package app

// RunPod is the gateway's first integration. Agents list GPUs, rent a pod with
// the person's approval, reach it over SSH and stop it. exo calls RunPod's v2
// REST API with the key from secrets.json, and guards the spending:
//
//   - Every rental names its hours, at most RunPodConfig.MaxHours, and exo
//     terminates the pod when they run out.
//   - A rental is refused if today's spending plus the most it could cost would
//     pass the daily cap.
//   - A pod belongs to the chat that rented it. That chat doesn't expire while
//     the pod runs, closing it offers to stop the pod, and a pod whose chat has
//     ended shows in the top bar until someone stops it.
//
// Pods get exo's own SSH key through the PUBLIC_KEY variable that RunPod's
// images read, so the keys on the person's account are never touched. Each pod
// has a Host alias in ~/.exo/ssh/config, which ~/.ssh/config includes, and its
// ProxyCommand asks exo where the pod is, so the alias works from the moment
// the rental is approved and still works if the pod's address changes.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

const runpodSecret = "runpod_api_key"

// runpodAPI is a variable so tests can point it at a fake.
var runpodAPI = "https://api.runpod.io"

const (
	// billingFresh is how long today's RunPod spending is reused before asking again.
	billingFresh = 5 * time.Minute
	// podCheckEvery is how often exo checks rented pods' hours and status.
	podCheckEvery = time.Minute
	// runpodTimeout is the longest one RunPod API call may take.
	runpodTimeout = 30 * time.Second
	// sshPoll is how often ssh asks exo whether a booting pod is reachable.
	sshPoll = 5 * time.Second
	// maxGPUs is the most GPUs one pod may have.
	maxGPUs = 8
)

type rpPod struct {
	ID     string  `json:"id"`
	Status string  `json:"status"`
	Cost   float64 `json:"cost"`
	SSH    *struct {
		Direct *struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		} `json:"direct"`
	} `json:"ssh"`
}

type rpGPU struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Memory int    `json:"memory"`
	Price  struct {
		Secure    float64 `json:"secure"`
		Community float64 `json:"community"`
	} `json:"price"`
	Availability string `json:"availability"`
}

func (g rpGPU) price(cloud string) float64 {
	if cloud == "COMMUNITY" {
		return g.Price.Community
	}
	return g.Price.Secure
}

func runpodDo(key, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, runpodAPI+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: runpodTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("RunPod: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("RunPod: %w", err)
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		return fmt.Errorf("RunPod: %s", tail(cmp.Or(e.Message, e.Error, strings.TrimSpace(string(data)), resp.Status), serviceTail))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// RentedPod is a pod exo rented. They're kept in ~/.exo/runpod.json, so the
// guards outlast a restart.
type RentedPod struct {
	ID    string  `json:"id"`
	Chat  string  `json:"chat,omitempty"`
	GPU   string  `json:"gpu"`
	Count int     `json:"count"`
	Rate  float64 `json:"rate"`
	// Status is RunPod's, as of the last check. Empty means just created.
	Status  string `json:"status,omitempty"`
	Started int64  `json:"started"`
	// Ends is when exo terminates the pod, in ms.
	Ends int64 `json:"ends"`
}

// billing reports whether the pod is still charging for compute.
func (p RentedPod) billing() bool {
	return p.Status == "" || p.Status == "PROVISIONING" || p.Status == "STARTING" || p.Status == "RUNNING"
}

type runpodState struct {
	mu     sync.Mutex
	loaded bool
	pods   []RentedPod
	// today is the day's spending from RunPod's billing, read at billed.
	today  float64
	billed time.Time
	err    string
}

func runpodPath() string { return filepath.Join(exoHome(), "runpod.json") }

// load must be called with mu held.
func (s *runpodState) load() {
	if !s.loaded {
		s.loaded = true
		_ = jsonfile.Read(runpodPath(), &s.pods)
	}
}

func (s *runpodState) list() []RentedPod {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return slices.Clone(s.pods)
}

// update changes the pods and saves them.
func (s *runpodState) update(change func([]RentedPod) []RentedPod) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.pods = change(s.pods)
	if err := jsonfile.Write(runpodPath(), s.pods); err != nil {
		log.Printf("runpod: %v", err)
	}
}

func (s *runpodState) get(id string) (RentedPod, bool) {
	for _, p := range s.list() {
		if p.ID == id {
			return p, true
		}
	}
	return RentedPod{}, false
}

// renting reports whether a chat has a pod that hasn't been stopped.
func (s *runpodState) renting(chat string) bool {
	return slices.ContainsFunc(s.list(), func(p RentedPod) bool { return p.Chat == chat })
}

func runpodKey() string { return readSecrets()[runpodSecret] }

// runpodChanged tells open pages to reload, so the bar follows the pods.
func (a *App) runpodChanged() {
	if a.hub != nil {
		a.hub.send([]byte(`{"runpod":true}`))
	}
}

// runpodToday is the day's spending so far. RunPod's billing lags a little, so
// a reading under five minutes old is used again unless fresh is set.
func (a *App) runpodToday(fresh bool) (float64, error) {
	a.runpod.mu.Lock()
	today, at := a.runpod.today, a.runpod.billed
	a.runpod.mu.Unlock()
	if !fresh && time.Since(at) < billingFresh {
		return today, nil
	}
	var resp struct {
		Records []struct {
			Total float64 `json:"totalAmount"`
		} `json:"records"`
	}
	err := runpodDo(runpodKey(), "GET", "/v2/billing?bucketSize=day&lastN=1", nil, &resp)
	a.runpod.mu.Lock()
	defer a.runpod.mu.Unlock()
	if err != nil {
		a.runpod.err = err.Error()
		return 0, err
	}
	a.runpod.today, a.runpod.billed, a.runpod.err = 0, time.Now(), ""
	if n := len(resp.Records); n > 0 {
		a.runpod.today = resp.Records[n-1].Total
	}
	return a.runpod.today, nil
}

func runpodCatalog(cloud string) ([]rpGPU, error) {
	var resp struct {
		GPUs []rpGPU `json:"gpus"`
	}
	err := runpodDo(runpodKey(), "GET", "/v2/catalog/gpus?include=AVAILABILITY&product=POD&cloud="+cloud, nil, &resp)
	return resp.GPUs, err
}

func object(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "required": required, "properties": props}
}

var cloudProp = map[string]any{"type": "string", "enum": []string{"SECURE", "COMMUNITY"},
	"description": "SECURE is RunPod's own data centers, the default. COMMUNITY is cheaper hosts run by others."}

var runpodTools = []gatewayTool{
	{
		Name:        "runpod_gpus",
		Description: "List the GPUs in stock on RunPod, cheapest first, with VRAM and price per hour. Pass an id from here to runpod_rent.",
		Schema: object(nil, map[string]any{
			"cloud":       cloudProp,
			"min_vram_gb": map[string]any{"type": "integer", "description": "Leave out GPUs with less VRAM than this."},
		}),
		Policy: PolicyAllow, ReadOnly: true, Run: runpodGPUs,
	},
	{
		Name: "runpod_rent",
		Description: "Rent a GPU pod on RunPod. The result names an ssh alias for it, and ssh, scp and rsync work with it; the first connection waits while the pod boots. " +
			"exo terminates the pod when its hours run out, deleting its disk, so copy results back before then, and call runpod_stop as soon as you're done.",
		Schema: object([]string{"gpu", "hours", "purpose"}, map[string]any{
			"gpu":     map[string]any{"type": "string", "description": "A GPU id from runpod_gpus."},
			"count":   map[string]any{"type": "integer", "minimum": 1, "maximum": maxGPUs, "description": "GPUs on the pod. Default 1."},
			"hours":   map[string]any{"type": "number", "description": "How long the pod may run before exo terminates it."},
			"purpose": map[string]any{"type": "string", "description": "What it's for, in a sentence, for the person approving it."},
			"cloud":   cloudProp,
			"image":   map[string]any{"type": "string", "description": "Docker image. It must start sshd from PUBLIC_KEY, as RunPod's own images do. Default is RunPod's PyTorch image."},
			"disk_gb": map[string]any{"type": "integer", "description": "Container disk in GB. Defaults to the size the person set."},
		}),
		Policy: PolicyApprove, Hold: holdRent, Run: runRent,
	},
	{
		Name:        "runpod_pods",
		Description: "List the pods exo has rented, with their status, price, time left, ssh alias and chat.",
		Schema:      object(nil, map[string]any{}),
		Policy:      PolicyAllow, ReadOnly: true, Run: runpodPods,
	},
	{
		Name:        "runpod_stop",
		Description: "Terminate a pod exo rented. Its disk is deleted, so copy back what you need first.",
		Schema:      object([]string{"pod"}, map[string]any{"pod": map[string]any{"type": "string", "description": "The pod's id or ssh alias."}}),
		Policy:      PolicyAllow, Run: runpodStopTool,
	},
}

func runpodGPUs(a *App, _ string, args json.RawMessage) (string, error) {
	var in struct {
		Cloud   string `json:"cloud"`
		MinVRAM int    `json:"min_vram_gb"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	cloud := cmp.Or(strings.ToUpper(in.Cloud), "SECURE")
	gpus, err := runpodCatalog(cloud)
	if err != nil {
		return "", err
	}
	gpus = slices.DeleteFunc(gpus, func(g rpGPU) bool {
		return g.Availability == "NONE" || g.price(cloud) <= 0 || g.Memory < in.MinVRAM
	})
	slices.SortFunc(gpus, func(x, y rpGPU) int { return cmp.Compare(x.price(cloud), y.price(cloud)) })
	if len(gpus) == 0 {
		return "No GPUs like that are in stock on the " + strings.ToLower(cloud) + " cloud right now.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "In stock on the %s cloud, per GPU:\n", strings.ToLower(cloud))
	for _, g := range gpus {
		fmt.Fprintf(&b, "- %s: %d GB, $%.2f/h, %s stock (id %q)\n", g.Name, g.Memory, g.price(cloud), strings.ToLower(cmp.Or(g.Availability, "unknown")), g.ID)
	}
	return b.String(), nil
}

type rentRequest struct {
	GPU     string  `json:"gpu"`
	Count   int     `json:"count"`
	Hours   float64 `json:"hours"`
	Purpose string  `json:"purpose"`
	Cloud   string  `json:"cloud"`
	Image   string  `json:"image"`
	DiskGB  int     `json:"disk_gb"`
	name    string
	rate    float64
}

// rent checks a rental against the limits and today's prices. It runs when the
// call is held and again on approval, since prices and spending move.
func (a *App) rent(args json.RawMessage) (rentRequest, error) {
	var r rentRequest
	if err := json.Unmarshal(args, &r); err != nil {
		return r, fmt.Errorf("invalid arguments: %w", err)
	}
	a.mu.RLock()
	cfg := a.cfg.RunPod
	a.mu.RUnlock()
	r.Count, r.DiskGB = cmp.Or(r.Count, 1), cmp.Or(r.DiskGB, cfg.DiskGB)
	r.Cloud, r.Image = cmp.Or(strings.ToUpper(r.Cloud), "SECURE"), cmp.Or(strings.TrimSpace(r.Image), cfg.Image)
	switch {
	case r.Count < 1 || r.Count > maxGPUs:
		return r, fmt.Errorf("count must be 1 to %d", maxGPUs)
	case r.Cloud != "SECURE" && r.Cloud != "COMMUNITY":
		return r, fmt.Errorf("unknown cloud %q", r.Cloud)
	case r.Hours <= 0 || r.Hours > cfg.MaxHours:
		return r, fmt.Errorf("hours must be more than 0 and at most %g, the limit the person set", cfg.MaxHours)
	case r.DiskGB < 1 || r.DiskGB > cfg.MaxDiskGB:
		return r, fmt.Errorf("disk_gb must be 1 to %d, the limit the person set", cfg.MaxDiskGB)
	case r.Image == "" || strings.ContainsAny(r.Image, " \t\n"):
		return r, fmt.Errorf("%q is not an image name", r.Image)
	}
	gpus, err := runpodCatalog(r.Cloud)
	if err != nil {
		return r, err
	}
	i := slices.IndexFunc(gpus, func(g rpGPU) bool { return g.ID == r.GPU })
	if i < 0 {
		return r, fmt.Errorf("unknown GPU %q: runpod_gpus lists them", r.GPU)
	}
	if gpus[i].Availability == "NONE" {
		return r, fmt.Errorf("%s is out of stock on the %s cloud", gpus[i].Name, strings.ToLower(r.Cloud))
	}
	r.name, r.rate = gpus[i].Name, gpus[i].price(r.Cloud)*float64(r.Count)
	today, err := a.runpodToday(false)
	if err != nil {
		return r, err
	}
	if most := r.rate * r.Hours; today+most > cfg.DailyCap {
		return r, fmt.Errorf("this could cost up to %s, and with %s spent today that passes the daily cap of %s. "+
			"Ask for fewer hours or a cheaper GPU, or ask the person to raise the cap in exo's settings", money(most), money(today), money(cfg.DailyCap))
	}
	return r, nil
}

func money(v float64) string { return fmt.Sprintf("$%.2f", v) }

func hoursText(h float64) string { return durText(time.Duration(h * float64(time.Hour))) }

// durText writes a duration to the minute: 4h, 1h 30m, 45m.
func durText(d time.Duration) string {
	d = max(d.Round(time.Minute), 0)
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func holdRent(a *App, _ string, args json.RawMessage) (Call, error) {
	r, err := a.rent(args)
	if err != nil {
		return Call{}, err
	}
	detail := fmt.Sprintf("**%s/h** on the %s cloud. exo terminates it after **%s**, so it costs at most **%s**.\n\nImage `%s`, %d GB disk.",
		money(r.rate), strings.ToLower(r.Cloud), hoursText(r.Hours), money(r.rate*r.Hours), r.Image, r.DiskGB)
	if p := strings.TrimSpace(r.Purpose); p != "" {
		detail += "\n\n> " + strings.ReplaceAll(p, "\n", "\n> ")
	}
	return Call{Title: fmt.Sprintf("renting %d× %s on RunPod", r.Count, r.name), Detail: detail}, nil
}

func runRent(a *App, chat string, args json.RawMessage) (string, error) {
	r, err := a.rent(args)
	if err != nil {
		return "", err
	}
	pub, err := sshKeyPair()
	if err != nil {
		return "", err
	}
	body := map[string]any{
		"name": strings.TrimSuffix("exo-"+chat, "-"), "cloud": r.Cloud, "gpu": map[string]any{"id": r.GPU, "count": r.Count},
		"image": r.Image, "disk": r.DiskGB, "ports": []string{"22/tcp"}, "env": map[string]string{"PUBLIC_KEY": pub}, "startSsh": true,
	}
	var pod rpPod
	if err := runpodDo(runpodKey(), "POST", "/v2/pods", body, &pod); err != nil {
		return "", err
	}
	now := time.Now()
	ends := now.Add(time.Duration(r.Hours * float64(time.Hour)))
	rp := RentedPod{ID: pod.ID, Chat: chat, GPU: r.name, Count: r.Count, Rate: cmp.Or(pod.Cost, r.rate), Status: pod.Status,
		Started: now.UnixMilli(), Ends: ends.UnixMilli()}
	a.runpod.update(func(ps []RentedPod) []RentedPod { return append(ps, rp) })
	if err := writeSSHConfig(a.runpod.list()); err != nil {
		return "", fmt.Errorf("pod %s was rented, but its ssh alias couldn't be written: %w", pod.ID, err)
	}
	if err := ensureSSHInclude(); err != nil {
		return "", fmt.Errorf("pod %s was rented, but ~/.ssh/config couldn't include its alias: %w", pod.ID, err)
	}
	a.runpodChanged()
	return fmt.Sprintf("Pod %s is starting: %d× %s at %s/h. Connect with `ssh %s`; scp and rsync work with the same alias. "+
		"The first connection waits while the pod boots, which usually takes a few minutes. "+
		"exo terminates it at %s, %s from now, deleting its disk, so copy results back before then, and call runpod_stop as soon as you're done.",
		pod.ID, r.Count, r.name, money(rp.Rate), sshAlias(pod.ID), ends.Format("15:04"), hoursText(r.Hours)), nil
}

func runpodPods(a *App, _ string, _ json.RawMessage) (string, error) {
	pods := a.runpod.list()
	if len(pods) == 0 {
		return "exo has no pods rented.", nil
	}
	var b strings.Builder
	for _, p := range pods {
		fmt.Fprintf(&b, "- %s (`ssh %s`): %d× %s, %s, %s/h, terminated in %s", p.ID, sshAlias(p.ID), p.Count, p.GPU,
			strings.ToLower(cmp.Or(p.Status, "starting")), money(p.Rate), durText(time.Until(time.UnixMilli(p.Ends))))
		if c, ok := a.chat(p.Chat); ok {
			fmt.Fprintf(&b, ", rented by chat %q", chatTitle(c))
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

func chatTitle(c Chat) string { return cmp.Or(c.Short, c.Title, c.ID) }

func runpodStopTool(a *App, _ string, args json.RawMessage) (string, error) {
	var in struct {
		Pod string `json:"pod"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	id := strings.TrimPrefix(strings.TrimSpace(in.Pod), "runpod-")
	if err := a.StopPod(id); err != nil {
		return "", err
	}
	return "Terminated pod " + id + ".", nil
}

// StopPod terminates one of exo's pods. Pods exo didn't rent are left alone.
func (a *App) StopPod(id string) error {
	if _, ok := a.runpod.get(id); !ok {
		return fmt.Errorf("exo hasn't rented a pod %q", id)
	}
	if err := runpodDo(runpodKey(), "DELETE", "/v2/pods/"+url.PathEscape(id), nil, nil); err != nil && !strings.Contains(err.Error(), "not found") {
		return err
	}
	a.forgetPods(id)
	return nil
}

func (a *App) forgetPods(ids ...string) {
	a.runpod.update(func(ps []RentedPod) []RentedPod {
		return slices.DeleteFunc(ps, func(p RentedPod) bool { return slices.Contains(ids, p.ID) })
	})
	if err := writeSSHConfig(a.runpod.list()); err != nil {
		log.Printf("runpod: %v", err)
	}
	a.runpodChanged()
}

// startRunPod checks the pods once a minute.
func (a *App) startRunPod() {
	if err := writeSSHConfig(a.runpod.list()); err != nil {
		log.Printf("runpod: %v", err)
	}
	go func() {
		for {
			a.checkPods(time.Now())
			time.Sleep(podCheckEvery)
		}
	}()
}

// checkPods follows each pod's status and rate, terminates any whose hours are
// up, and forgets those RunPod no longer has.
func (a *App) checkPods(now time.Time) {
	key := runpodKey()
	pods := a.runpod.list()
	if key == "" {
		return
	}
	if _, err := a.runpodToday(false); err != nil {
		log.Printf("runpod billing: %v", err)
	}
	if len(pods) == 0 {
		return
	}
	var resp struct {
		Pods []rpPod `json:"pods"`
	}
	if err := runpodDo(key, "GET", "/v2/pods", nil, &resp); err != nil {
		a.runpod.mu.Lock()
		a.runpod.err = err.Error()
		a.runpod.mu.Unlock()
		return
	}
	live := map[string]rpPod{}
	for _, p := range resp.Pods {
		live[p.ID] = p
	}
	var gone []string
	for _, p := range pods {
		got, ok := live[p.ID]
		if !ok || got.Status == "TERMINATED" {
			gone = append(gone, p.ID)
			continue
		}
		if now.UnixMilli() >= p.Ends {
			if err := runpodDo(key, "DELETE", "/v2/pods/"+url.PathEscape(p.ID), nil, nil); err != nil {
				log.Printf("runpod: terminate %s: %v", p.ID, err)
				continue
			}
			log.Printf("runpod: terminated %s, its hours were up", p.ID)
			gone = append(gone, p.ID)
		}
	}
	a.runpod.update(func(ps []RentedPod) []RentedPod {
		for i, p := range ps {
			if got, ok := live[p.ID]; ok {
				ps[i].Status, ps[i].Rate = got.Status, cmp.Or(got.Cost, p.Rate)
			}
		}
		return ps
	})
	a.forgetPods(gone...)
}

// RunPodMeter is RunPod's part of the bar at the top of the app. Burn is what
// the pods charging for compute cost per hour, and Orphans counts pods whose
// chat has ended.
type RunPodMeter struct {
	Today   float64 `json:"today"`
	Cap     float64 `json:"cap"`
	Burn    float64 `json:"burn"`
	Pods    int     `json:"pods"`
	Orphans int     `json:"orphans"`
	Error   string  `json:"error,omitempty"`
}

func (a *App) runpodMeter() *RunPodMeter {
	if runpodKey() == "" {
		return nil
	}
	a.mu.RLock()
	m := &RunPodMeter{Cap: a.cfg.RunPod.DailyCap}
	a.mu.RUnlock()
	a.runpod.mu.Lock()
	m.Today, m.Error = a.runpod.today, a.runpod.err
	a.runpod.mu.Unlock()
	for _, p := range a.runpod.list() {
		m.Pods++
		if p.billing() {
			m.Burn += p.Rate
		}
		if c, ok := a.chat(p.Chat); !ok || !c.open() {
			m.Orphans++
		}
	}
	return m
}

// PodView is a pod as settings and the close prompt show it.
type PodView struct {
	RentedPod
	Alias     string `json:"alias"`
	ChatTitle string `json:"chat_title,omitempty"`
	ChatOpen  bool   `json:"chat_open"`
}

func (a *App) podViews() []PodView {
	out := []PodView{}
	for _, p := range a.runpod.list() {
		v := PodView{RentedPod: p, Alias: sshAlias(p.ID)}
		if c, ok := a.chat(p.Chat); ok {
			v.ChatTitle, v.ChatOpen = chatTitle(c), c.open()
		}
		out = append(out, v)
	}
	return out
}

// RunPodSettings is the RunPod section of settings. The key itself never
// leaves exo: the page only learns its last four characters.
type RunPodSettings struct {
	KeyHint string       `json:"key_hint,omitempty"`
	Config  RunPodConfig `json:"config"`
	Pods    []PodView    `json:"pods"`
	Tools   []ToolView   `json:"tools"`
}

func (a *App) runpodSettings() RunPodSettings {
	s := RunPodSettings{Pods: a.podViews(), Tools: a.ToolViews("runpod")}
	if k := runpodKey(); len(k) > 4 {
		s.KeyHint = k[len(k)-4:]
	}
	a.mu.RLock()
	s.Config = a.cfg.RunPod
	a.mu.RUnlock()
	return s
}

// SetRunPodKey checks a key against RunPod before saving it, and makes exo's
// SSH key ready. An empty key turns the integration off.
func (a *App) SetRunPodKey(key string) error {
	key = strings.TrimSpace(key)
	if key != "" {
		if err := runpodDo(key, "GET", "/v2/pods?limit=1", nil, nil); err != nil {
			return err
		}
		if _, err := sshKeyPair(); err != nil {
			return err
		}
	}
	if err := saveSecret(runpodSecret, key); err != nil {
		return err
	}
	a.runpod.mu.Lock()
	a.runpod.billed, a.runpod.err = time.Time{}, ""
	a.runpod.mu.Unlock()
	if key != "" {
		go a.checkPods(time.Now())
	}
	a.runpodChanged()
	return nil
}

func (a *App) SetRunPodConfig(c RunPodConfig) error {
	c.Image = strings.TrimSpace(c.Image)
	switch {
	case c.MaxHours <= 0:
		return errors.New("the longest rental needs to be more than 0 hours")
	case c.DailyCap <= 0:
		return errors.New("the daily cap needs to be more than $0")
	case c.Image == "" || strings.ContainsAny(c.Image, " \t\n"):
		return fmt.Errorf("%q is not an image name", c.Image)
	case c.DiskGB < 1 || c.MaxDiskGB < c.DiskGB:
		return errors.New("the default disk needs at least 1 GB, and the maximum can't be below it")
	case c.ReadyMinutes < 1:
		return errors.New("the wait for a pod to boot needs to be at least 1 minute")
	}
	if err := updateConfig(func(cfg *Config) { cfg.RunPod = c }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.RunPod = c
	a.mu.Unlock()
	a.runpodChanged()
	return nil
}

// podSSH is where to reach a pod over SSH, or its status while it isn't up.
func (a *App) podSSH(id string) (map[string]any, error) {
	if _, ok := a.runpod.get(id); !ok {
		return nil, fmt.Errorf("exo hasn't rented a pod %q", id)
	}
	var pod rpPod
	if err := runpodDo(runpodKey(), "GET", "/v2/pods/"+url.PathEscape(id), nil, &pod); err != nil {
		return nil, err
	}
	switch {
	case pod.Status == "RUNNING" && pod.SSH != nil && pod.SSH.Direct != nil:
		return map[string]any{"host": pod.SSH.Direct.Host, "port": pod.SSH.Direct.Port}, nil
	case pod.Status == "EXITED" || pod.Status == "ERROR" || pod.Status == "TERMINATED":
		return nil, fmt.Errorf("pod %s is %s", id, strings.ToLower(pod.Status))
	}
	return map[string]any{"status": cmp.Or(pod.Status, "STARTING")}, nil
}

func sshDir() string     { return filepath.Join(exoHome(), "ssh") }
func sshKeyPath() string { return filepath.Join(sshDir(), "id_ed25519") }
func sshAlias(id string) string {
	return "runpod-" + id
}

// sshKeyPair makes exo's key on first use and returns its public half. The key
// is only ever given to pods exo rents.
func sshKeyPair() (string, error) {
	if b, err := os.ReadFile(sshKeyPath() + ".pub"); err == nil {
		return strings.TrimSpace(string(b)), nil
	}
	if err := os.MkdirAll(sshDir(), 0o700); err != nil {
		return "", err
	}
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "exo-runpod", "-f", sshKeyPath()).CombinedOutput(); err != nil {
		return "", fmt.Errorf("ssh-keygen: %v: %s", err, out)
	}
	b, err := os.ReadFile(sshKeyPath() + ".pub")
	return strings.TrimSpace(string(b)), err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// writeSSHConfig writes a Host alias for each pod.
func writeSSHConfig(pods []RentedPod) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by exo for the RunPod pods it rents, and rewritten whenever they change.\n")
	for _, p := range pods {
		fmt.Fprintf(&b, "\nHost %s\n  User root\n  IdentityFile %q\n  IdentitiesOnly yes\n  StrictHostKeyChecking no\n"+
			"  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n  ProxyCommand %s pod-proxy %s\n", sshAlias(p.ID), sshKeyPath(), shellQuote(exe), p.ID)
	}
	if err := os.MkdirAll(sshDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(sshDir(), "config"), []byte(b.String()), 0o600)
}

// ensureSSHInclude adds exo's aliases to ~/.ssh/config, once, at the top so
// they apply whatever the rest of the file says.
func ensureSSHInclude() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".ssh", "config")
	line := fmt.Sprintf("Include %q", filepath.Join(sshDir(), "config"))
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.Contains(string(old), line) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("# Added by exo, for the RunPod pods it rents.\n"+line+"\n\n"+string(old)), 0o600)
}

// podProxy is ssh's ProxyCommand for a pod. It asks the running exo where the
// pod is, waiting while it boots, then carries the connection.
func podProxy(id string) {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal("exo: ", err)
	}
	where := "http://" + cfg.Listen + "/api/runpod/pods/" + url.PathEscape(id) + "/ssh"
	deadline := time.Now().Add(time.Duration(cfg.RunPod.ReadyMinutes) * time.Minute)
	said := ""
	var ep struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	for {
		status := "not answering"
		req, _ := http.NewRequest("GET", where, nil)
		if tok, err := apiToken(); err == nil {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			err = json.NewDecoder(resp.Body).Decode(&ep)
			resp.Body.Close()
			if ep.Error != "" {
				log.Fatal("exo: ", ep.Error)
			}
			if err == nil && ep.Host != "" {
				break
			}
			status = strings.ToLower(cmp.Or(ep.Status, "starting"))
		}
		if status != said {
			fmt.Fprintf(os.Stderr, "exo: pod %s is %s, waiting\n", id, status)
			said = status
		}
		if time.Now().After(deadline) {
			log.Fatalf("exo: pod %s still isn't reachable", id)
		}
		time.Sleep(sshPoll)
	}
	conn, err := net.Dial("tcp", net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)))
	if err != nil {
		log.Fatal("exo: ", err)
	}
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(os.Stdout, conn)
}
