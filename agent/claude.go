package agent

// Drives the unmodified `claude` binary in stream-json mode. Login stays with
// Claude Code: exo never reads or stores its credentials, and a subscription
// or ANTHROPIC_API_KEY works exactly as it does in the terminal.
//
// Permission prompts use the control protocol the Agent SDK speaks over stdio.
// It is not a documented public format, so check it when upgrading Claude Code.

import (
	"bufio"
	"bytes"
	"context"

	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
	pending  map[string]json.RawMessage
	idle     *time.Timer
	// mode is the permission mode the process was last given.
	mode string
	// effort and model are fixed at launch; changing either resumes this
	// session in a new process.
	effort, model string
	done          chan struct{}
}

type Claude struct {
	host  Host
	mu    sync.Mutex
	procs map[string]*claudeProc
}

const (
	// stopGrace is how long a stopped process gets to exit before it's killed.
	stopGrace = 5 * time.Second
	// maxLine is the longest line read from Claude Code's output.
	maxLine = 64 << 20
	// claudeStderrLimit keeps crash banners and stacks without unbounded logs.
	claudeStderrLimit = 64 << 10
)

// claudeStderr retains the most recent diagnostics while continuing to drain
// stderr, including lines longer than a Scanner token.
type claudeStderr struct {
	data      []byte
	truncated bool
}

func (b *claudeStderr) Write(p []byte) (int, error) {
	n := len(p)
	if n > claudeStderrLimit {
		p = p[n-claudeStderrLimit:]
		b.truncated = true
	}
	if drop := len(b.data) + len(p) - claudeStderrLimit; drop > 0 {
		b.data = b.data[:copy(b.data, b.data[drop:])]
		b.truncated = true
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *claudeStderr) String() string {
	detail := strings.ToValidUTF8(string(b.data), "")
	if b.truncated {
		return "[earlier stderr omitted]\n" + detail
	}
	return detail
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// chatSettings adds the per-chat hook that delivers deeper READMEs, exo's
// allowlist, and the MCP tools that run without asking. Passing them on the
// command line leaves the user's and the repo's settings alone.
// chatSettings takes self, the exo binary where the agent runs, for the hooks.
func chatSettings(self, worktree string, allow []string, tools map[string]bool, servers []ManagedServer) (string, error) {
	rules := append(claudeAllow(allow), "WebSearch", "WebFetch")
	for _, s := range servers {
		for _, tool := range s.Allowed {
			rules = append(rules, "mcp__"+s.Name+"__"+tool)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if tools[name] {
			rules = append(rules, "mcp__"+MCPServer+"__"+name)
		}
	}
	b, err := json.Marshal(map[string]any{
		"permissions": map[string]any{"allow": rules},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": "Read|Edit|Write|MultiEdit|NotebookEdit|Glob|Grep",
			"hooks": []any{map[string]any{"type": "command", "timeout": 5,
				"command": fmt.Sprintf("%q readme-hook %q", self, worktree)}},
		}}, "Stop": stopHookConfig(self, worktree)},
	})
	return string(b), err
}

func claudeAllow(list []string) []string {
	var out []string
	for _, c := range list {
		out = append(out, "Bash("+c+":*)")
	}
	return out
}

// stopHookSeconds is how long Claude Code gives exo's stop hook, which sends an
// implementing turn back to commit.
const stopHookSeconds = 10

func stopHookConfig(self, worktree string) []any {
	return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "timeout": stopHookSeconds,
		"command": fmt.Sprintf("%q stop-hook %q", self, filepath.Clean(worktree))}}}}
}

// unusedTools are Claude Code tools a chat never needs. Disallowing them drops
// their definitions from every request, not just their calls.
var unusedTools = []string{
	// exo's ask and propose replace Claude Code's question and plan tools.
	"AskUserQuestion", "ExitPlanMode",
	// Multi-agent workflows and review reporting: about a third of the prompt
	// for features exo chats don't use.
	"Workflow", "ReportFindings", "ListAgents",
	// Scheduling, remote triggers and notifications: exo owns a chat's lifecycle
	// and its queue for what needs the person.
	"ScheduleWakeup", "CronCreate", "CronDelete", "CronList", "RemoteTrigger", "PushNotification",
	// Design syncing, which repo chats don't use.
	"DesignSync",
	// exo gives each chat its own worktree and tracks its commits there.
	"EnterWorktree", "ExitWorktree",
}

// leanArgs leaves out what a chat inherits from the person's account: claude.ai
// connectors and synced skills add thousands of tokens to every chat and are
// rarely about code. The repo's own MCP servers and skills still load, and so
// do exo's and the ones it manages, in place of Claude Code's own question and
// plan tools. A repo server named like one exo manages gives way to exo's.
func leanArgs(dir, mcp, token string, managed []ManagedServer) []string {
	servers := map[string]any{MCPServer: map[string]any{"type": "http", "url": mcp,
		"headers": map[string]string{"Authorization": "Bearer " + token}}}
	for _, s := range managed {
		if len(s.Command) > 0 {
			servers[s.Name] = map[string]any{"command": s.Command[0], "args": s.Command[1:]}
		} else {
			server := map[string]any{"type": "http", "url": s.URL}
			if s.Token {
				server["headers"] = map[string]string{"Authorization": "Bearer " + token}
			}
			servers[s.Name] = server
		}
	}
	exo, _ := json.Marshal(map[string]any{"mcpServers": servers})
	var configs []string
	if top, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		dir = strings.TrimSpace(string(top))
	}
	path := filepath.Join(dir, ".mcp.json")
	if data, err := os.ReadFile(path); err == nil {
		var project struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		shadowed := func(name string) bool { _, ok := servers[name]; return ok }
		if json.Unmarshal(data, &project) == nil && slices.ContainsFunc(slices.Collect(maps.Keys(project.Servers)), shadowed) {
			maps.DeleteFunc(project.Servers, func(name string, _ json.RawMessage) bool { return shadowed(name) })
			filtered, _ := json.Marshal(project)
			configs = append(configs, string(filtered))
		} else {
			configs = append(configs, path)
		}
	}
	// Claude in Chrome drives the person's own browser; Playwright uses a private browser instead.
	args := []string{"--strict-mcp-config", "--no-chrome", "--disallowedTools", strings.Join(unusedTools, ","), "--mcp-config"}
	args = append(args, append(configs, string(exo))...)
	for _, d := range []string{"skills", "commands"} {
		if _, err := os.Stat(filepath.Join(dir, ".claude", d)); err == nil {
			return args
		}
	}
	return append(args, "--disable-slash-commands")
}

// claudeModels are aliases, so they keep working as new versions ship.
var claudeModels = []string{"haiku", "sonnet", "opus", "fable"}

func (cl *Claude) Models() ([]string, error) { return claudeModels, nil }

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

// mode is the Claude Code permission mode for a chat's next turn.
func (cl *Claude) mode() string {
	return cl.host.Settings("claude").ClaudeMode
}

func (cl *Claude) start(c Chat, session string, resume bool) (*claudeProc, error) {
	sb, err := cl.host.Sandbox(c.ID)
	if err != nil {
		return nil, err
	}
	if err := sb.Start(); err != nil {
		return nil, err
	}
	self, err := sb.Exo()
	if err != nil {
		return nil, err
	}
	env, err := sb.ClaudeEnv()
	if err != nil {
		return nil, err
	}
	if c.SubscriptionOnly {
		auth, err := sb.Command(c.Dir, env, "claude", "auth", "status")
		if err != nil {
			return nil, err
		}
		var status struct {
			AuthMethod string
			LoggedIn   bool
		}
		data, err := auth.Output()
		if err != nil || json.Unmarshal(data, &status) != nil || !status.LoggedIn || (status.AuthMethod != "claude.ai" && status.AuthMethod != "oauth_token") {
			return nil, ErrSubscriptionRequired
		}
	}
	allow, tools := cl.host.Allowed(c.ID)
	settings, err := chatSettings(self, c.Worktree, allow, tools, c.Servers)
	if err != nil {
		return nil, err
	}
	prompt, err := cl.host.Prompt(c, session, resume)
	if err != nil {
		return nil, err
	}
	mode := cl.mode()
	args := []string{"-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--permission-prompt-tool", "stdio",
		"--permission-mode", mode, "--model", c.Model, "--settings", settings,
		"--append-system-prompt", prompt}
	mcp, token := cl.host.MCP(c.ID)
	args = append(args, leanArgs(c.Dir, mcp, token, c.Servers)...)
	if resume {
		args = append(args, "--resume", session)
		if c.Fork {
			args = append(args, "--fork-session")
		}
	} else {
		args = append(args, "--session-id", session)
	}
	// A stdio server can take a while to start the first time, Playwright most of all.
	if len(c.Servers) > 0 {
		env = append(env, "MCP_TIMEOUT=180000")
	}
	env = claudeEffortEnv(env, c.Effort)
	if subagent := cl.host.Settings("claude").text("subagent_model"); subagent != "" {
		// FORCE also covers the built-in Explore and Plan subagents, which the
		// plain setting leaves alone. Needs Claude Code 2.1.257 or later.
		env = append(env, "CLAUDE_CODE_SUBAGENT_MODEL="+subagent, "CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1")
	}
	cmd, err := sb.Command(c.Dir, env, append([]string{"claude"}, args...)...)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr claudeStderr
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start claude (is Claude Code installed?): %w", err)
	}
	p := &claudeProc{cmd: cmd, stdin: stdin, pending: map[string]json.RawMessage{}, mode: mode, effort: c.Effort, model: c.Model,
		done: make(chan struct{}), totals: c.Totals, baseline: resume && len(c.Totals) == 0}
	go cl.read(c, p, stdout, &stderr)
	return p, nil
}

func (cl *Claude) read(c Chat, p *claudeProc, stdout io.Reader, stderr *claudeStderr) {
	defer close(p.done)
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), maxLine)
	for sc.Scan() {
		cl.line(c, p, sc.Bytes())
	}
	// Wait also joins exec's stderr copier, so the report is complete and no
	// writer can race with the buffer read below.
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
		cl.host.Event(c.ID, Event{Kind: "end", Stopped: true})
		return
	}
	msg := "the agent exited"
	if err != nil {
		msg = err.Error()
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			msg += "\n" + detail
		}
	}
	cl.host.Event(c.ID, Event{Kind: "end", Err: msg})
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
			Block struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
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
			Subtype   string          `json:"subtype"`
			ToolName  string          `json:"tool_name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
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
			cl.host.Event(c.ID, Event{Kind: "session", Session: m.SessionID})
		}
	case "rate_limit_event":
		cl.host.SetQuota(c.ID, m.RateLimit.quota())
	case "stream_event":
		if m.Parent == nil {
			if phase, ok := claudePhase(m.Event.Type, m.Event.Block.Type, m.Event.Block.Name); ok {
				cl.host.Event(c.ID, Event{Kind: "phase", Phase: phase})
			}
		}
		if m.Event.Type == "content_block_delta" && m.Event.Delta.Type == "text_delta" {
			p.mu.Lock()
			p.msg.Text += m.Event.Delta.Text
			snap := p.snap()
			p.mu.Unlock()
			cl.host.Event(c.ID, Event{Kind: "update", Msg: &snap})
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
				p.msg.Tools = append(p.msg.Tools, Tool{ID: b.ID, Name: b.Name, Description: toolDescription(b.Input), Input: cl.host.ToolInput(b.Name, b.Input), Arguments: string(b.Input), Cwd: c.Dir, Start: nowMs()})
			}
		}
		// Separate paragraphs from separate model calls within one turn.
		if !strings.HasSuffix(p.msg.Text, "\n\n") && p.msg.Text != "" {
			p.msg.Text += "\n\n"
		}
		snap := p.snap()
		p.mu.Unlock()
		cl.host.Event(c.ID, Event{Kind: "update", Msg: &snap})
	case "user":
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(m.Message.Content, &blocks)
		p.mu.Lock()
		results := false
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			results = true
			for i := range p.msg.Tools {
				if p.msg.Tools[i].ID == b.ToolUseID {
					p.msg.Tools[i].Output = toolText(b.Content)
					p.msg.Tools[i].Error = b.IsError
					p.msg.Tools[i].End = nowMs()
				}
			}
		}
		snap := p.snap()
		p.mu.Unlock()
		cl.host.Event(c.ID, Event{Kind: "update", Msg: &snap})
		// The main agent's tool results go back to the model next.
		if m.Parent == nil && results {
			cl.host.Event(c.ID, Event{Kind: "phase", Phase: Phase{Kind: PhaseWaiting}})
		}
	case "control_request":
		if m.Request.Subtype != "can_use_tool" {
			return
		}
		ask := NewAsk(m.RequestID, m.Request.ToolName, m.Request.Input)
		ask.CallID, ask.Cwd = m.Request.ToolUseID, c.Dir
		p.mu.Lock()
		p.pending[m.RequestID] = m.Request.Input
		p.mu.Unlock()
		cl.host.Event(c.ID, Event{Kind: "ask", Ask: &ask})
	case "control_cancel_request":
		p.mu.Lock()
		delete(p.pending, m.RequestID)
		p.mu.Unlock()
		cl.host.Event(c.ID, Event{Kind: "ask_done", AskID: m.RequestID})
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
		clear(p.pending)
		stopped := p.stopping
		p.stopping = false
		p.rest(cl.idle())
		p.mu.Unlock()
		e := Event{Kind: "end", Turns: turns, Totals: totals, Stopped: stopped, Context: p.context}
		if m.IsError && !stopped {
			e.Err = m.Result
			if e.Err == "" {
				e.Err = m.Subtype
			}
		}
		cl.host.Event(c.ID, e)
	}
}

func (cl *Claude) idle() time.Duration {
	return time.Duration(cl.host.Settings("claude").IdleMinutes) * time.Minute
}

// rest lets the process exit after d without a follow-up; a later message
// resumes the same session. Closing stdin mid-turn would fail every pending
// and later permission request, so a turn in progress keeps it open. Call it
// holding p.mu.
func (p *claudeProc) rest(d time.Duration) {
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	if d <= 0 {
		return
	}
	p.idle = time.AfterFunc(d, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.ending {
			_ = p.stdin.Close()
		}
	})
}

// snap copies the message for the host, which keeps it while tool results
// keep arriving. Call it holding p.mu.
func (p *claudeProc) snap() Msg {
	m := p.msg
	m.Tools = slices.Clone(m.Tools)
	return m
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
	cl.mu.Lock()
	p := cl.procs[c.ID]
	cl.mu.Unlock()
	session := c.Session
	if p != nil && c.SubscriptionOnly {
		p.mu.Lock()
		subscription := p.billing == BillingSubscription
		p.mu.Unlock()
		if !subscription {
			cl.Forget(c.ID)
			return "", ErrSubscriptionRequired
		}
	}
	if p != nil && (p.effort != c.Effort || p.model != c.Model) {
		// Wait for the old process to flush its transcript before restoring it.
		cl.Forget(c.ID)
		select {
		case <-p.done:
		case <-time.After(stopGrace):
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
			sb, err := cl.host.Sandbox(c.ID)
			if err != nil {
				return "", err
			}
			if err := cl.placeTranscript(sb.ClaudeHome(), c); err != nil {
				return "", err
			}
		} else if err := cl.restore(c); err != nil {
			log.Printf("restore %s: %v", c.ID, err)
		}
		var err error
		if p, err = cl.start(c, session, resume); err != nil {
			return "", err
		}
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
	p.rest(0)
	mode, want := p.mode, cl.mode()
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
	if !a.Valid() {
		return errors.New("invalid approval decision")
	}
	// write takes p.mu itself, so the request is claimed first and put back
	// if Claude Code can't be told.
	p.mu.Lock()
	pa, ok := p.pending[ask]
	delete(p.pending, ask)
	p.mu.Unlock()
	if !ok {
		return errors.New("that request is no longer open")
	}
	resp := map[string]any{"behavior": "deny", "message": "The user denied this."}
	if a.Decision != "deny" {
		resp = map[string]any{"behavior": "allow", "updatedInput": pa}
	}
	if err := p.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": ask, "response": resp}}); err != nil {
		p.mu.Lock()
		if !p.ending {
			p.pending[ask] = pa
		}
		p.mu.Unlock()
		return err
	}
	cl.host.Event(c.ID, Event{Kind: "ask_done", AskID: ask, Decision: a.Decision})
	return nil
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
		p.rest(0)
		p.mu.Unlock()
		_ = p.stdin.Close()
	}
}

// claudeTranscript finds a session in any of the Claude Code folders.
func claudeTranscript(homes []string, session string) string {
	for _, home := range homes {
		if m, _ := filepath.Glob(filepath.Join(home, "projects", "*", session+".jsonl")); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

func (cl *Claude) Raw(c Chat) (string, []byte, error) {
	path := claudeTranscript(cl.host.ClaudeHomes(), c.Session)
	if path == "" {
		return "", nil, errors.New("no transcript")
	}
	data, err := os.ReadFile(path)
	return "claude.jsonl", data, err
}

// placeTranscript copies a session to the folder Claude Code looks in for this
// worktree, so a fork can start there. The original stays where it is.
func (cl *Claude) placeTranscript(home string, c Chat) error {
	src := claudeTranscript(cl.host.ClaudeHomes(), c.Session)
	if src == "" {
		return errors.New("Claude Code no longer has this session")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	dst, err := transcriptPath(home, c)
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

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// transcriptPath is where Claude Code, with its config in home, keeps a chat's session.
func transcriptPath(home string, c Chat) (string, error) {
	cwd, err := filepath.EvalSymlinks(c.Dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "projects", nonAlnum.ReplaceAllString(cwd, "-"), c.Session+".jsonl"), nil
}

// restore puts the logged transcript back when Claude Code no longer has the
// session, such as on a fresh machine. Secrets stay redacted and images become
// placeholders, so the agent sees a slightly lossy history. A session in
// another Claude folder, from before the chat's sandbox changed, is copied.
func (cl *Claude) restore(c Chat) error {
	sb, err := cl.host.Sandbox(c.ID)
	if err != nil {
		return err
	}
	home := sb.ClaudeHome()
	path, err := transcriptPath(home, c)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if claudeTranscript(cl.host.ClaudeHomes(), c.Session) != "" {
		return cl.placeTranscript(home, c)
	}
	data, err := os.ReadFile(filepath.Join(c.Logs, "claude.jsonl"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// turnDelta is what happened between two readings of a cumulative counter.
func turnDelta(prev, now Turn) Turn {
	// A lower reading means the counter started over.
	if now.Cost < prev.Cost || now.Input < prev.Input || now.Output < prev.Output ||
		now.CacheRead < prev.CacheRead || now.CacheWrite < prev.CacheWrite {
		prev = Turn{}
	}
	return Turn{Cost: now.Cost - prev.Cost, Input: now.Input - prev.Input, Output: now.Output - prev.Output,
		CacheRead: now.CacheRead - prev.CacheRead, CacheWrite: now.CacheWrite - prev.CacheWrite}
}

// claudeTurns works out one turn from Claude Code's per-model counters.
func claudeTurns(prev, now map[string]Turn, billing string) []Turn {
	var out []Turn
	for _, model := range slices.Sorted(maps.Keys(now)) {
		d := turnDelta(prev[model], now[model])
		if d == (Turn{}) {
			continue
		}
		d.Model, d.Billing = model, billing
		out = append(out, d)
	}
	return out
}

// claudePhase is what a stream event says the model has started producing.
func claudePhase(event, block, name string) (Phase, bool) {
	switch {
	case event != "content_block_start":
		return Phase{}, false
	case block == "thinking" || block == "redacted_thinking":
		return Phase{Kind: PhaseThinking}, true
	case block == "text":
		return Phase{Kind: PhaseWriting}, true
	case strings.HasSuffix(block, "tool_use"):
		return Phase{Kind: PhaseCalling, Tool: name}, true
	}
	return Phase{}, false
}

// claudeRateLimit is the rate_limit_info of a rate_limit_event.
type claudeRateLimit struct {
	Status         string `json:"status"`
	UnifiedWindows map[string]struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    int64   `json:"resetsAt"`
	} `json:"unifiedWindows"`
}

func (l claudeRateLimit) quota() Quota {
	q := Quota{Status: l.Status}
	for _, name := range slices.Sorted(maps.Keys(l.UnifiedWindows)) {
		w := l.UnifiedWindows[name]
		q.Windows = append(q.Windows, QuotaWindow{Name: name, Used: w.Utilization, Resets: w.ResetsAt * 1000})
	}
	return q
}

func (cl *Claude) DefaultEffort(model, directory string) (string, error) {
	return "", nil
}

// Text runs a one-off prompt with no tools, settings or saved session,
// outside any repo, on the person's Claude Code sign-in. That is a subscription
// unless an API key is set, the same as for chats.
func (*Claude) Text(ctx context.Context, model, system, prompt string) (string, Turn, error) {
	out, runErr := textCommand(ctx, "claude", prompt, "-p", "--model", model, "--no-session-persistence",
		"--tools", "", "--setting-sources", "", "--strict-mcp-config", "--output-format", "stream-json", "--verbose", "--system-prompt", system)
	// A failed run, such as an expired login, still reports why in its result.
	if runErr != nil && len(out) == 0 {
		return "", Turn{}, runErr
	}
	type response struct {
		Type      string `json:"type"`
		Subtype   string
		APIKey    string          `json:"apiKeySource"`
		RateLimit claudeRateLimit `json:"rate_limit_info"`
		Result    string          `json:"result"`
		IsError   bool            `json:"is_error"`
		Cost      float64         `json:"total_cost_usd"`
		Usage     struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	billing := BillingSubscription
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		billing = BillingAPI
	}
	var res response
	var reading *Quota
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var event response
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			if runErr != nil {
				return "", Turn{}, runErr
			}
			return "", Turn{}, fmt.Errorf("claude: %w", err)
		}
		switch event.Type {
		case "system":
			if event.Subtype == "init" && event.APIKey != "" && event.APIKey != "none" {
				billing = BillingAPI
			}
		case "rate_limit_event":
			q := event.RateLimit.quota()
			reading = &q
		case "result":
			res = event
		}
	}
	if runErr != nil && !res.IsError {
		return "", Turn{}, runErr
	}
	if res.Type == "" {
		return "", Turn{}, errors.New("Claude text request missing result")
	}
	t := Turn{QuotaReading: reading, Billing: billing, Cost: res.Cost, Input: res.Usage.Input, Output: res.Usage.Output, CacheRead: res.Usage.CacheRead, CacheWrite: res.Usage.CacheWrite}
	if res.IsError {
		return "", t, fmt.Errorf("claude: %s", tail(res.Result, msgTail))
	}
	return res.Result, t, nil
}
