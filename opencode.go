package main

// Drives OpenCode over its HTTP API. It covers API keys for any provider and
// whatever else `opencode auth login` holds. The server runs detached, so
// agents survive exo restarts; exo reattaches using the saved password.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

type OpenCode struct {
	app     *App
	mu      sync.Mutex
	url     string
	pass    string
	config  string // what the server at url started with
	watched map[string]chan struct{}
	asks    map[string]string // ask id -> "form" or "permission"

	models   []string
	modelsAt time.Time
}

type ocConn struct {
	URL  string `json:"url"`
	Pass string `json:"pass"`
	// Config is the inline config the server started with. It can't change on a
	// running server, so a different one means a restart.
	Config string `json:"config"`
}

func (o *OpenCode) connPath() string { return filepath.Join(exoHome(), "opencode.json") }

// ensure connects to the running server or starts one, for a turn in the given
// chat. A server with old config is replaced unless another chat is mid-turn on
// it, since that would cut the turn off; a later send picks up the change. The
// saved connection holds a password, so the file is private.
func (o *OpenCode) ensure(chat string) error {
	want := opencodeConfig(o.app.allowed())
	o.mu.Lock()
	defer o.mu.Unlock()
	up := o.url != "" && o.do("GET", "/api/session?limit=1", nil, nil) == nil
	if !up {
		var conn ocConn
		if readJSON(o.connPath(), &conn) == nil {
			o.url, o.pass, o.config = conn.URL, conn.Pass, conn.Config
			up = o.do("GET", "/api/session?limit=1", nil, nil) == nil
		}
	}
	if up {
		if o.config == want || o.app.agentBusy("opencode", chat) {
			return nil
		}
		o.stopServer()
	}
	logPath := filepath.Join(exoHome(), "opencode.log")
	logf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command("opencode", "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(o.app.cfg.OpenCodePort))
	cmd.Stdout, cmd.Stderr, cmd.Env = logf, logf, append(agentEnv(), "OPENCODE_CONFIG_CONTENT="+want)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start opencode (is it installed?): %w", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		f, err := os.Open(logPath)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if pw, ok := strings.CutPrefix(sc.Text(), "server password "); ok {
				_ = f.Close()
				o.url = fmt.Sprintf("http://127.0.0.1:%d", o.app.cfg.OpenCodePort)
				o.pass, o.config = strings.TrimSpace(pw), want
				if err := writeJSON(o.connPath(), ocConn{o.url, o.pass, want}); err != nil {
					return err
				}
				return os.Chmod(o.connPath(), 0o600)
			}
		}
		_ = f.Close()
	}
	return errors.New("timed out waiting for opencode; see " + logPath)
}

// stopServer ends the server at o.url, which the caller has just authenticated
// to, so whatever listens on that port is ours.
func (o *OpenCode) stopServer() {
	u, err := url.Parse(o.url)
	if err != nil {
		return
	}
	out, _ := exec.Command("lsof", "-ti", "tcp:"+u.Port(), "-sTCP:LISTEN").Output()
	for _, f := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(f); err == nil {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	for range 25 {
		if o.do("GET", "/api/session?limit=1", nil, nil) != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (o *OpenCode) do(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, o.url+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("opencode:"+o.pass)))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("opencode %s %s: %d %s", method, path, resp.StatusCode, tail(string(b), 400))
	}
	if out != nil && len(bytes.TrimSpace(b)) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

type ocMessage struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Time struct {
		Created int64 `json:"created"`
	} `json:"time"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		State json.RawMessage `json:"state"`
	} `json:"content"`
	Cost  float64 `json:"cost"`
	Model struct {
		ID       string `json:"id"`
		Provider string `json:"providerID"`
	} `json:"model"`
	Tokens struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

func (o *OpenCode) messages(id string) ([]ocMessage, error) {
	var all []ocMessage
	cursor := ""
	for range 100 {
		var r struct {
			Data   []ocMessage
			Cursor struct{ Next *string }
		}
		q := "/api/session/" + id + "/message?limit=200"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := o.do("GET", q, nil, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Data...)
		if r.Cursor.Next == nil || *r.Cursor.Next == "" || len(r.Data) == 0 {
			break
		}
		cursor = *r.Cursor.Next
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Time.Created < all[j].Time.Created })
	return all, nil
}

// Models lists what OpenCode can run, including custom and local providers from
// its config. The command is slow, so the list is kept for a minute.
func (o *OpenCode) Models() ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Since(o.modelsAt) < time.Minute {
		return o.models, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "opencode", "models", "--standalone")
	cmd.Env = agentEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list OpenCode models: %w", err)
	}
	models := []string{}
	for line := range strings.Lines(string(out)) {
		if m := strings.TrimSpace(line); validateModel(m) == nil && strings.Contains(m, "/") {
			models = append(models, m)
		}
	}
	o.models, o.modelsAt = models, time.Now()
	return models, nil
}

func (o *OpenCode) userTurns(session string) int {
	ms, _ := o.messages(session)
	n := 0
	for _, m := range ms {
		if m.Type == "user" {
			n++
		}
	}
	return n
}

func splitModel(s string) map[string]string {
	provider, id, _ := strings.Cut(s, "/")
	id, variant, _ := strings.Cut(id, "#")
	ref := map[string]string{"providerID": provider, "id": id}
	if variant != "" {
		ref["variant"] = variant
	}
	return ref
}

func effortModel(c Chat) map[string]string {
	ref := splitModel(c.Model)
	if c.Effort != "" {
		ref["variant"] = c.Effort
	}
	return ref
}

// Efforts uses the catalog for the actual project, including custom providers.
// Only ordered effort variants belong on a slider; unrelated variants do not.
func (o *OpenCode) Efforts(model, directory string) ([]string, error) {
	if err := o.ensure(""); err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
			Enabled    bool   `json:"enabled"`
			Variants   []struct {
				ID string `json:"id"`
			} `json:"variants"`
		} `json:"data"`
	}
	q := url.Values{"location[directory]": {directory}}
	if err := o.do("GET", "/api/model?"+q.Encode(), nil, &r); err != nil {
		return nil, err
	}
	ref := splitModel(model)
	for _, m := range r.Data {
		if m.ID != ref["id"] || m.ProviderID != ref["providerID"] || !m.Enabled {
			continue
		}
		variants := []string{}
		for _, v := range m.Variants {
			variants = append(variants, v.ID)
		}
		return intersectEfforts([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}, variants), nil
	}
	return nil, fmt.Errorf("model %s is not available in this project", model)
}

func (o *OpenCode) Send(c Chat, msgs []Msg, text string, images []Image) (string, error) {
	if err := o.ensure(c.ID); err != nil {
		return "", err
	}
	p, ok := o.app.project(c.Project)
	if !ok {
		return "", errors.New("no such project")
	}
	session := c.Session
	if session != "" && o.do("GET", "/api/session/"+session, nil, nil) != nil {
		// OpenCode has no import, so a lost session restarts from the log.
		session = ""
		text = transcriptPreamble(msgs) + text
	}
	if session == "" {
		var r struct {
			Data struct {
				ID string `json:"id"`
			}
		}
		body := map[string]any{"location": map[string]any{"directory": filepath.Join(c.Worktree, p.Path)},
			"model": effortModel(c), "metadata": map[string]any{"exo_chat": c.ID}}
		if err := o.do("POST", "/api/session", body, &r); err != nil {
			return "", err
		}
		session = r.Data.ID
		text = agentGuide(p) + "\n\n" + text
	}
	if err := o.do("POST", "/api/session/"+session+"/agent", map[string]any{"agent": opencodeAgent(c)}, nil); err != nil {
		return "", err
	}
	// The session survives exo restarts. Always set its selection before a turn,
	// including Default, so clearing an effort override clears the old variant.
	if err := o.do("POST", "/api/session/"+session+"/model", map[string]any{"model": effortModel(c)}, nil); err != nil {
		return "", err
	}
	before := o.userTurns(session)
	files := []map[string]string{}
	for i, img := range images {
		files = append(files, map[string]string{"uri": "data:" + img.Mime + ";base64," + img.Data, "name": fmt.Sprintf("image-%d", i+1)})
	}
	if err := o.do("POST", "/api/session/"+session+"/prompt", map[string]any{"text": text, "files": files}, nil); err != nil {
		return "", err
	}
	go o.watch(c, session, before)
	return session, nil
}

// watch polls one running turn. OpenCode also has an event stream, but message
// text and approvals have to be read over HTTP regardless, and a poll can't
// miss the end of a turn across a reconnect.
func (o *OpenCode) watch(c Chat, session string, before int) {
	msg := Msg{Role: "assistant", Time: nowMs(), Model: c.Model}
	shown := map[string]bool{}
	last := ""
	idle := 0
	for {
		time.Sleep(700 * time.Millisecond)
		ms, err := o.messages(session)
		if err != nil {
			o.app.event(c.ID, Event{Kind: "end", Err: err.Error()})
			return
		}
		users := 0
		for _, m := range ms {
			if m.Type == "user" {
				users++
			}
		}
		if users <= before {
			continue
		}
		var turn []ocMessage
		for i := len(ms) - 1; i >= 0 && ms[i].Type != "user"; i-- {
			turn = append([]ocMessage{ms[i]}, turn...)
		}
		next := ocTurn(turn, msg)
		if b, _ := json.Marshal(next); string(b) != last {
			last = string(b)
			msg2 := next
			o.app.event(c.ID, Event{Kind: "update", Msg: &msg2})
		}
		live := map[string]bool{}
		for _, ask := range o.pendingAsks(session) {
			live[ask.ID] = true
			if !shown[ask.ID] {
				shown[ask.ID] = true
				a := ask
				o.app.event(c.ID, Event{Kind: "ask", Ask: &a})
			}
		}
		for id := range shown {
			if !live[id] {
				delete(shown, id)
				o.app.event(c.ID, Event{Kind: "ask_done", AskID: id})
			}
		}
		var active struct{ Data map[string]any }
		_ = o.do("GET", "/api/session/active", nil, &active)
		_, running := active.Data[session]
		if running || len(live) > 0 {
			idle = 0
			continue
		}
		// One clean poll can land between turns' steps, so require a few.
		if idle++; idle >= 3 {
			o.app.event(c.ID, Event{Kind: "end", Turns: ocTurns(turn)})
			return
		}
	}
}

func ocTurn(turn []ocMessage, base Msg) Msg {
	m := base
	m.Text, m.Tools = "", nil
	var text []string
	for _, t := range turn {
		for _, c := range t.Content {
			switch c.Type {
			case "text":
				text = append(text, c.Text)
			case "tool":
				var st struct {
					Status string          `json:"status"`
					Input  json.RawMessage `json:"input"`
					Output string          `json:"output"`
					Error  string          `json:"error"`
					Time   struct {
						Start int64 `json:"start"`
						End   int64 `json:"end"`
					} `json:"time"`
				}
				_ = json.Unmarshal(c.State, &st)
				tool := Tool{Name: c.Name, Input: summarize(st.Input), Output: tail(st.Output, 4000), Error: st.Status == "error", Start: st.Time.Start, End: st.Time.End}
				if st.Error != "" {
					tool.Output = st.Error
				}
				m.Tools = append(m.Tools, tool)
			}
		}
	}
	m.Text = strings.Join(text, "\n\n")
	return m
}

func (o *OpenCode) pendingAsks(session string) []Ask {
	var forms struct {
		Data []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Fields []struct {
				Key     string `json:"key"`
				Title   string `json:"title"`
				Options []struct {
					Label       string `json:"label"`
					Value       string `json:"value"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"fields"`
		}
	}
	var perms struct {
		Data []struct {
			ID        string   `json:"id"`
			Action    string   `json:"action"`
			Message   string   `json:"message"`
			Resources []string `json:"resources"`
		}
	}
	_ = o.do("GET", "/api/session/"+session+"/form", nil, &forms)
	_ = o.do("GET", "/api/session/"+session+"/permission", nil, &perms)
	var out []Ask
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, f := range forms.Data {
		a := Ask{ID: f.ID, Kind: "question", Detail: f.Title}
		for _, fd := range f.Fields {
			q := Question{Key: fd.Key, Text: fd.Title}
			for _, op := range fd.Options {
				q.Options = append(q.Options, Option(op))
			}
			a.Questions = append(a.Questions, q)
		}
		o.asks[f.ID] = "form"
		out = append(out, a)
	}
	for _, p := range perms.Data {
		detail := strings.Join(p.Resources, "\n")
		if detail == "" {
			detail = p.Message
		}
		o.asks[p.ID] = "permission"
		out = append(out, Ask{ID: p.ID, Kind: "permission", Tool: p.Action, Detail: detail})
	}
	return out
}

func (o *OpenCode) Answer(c Chat, ask string, a Answer) error {
	o.mu.Lock()
	kind := o.asks[ask]
	delete(o.asks, ask)
	o.mu.Unlock()
	path := "/api/session/" + c.Session
	if kind == "form" {
		return o.do("POST", path+"/form/"+ask+"/reply", map[string]any{"answer": a.Answers}, nil)
	}
	decision := map[string]string{"allow": "once", "always": "always", "deny": "reject"}[a.Decision]
	if decision == "" {
		return fmt.Errorf("unknown decision %q", a.Decision)
	}
	return o.do("POST", path+"/permission/"+ask+"/reply", map[string]any{"decision": decision}, nil)
}

func (o *OpenCode) Stop(c Chat) error {
	if c.Session == "" {
		return nil
	}
	return o.do("POST", "/api/session/"+c.Session+"/interrupt", nil, nil)
}

func (o *OpenCode) Forget(string) {}

func (o *OpenCode) Raw(c Chat) (string, []byte, error) {
	if o.url == "" {
		return "", nil, errors.New("not connected")
	}
	ms, err := o.messages(c.Session)
	if err != nil {
		return "", nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, m := range ms {
		if err := enc.Encode(m); err != nil {
			return "", nil, err
		}
	}
	return "opencode.jsonl", b.Bytes(), nil
}
