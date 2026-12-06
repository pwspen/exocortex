package agent

// Drives pi (earendil-works/pi) in RPC mode: one process per chat, JSONL over
// stdio, sessions as files. pi has no approvals of its own, so pi_exo.js,
// loaded with -e, sends every tool call here as an extension dialog and
// piPolicy decides it. On this machine pi uses the person's own login and
// sessions. In a container it gets its own pi folder and only the provider's
// resolved key, through an environment variable.

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed pi_exo.js
var piExtension []byte

// piMinimum is the oldest pi whose RPC protocol and extension API this follows.
const piMinimum = "1.4"

const piInstall = "npm install -g --ignore-scripts @earendil-works/pi-coding-agent@1.4.0"

const piTimeout = 60 * time.Second

type Pi struct {
	host  Host
	mu    sync.Mutex
	procs map[string]*piProc
	// levels caches each model's thinking levels, which take a pi start to read.
	levels map[string]piLevels
}

type piLevels struct {
	levels []string
	level  string
	at     time.Time
}

// piLevelsFor is how long a model's thinking levels are kept.
const piLevelsFor = 5 * time.Minute

// piLine is any record pi writes: a response, an event or a dialog.
type piLine struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
	Message json.RawMessage `json:"message"`
	Event   struct {
		Type    string `json:"type"`
		Delta   string `json:"delta"`
		Index   int    `json:"contentIndex"`
		Partial struct {
			Content []struct {
				Name string `json:"name"`
			} `json:"content"`
		} `json:"partial"`
	} `json:"assistantMessageEvent"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Result     struct {
		Content json.RawMessage `json:"content"`
	} `json:"result"`
	IsError bool   `json:"isError"`
	Aborted bool   `json:"aborted"`
	Method  string `json:"method"`
	Title   string `json:"title"`
}

// piMessage is the part of an agent message exo reads.
type piMessage struct {
	Role    string `json:"role"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	StopReason   string `json:"stopReason"`
	ErrorMessage string `json:"errorMessage"`
	Usage        struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Cost       struct {
			Total float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

type piProc struct {
	owner   *Pi
	id      string
	chat    Chat
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	mu      sync.Mutex
	writeMu sync.Mutex
	next    int
	calls   map[string]chan piLine
	done    chan struct{}
	once    sync.Once
	// session is the session file as pi sees it, and home the folder here and
	// inside holding a contained chat's pi state.
	session      string
	home, inside string
	billing      string
	model        string
	effort       string
	active       bool
	stopping     bool
	idle         *time.Timer
	msg          Msg
	texts        []string
	turns        []Turn
	context      int64
	turnErr      string
	// pending tracks extension dialogs awaiting a response.
	pending map[string]bool
}

func (p *piProc) write(v any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.stdin).Encode(v)
}

// call sends a command and waits for its response. out gets the data.
func (p *piProc) call(cmd map[string]any, out any) error {
	p.mu.Lock()
	p.next++
	id := fmt.Sprintf("exo-%d", p.next)
	ch := make(chan piLine, 1)
	p.calls[id] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.calls, id); p.mu.Unlock() }()
	cmd["id"] = id
	if err := p.write(cmd); err != nil {
		return err
	}
	timer := time.NewTimer(piTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if !r.Success {
			return fmt.Errorf("pi %s: %s", cmd["type"], r.Error)
		}
		if out != nil {
			return json.Unmarshal(r.Data, out)
		}
		return nil
	case <-p.done:
		return errors.New("pi exited; send again to resume the session")
	case <-timer.C:
		p.close()
		return fmt.Errorf("pi %s timed out", cmd["type"])
	}
}

// piModel turns provider/model into pi's two flags. Model IDs can hold
// slashes themselves, as OpenRouter's do.
func piModel(model string) (provider, id string) {
	provider, id, _ = strings.Cut(model, "/")
	return provider, id
}

func piModelProvider(model string) string {
	provider, _ := piModel(model)
	return provider
}

// run is where a chat's pi runs, or with no chat, this machine.
func (pi *Pi) run(chat string) (procRun, error) {
	if chat == "" {
		return hostRun{}, nil
	}
	sb, err := pi.host.Sandbox(chat)
	if err != nil {
		return nil, err
	}
	return sb, nil
}

// piCheckVersion refuses a pi older than the protocol this adapter speaks.
func piCheckVersion(run procRun, dir string) error {
	cmd, err := run.Command(dir, nil, "pi", "--version")
	if err != nil {
		return err
	}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("pi not found: install it with %s", piInstall)
	}
	version := strings.TrimSpace(string(out))
	var major, minor int
	if _, err = fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil || major < 1 || major == 1 && minor < 4 {
		return fmt.Errorf("pi %s is too old: exo needs %s or newer, from %s", version, piMinimum, piInstall)
	}
	return nil
}

// launch starts pi for a chat in its sandbox, resuming or forking session, or
// with no chat ID, a throwaway one here for the catalog.
func (pi *Pi) launch(c Chat, session string, extra ...string) (*piProc, error) {
	run, err := pi.run(c.ID)
	if err != nil {
		return nil, err
	}
	if run.Contained() {
		if err = run.Start(); err != nil {
			return nil, err
		}
	}
	if err = piCheckVersion(run, c.Dir); err != nil {
		return nil, err
	}
	p := &piProc{owner: pi, id: c.ID, chat: c, calls: map[string]chan piLine{}, done: make(chan struct{}),
		pending: map[string]bool{}, billing: piBilling(c.Model), model: c.Model}
	provider, model := piModel(c.Model)
	args := []string{"pi", "--mode", "rpc", "--provider", provider, "--model", model}
	env := []string{"PI_SKIP_VERSION_CHECK=1"}
	if c.ID != "" {
		ext, err := pi.prepare(p, run, &env)
		if err != nil {
			return nil, err
		}
		prompt, err := pi.host.Prompt(c, session, session != "")
		if err != nil {
			return nil, err
		}
		args = append(args, "-e", ext, "--append-system-prompt", prompt)
		switch {
		case session != "" && c.Fork:
			args = append(args, "--fork", session)
		case session != "":
			args = append(args, "--session", session)
		}
		if c.Effort != "" {
			args = append(args, "--thinking", c.Effort)
			p.effort = c.Effort
		}
	}
	cmd, err := run.Command(c.Dir, env, append(args, extra...)...)
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	// Diagnostics go to stderr, and extensions may print anything there.
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd = cmd
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	go p.read(stdout)
	return p, nil
}

// prepare writes what a chat's pi needs and returns the extension's path as pi
// sees it. A contained chat gets its own pi folder, signed in through
// EXO_PI_KEY with the key this machine's pi resolves, never a refresh token.
func (pi *Pi) prepare(p *piProc, run procRun, env *[]string) (string, error) {
	url, token := pi.host.MCP(p.id)
	*env = append(*env, "EXO_PI_MCP_URL="+url, "EXO_PI_MCP_TOKEN="+token)
	if len(p.chat.Servers) > 0 {
		var servers []map[string]any
		for _, s := range p.chat.Servers {
			server := map[string]any{"name": s.Name, "url": s.URL, "token": s.Token}
			if len(s.Command) > 0 {
				server["command"], server["args"] = s.Command[0], s.Command[1:]
			}
			servers = append(servers, server)
		}
		list, _ := json.Marshal(servers)
		*env = append(*env, "EXO_PI_MCP_SERVERS="+string(list))
	}
	dir, inside := filepath.Join(pi.host.Settings("pi").Home, "pi"), ""
	if sb, ok := run.(Sandbox); ok && run.Contained() {
		dir, inside = sb.PiHome()
		provider, _ := piModel(p.chat.Model)
		cmd := exec.Command("pi", "auth", "print-api-key", "--provider", provider)
		cmd.Env = append(Env(), "PI_SKIP_VERSION_CHECK=1")
		out, err := cmd.Output()
		key := strings.TrimSpace(string(out))
		if err != nil || key == "" {
			return "", fmt.Errorf("pi has no key for %s on this machine: run pi auth login %s, or set its API key variable", provider, provider)
		}
		auth, _ := json.Marshal(map[string]any{provider: map[string]string{"type": "api_key", "key": "!printenv EXO_PI_KEY"}})
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		if err = os.WriteFile(filepath.Join(dir, "auth.json"), auth, 0o600); err != nil {
			return "", err
		}
		*env = append(*env, "PI_CODING_AGENT_DIR="+inside, "EXO_PI_KEY="+key)
		p.home, p.inside = dir, inside
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := filepath.Join(dir, "exo.js")
	if old, err := os.ReadFile(ext); err != nil || string(old) != string(piExtension) {
		if err = os.WriteFile(ext, piExtension, 0o600); err != nil {
			return "", err
		}
	}
	if inside != "" {
		return filepath.Join(inside, "exo.js"), nil
	}
	return ext, nil
}

// piAgentDir is the person's own pi folder, where its logins are.
func piAgentDir() string {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent")
}

// piBilling is a subscription when pi signs in to the provider with OAuth.
func piBilling(model string) string {
	provider, _ := piModel(model)
	var auth map[string]struct {
		Type string `json:"type"`
	}
	b, _ := os.ReadFile(filepath.Join(piAgentDir(), "auth.json"))
	if json.Unmarshal(b, &auth) == nil && auth[provider].Type == "oauth" {
		return BillingSubscription
	}
	return BillingAPI
}

func piHostPath(session, home, inside string) string {
	if inside != "" {
		if rest, ok := strings.CutPrefix(session, inside+"/"); ok {
			return filepath.Join(home, rest)
		}
	}
	return session
}

func (p *piProc) read(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 65536), maxLine)
	for scanner.Scan() {
		var m piLine
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if m.Type == "response" {
			p.mu.Lock()
			ch := p.calls[m.ID]
			p.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		p.handle(m)
	}
	err := scanner.Err()
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	_ = p.cmd.Wait()
	p.mu.Lock()
	active := p.active
	p.active = false
	p.clearAsks()
	p.mu.Unlock()
	p.close()
	if active {
		detail := "pi exited; send again to resume"
		if err != nil {
			detail += " (" + err.Error() + ")"
		}
		p.owner.host.Event(p.id, Event{Kind: "end", Err: detail})
	}
}

func (p *piProc) close() {
	p.once.Do(func() {
		close(p.done)
		_ = p.stdin.Close()
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	})
}

func (p *piProc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (pi *Pi) get(id string) *piProc { pi.mu.Lock(); defer pi.mu.Unlock(); return pi.procs[id] }

// proc is the chat's running pi, started if need be. recovered means the
// session file is gone and a new session started in its place.
func (pi *Pi) proc(c Chat) (p *piProc, recovered bool, err error) {
	pi.mu.Lock()
	defer pi.mu.Unlock()
	if pi.procs == nil {
		pi.procs = map[string]*piProc{}
	}
	p = pi.procs[c.ID]
	if p != nil && (!p.alive() || c.Fork || (c.Effort == "" && p.effort != "") ||
		(piModelProvider(c.Model) != piModelProvider(p.model) && p.inside != "")) {
		p.close()
		p = nil
	}
	if p != nil {
		return p, false, nil
	}
	session := c.Session
	if session != "" {
		run, err := pi.run(c.ID)
		if err != nil {
			return nil, false, err
		}
		home, inside := "", ""
		if sb, ok := run.(Sandbox); ok && run.Contained() {
			home, inside = sb.PiHome()
		}
		if _, err := os.Stat(piHostPath(session, home, inside)); err != nil {
			session, recovered = "", true
		}
	}
	if p, err = pi.launch(c, session); err != nil {
		return nil, false, err
	}
	var state struct {
		SessionFile string `json:"sessionFile"`
	}
	if err = p.call(map[string]any{"type": "get_state"}, &state); err != nil {
		p.close()
		return nil, false, err
	}
	if state.SessionFile == "" {
		p.close()
		return nil, false, errors.New("pi started without a session file")
	}
	p.session = state.SessionFile
	pi.procs[c.ID] = p
	return p, recovered, nil
}

func (pi *Pi) Send(c Chat, msgs []Msg, text string, images []Image) (string, error) {
	p, recovered, err := pi.proc(c)
	if err != nil {
		return "", err
	}
	if recovered || (c.Session == "" && len(msgs) > 0) {
		notice := "pi's session file is gone. Restored saved conversation text; tool state, reasoning and images may be missing."
		text = TranscriptPreamble(msgs) + text + "\n[Recovery: " + notice + "]"
		pi.host.Event(c.ID, Event{Kind: "recovery", Notice: notice})
	}
	if p.session != c.Session {
		pi.host.Event(c.ID, Event{Kind: "session", Session: p.session})
	}
	p.mu.Lock()
	if p.active {
		p.mu.Unlock()
		return "", errors.New("pi chat already has an active turn")
	}
	if p.idle != nil {
		p.idle.Stop()
	}
	p.chat = c
	model, effort := p.model, p.effort
	p.mu.Unlock()
	if c.Model != model {
		provider, id := piModel(c.Model)
		if err = p.call(map[string]any{"type": "set_model", "provider": provider, "modelId": id}, nil); err != nil {
			return "", err
		}
	}
	if c.Effort != "" && c.Effort != effort {
		if err = p.call(map[string]any{"type": "set_thinking_level", "level": c.Effort}, nil); err != nil {
			return "", err
		}
	}
	cmd := map[string]any{"type": "prompt", "message": text}
	if len(images) > 0 {
		var imgs []map[string]string
		for _, img := range images {
			imgs = append(imgs, map[string]string{"type": "image", "data": img.Data, "mimeType": img.Mime})
		}
		cmd["images"] = imgs
	}
	p.mu.Lock()
	p.model, p.effort = c.Model, c.Effort
	if c.Effort == "" {
		p.effort = effort
	}
	p.billing = piBilling(c.Model)
	p.msg = Msg{Role: "assistant", Model: c.Model, Time: nowMs()}
	p.texts, p.turns, p.context, p.turnErr = nil, nil, 0, ""
	p.active, p.stopping = true, false
	p.mu.Unlock()
	if err = p.call(cmd, nil); err != nil {
		p.mu.Lock()
		p.active = false
		p.mu.Unlock()
		return "", err
	}
	return p.session, nil
}

func (p *piProc) handle(m piLine) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch m.Type {
	case "extension_ui_request":
		p.dialog(m)
	case "message_start":
		var msg piMessage
		if json.Unmarshal(m.Message, &msg) == nil && msg.Role == "assistant" {
			p.texts = append(p.texts, "")
		}
	case "message_update":
		if m.Event.Type == "text_delta" && len(p.texts) > 0 {
			p.texts[len(p.texts)-1] += m.Event.Delta
			p.update()
		}
		if phase, ok := piPhase(m); ok {
			p.owner.host.Event(p.id, Event{Kind: "phase", Phase: phase})
		}
	case "message_end":
		var msg piMessage
		if json.Unmarshal(m.Message, &msg) != nil || msg.Role != "assistant" {
			return
		}
		var text []string
		for _, c := range msg.Content {
			if c.Type == "text" && c.Text != "" {
				text = append(text, c.Text)
			}
		}
		if len(p.texts) == 0 {
			p.texts = append(p.texts, "")
		}
		p.texts[len(p.texts)-1] = strings.Join(text, "\n\n")
		p.usage(msg)
		p.turnErr = ""
		if msg.StopReason == "error" {
			p.turnErr = msg.ErrorMessage
		}
		p.update()
	case "tool_execution_start":
		p.msg.Tools = append(p.msg.Tools, Tool{ID: m.ToolCallID, Name: m.ToolName, Description: toolDescription(m.Args),
			Input: p.owner.host.ToolInput(m.ToolName, m.Args), Arguments: string(m.Args), Cwd: p.chat.Dir, Start: nowMs()})
		p.update()
	case "tool_execution_end":
		for i := range p.msg.Tools {
			if t := &p.msg.Tools[i]; t.ID == m.ToolCallID {
				t.Output, t.Error, t.End = toolText(m.Result.Content), m.IsError, nowMs()
			}
		}
		p.update()
		p.owner.host.Event(p.id, Event{Kind: "phase", Phase: Phase{Kind: PhaseWaiting}})
	case "agent_settled":
		p.settle(m.Aborted)
	}
}

// piPhase is what a message update says the model has started producing.
func piPhase(m piLine) (Phase, bool) {
	switch m.Event.Type {
	case "thinking_start":
		return Phase{Kind: PhaseThinking}, true
	case "text_start":
		return Phase{Kind: PhaseWriting}, true
	case "toolcall_start":
		phase := Phase{Kind: PhaseCalling}
		if c := m.Event.Partial.Content; m.Event.Index >= 0 && m.Event.Index < len(c) {
			phase.Tool = c[m.Event.Index].Name
		}
		return phase, true
	}
	return Phase{}, false
}

// usage adds one model call to the turn, by model.
func (p *piProc) usage(msg piMessage) {
	model := p.chat.Model
	if msg.Provider != "" && msg.Model != "" {
		model = msg.Provider + "/" + msg.Model
	}
	u := msg.Usage
	p.context = u.Input + u.CacheRead + u.CacheWrite
	for i := range p.turns {
		if t := &p.turns[i]; t.Model == model {
			t.Input += u.Input
			t.Output += u.Output
			t.CacheRead += u.CacheRead
			t.CacheWrite += u.CacheWrite
			t.Cost += u.Cost.Total
			return
		}
	}
	p.turns = append(p.turns, Turn{Model: model, Billing: p.billing, Cost: u.Cost.Total,
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite})
}

func (p *piProc) update() {
	var text []string
	for _, t := range p.texts {
		if t != "" {
			text = append(text, t)
		}
	}
	p.msg.Text = strings.Join(text, "\n\n")
	m := p.msg
	m.Tools = append([]Tool(nil), m.Tools...)
	p.owner.host.Event(p.id, Event{Kind: "update", Msg: &m})
}

// settle ends the turn once pi won't continue on its own.
func (p *piProc) settle(aborted bool) {
	if !p.active {
		return
	}
	p.active = false
	p.clearAsks()
	aborted = aborted || p.stopping
	e := Event{Kind: "end", Stopped: aborted, Turns: p.turns, Context: p.context}
	if !aborted {
		e.Err = p.turnErr
	}
	p.owner.host.Event(p.id, e)
	if minutes := p.owner.host.Settings("pi").IdleMinutes; minutes > 0 {
		p.idle = time.AfterFunc(time.Duration(minutes)*time.Minute, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if !p.active {
				p.close()
			}
		})
	}
}

// dialog answers an extension's request. Only exo's own tool calls are
// expected; any other dialog is cancelled, since nobody is at pi's terminal.
func (p *piProc) dialog(m piLine) {
	payload, ok := strings.CutPrefix(m.Title, "exo:tool_call ")
	if m.Method != "select" || !ok {
		if m.Method == "select" || m.Method == "confirm" || m.Method == "input" || m.Method == "editor" {
			_ = p.write(map[string]any{"type": "extension_ui_response", "id": m.ID, "cancelled": true})
		}
		return
	}
	var call struct {
		ID    string          `json:"id"`
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	_ = json.Unmarshal([]byte(payload), &call)
	allow, tools := p.owner.host.Allowed(p.id)
	verdict, ask := piPolicy(p.chat, allow, tools, call.Tool, call.Input)
	if ask != nil {
		ask.ID, ask.CallID, ask.Cwd = m.ID, call.ID, p.chat.Dir
		ask.Args = call.Input
		p.pending[m.ID] = true
		p.owner.host.Event(p.id, Event{Kind: "ask", Ask: ask})
		return
	}
	if err := p.write(map[string]any{"type": "extension_ui_response", "id": m.ID, "value": verdict}); err == nil {
		q := NewAsk(m.ID, call.Tool, call.Input)
		q.CallID, q.Cwd = call.ID, p.chat.Dir
		p.owner.host.Event(p.id, Event{Kind: "ask", Ask: &q, Decision: "allow"})
	}
}

// piPolicy decides a tool call: "allow", a reason to block it, or an ask for
// the person. Reads always run. Allowlisted commands run, and so do edits
// inside the worktree in every workflow mode.
func piPolicy(c Chat, allow []string, tools map[string]bool, tool string, input json.RawMessage) (string, *Ask) {
	var in struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal(input, &in)
	switch tool {
	case "read", "grep", "find", "ls":
		return "allow", nil
	case "bash":
		if piAllowed(in.Command, allow) {
			return "allow", nil
		}
		q := NewAsk("", "Bash", input)
		return "", &q
	case "edit", "write":
		path := in.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(c.Dir, path)
		}
		if rel, err := filepath.Rel(c.Worktree, filepath.Clean(path)); c.Worktree != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return "allow", nil
		}
		q := NewAsk("", strings.ToUpper(tool[:1])+tool[1:], input)
		return "", &q
	}
	q := NewAsk("", tool, input)
	if bare, ok := strings.CutPrefix(tool, "mcp__"+q.Server+"__"); ok && preapprovedTool(c, tools, q.Server, bare) {
		return "allow", nil
	}
	return "", &q
}

// piAllowed reports whether every command in a shell line starts with an
// allowlisted prefix. Anything that runs code another way, through
// substitution, redirection or a subshell, is asked about.
func piAllowed(line string, allow []string) bool {
	line = strings.ReplaceAll(line, "2>&1", "")
	if strings.ContainsAny(line, "`$<>()\n\\") {
		return false
	}
	for _, sep := range []string{"&&", "||", ";", "|"} {
		line = strings.ReplaceAll(line, sep, "\x00")
	}
	if strings.Contains(line, "&") {
		return false
	}
	for part := range strings.SplitSeq(line, "\x00") {
		cmd := strings.Join(strings.Fields(part), " ")
		ok := false
		for _, prefix := range allow {
			if cmd == prefix || strings.HasPrefix(cmd, prefix+" ") {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func (p *piProc) clearAsks() {
	for id := range p.pending {
		_ = p.write(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true})
		p.owner.host.Event(p.id, Event{Kind: "ask_done", AskID: id})
	}
	p.pending = map[string]bool{}
}

func (pi *Pi) Answer(c Chat, id string, a Answer) error {
	p := pi.get(c.ID)
	if p == nil {
		return errors.New("pi approval expired")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.pending[id] {
		return errors.New("pi approval expired")
	}
	verdict := map[string]string{"allow": "allow", "deny": "The person denied this call."}[a.Decision]
	if verdict == "" {
		return errors.New("invalid approval decision")
	}
	if err := p.write(map[string]any{"type": "extension_ui_response", "id": id, "value": verdict}); err != nil {
		return err
	}
	delete(p.pending, id)
	pi.host.Event(c.ID, Event{Kind: "ask_done", AskID: id, Decision: a.Decision})
	return nil
}

// Stop aborts the turn. pi then reports it settled, which ends it here.
func (pi *Pi) Stop(c Chat) error {
	p := pi.get(c.ID)
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.stopping = true
	p.clearAsks()
	p.mu.Unlock()
	return p.write(map[string]any{"type": "abort", "id": "exo-abort"})
}

func (pi *Pi) Forget(id string) {
	pi.mu.Lock()
	p := pi.procs[id]
	delete(pi.procs, id)
	pi.mu.Unlock()
	if p != nil {
		p.close()
	}
}

// Raw is pi's session file, which outlives the process and the container.
func (pi *Pi) Raw(c Chat) (string, []byte, error) {
	if c.Session == "" {
		return "", nil, errors.New("pi chat has no session yet")
	}
	home, inside := "", ""
	if run, err := pi.run(c.ID); err == nil {
		if sb, ok := run.(Sandbox); ok && run.Contained() {
			home, inside = sb.PiHome()
		}
	}
	data, err := os.ReadFile(piHostPath(c.Session, home, inside))
	return "pi-session.jsonl", data, err
}

// Models lists what pi can run with the logins and models.json on this machine.
func (pi *Pi) Models() ([]string, error) {
	cmd := exec.Command("pi", "--list-models")
	cmd.Env = append(Env(), "PI_SKIP_VERSION_CHECK=1")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list pi models: %w", err)
	}
	return piModels(string(out)), nil
}

// piModels reads --list-models' table, whose first two columns are the
// provider and the model.
func piModels(table string) []string {
	out := []string{}
	for i, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 2 {
			continue
		}
		out = append(out, f[0]+"/"+f[1])
	}
	return out
}

// catalog asks a throwaway pi for a model's thinking levels and its default.
func (pi *Pi) catalog(model, dir string) ([]string, string, error) {
	pi.mu.Lock()
	cached, ok := pi.levels[model]
	pi.mu.Unlock()
	if ok && time.Since(cached.at) < piLevelsFor {
		return cached.levels, cached.level, nil
	}
	levels, level, err := pi.readLevels(model, dir)
	if err == nil {
		pi.mu.Lock()
		if pi.levels == nil {
			pi.levels = map[string]piLevels{}
		}
		pi.levels[model] = piLevels{levels, level, time.Now()}
		pi.mu.Unlock()
	}
	return levels, level, err
}

func (pi *Pi) readLevels(model, dir string) (levels []string, level string, err error) {
	if _, err := os.Stat(dir); dir == "" || err != nil {
		dir = os.TempDir()
	}
	p, err := pi.launch(Chat{Model: model, Dir: dir}, "", "--no-session", "--no-extensions", "--no-context-files", "--no-mcp")
	if err != nil {
		return nil, "", err
	}
	defer p.close()
	var r struct {
		Levels []string `json:"levels"`
	}
	if err = p.call(map[string]any{"type": "get_available_thinking_levels"}, &r); err != nil {
		return nil, "", err
	}
	var state struct {
		Level string `json:"thinkingLevel"`
	}
	if err = p.call(map[string]any{"type": "get_state"}, &state); err != nil {
		return nil, "", err
	}
	return r.Levels, state.Level, nil
}

func (pi *Pi) Efforts(model, dir string) ([]string, error) {
	levels, _, err := pi.catalog(model, dir)
	return levels, err
}

func (pi *Pi) DefaultEffort(model, dir string) (string, error) {
	_, level, err := pi.catalog(model, dir)
	return level, err
}

func (*Pi) Text(ctx context.Context, model, system, prompt string) (string, Turn, error) {
	provider, id := piModel(model)
	out, err := textCommand(ctx, "pi", prompt, "--print", "--mode", "json", "--provider", provider, "--model", id,
		"--no-session", "--no-tools", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates",
		"--no-context-files", "--system-prompt", system)
	if err != nil {
		return "", Turn{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var result string
	var turn Turn
	turn.Billing = piBilling(model)
	for {
		var event piLine
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "", Turn{}, err
		}
		if event.Type == "tool_execution_start" {
			return "", Turn{}, errors.New("pi text request attempted to use a tool")
		}
		if event.Type != "message_end" {
			continue
		}
		var msg piMessage
		if err := json.Unmarshal(event.Message, &msg); err != nil {
			return "", Turn{}, err
		}
		if msg.Role != "assistant" {
			continue
		}
		if msg.StopReason != "stop" {
			return "", Turn{}, fmt.Errorf("pi text request: %s", tail(msg.StopReason+" "+msg.ErrorMessage, msgTail))
		}
		var parts []string
		for _, part := range msg.Content {
			if part.Type == "text" {
				parts = append(parts, part.Text)
			}
		}
		result = strings.Join(parts, "\n")
		u := msg.Usage
		turn.Input += u.Input
		turn.Output += u.Output
		turn.CacheRead += u.CacheRead
		turn.CacheWrite += u.CacheWrite
		turn.Cost += u.Cost.Total
	}
	if result == "" {
		return "", Turn{}, errors.New("pi text request ended without a reply")
	}
	return result, turn, nil
}
