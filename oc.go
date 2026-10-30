package main

// OpenCode is the harness: agent loop, tools, providers, sessions. exo runs
// one `opencode serve` per machine, points sessions at node directories, and
// mirrors finished sessions into the tree as plain JSONL (.chats/), so the
// files on disk, not OpenCode's SQLite, are the durable record.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type OC struct {
	url, pass string
	cmd       *exec.Cmd
	client    *http.Client
}

func startOC(c *Config) (*OC, error) {
	if c.OCURL != "" {
		return &OC{url: strings.TrimRight(c.OCURL, "/"), pass: c.OCPass, client: &http.Client{}}, nil
	}
	cmd := exec.Command(c.OCBinary, "serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(c.OCPort))
	cmd.Dir = c.Root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start opencode (is it installed? `brew install opencode`): %w", err)
	}
	o := &OC{url: fmt.Sprintf("http://127.0.0.1:%d", c.OCPort), cmd: cmd, client: &http.Client{}}
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			if pw, ok := strings.CutPrefix(line, "server password "); ok {
				ready <- strings.TrimSpace(pw)
			} else if !strings.HasPrefix(line, "server listening") {
				log.Printf("opencode: %s", line)
			}
		}
		close(ready)
	}()
	select {
	case pw, ok := <-ready:
		if !ok {
			return nil, errors.New("opencode exited before it was ready (port in use? set opencode_port in .exo/local.toml)")
		}
		o.pass = pw
	case <-time.After(45 * time.Second):
		o.Stop()
		return nil, errors.New("timed out waiting for opencode")
	}
	return o, nil
}

func (o *OC) Stop() {
	if o.cmd != nil && o.cmd.Process != nil {
		syscall.Kill(-o.cmd.Process.Pid, syscall.SIGTERM)
	}
}

func (o *OC) auth(r *http.Request) {
	r.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("opencode:"+o.pass)))
}

func (o *OC) do(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, o.url+path, rd)
	o.auth(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("opencode %s %s: %d %s", method, path, resp.StatusCode, tail(string(b), 400))
	}
	if out != nil && len(bytes.TrimSpace(b)) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// --- OpenCode wire types (only the fields exo reads) ---

type ocSession struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Model    map[string]string `json:"model"`
	Metadata map[string]any    `json:"metadata"`
	Fork     *struct {
		SessionID string `json:"sessionID"`
		Boundary  struct {
			MessageID string `json:"messageID"`
		} `json:"boundary"`
	} `json:"fork"`
	Time     struct{ Created, Updated int64 } `json:"time"`
	Cost     float64                          `json:"cost"`
	Location struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

type ocMessage struct {
	ID    string            `json:"id"`
	Type  string            `json:"type"`
	Text  string            `json:"text"`
	Model map[string]string `json:"model"`
	Time  struct {
		Created int64 `json:"created"`
	} `json:"time"`
	Files   []struct{ Name, Mime string } `json:"files"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		State json.RawMessage `json:"state"`
	} `json:"content"`
	Cost float64 `json:"cost"`
}

func (o *OC) Session(id string) (ocSession, error) {
	var r struct{ Data ocSession }
	err := o.do("GET", "/api/session/"+id, nil, &r)
	return r.Data, err
}

// Messages returns a session's messages oldest-first, following the cursor
// (OpenCode pages at most 200 at a time).
func (o *OC) Messages(id string) ([]ocMessage, error) {
	var all []ocMessage
	cursor := ""
	for page := 0; page < 100; page++ {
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

func modelStr(m map[string]string) string {
	if m == nil {
		return ""
	}
	return m["providerID"] + "/" + m["id"]
}

// --- live state, fed by OpenCode's event stream ---

type Live struct {
	Session string `json:"session"`
	Key     string `json:"key"`
	Title   string `json:"title"`
	Model   string `json:"model"`
	Since   int64  `json:"since"`
	Machine string `json:"machine"`
}

func (a *App) watchEvents() {
	var active struct{ Data map[string]any }
	if a.oc.do("GET", "/api/session/active", nil, &active) == nil {
		for id := range active.Data {
			a.markLive(id, "")
		}
	}
	go a.syncRecent()
	for {
		req, _ := http.NewRequest("GET", a.oc.url+"/api/event", nil)
		a.oc.auth(req)
		resp, err := (&http.Client{}).Do(req)
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			line, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var ev struct {
				Type     string                     `json:"type"`
				Location struct{ Directory string } `json:"location"`
				Data     struct {
					SessionID string `json:"sessionID"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil || ev.Data.SessionID == "" {
				continue
			}
			switch ev.Type {
			case "session.execution.started":
				a.markLive(ev.Data.SessionID, ev.Location.Directory)
			case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted":
				a.mu.Lock()
				delete(a.live, ev.Data.SessionID)
				a.mu.Unlock()
				go a.exportLogged(ev.Data.SessionID)
			case "session.moved":
				go a.markMoved(ev.Data.SessionID)
			}
		}
		resp.Body.Close()
		time.Sleep(time.Second)
	}
}

func (a *App) markLive(id, dir string) {
	s, err := a.oc.Session(id)
	if err != nil {
		return
	}
	if dir == "" {
		dir = s.Location.Directory
	}
	key := a.dirKey(dir)
	if key == "" {
		return
	}
	a.mu.Lock()
	a.live[id] = &Live{Session: id, Key: key, Title: s.Title, Model: modelStr(s.Model), Since: time.Now().UnixMilli(), Machine: a.cfg.Machine}
	a.mu.Unlock()
}

func (a *App) markMoved(id string) {
	a.mu.Lock()
	_, ok := a.live[id]
	a.mu.Unlock()
	if ok {
		a.markLive(id, "")
	}
}

// syncRecent exports recent sessions under the root that exo has not seen
// finish (e.g. ones run from the OpenCode TUI while exo was down).
func (a *App) syncRecent() {
	var r struct{ Data []ocSession }
	if a.oc.do("GET", "/api/session?limit=100", nil, &r) != nil {
		return
	}
	for _, s := range r.Data {
		if a.dirKey(s.Location.Directory) != "" {
			a.exportLogged(s.ID)
		}
	}
}

func (a *App) exportLogged(id string) {
	if err := a.Export(id); err != nil {
		log.Printf("export %s: %v", id, err)
	}
}

// --- export: OpenCode session -> <node>/.chats/<machine>/<session>.jsonl ---

func (a *App) Export(id string) error {
	s, err := a.oc.Session(id)
	if err != nil {
		return err
	}
	if eph, _ := s.Metadata["ephemeral"].(bool); eph {
		return nil
	}
	key := a.dirKey(s.Location.Directory)
	if key == "" {
		return nil
	}
	msgs, err := a.oc.Messages(id)
	if err != nil {
		return err
	}
	_, p := parseKey(key)
	hdr := map[string]any{"kind": "header", "session": s.ID, "title": s.Title, "machine": a.cfg.Machine,
		"node": p, "created": s.Time.Created, "model": modelStr(s.Model), "cost": s.Cost}
	if s.Fork != nil {
		hdr["parent"], hdr["fork_at"] = s.Fork.SessionID, s.Fork.Boundary.MessageID
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(hdr)
	for _, m := range msgs {
		switch m.Type {
		case "user":
			row := map[string]any{"id": m.ID, "type": "user", "time": m.Time.Created, "text": m.Text}
			var files []string
			for _, f := range m.Files {
				files = append(files, f.Name)
			}
			if files != nil {
				row["files"] = files
			}
			enc.Encode(row)
		case "assistant":
			var text []string
			var tools []string
			for _, c := range m.Content {
				switch c.Type {
				case "text":
					text = append(text, c.Text)
				case "tool":
					var st struct{ Status string }
					json.Unmarshal(c.State, &st)
					tools = append(tools, c.Name+":"+st.Status)
				}
			}
			row := map[string]any{"id": m.ID, "type": "assistant", "time": m.Time.Created, "model": modelStr(m.Model), "text": strings.Join(text, "\n\n")}
			if tools != nil {
				row["tools"] = tools
			}
			if m.Cost > 0 {
				row["cost"] = m.Cost
			}
			enc.Encode(row)
		}
	}
	dir := filepath.Join(a.keyDir(key), ".chats", a.cfg.Machine)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	a.invalidate()
	return os.WriteFile(filepath.Join(dir, id+".jsonl"), b.Bytes(), 0o644)
}

// --- chat operations ---

type File struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

func (a *App) slot(pos int) (RosterSlot, error) {
	if pos < 1 || pos > len(a.cfg.Roster) {
		return RosterSlot{}, fmt.Errorf("roster has no position %d (have %d)", pos, len(a.cfg.Roster))
	}
	return a.cfg.Roster[pos-1], nil
}

// defaultPos is the node's (or nearest ancestor's) `roster` setting, else 2.
func (a *App) defaultPos(key string) int {
	ws, _ := parseKey(key)
	if v := nearestSetting(a.wsDir(ws), a.keyDir(key), "roster"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return min(2, len(a.cfg.Roster))
}

func (a *App) NewChat(key string, pos int, text string, files []File, ephemeral bool) (ocSession, error) {
	dir := a.keyDir(key)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ocSession{}, fmt.Errorf("no node %s", key)
	}
	if pos == 0 {
		pos = a.defaultPos(key)
	}
	sl, err := a.slot(pos)
	if err != nil {
		return ocSession{}, err
	}
	var r struct{ Data ocSession }
	body := map[string]any{"location": map[string]string{"directory": dir}, "model": sl.Ref(),
		"metadata": map[string]any{"ephemeral": ephemeral, "exo_node": key}}
	if err := a.oc.do("POST", "/api/session", body, &r); err != nil {
		return r.Data, err
	}
	return r.Data, a.Prompt(r.Data.ID, text, files, 0)
}

func (a *App) Prompt(id, text string, files []File, pos int) error {
	if pos > 0 {
		sl, err := a.slot(pos)
		if err != nil {
			return err
		}
		if err := a.oc.do("POST", "/api/session/"+id+"/model", map[string]any{"model": sl.Ref()}, nil); err != nil {
			return err
		}
	}
	body := map[string]any{"text": text}
	if len(files) > 0 {
		body["files"] = files
	}
	return a.oc.do("POST", "/api/session/"+id+"/prompt", body, nil)
}

type ForkReq struct {
	Session string `json:"session"`
	Message string `json:"message"` // fork keeps history through this message
	Quote   string `json:"quote"`
	Text    string `json:"text"`
	Files   []File `json:"files"`
	Pos     int    `json:"pos"`
	Isolate bool   `json:"isolate"` // also fork the code: git branch + worktree
	Kind    string `json:"kind"`
	Name    string `json:"name"`
}

func (a *App) ForkChat(fr ForkReq) (ocSession, *Fork, error) {
	msgs, err := a.oc.Messages(fr.Session)
	if err != nil {
		return ocSession{}, nil, err
	}
	body := map[string]any{}
	for i, m := range msgs {
		if m.ID != fr.Message {
			continue
		}
		for _, n := range msgs[i+1:] {
			if n.Type == "user" {
				body["before"] = n.ID
				break
			}
		}
	}
	var r struct{ Data ocSession }
	if err := a.oc.do("POST", "/api/session/"+fr.Session+"/fork", body, &r); err != nil {
		return r.Data, nil, err
	}
	child := r.Data
	var fork *Fork
	if fr.Isolate {
		ws, p := parseKey(a.dirKey(child.Location.Directory))
		leaf := fr.Name
		if leaf == "" {
			leaf = slug(fr.Text)
		}
		f, err := a.CreateFork(p, ws, leaf, fr.Kind, fr.Text)
		if err != nil {
			return child, nil, err
		}
		fork = &f
		dir := filepath.Join(a.wsDir(f.Name), filepath.FromSlash(p))
		if err := a.oc.do("POST", "/api/session/"+child.ID+"/move", map[string]any{"directory": dir}, nil); err != nil {
			return child, fork, err
		}
	}
	text := fr.Text
	if q := strings.TrimSpace(fr.Quote); q != "" {
		text = "> " + strings.ReplaceAll(q, "\n", "\n> ") + "\n\n" + text
	}
	if fork != nil {
		text += fmt.Sprintf("\n\n(You are now in an isolated git worktree for fork `%s`; commit freely, it merges back through `exo merge`.)", fork.Name)
	}
	return child, fork, a.Prompt(child.ID, text, fr.Files, fr.Pos)
}

// Classify asks the cheapest roster model where a new chat belongs. It only
// sees `key` and below; "UP" bounces the chat one level toward the root.
func (a *App) Classify(key, text string) (string, string, error) {
	var start *Node
	var find func(n *Node)
	find = func(n *Node) {
		if n.Key == key {
			start = n
		}
		for _, c := range n.Children {
			find(c)
		}
	}
	find(a.Tree())
	if start == nil {
		return key, "", fmt.Errorf("no node %s", key)
	}
	var list strings.Builder
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		if n.Inactive || n.Kind == "fork" || depth > 3 { // forks are entered on purpose, not filed into
			return
		}
		fmt.Fprintf(&list, "%s%s  — %s\n", strings.Repeat("  ", depth), n.Key, n.Readme)
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(start, 0)
	prompt := "You file a user's new message into a folder hierarchy. Folders (key — description):\n" + list.String() +
		"\nMessage:\n<<<\n" + tail(text, 3000) + "\n>>>\n\nAnswer with ONLY a JSON object: " +
		`{"key": "<the most specific folder key above that fits>", "reason": "<few words>"}` +
		`. If it fits none of them, use "UP" as the key.`
	if len(a.cfg.Roster) == 0 {
		return key, "no roster", nil
	}
	var r struct{ Data struct{ Text string } }
	if err := a.oc.do("POST", "/api/experimental/generate/text", map[string]any{"prompt": prompt, "model": a.cfg.Roster[0].Ref()}, &r); err != nil {
		return key, "", err
	}
	var ans struct{ Key, Reason string }
	if m := regexp.MustCompile(`(?s)\{.*\}`).FindString(r.Data.Text); m != "" {
		json.Unmarshal([]byte(m), &ans)
	}
	switch {
	case ans.Key == "UP":
		ws, p := parseKey(key)
		if p == "" {
			return key, "fits nowhere; stays at root", nil
		}
		parent := filepath.ToSlash(filepath.Dir(p))
		if parent == "." {
			parent = ""
		}
		return nodeKey(ws, parent), "bounced up: " + ans.Reason, nil
	case ans.Key == "":
		return key, "classifier gave no answer", nil
	}
	if _, err := os.Stat(a.keyDir(ans.Key)); err != nil {
		return key, "classifier picked unknown " + ans.Key, nil
	}
	return ans.Key, ans.Reason, nil
}
