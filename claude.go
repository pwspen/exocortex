package main

// Drives the unmodified `claude` binary in stream-json mode. Login stays with
// Claude Code: exo never reads or stores its credentials, and a subscription
// or ANTHROPIC_API_KEY works exactly as it does in the terminal.
//
// Permission prompts use the control protocol the Agent SDK speaks over stdio.
// It is not a documented public format, so check it when upgrading Claude Code.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type claudeProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	mu    sync.Mutex
	// totals is the last reading of Claude Code's counters, which are cumulative
	// and survive --resume and --fork-session.
	totals map[string]Turn
	// baseline means the counters include work exo never recorded, so the first
	// reading only sets the starting point.
	baseline bool
	billing  string
	// context is the main agent's prompt size on its latest model call.
	context  int64
	msg      Msg
	ending   bool
	stopping bool
	pending  map[string]pendingAsk
	idle     *time.Timer
	// mode is the permission mode the process was last given.
	mode string
	// effort is fixed at launch; changing it resumes this session in a new process.
	effort string
	done   chan struct{}
}

type pendingAsk struct {
	tool        string
	input       json.RawMessage
	suggestions json.RawMessage
}

type Claude struct {
	app   *App
	mu    sync.Mutex
	procs map[string]*claudeProc
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// agentEnv hides a parent Claude Code session, whose variables would otherwise
// make the child act as its subprocess.
func agentEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDE") {
			out = append(out, kv)
		}
	}
	return out
}

// claudeTitle asks a small model for a few-word name for a task. It runs with
// no tools, settings or saved session, outside any repo.
func claudeTitle(text string) (string, error) {
	if r := []rune(text); len(r) > 2000 {
		text = string(r[:2000])
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", "haiku", "--no-session-persistence",
		"--tools", "", "--setting-sources", "", "--system-prompt", "You name coding tasks.")
	cmd.Dir, cmd.Env = os.TempDir(), agentEnv()
	cmd.Stdin = strings.NewReader("Name this coding task in 3 to 5 words, sentence case, no punctuation at the end. " +
		"Reply with the name only.\n\nTask:\n" + text)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("name chat: %w", err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	line = strings.TrimRight(strings.Trim(strings.TrimSpace(line), `"'*`), ".")
	if r := []rune(line); len(r) > 48 {
		line = string(r[:48])
	}
	return line, nil
}

// chatSettings adds the per-chat hook that delivers deeper READMEs and exo's
// allowlist. Passing them on the command line leaves the user's and the repo's
// settings alone.
func chatSettings(worktree string, allow []string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]any{
		"permissions": map[string]any{"allow": claudeAllow(allow)},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": "Read|Edit|Write|MultiEdit|NotebookEdit|Glob|Grep",
			"hooks": []any{map[string]any{"type": "command", "timeout": 5,
				"command": fmt.Sprintf("%q readme-hook %q", self, worktree)}},
		}}, "Stop": stopHookConfig(self, worktree)},
	})
	return string(b), err
}

// leanArgs leaves out what a chat inherits from the person's account: claude.ai
// connectors and synced skills add thousands of tokens to every chat and are
// rarely about code. The repo's own MCP servers and skills still load.
func leanArgs(dir string) []string {
	args := []string{"--strict-mcp-config"}
	if top, err := gitLine(dir, "rev-parse", "--show-toplevel"); err == nil {
		dir = top
	}
	if _, err := os.Stat(filepath.Join(dir, ".mcp.json")); err == nil {
		args = append(args, "--mcp-config", filepath.Join(dir, ".mcp.json"))
	}
	for _, d := range []string{"skills", "commands"} {
		if _, err := os.Stat(filepath.Join(dir, ".claude", d)); err == nil {
			return args
		}
	}
	return append(args, "--disable-slash-commands")
}

// systemPrompt is fixed when a chat first starts and reused on every resume.
// Rebuilding it would pick up edited READMEs, and any change to the system
// prompt throws away the cached history. Later README edits reach the agent
// through the hook instead, as new messages.
func systemPrompt(c Chat, project Project, session string, resume bool) string {
	file := filepath.Join(exoHome(), "cache", "prompts", c.ID+".txt")
	if b, err := os.ReadFile(file); err == nil && resume {
		return string(b)
	}
	stack, seen := readmeStack(c.Worktree, filepath.ToSlash(project.Path), nil)
	writeSeen(session, seen)
	prompt := agentGuide(project) + "\n\n" + stack
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err == nil {
		_ = os.WriteFile(file, []byte(prompt), 0o600)
	}
	return prompt
}

// Efforts follows Claude Code's documented model support. Unknown deployments
// stay at Default rather than advertising controls that the CLI would ignore.
func (cl *Claude) Efforts(model, _ string) ([]string, error) {
	model = strings.TrimSuffix(model, "[1m]")
	if model == "opusplan" {
		opus, _ := cl.Efforts("opus", "")
		sonnet, _ := cl.Efforts("sonnet", "")
		return intersectEfforts(opus, sonnet), nil
	}
	family := model
	if model == "best" {
		family = "fable"
	}
	switch family {
	case "opus", "sonnet", "haiku", "fable":
		if override := os.Getenv("ANTHROPIC_DEFAULT_" + strings.ToUpper(family) + "_MODEL"); override != "" && override != model {
			model = override
		} else {
			return []string{"low", "medium", "high", "xhigh", "max"}, nil
		}
	}
	for _, name := range []string{"opus-5", "sonnet-5", "haiku-5-5", "fable-5", "opus-4-8", "opus-4-7"} {
		if claudeModelVersion(model, name) {
			return []string{"low", "medium", "high", "xhigh", "max"}, nil
		}
	}
	for _, name := range []string{"opus-4-6", "sonnet-4-6"} {
		if claudeModelVersion(model, name) {
			return []string{"low", "medium", "high", "max"}, nil
		}
	}
	return []string{}, nil
}

func claudeModelVersion(model, version string) bool {
	_, rest, ok := strings.Cut(model, "claude-"+version)
	return ok && (rest == "" || strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "["))
}

// Explicit per-chat effort outranks inherited settings, without writing any
// account files. Default leaves the person's environment and settings intact.
func claudeEffortEnv(env []string, effort string) []string {
	if effort == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, "CLAUDE_CODE_EFFORT_LEVEL=") {
			out = append(out, entry)
		}
	}
	return append(out, "CLAUDE_CODE_EFFORT_LEVEL="+effort)
}

func (cl *Claude) start(c Chat, project Project, session string, resume bool) (*claudeProc, error) {
	settings, err := chatSettings(c.Worktree, cl.app.allowed())
	if err != nil {
		return nil, err
	}
	args := []string{"-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--permission-prompt-tool", "stdio",
		"--permission-mode", cl.app.claudeMode(c), "--model", c.Model, "--settings", settings,
		"--append-system-prompt", systemPrompt(c, project, session, resume)}
	args = append(args, leanArgs(filepath.Join(c.Worktree, project.Path))...)
	if resume {
		args = append(args, "--resume", session)
		if c.Fork {
			args = append(args, "--fork-session")
		}
	} else {
		args = append(args, "--session-id", session)
	}
	cmd := exec.Command("claude", args...)
	cmd.Dir, cmd.Env = filepath.Join(c.Worktree, project.Path), agentEnv()
	cmd.Env = claudeEffortEnv(cmd.Env, c.Effort)
	cl.app.mu.RLock()
	subagent := cl.app.cfg.SubagentModel
	cl.app.mu.RUnlock()
	if subagent != "" {
		// FORCE also covers the built-in Explore and Plan subagents, which the
		// plain setting leaves alone. Needs Claude Code 2.1.257 or later.
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_SUBAGENT_MODEL="+subagent, "CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start claude (is Claude Code installed?): %w", err)
	}
	p := &claudeProc{cmd: cmd, stdin: stdin, pending: map[string]pendingAsk{}, mode: cl.app.claudeMode(c), effort: c.Effort,
		done: make(chan struct{}), totals: c.Totals, baseline: resume && len(c.Totals) == 0}
	var errTail strings.Builder
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if errTail.Len() < 2000 {
				errTail.WriteString(sc.Text() + "\n")
			}
		}
	}()
	go cl.read(c, p, stdout, &errTail)
	return p, nil
}

func (cl *Claude) read(c Chat, p *claudeProc, stdout io.Reader, errTail *strings.Builder) {
	defer close(p.done)
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		cl.line(c, p, sc.Bytes())
	}
	err := p.cmd.Wait()
	cl.mu.Lock()
	if cl.procs[c.ID] == p {
		delete(cl.procs, c.ID)
	}
	cl.mu.Unlock()
	p.mu.Lock()
	inTurn, stopping := !p.ending, p.stopping
	p.ending = true
	p.mu.Unlock()
	if !inTurn {
		return
	}
	if stopping {
		cl.app.event(c.ID, Event{Kind: "end", Stopped: true})
		return
	}
	msg := "the agent exited"
	if err != nil {
		msg = strings.TrimSpace(err.Error() + " " + tail(errTail.String(), 400))
	}
	cl.app.event(c.ID, Event{Kind: "end", Err: msg})
}

func (cl *Claude) line(c Chat, p *claudeProc, line []byte) {
	var m struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		IsError   bool   `json:"is_error"`
		Result    string `json:"result"`
		APIKey    string `json:"apiKeySource"`
		RequestID string `json:"request_id"`
		SessionID string `json:"session_id"`
		// Usage covers this turn's main model. ModelUsage counts every model,
		// subagents too, but it's cumulative.
		Usage struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
		ModelUsage map[string]struct {
			Input      int64   `json:"inputTokens"`
			Output     int64   `json:"outputTokens"`
			CacheRead  int64   `json:"cacheReadInputTokens"`
			CacheWrite int64   `json:"cacheCreationInputTokens"`
			Cost       float64 `json:"costUSD"`
		} `json:"modelUsage"`
		RateLimit claudeRateLimit `json:"rate_limit_info"`
		Event     struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		} `json:"event"`
		Parent  *string `json:"parent_tool_use_id"`
		Message struct {
			Content json.RawMessage `json:"content"`
			Usage   struct {
				Input      int64 `json:"input_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Request struct {
			Subtype     string          `json:"subtype"`
			ToolName    string          `json:"tool_name"`
			Input       json.RawMessage `json:"input"`
			Suggestions json.RawMessage `json:"permission_suggestions"`
			Description string          `json:"description"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "system":
		if m.Subtype == "init" {
			p.mu.Lock()
			p.billing = BillingSubscription
			if m.APIKey != "" && m.APIKey != "none" {
				p.billing = BillingAPI
			}
			p.mu.Unlock()
		}
		if c.Fork && m.Subtype == "init" && m.SessionID != "" {
			cl.app.event(c.ID, Event{Kind: "session", Session: m.SessionID})
		}
	case "rate_limit_event":
		cl.app.setQuota(c.ID, m.RateLimit.quota())
	case "stream_event":
		if m.Event.Type == "content_block_delta" && m.Event.Delta.Type == "text_delta" {
			p.mu.Lock()
			p.msg.Text += m.Event.Delta.Text
			snap := p.msg
			p.mu.Unlock()
			cl.app.event(c.ID, Event{Kind: "update", Msg: &snap})
		}
	case "assistant":
		var blocks []struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		_ = json.Unmarshal(m.Message.Content, &blocks)
		p.mu.Lock()
		// The main agent's latest prompt size is what a resume has to send again.
		if u := m.Message.Usage; m.Parent == nil && u.Input+u.CacheRead+u.CacheWrite > 0 {
			p.context = u.Input + u.CacheRead + u.CacheWrite
		}
		for _, b := range blocks {
			if b.Type == "tool_use" {
				p.msg.Tools = append(p.msg.Tools, Tool{ID: b.ID, Name: b.Name, Input: summarize(b.Input), Start: nowMs()})
			}
		}
		// Separate paragraphs from separate model calls within one turn.
		if !strings.HasSuffix(p.msg.Text, "\n\n") && p.msg.Text != "" {
			p.msg.Text += "\n\n"
		}
		snap := p.msg
		p.mu.Unlock()
		cl.app.event(c.ID, Event{Kind: "update", Msg: &snap})
	case "user":
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(m.Message.Content, &blocks)
		p.mu.Lock()
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			for i := range p.msg.Tools {
				if p.msg.Tools[i].ID == b.ToolUseID {
					p.msg.Tools[i].Output = toolText(b.Content)
					p.msg.Tools[i].Error = b.IsError
					p.msg.Tools[i].End = nowMs()
				}
			}
		}
		snap := p.msg
		p.mu.Unlock()
		cl.app.event(c.ID, Event{Kind: "update", Msg: &snap})
	case "control_request":
		if m.Request.Subtype != "can_use_tool" {
			return
		}
		ask := Ask{ID: m.RequestID, Kind: "permission", Tool: m.Request.ToolName, Detail: summarize(m.Request.Input)}
		if m.Request.ToolName == "AskUserQuestion" {
			ask = Ask{ID: m.RequestID, Kind: "question", Questions: claudeQuestions(m.Request.Input)}
		}
		p.mu.Lock()
		p.pending[m.RequestID] = pendingAsk{m.Request.ToolName, m.Request.Input, m.Request.Suggestions}
		p.mu.Unlock()
		cl.app.event(c.ID, Event{Kind: "ask", Ask: &ask})
	case "control_cancel_request":
		p.mu.Lock()
		delete(p.pending, m.RequestID)
		p.mu.Unlock()
		cl.app.event(c.ID, Event{Kind: "ask_done", AskID: m.RequestID})
	case "result":
		now := map[string]Turn{}
		for model, u := range m.ModelUsage {
			now[model] = Turn{Cost: u.Cost, Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
		}
		p.mu.Lock()
		var turns []Turn
		if p.baseline {
			turns = []Turn{{Model: c.Model, Billing: p.billing, Input: m.Usage.Input, Output: m.Usage.Output,
				CacheRead: m.Usage.CacheRead, CacheWrite: m.Usage.CacheWrite}}
		} else {
			turns = claudeTurns(p.totals, now, p.billing)
		}
		// A failed result can come without counters, and the next one catches up.
		if len(now) > 0 {
			p.totals, p.baseline = now, false
		}
		totals := p.totals
		p.ending = true
		stopped := p.stopping
		p.stopping = false
		if p.idle != nil {
			p.idle.Reset(time.Duration(cl.app.cfg.IdleMinutes) * time.Minute)
		}
		p.mu.Unlock()
		e := Event{Kind: "end", Turns: turns, Totals: totals, Stopped: stopped, Context: p.context}
		if m.IsError && !stopped {
			e.Err = m.Result
			if e.Err == "" {
				e.Err = m.Subtype
			}
		}
		cl.app.event(c.ID, e)
	}
}

func toolText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return tail(s, 4000)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return tail(b.String(), 4000)
}

func claudeQuestions(input json.RawMessage) []Question {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(input, &in)
	var out []Question
	for _, q := range in.Questions {
		nq := Question{Key: q.Question, Text: q.Question}
		for _, o := range q.Options {
			nq.Options = append(nq.Options, Option{o.Label, o.Label, o.Description})
		}
		out = append(out, nq)
	}
	return out
}

func (p *claudeProc) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (cl *Claude) Send(c Chat, msgs []Msg, text string, images []Image) (string, error) {
	p0, ok := cl.app.project(c.Project)
	if !ok {
		return "", errors.New("no such project")
	}
	cl.mu.Lock()
	p := cl.procs[c.ID]
	cl.mu.Unlock()
	session := c.Session
	if p != nil && p.effort != c.Effort {
		// Wait for the old process to flush its transcript before restoring it.
		cl.Forget(c.ID)
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		p = nil
	}
	if p == nil {
		resume := session != ""
		if session == "" {
			session = newUUID()
		} else if c.Fork {
			if err := placeTranscript(c, p0); err != nil {
				return "", err
			}
		} else if err := cl.restore(c, p0); err != nil {
			log.Printf("restore %s: %v", c.ID, err)
		}
		var err error
		if p, err = cl.start(c, p0, session, resume); err != nil {
			return "", err
		}
		// The process stays up for fast follow-ups, then goes away; a later
		// message resumes the same session.
		p.idle = time.AfterFunc(time.Duration(cl.app.cfg.IdleMinutes)*time.Minute, func() { _ = p.stdin.Close() })
		cl.mu.Lock()
		cl.procs[c.ID] = p
		cl.mu.Unlock()
		if c.Fork {
			session = ""
		}
	}
	p.mu.Lock()
	p.msg = Msg{Role: "assistant", Time: nowMs(), Model: c.Model}
	p.ending, p.stopping = false, false
	mode, want := p.mode, cl.app.claudeMode(c)
	p.mode = want
	p.mu.Unlock()
	if mode != want {
		req := map[string]any{"subtype": "set_permission_mode", "mode": want}
		if err := p.write(map[string]any{"type": "control_request", "request_id": newUUID(), "request": req}); err != nil {
			return "", err
		}
	}
	content := []map[string]any{}
	if text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": img.Mime, "data": img.Data}})
	}
	return session, p.write(map[string]any{"type": "user", "session_id": "", "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": content}})
}

func (cl *Claude) Answer(c Chat, ask string, a Answer) error {
	cl.mu.Lock()
	p := cl.procs[c.ID]
	cl.mu.Unlock()
	if p == nil {
		return errors.New("the agent is no longer running")
	}
	p.mu.Lock()
	pa, ok := p.pending[ask]
	delete(p.pending, ask)
	p.mu.Unlock()
	if !ok {
		return errors.New("that request is no longer open")
	}
	var resp map[string]any
	switch {
	case a.Answers != nil:
		input := map[string]any{}
		_ = json.Unmarshal(pa.input, &input)
		input["answers"] = a.Answers
		resp = map[string]any{"behavior": "allow", "updatedInput": input}
	case a.Decision == "deny":
		resp = map[string]any{"behavior": "deny", "message": "The user denied this."}
	default:
		resp = map[string]any{"behavior": "allow", "updatedInput": pa.input}
		if a.Decision == "always" && len(pa.suggestions) > 0 {
			resp["updatedPermissions"] = pa.suggestions
		}
		// An approved plan starts implementing, in exo's mode rather than the
		// one Claude Code would pick.
		if pa.tool == "ExitPlanMode" {
			mode := cl.app.cfg.ClaudeMode
			resp["updatedPermissions"] = []any{map[string]any{"type": "setMode", "mode": mode, "destination": "session"}}
			p.mu.Lock()
			p.mode = mode
			p.mu.Unlock()
		}
	}
	return p.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": ask, "response": resp}})
}

func (cl *Claude) Stop(c Chat) error {
	cl.mu.Lock()
	p := cl.procs[c.ID]
	cl.mu.Unlock()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.stopping = true
	p.mu.Unlock()
	return p.write(map[string]any{"type": "control_request", "request_id": newUUID(), "request": map[string]any{"subtype": "interrupt"}})
}

func (cl *Claude) Forget(id string) {
	cl.mu.Lock()
	p := cl.procs[id]
	delete(cl.procs, id)
	cl.mu.Unlock()
	if p != nil {
		p.mu.Lock()
		p.ending = true
		p.mu.Unlock()
		if p.idle != nil {
			p.idle.Stop()
		}
		_ = p.stdin.Close()
	}
}

func claudeTranscript(session string) string {
	home, _ := os.UserHomeDir()
	m, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", session+".jsonl"))
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

func (cl *Claude) Raw(c Chat) (string, []byte, error) {
	path := claudeTranscript(c.Session)
	if path == "" {
		return "", nil, errors.New("no transcript")
	}
	data, err := os.ReadFile(path)
	return "claude.jsonl", data, err
}

// placeTranscript copies a session to the folder Claude Code looks in for this
// worktree, so a fork can start there. The original stays where it is.
func placeTranscript(c Chat, p Project) error {
	src := claudeTranscript(c.Session)
	if src == "" {
		return errors.New("Claude Code no longer has this session")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	dst, err := transcriptPath(c, p)
	if err != nil {
		return err
	}
	if dst == src {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

func transcriptPath(c Chat, p Project) (string, error) {
	cwd, err := filepath.EvalSymlinks(filepath.Join(c.Worktree, p.Path))
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects", nonAlnum.ReplaceAllString(cwd, "-"), c.Session+".jsonl"), nil
}

// restore puts the logged transcript back when Claude Code no longer has the
// session, such as on a fresh machine. Secrets stay redacted and images become
// placeholders, so the agent sees a slightly lossy history.
func (cl *Claude) restore(c Chat, p Project) error {
	if claudeTranscript(c.Session) != "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(chatLogDir(p, c.ID), "raw", "claude.jsonl"))
	if err != nil {
		return err
	}
	path, err := transcriptPath(c, p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
