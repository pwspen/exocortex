package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

const runpodSecret = "runpod_api_key"
const skyTimeout = 45 * time.Second

// RentedPod is a pod exo rented. They're kept in ~/.exo/runpod.json, so the
// guards outlast a restart.
type RentedPod struct {
	ID    string  `json:"id"`
	Chat  string  `json:"chat,omitempty"`
	GPU   string  `json:"gpu"`
	Count int     `json:"count"`
	Rate  float64 `json:"rate"`
	// Status comes from SkyPilot, or from RunPod for pre-upgrade rentals.
	Status string `json:"status,omitempty"`
	// Ends is when exo terminates the pod, in ms.
	Ends    int64 `json:"ends"`
	Sky     bool  `json:"sky,omitempty"`
	ReadyBy int64 `json:"ready_by,omitempty"`
}

func (p RentedPod) alias() string {
	if p.Sky {
		return p.ID
	}
	return "runpod-" + p.ID
}

// billing reports whether the pod is still charging for compute.
func (p RentedPod) billing() bool {
	return p.Status == "UP" || p.Status == "INIT" || p.Status == "" || p.Status == "PROVISIONING" || p.Status == "STARTING" || p.Status == "RUNNING"
}

type runpodState struct {
	op       sync.Mutex // serializes approval rechecks, launches, and reconciliation
	mu       sync.Mutex
	loaded   bool
	loadErr  error
	pods     []RentedPod
	cost     []skyCost
	err      string
	readCost bool
	command  func(string, time.Duration, ...string) ([]byte, error)
}

func runpodPath() string { return filepath.Join(exoHome(), "runpod.json") }

// load must be called with mu held.
func (s *runpodState) load() {
	if !s.loaded {
		s.loaded = true
		s.loadErr = jsonfile.Read(runpodPath(), &s.pods)
		if errors.Is(s.loadErr, os.ErrNotExist) {
			s.loadErr = nil
		}
		if s.loadErr != nil {
			s.err = s.loadErr.Error()
		}
	}
}

func (s *runpodState) list() []RentedPod {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return slices.Clone(s.pods)
}

// update changes the pods and saves them.
func (s *runpodState) update(change func([]RentedPod) []RentedPod) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if s.loadErr != nil {
		return s.loadErr
	}
	next := change(slices.Clone(s.pods))
	if slices.Equal(next, s.pods) {
		return nil
	}
	if err := jsonfile.Write(runpodPath(), next); err != nil {
		return err
	}
	s.pods = next
	return nil
}

func (s *runpodState) snapshotError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.loadErr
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

// skyOffer is one priced GPU configuration from the SkyPilot catalog.
type skyOffer struct {
	Instance string
	GPU      string
	Count    int
	VRAM     int
	Rate     float64
}

type skyCluster struct {
	Name   string
	Status string
}

type skyCost struct {
	Name      string
	TotalCost float64    `json:"total_cost"`
	Duration  float64    `json:"duration"`
	Intervals [][2]int64 `json:"usage_intervals"`
}

// The CLI's --days filters cluster records, while total_cost is lifetime
// cost. Price only the parts of their usage intervals inside this window.
func skySpend(records []skyCost, now time.Time) float64 {
	end, start := now.Unix(), now.Add(-24*time.Hour).Unix()
	var spend float64
	for _, c := range records {
		for _, interval := range c.Intervals {
			stop := cmp.Or(interval[1], end)
			spend += c.rate() * float64(max(0, min(stop, end)-max(interval[0], start))) / 3600
		}
	}
	return spend
}

func (c skyCost) rate() float64 {
	if c.Duration <= 0 {
		return 0
	}
	return c.TotalCost / c.Duration * 3600
}

func (s *runpodState) sky(timeout time.Duration, args ...string) ([]byte, error) {
	if s.command != nil {
		return s.command(runpodKey(), timeout, args...)
	}
	return skyCommand(runpodKey(), timeout, args...)
}

func (s *runpodState) stopServer() error {
	_, err := s.sky(skyTimeout, "shutdown")
	return err
}

func skyRead[T any](s *runpodState, args ...string) ([]T, error) {
	out, err := s.sky(skyTimeout, args...)
	var records []T
	if err == nil {
		err = skyJSON(out, &records)
	}
	return records, err
}

func (s *runpodState) status() ([]skyCluster, error) {
	return skyRead[skyCluster](s, "status", "--refresh", "--no-show-managed-jobs", "--no-show-services", "--no-show-pools", "-o", "json")
}

func (a *App) refreshClusters() error {
	clusters, err := a.runpod.status()
	if err != nil {
		return err
	}
	return a.runpod.update(func(pods []RentedPod) []RentedPod {
		var keep []RentedPod
		for _, p := range pods {
			if p.Sky {
				if i := slices.IndexFunc(clusters, func(c skyCluster) bool { return c.Name == p.ID }); i >= 0 {
					p.Status = clusters[i].Status
					if p.Status == "UP" {
						p.ReadyBy = 0
					}
				} else if p.ReadyBy == 0 {
					continue
				}
			}
			keep = append(keep, p)
		}
		return keep
	})
}

func (a *App) refreshSky() (float64, error) {
	if err := a.refreshClusters(); err != nil {
		return 0, err
	}
	return a.refreshSkyCosts()
}

func (a *App) refreshSkyCosts() (float64, error) {
	cost, err := skyRead[skyCost](&a.runpod, "cost-report", "-o", "json", "--days", "1")
	if err != nil {
		return 0, err
	}
	a.runpod.mu.Lock()
	a.runpod.cost, a.runpod.err = cost, ""
	a.runpod.mu.Unlock()
	a.runpod.readCost = true
	return skySpend(cost, time.Now()), a.runpod.update(func(pods []RentedPod) []RentedPod {
		for i, p := range pods {
			if p.Sky {
				if j := slices.IndexFunc(cost, func(c skyCost) bool { return c.Name == p.ID }); j >= 0 {
					pods[i].Rate = cmp.Or(cost[j].rate(), p.Rate)
				}
			}
		}
		return pods
	})
}

type skyRequest struct {
	GPU     string  `json:"gpu"`
	Count   int     `json:"count"`
	Hours   float64 `json:"hours"`
	Purpose string  `json:"purpose"`
	Cloud   string  `json:"cloud"`
	Image   string  `json:"image"`
	DiskGB  int     `json:"disk_gb"`
}

func (r skyRequest) offers(s *runpodState) ([]skyOffer, error) {
	if r.Cloud != "SECURE" && r.Cloud != "COMMUNITY" {
		return nil, fmt.Errorf("unknown RunPod cloud %q", r.Cloud)
	}
	offers, err := skyRead[skyOffer](s, "catalog")
	if err != nil {
		return nil, err
	}
	offers = slices.DeleteFunc(offers, func(o skyOffer) bool {
		return o.Count != r.Count || !strings.HasSuffix(o.Instance, "_"+r.Cloud)
	})
	slices.SortFunc(offers, func(x, y skyOffer) int {
		return cmp.Or(cmp.Compare(x.Rate, y.Rate), cmp.Compare(x.Instance, y.Instance))
	})
	return offers, nil
}

func skyGPUs(a *App, _ string, args json.RawMessage) (string, error) {
	var in struct {
		Cloud   string `json:"cloud"`
		Count   int    `json:"count"`
		MinVRAM int    `json:"min_vram_gb"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	count := cmp.Or(in.Count, 1)
	if count < 1 || count > 8 || in.MinVRAM < 0 {
		return "", errors.New("count must be 1 to 8 and min_vram_gb must be nonnegative")
	}
	offers, err := (skyRequest{Count: count, Cloud: cmp.Or(strings.ToUpper(in.Cloud), "SECURE")}).offers(&a.runpod)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("SkyPilot catalog estimates for RunPod. Live availability can vary.\n")
	for _, o := range offers {
		if o.VRAM >= in.MinVRAM {
			fmt.Fprintf(&b, "- %s: %d GPUs, %d GB each, %s/h\n", o.GPU, o.Count, o.VRAM, money(o.Rate))
		}
	}
	return b.String(), nil
}

// rent runs under op before holding the approval and again on execution.
func (a *App) rent(args json.RawMessage) (skyRequest, skyOffer, float64, error) {
	var r skyRequest
	empty := skyOffer{}
	if err := json.Unmarshal(args, &r); err != nil {
		return r, empty, 0, err
	}
	if runpodKey() == "" {
		return r, empty, 0, errors.New("save a RunPod key in settings first")
	}
	cfg := a.runpodConfig()
	r.Count, r.DiskGB = cmp.Or(r.Count, 1), cmp.Or(r.DiskGB, cfg.DiskGB)
	r.Cloud = cmp.Or(strings.ToUpper(r.Cloud), "SECURE")
	r.Image = cmp.Or(strings.TrimSpace(r.Image), cfg.Image)
	switch {
	case r.Count < 1 || r.Count > 8:
		return r, empty, 0, errors.New("count must be 1 to 8")
	case r.Hours <= 0 || r.Hours > cfg.MaxHours:
		return r, empty, 0, fmt.Errorf("hours must be more than 0 and at most %g", cfg.MaxHours)
	case r.DiskGB < 1 || r.DiskGB > cfg.MaxDiskGB:
		return r, empty, 0, fmt.Errorf("disk_gb must be 1 to %d", cfg.MaxDiskGB)
	case r.Image == "" || strings.ContainsAny(r.Image, " \t\n"):
		return r, empty, 0, fmt.Errorf("%q is not an image name", r.Image)
	case strings.TrimSpace(r.Purpose) == "":
		return r, empty, 0, errors.New("a launch needs a purpose for the approval card")
	}
	offers, err := r.offers(&a.runpod)
	if err != nil {
		return r, empty, 0, err
	}
	i := slices.IndexFunc(offers, func(o skyOffer) bool { return o.GPU == r.GPU })
	if i < 0 {
		return r, empty, 0, fmt.Errorf("no %d× %s on %s in the SkyPilot catalog. See sky_gpus", r.Count, r.GPU, r.Cloud)
	}
	spent, err := a.refreshSky()
	if err == nil && spent >= cfg.DailyCap {
		err = fmt.Errorf("estimated spending for the past 24 hours is %s, at or above the %s cap", money(spent), money(cfg.DailyCap))
	}
	return r, offers[i], spent, err
}

func money(v float64) string { return fmt.Sprintf("$%.2f", v) }

func hoursText(h float64) string { return durText(time.Duration(h * float64(time.Hour))) }

func durText(d time.Duration) string {
	d = max(d.Round(time.Minute), 0)
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	default:
		return fmt.Sprintf("%dh %dm", h, m)
	}
}

func holdSkyLaunch(a *App, _ string, args json.RawMessage) (Call, error) {
	defer a.skyOperation()()
	r, o, spend, err := a.rent(args)
	if err != nil {
		return Call{}, err
	}
	return Call{
		Title: fmt.Sprintf("renting %d× %s on RunPod", r.Count, o.GPU),
		Detail: fmt.Sprintf("**%s/h** catalog estimate on %s. exo terminates the cluster after **%s**, for an estimated **%s**. "+
			"Estimated spending over the past 24 hours is %s.\n\nImage `%s`, %d GB disk.\n\n> %s",
			money(o.Rate), strings.ToLower(r.Cloud), hoursText(r.Hours), money(o.Rate*r.Hours), money(spend), r.Image, r.DiskGB,
			strings.ReplaceAll(strings.TrimSpace(r.Purpose), "\n", "\n> ")),
	}, nil
}

func skyLaunch(a *App, chat string, args json.RawMessage) (string, error) {
	defer a.skyOperation()()
	r, o, _, err := a.rent(args)
	if err != nil {
		return "", err
	}
	if err := ensureSkySSHInclude(); err != nil {
		return "", err
	}
	readyMinutes := a.runpodConfig().ReadyMinutes
	now := time.Now()
	id := "exo-" + cmp.Or(chat, "unassigned") + "-" + newID()
	p := RentedPod{ID: id, Chat: chat, GPU: o.GPU, Count: o.Count, Rate: o.Rate, Status: "INIT", Sky: true,
		Ends:    now.Add(time.Duration(r.Hours * float64(time.Hour))).UnixMilli(),
		ReadyBy: now.Add(time.Duration(readyMinutes) * time.Minute).UnixMilli()}
	if err := a.runpod.update(func(pods []RentedPod) []RentedPod { return append(pods, p) }); err != nil {
		return "", err
	}
	// Keep the persisted ID on any ambiguous submission result, so a request
	// accepted just before a disconnect is still discoverable and terminates.
	if _, err := a.runpod.sky(skyTimeout, "launch", "--async", "--yes", "--cluster", id, "--infra", "runpod",
		"--instance-type", o.Instance, "--image-id", "docker:"+strings.TrimPrefix(r.Image, "docker:"), "--disk-size", strconv.Itoa(r.DiskGB)); err != nil {
		return "", fmt.Errorf("launch of %s could not be confirmed and will be checked for cleanup: %w", id, err)
	}
	return fmt.Sprintf("SkyPilot is provisioning %s at an estimated %s/h. Use sky_status until it is UP, then connect with `ssh %s` from this machine. "+
		"exo will tear it down at %s. Copy back results before then and use sky_down when done.",
		id, money(p.Rate), id, time.UnixMilli(p.Ends).Format("15:04 MST")), nil
}

func skyStatus(a *App, _ string, _ json.RawMessage) (string, error) {
	defer a.skyOperation()()
	if slices.ContainsFunc(a.runpod.list(), func(p RentedPod) bool { return p.Sky }) {
		if err := a.refreshClusters(); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	for _, p := range a.runpod.list() {
		fmt.Fprintf(&b, "- %s (`ssh %s`): %d× %s, %s, %s/h, terminates in %s",
			p.ID, p.alias(), p.Count, p.GPU, cmp.Or(p.Status, "STARTING"), money(p.Rate), durText(time.Until(time.UnixMilli(p.Ends))))
		if c, ok := a.chat(p.Chat); ok {
			fmt.Fprintf(&b, ", rented by chat %q", cmp.Or(c.Short, c.Title, c.ID))
		}
		b.WriteByte('\n')
	}
	return cmp.Or(b.String(), "exo has no GPU rentals."), nil
}

func skyDown(a *App, _ string, args json.RawMessage) (string, error) {
	var in struct {
		Cluster string `json:"cluster"`
		Pod     string `json:"pod"` // Older held stop calls.
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	id := strings.TrimPrefix(strings.TrimSpace(cmp.Or(in.Cluster, in.Pod)), "runpod-")
	if err := a.StopPod(id); err != nil {
		return "", err
	}
	return "Terminated " + id + ".", nil
}

func (a *App) StopPod(id string) error {
	defer a.skyOperation()()
	p, ok := a.runpod.get(id)
	if !ok {
		return fmt.Errorf("exo hasn't rented %q", id)
	}
	return a.stopPod(p)
}

func (a *App) stopPod(p RentedPod) error {
	if p.Sky {
		s := &a.runpod
		// A queued launch may not yet show in cluster status. Cancel its
		// requests before asking SkyPilot to clean up any allocated cluster.
		if p.ReadyBy != 0 {
			type request struct {
				ID      string `json:"request_id"`
				Name    string `json:"name"`
				Cluster string `json:"cluster_name"`
			}
			requests, err := skyRead[request](s, "api", "status", "--verbose", "--limit", "none", "-o", "json")
			if err != nil {
				return err
			}
			args := []string{"api", "cancel"}
			for _, r := range requests {
				if r.ID != "" && r.Name == "sky.launch" && r.Cluster == p.ID {
					args = append(args, r.ID)
				}
			}
			if len(args) > 2 {
				if _, err := s.sky(skyTimeout, args...); err != nil {
					return err
				}
			}
		}
		if _, err := s.sky(skyTimeout, "down", "--yes", p.ID); err != nil {
			return err
		}
		// sky down can exit zero after reporting a per-cluster error.
		live, err := s.status()
		if err != nil {
			return err
		}
		if slices.ContainsFunc(live, func(c skyCluster) bool { return c.Name == p.ID }) {
			return fmt.Errorf("SkyPilot still reports %s after down; exo will keep tracking it", p.ID)
		}
	} else if err := runpodDo(runpodKey(), "DELETE", "/v2/pods/"+url.PathEscape(p.ID), nil); err != nil && !errors.Is(err, errRunPodMissing) {
		return err
	}
	if err := a.runpod.update(func(pods []RentedPod) []RentedPod {
		return slices.DeleteFunc(pods, func(q RentedPod) bool { return q.ID == p.ID })
	}); err != nil {
		return err
	}
	if !p.Sky {
		if !slices.ContainsFunc(a.runpod.list(), func(p RentedPod) bool { return !p.Sky }) {
			return retireLegacySSHConfig()
		}
		return nil
	}
	// Capture final usage before the server idles.
	if _, err := a.refreshSkyCosts(); err != nil {
		a.runpod.readCost = false
		log.Printf("sky cost after terminating %s: %v", p.ID, err)
	}
	return nil
}

func (a *App) skyOperation() func() {
	a.runpod.op.Lock()
	return func() {
		if a.runpod.snapshotError() == nil && !slices.ContainsFunc(a.runpod.list(), func(p RentedPod) bool { return p.Sky }) {
			if err := a.runpod.stopServer(); err != nil {
				log.Printf("sky: %v", err)
			}
		}
		a.runpod.op.Unlock()
		a.runpodChanged()
	}
}

func (a *App) startRunPod() {
	go func() {
		for {
			a.checkPods(time.Now())
			time.Sleep(time.Minute)
		}
	}()
}

func (a *App) checkPods(now time.Time) {
	if runpodKey() == "" {
		return
	}
	defer a.skyOperation()()
	if a.runpod.snapshotError() != nil {
		return
	}
	if real := time.Now(); now.Before(real) {
		now = real
	}
	var failure error
	for _, p := range a.runpod.list() {
		if p.Ends <= now.UnixMilli() {
			failure = errors.Join(failure, a.stopPod(p))
		}
	}
	hasSky := slices.ContainsFunc(a.runpod.list(), func(p RentedPod) bool { return p.Sky })
	_, installed := os.Stat(filepath.Join(skyHome(), "endpoint.json"))
	if hasSky || !a.runpod.readCost && installed == nil {
		_, err := a.refreshSky()
		failure = errors.Join(failure, err)
	}
	for _, p := range a.runpod.list() {
		if p.Sky {
			if p.ReadyBy != 0 && p.ReadyBy <= now.UnixMilli() && p.Ends > now.UnixMilli() {
				failure = errors.Join(failure, a.stopPod(p))
			}
			continue
		}
		var live rpPod
		err := runpodDo(runpodKey(), "GET", "/v2/pods/"+url.PathEscape(p.ID), &live)
		if errors.Is(err, errRunPodMissing) || live.Status == "TERMINATED" {
			failure = errors.Join(failure, a.stopPod(p))
		} else if err != nil {
			failure = errors.Join(failure, err)
		} else if p.Status != live.Status || live.Cost > 0 && p.Rate != live.Cost {
			failure = errors.Join(failure, a.runpod.update(func(pods []RentedPod) []RentedPod {
				i := slices.IndexFunc(pods, func(q RentedPod) bool { return q.ID == p.ID })
				pods[i].Status, pods[i].Rate = live.Status, cmp.Or(live.Cost, p.Rate)
				return pods
			}))
		}
	}
	a.runpod.mu.Lock()
	a.runpod.err = ""
	if failure != nil {
		a.runpod.err = failure.Error()
	}
	a.runpod.mu.Unlock()
}

func ensureSkySSHInclude() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".ssh", "config")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	line := fmt.Sprintf("Include %q", filepath.Join(skyHome(), ".sky", "generated", "ssh", "*"))
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range strings.Split(string(old), "\n") {
		if strings.TrimSpace(entry) == line {
			return nil
		}
	}
	return skyFile(path, append([]byte(line+"\n"), old...), 0o600)
}

// RunPodMeter is the rental gauge in the sidebar. Burn is the estimated hourly cost
// of current rentals, and Orphans counts rentals whose
// chat has ended.
type RunPodMeter struct {
	Spent   float64 `json:"spent"`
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
	m := &RunPodMeter{Cap: a.runpodConfig().DailyCap}
	a.runpod.mu.Lock()
	m.Spent, m.Error = skySpend(a.runpod.cost, time.Now()), a.runpod.err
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
		v := PodView{RentedPod: p, Alias: p.alias()}
		if c, ok := a.chat(p.Chat); ok {
			v.ChatTitle, v.ChatOpen = cmp.Or(c.Short, c.Title, c.ID), c.open()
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
	s := RunPodSettings{Config: a.runpodConfig(), Pods: a.podViews(), Tools: a.ToolViews("runpod")}
	if k := runpodKey(); len(k) > 4 {
		s.KeyHint = k[len(k)-4:]
	} else if k != "" {
		s.KeyHint = "••••"
	}
	return s
}

// Existing rentals need the same credentials through their final cleanup.
func (a *App) SetRunPodKey(key string) error {
	a.runpod.op.Lock()
	defer a.runpod.op.Unlock()
	key = strings.TrimSpace(key)
	if key == runpodKey() {
		return nil
	}
	if err := a.runpod.snapshotError(); err != nil {
		return err
	}
	if len(a.runpod.list()) != 0 {
		return errors.New("stop active rentals before changing the RunPod key")
	}
	if key != "" {
		if err := runpodDo(key, "GET", "/v2/pods?limit=1", nil); err != nil {
			return err
		}
	}
	if err := a.runpod.stopServer(); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(skyHome(), ".runpod", "config.toml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := saveSecret(runpodSecret, key); err != nil {
		return err
	}
	a.runpod.mu.Lock()
	a.runpod.err = ""
	a.runpod.mu.Unlock()
	a.runpod.readCost = false
	a.runpodChanged()
	return nil
}

func (a *App) runpodConfig() RunPodConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.RunPod
}

func (a *App) SetRunPodConfig(c RunPodConfig) error {
	a.runpod.op.Lock()
	defer a.runpod.op.Unlock()
	c.Image = strings.TrimSpace(c.Image)
	switch {
	case c.MaxHours <= 0 || c.MaxHours > float64(math.MaxInt64)/float64(time.Hour):
		return errors.New("enter a positive rental limit within the supported duration")
	case c.DailyCap <= 0:
		return errors.New("the daily cap needs to be more than $0")
	case c.Image == "" || strings.ContainsAny(c.Image, " \t\n"):
		return fmt.Errorf("%q is not an image name", c.Image)
	case c.DiskGB < 1 || c.MaxDiskGB < c.DiskGB:
		return errors.New("the default disk needs at least 1 GB, and the maximum can't be below it")
	case c.ReadyMinutes < 1 || int64(c.ReadyMinutes) > int64(math.MaxInt64)/int64(time.Minute):
		return errors.New("enter a supported boot deadline of at least 1 minute")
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

var skyGPUsTool = gatewayTool{
	Name: "sky_gpus", Description: "List catalog GPU configurations and estimated hourly prices on RunPod.",
	Schema: object(nil, map[string]any{
		"cloud": skyCloud, "count": skyCount, "min_vram_gb": map[string]any{"type": "integer", "minimum": 0},
	}),
	Policy: PolicyAllow, ReadOnly: true, Run: skyGPUs,
}

var skyCloud = map[string]any{"type": "string", "enum": []string{"SECURE", "COMMUNITY"}, "default": "SECURE"}
var skyCount = map[string]any{"type": "integer", "minimum": 1, "maximum": 8, "default": 1}

var skyTools = []gatewayTool{
	{
		Name: "sky_launch",
		Description: "Provision a RunPod GPU cluster through SkyPilot for a fixed rental. Use sky_status until SSH is ready. " +
			"exo tears it down at the deadline, deleting the disk. Copy results back before then and use sky_down when done.",
		Schema: object([]string{"gpu", "hours", "purpose"}, map[string]any{
			"gpu":     map[string]any{"type": "string", "description": "An accelerator name from sky_gpus."},
			"hours":   map[string]any{"type": "number", "description": "Time until exo terminates the cluster."},
			"purpose": map[string]any{"type": "string", "description": "One sentence for the person approving the rental."},
			"count":   skyCount, "cloud": skyCloud,
			"image":   map[string]any{"type": "string", "description": "A Docker image suitable for SkyPilot's RunPod setup."},
			"disk_gb": map[string]any{"type": "integer", "minimum": 1},
		}),
		Policy: PolicyApprove, Policies: []string{PolicyApprove, PolicyHidden}, Hold: holdSkyLaunch, Run: skyLaunch,
	},
	{
		Name: "sky_status", Description: "Refresh exo's GPU rentals and show status, price, deadline, SSH alias and chat.",
		Schema: object(nil, map[string]any{}), Policy: PolicyAllow, ReadOnly: true, Run: skyStatus,
	},
	{
		Name: "sky_down", Description: "Terminate a cluster exo rented and delete its disk.",
		Schema: object([]string{"cluster"}, map[string]any{"cluster": map[string]any{"type": "string"}}),
		Policy: PolicyAllow, Run: skyDown,
	},
}
