package agent

// Codex uses one app-server per chat. On this machine, credentials and native
// threads remain in the person's Codex home and exo only supplies
// process-local configuration. In a container, the chat has its own Codex home
// and signs in with access tokens only (see codex_auth.go).
import (
	"bufio"
	"bytes"
	"context"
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

	"exocortex/internal/pricing"
)

type Codex struct {
	host        Host
	mu          sync.Mutex
	procs       map[string]*codexProc
	catalogMu   sync.Mutex
	models      []codexModel
	modelsUntil time.Time
	priceOnce   sync.Once
	prices      *pricing.Catalog
}
type codexRPC struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Message string
	} `json:"error,omitempty"`
}
type codexModel struct {
	Model   string `json:"model"`
	Default string `json:"defaultReasoningEffort"`
	Efforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}
type codexApproval struct {
	id          json.RawMessage
	method      string
	permissions json.RawMessage
	question    string
	denyOnly    bool
	deny        string
}
type codexProc struct {
	owner                  *Codex
	id                     string
	chat                   Chat
	cmd                    *exec.Cmd
	stdin                  io.WriteCloser
	mu                     sync.Mutex
	sendMu                 sync.Mutex
	writeMu                sync.Mutex
	next                   int
	calls                  map[string]chan codexRPC
	done                   chan struct{}
	once                   sync.Once
	session, turn, billing string
	approvalPrefix         string
	active                 bool
	idle                   *time.Timer
	msg                    Msg
	texts                  map[string]string
	order                  []string
	phase                  string // last reported, so deltas don't repeat it
	pending                map[string]codexApproval
	catalog                []codexModel
	totals, before         Turn
	baseline               bool
	cleanup                func()
	// contained means the app-server runs in the chat's container, where
	// the container is the only boundary. access is the token it was given.
	contained bool
	access    string
}

const codexTimeout = 30 * time.Second

func (p *codexProc) write(v any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.stdin).Encode(v)
}
func (p *codexProc) call(method string, params any, out any) error {
	p.mu.Lock()
	p.next++
	id := fmt.Sprint(p.next)
	ch := make(chan codexRPC, 1)
	p.calls[id] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.calls, id); p.mu.Unlock() }()
	if err := p.write(map[string]any{"id": p.nextID(id), "method": method, "params": params}); err != nil {
		return err
	}
	timer := time.NewTimer(codexTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("Codex %s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-p.done:
		return errors.New("Codex app-server exited; retry to resume the saved thread")
	case <-timer.C:
		p.close()
		return fmt.Errorf("Codex %s timed out", method)
	}
}
func (*codexProc) nextID(id string) json.RawMessage { return json.RawMessage(id) }

// procRun is where an agent process runs: a chat's sandbox, or this machine
// for catalogs and the person's own login.
type procRun interface {
	Start() error
	Command(dir string, env []string, args ...string) (*exec.Cmd, error)
	Contained() bool
}

type hostRun struct{}

func (hostRun) Start() error    { return nil }
func (hostRun) Contained() bool { return false }
func (hostRun) Command(dir string, env []string, args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, append(Env(), env...)
	return cmd, nil
}

// launch starts an app-server for a chat in its sandbox, or with no chat ID,
// on this machine.
func (cx *Codex) launch(c Chat) (*codexProc, error) {
	var run procRun = hostRun{}
	if c.ID != "" {
		sb, err := cx.host.Sandbox(c.ID)
		if err != nil {
			return nil, err
		}
		run = sb
	}
	if run.Contained() {
		if err := run.Start(); err != nil {
			return nil, err
		}
	} else if _, err := exec.LookPath("codex"); err != nil {
		return nil, errors.New("Codex binary not found: install Codex CLI and ensure codex is on exo's PATH, then run codex login")
	}
	p := &codexProc{owner: cx, id: c.ID, approvalPrefix: newUUID(), chat: c, calls: map[string]chan codexRPC{}, done: make(chan struct{}), pending: map[string]codexApproval{}, texts: map[string]string{}, contained: run.Contained()}
	args, env, cleanup, err := cx.processConfig(p, run)
	if err != nil {
		return nil, err
	}
	p.cleanup = cleanup
	cmd, err := run.Command(c.Dir, env, append([]string{"codex"}, args...)...)
	if err != nil {
		cleanup()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	p.stdin, err = cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	// Don't relay stderr: personal plugins may print credentials there.
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd = cmd
	if err = cmd.Start(); err != nil {
		cleanup()
		return nil, err
	}
	go p.read(stdout)
	if err = p.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "exo", "title": "exo", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}, nil); err == nil {
		err = p.write(map[string]any{"method": "initialized"})
	}
	if err != nil {
		p.close()
		return nil, fmt.Errorf("Codex app-server initialization failed; upgrade Codex CLI: %w", err)
	}
	if p.contained {
		if err = p.signIn(); err != nil {
			p.close()
			return nil, err
		}
	}

	var account struct {
		Account *struct {
			Type string `json:"type"`
		} `json:"account"`
	}
	if err = p.call("account/read", map[string]any{}, &account); err != nil {
		p.close()
		return nil, err
	}
	if account.Account == nil {
		p.close()
		return nil, errors.New("Codex is not signed in: run codex login in a terminal, then retry")
	}
	p.billing = BillingAPI
	if account.Account.Type == "chatgpt" {
		p.billing = BillingSubscription
	}
	cursor := ""
	for {
		var r struct {
			Data []codexModel `json:"data"`
			Next string       `json:"nextCursor"`
		}
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err = p.call("model/list", params, &r); err != nil {
			p.close()
			return nil, err
		}
		p.catalog = append(p.catalog, r.Data...)
		if r.Next == "" {
			break
		}
		cursor = r.Next
	}
	return p, nil
}
func (p *codexProc) read(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 65536), maxLine)
	for scanner.Scan() {
		var m codexRPC
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" {
			p.mu.Lock()
			ch := p.calls[string(m.ID)]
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
		detail := "Codex app-server exited; send again to resume"
		if err != nil {
			detail += " (" + err.Error() + ")"
		}
		p.owner.host.Event(p.id, Event{Kind: "end", Err: detail})
	}
}
func (p *codexProc) close() {
	p.once.Do(func() {
		close(p.done)
		_ = p.stdin.Close()
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		if p.cleanup != nil {
			p.cleanup()
		}
	})
}
func (cx *Codex) get(id string) *codexProc { cx.mu.Lock(); defer cx.mu.Unlock(); return cx.procs[id] }
func (cx *Codex) Send(c Chat, msgs []Msg, text string, images []Image) (string, error) {
	cx.mu.Lock()
	if cx.procs == nil {
		cx.procs = map[string]*codexProc{}
	}
	p := cx.procs[c.ID]
	if p != nil {
		select {
		case <-p.done:
			p = nil
		default:
		}
	}
	if p == nil {
		var err error
		p, err = cx.launch(c)
		if err != nil {
			cx.mu.Unlock()
			return "", err
		}
		cx.procs[c.ID] = p
	}
	cx.mu.Unlock()
	if c.SubscriptionOnly && p.billing != BillingSubscription {
		cx.Forget(c.ID)
		return "", ErrSubscriptionRequired
	}
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	p.mu.Lock()
	if p.active {
		p.mu.Unlock()
		return "", errors.New("Codex chat already has an active turn")
	}
	if p.idle != nil {
		p.idle.Stop()
	}
	p.chat = c
	p.mu.Unlock()
	if p.session == "" || c.Fork {
		prompt, err := cx.host.Prompt(c, c.Session, c.Session != "")
		if err != nil {
			return "", err
		}
		mode := "workspace-write"
		if p.contained {
			// The container is the boundary: Codex's own sandbox can't run in it.
			mode = "danger-full-access"
		}
		params := map[string]any{"model": c.Model, "cwd": c.Dir, "approvalPolicy": "on-request", "sandbox": mode, "developerInstructions": prompt}
		method := "thread/start"
		if c.Session != "" {
			method = "thread/resume"
			params["threadId"] = c.Session
			if c.Fork {
				method = "thread/fork"
			}
		}
		var r struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		err = p.call(method, params, &r)
		if err != nil && c.Session != "" && codexMissingThread(err) {
			delete(params, "threadId")
			// The replacement thread has no policy updates from the lost history.
			params["developerInstructions"], err = cx.host.Prompt(c, "", false)
			if err != nil {
				return "", err
			}
			err = p.call("thread/start", params, &r)
			notice := "Native thread unavailable. Restored saved conversation text; tool state, reasoning and images may be missing."
			text = TranscriptPreamble(msgs) + text + "\n[Recovery: " + notice + "]"
			cx.host.Event(c.ID, Event{Kind: "recovery", Notice: notice})
			c.Totals = nil
			c.Session = ""
		}
		if err != nil {
			return "", err
		}
		if r.Thread.ID == "" {
			return "", errors.New("Codex returned an empty thread ID")
		}
		p.mu.Lock()
		p.session = r.Thread.ID
		p.mu.Unlock()
		cx.host.Event(c.ID, Event{Kind: "session", Session: p.session})
		p.mu.Lock()
		p.totals = c.Totals["codex"]
		p.baseline = c.Session != "" && c.Totals == nil
		p.mu.Unlock()
	}
	effort := c.Effort
	if effort == "" {
		for _, m := range p.catalog {
			if m.Model == c.Model {
				effort = m.Default
				break
			}
		}
	}
	if effort == "" {
		return "", fmt.Errorf("Codex model %q has no default effort in model/list", c.Model)
	}
	input := []map[string]any{{"type": "text", "text": text, "text_elements": []any{}}}
	for _, img := range images {
		input = append(input, map[string]any{"type": "image", "url": "data:" + img.Mime + ";base64," + img.Data})
	}
	sandbox := codexPolicy(c, p.contained)
	p.mu.Lock()
	p.msg = Msg{Role: "assistant", Model: c.Model, Time: nowMs()}
	p.texts = map[string]string{}
	p.order = nil
	p.phase = PhaseWaiting
	p.before = p.totals
	p.active = true
	p.turn = ""
	p.mu.Unlock()
	var r struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := p.call("turn/start", map[string]any{"threadId": p.session, "model": c.Model, "effort": effort, "cwd": c.Dir, "approvalPolicy": "on-request", "approvalsReviewer": "user", "sandboxPolicy": sandbox, "input": input}, &r); err != nil {
		p.mu.Lock()
		p.active = false
		p.mu.Unlock()
		p.close()
		return "", err
	}
	p.mu.Lock()
	if p.active && p.turn == "" {
		p.turn = r.Turn.ID
	}
	p.mu.Unlock()
	return p.session, nil
}
func (cx *Codex) Forget(id string) {
	cx.mu.Lock()
	p := cx.procs[id]
	delete(cx.procs, id)
	cx.mu.Unlock()
	if p != nil {
		p.close()
	}
}
func (cx *Codex) Stop(c Chat) error {
	p := cx.get(c.ID)
	if p == nil {
		return nil
	}
	p.mu.Lock()
	turn := p.turn
	p.clearAsks()
	p.mu.Unlock()
	return p.call("turn/interrupt", map[string]string{"threadId": p.session, "turnId": turn}, nil)
}
func (cx *Codex) Raw(c Chat) (string, []byte, error) {
	p := cx.get(c.ID)
	if p != nil {
		select {
		case <-p.done:
			p = nil
		default:
		}
	}
	temporary := false
	if p == nil {
		// A contained chat's container may be gone, but its threads are on disk.
		if sb, err := cx.host.Sandbox(c.ID); err == nil && sb.CodexHome() != "" {
			data, err := codexRollout(sb.CodexHome(), c.Session)
			return "codex-rollout.jsonl", data, err
		}
		var err error
		rawChat := c
		if _, statErr := os.Stat(rawChat.Dir); statErr != nil {
			rawChat.Dir = os.TempDir()
		}
		p, err = cx.launch(rawChat)
		if err != nil {
			return "", nil, err
		}
		temporary = true
	}
	if temporary {
		defer p.close()
	}
	var raw json.RawMessage
	err := p.call("thread/read", map[string]any{"threadId": c.Session, "includeTurns": true}, &raw)
	return "codex.jsonl", append(raw, '\n'), err
}
func (cx *Codex) catalog() ([]codexModel, error) {
	// The effort control asks for levels and a default separately; creation
	// validates the chosen level again. Share discovery rather than starting
	// another app-server for each question. Failed discovery is never cached.
	cx.catalogMu.Lock()
	defer cx.catalogMu.Unlock()
	if time.Now().Before(cx.modelsUntil) {
		return cx.models, nil
	}
	p, err := cx.launch(Chat{Dir: os.TempDir()})
	if err != nil {
		return nil, err
	}
	defer p.close()
	cx.models = p.catalog
	cx.modelsUntil = time.Now().Add(5 * time.Minute)
	return cx.models, nil
}

// ReadQuota refreshes an idle account without starting a model turn.
func (cx *Codex) ReadQuota() (Quota, error) {
	p, err := cx.launch(Chat{Dir: os.TempDir()})
	if err != nil {
		return Quota{}, err
	}
	defer p.close()
	if p.billing != BillingSubscription {
		return Quota{}, ErrSubscriptionRequired
	}
	var raw json.RawMessage
	if err = p.call("account/rateLimits/read", map[string]any{}, &raw); err != nil {
		return Quota{}, err
	}
	q := codexQuota(raw)
	if len(q.Windows) == 0 {
		return Quota{}, errors.New("Codex returned no quota windows")
	}
	return q, nil
}

func (cx *Codex) Models() ([]string, error) {
	ms, err := cx.catalog()
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Model)
	}
	return out, err
}
func (cx *Codex) Efforts(model, dir string) ([]string, error) {
	ms, err := cx.catalog()
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.Model == model {
			out := []string{}
			for _, e := range m.Efforts {
				out = append(out, e.Effort)
			}
			return out, nil
		}
	}
	return nil, fmt.Errorf("Codex model %s is unavailable", model)
}
func (p *codexProc) clearAsks() {
	for id := range p.pending {
		p.owner.host.Event(p.id, Event{Kind: "ask_done", AskID: id})
	}
	p.pending = map[string]codexApproval{}
}
func (cx *Codex) Answer(c Chat, id string, a Answer) error {
	p := cx.get(c.ID)
	if p == nil {
		return errors.New("Codex approval expired")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.pending[id]
	if !ok {
		return errors.New("Codex approval expired")
	}
	if !a.Valid() || q.denyOnly && a.Decision == "allow" {
		return errors.New("invalid approval decision")
	}
	if err := p.write(map[string]any{"id": q.id, "result": q.response(a.Decision != "deny")}); err != nil {
		return err
	}
	delete(p.pending, id)
	cx.host.Event(c.ID, Event{Kind: "ask_done", AskID: id, Decision: a.Decision})
	return nil
}

func (p *codexProc) handle(m codexRPC) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var v struct {
		ThreadID string          `json:"threadId"`
		ItemID   string          `json:"itemId"`
		Delta    string          `json:"delta"`
		Item     json.RawMessage `json:"item"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string          `json:"message"`
				Code    json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
		TokenUsage struct {
			Total codexUsage `json:"total"`
			Last  codexUsage `json:"last"`
		} `json:"tokenUsage"`
	}
	_ = json.Unmarshal(m.Params, &v)
	if m.Method == "account/chatgptAuthTokens/refresh" {
		// Refreshing can start an app-server here, so not under p.mu.
		go p.refreshAuth(m.ID)
		return
	}
	if len(m.ID) > 0 {
		p.request(m)
		return
	}
	if v.ThreadID != "" && v.ThreadID != p.session {
		return
	}
	switch m.Method {
	case "turn/started":
		p.turn = v.Turn.ID
	case "item/agentMessage/delta":
		if _, ok := p.texts[v.ItemID]; !ok {
			p.order = append(p.order, v.ItemID)
		}
		p.texts[v.ItemID] += v.Delta
		p.update()
		p.report(PhaseWriting)
	case "item/started", "item/completed":
		p.item(v.Item, m.Method == "item/completed")
		p.update()
		p.itemPhase(v.Item, m.Method == "item/completed")
	case "item/commandExecution/outputDelta":
		for i := range p.msg.Tools {
			if p.msg.Tools[i].ID == v.ItemID {
				p.msg.Tools[i].Output = tail(p.msg.Tools[i].Output+v.Delta, toolTail)
			}
		}
		p.update()
	case "thread/tokenUsage/updated":
		p.usage(v.TokenUsage.Total, v.TokenUsage.Last)
	case "account/rateLimits/updated":
		p.rateLimits(m.Params)
	case "serverRequest/resolved":
		var r struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		_ = json.Unmarshal(m.Params, &r)
		id := p.askID(r.RequestID)
		delete(p.pending, id)
		p.owner.host.Event(p.id, Event{Kind: "ask_done", AskID: id})
	case "turn/completed":
		if !p.active {
			return
		}
		p.active = false
		p.clearAsks()
		e := Event{Kind: "end", Stopped: v.Turn.Status == "interrupted", Totals: map[string]Turn{"codex": p.totals}}
		if v.Turn.Error != nil {
			e.Err = v.Turn.Error.Message
			switch string(v.Turn.Error.Code) {
			case `"unauthorized"`:
				e.Err += "; run codex login and retry"
			case `"usageLimitExceeded"`, `"rateLimitExceeded"`:
				p.owner.host.SetQuota(p.id, Quota{Status: "rejected"})
			}
		}
		if v.Turn.Status == "failed" && e.Err == "" {
			e.Err = "Codex turn failed"
		}
		t := codexDelta(p.totals, p.before)
		t.Model = p.chat.Model
		t.Billing = p.billing
		t = p.owner.price(t)
		e.Turns = []Turn{t}
		p.owner.host.Event(p.id, e)
		minutes := p.owner.host.Settings("codex").IdleMinutes
		if minutes > 0 {
			p.idle = time.AfterFunc(time.Duration(minutes)*time.Minute, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if !p.active {
					p.close()
				}
			})
		}
	}
}
func (p *codexProc) update() {
	text := []string{}
	for _, id := range p.order {
		text = append(text, p.texts[id])
	}
	p.msg.Text = strings.Join(text, "\n\n")
	m := p.msg
	m.Tools = append([]Tool(nil), m.Tools...)
	p.owner.host.Event(p.id, Event{Kind: "update", Msg: &m})
}

// itemPhase reports what an item starting or ending says the model is doing.
// Tools show as running on the message, and anything that ends leaves the
// model working on what comes next.
func (p *codexProc) itemPhase(raw json.RawMessage, done bool) {
	var i struct{ Type string }
	_ = json.Unmarshal(raw, &i)
	switch {
	case done:
		p.report(PhaseWaiting)
	case i.Type == "reasoning":
		p.report(PhaseThinking)
	case i.Type == "agentMessage":
		p.report(PhaseWriting)
	}
}

// report sends a phase unless it was the last one sent.
func (p *codexProc) report(kind string) {
	if p.phase == kind {
		return
	}
	p.phase = kind
	p.owner.host.Event(p.id, Event{Kind: "phase", Phase: Phase{Kind: kind}})
}

func (p *codexProc) item(raw json.RawMessage, done bool) {
	var i struct {
		ID, Type, Text, Command, Server, Tool, Status, AggregatedOutput, Cwd, Query, Path string
		Arguments                                                                         json.RawMessage
		Result                                                                            json.RawMessage
		Action                                                                            json.RawMessage
		Changes                                                                           json.RawMessage
		StartedAtMs                                                                       int64           `json:"startedAtMs"`
		CompletedAtMs                                                                     int64           `json:"completedAtMs"`
		Error                                                                             json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(raw, &i)
	if i.Type == "agentMessage" {
		if _, ok := p.texts[i.ID]; !ok {
			p.order = append(p.order, i.ID)
			p.texts[i.ID] = ""
		}
		if i.Text != "" {
			p.texts[i.ID] = i.Text
		}
		return
	}
	name := ""
	input := ""
	var args json.RawMessage
	output := i.AggregatedOutput
	switch i.Type {
	case "commandExecution":
		name = "Bash"
		input = i.Command
		args, _ = json.Marshal(map[string]string{"command": i.Command})
	case "fileChange":
		name = "Edit"
		input = string(i.Changes)
		args = i.Changes
	case "mcpToolCall":
		name = "mcp__" + i.Server + "__" + i.Tool
		input = p.owner.host.ToolInput(name, i.Arguments)
		args = i.Arguments
		var result struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(i.Result, &result)
		output = toolText(result.Content)
		if len(i.Error) > 0 && string(i.Error) != "null" {
			output = string(i.Error)
		}
	case "dynamicToolCall":
		name, input, args = i.Tool, p.owner.host.ToolInput(i.Tool, i.Arguments), i.Arguments
	case "webSearch":
		name, input = "WebSearch", i.Query
		args, _ = json.Marshal(map[string]any{"query": i.Query, "action": i.Action})
	case "imageView":
		name, input = "ImageView", i.Path
		args, _ = json.Marshal(map[string]string{"path": i.Path})
	case "imageGeneration", "collabAgentToolCall", "sleep":
		name = i.Type
	default:
		return
	}
	idx := -1
	for n, t := range p.msg.Tools {
		if t.ID == i.ID {
			idx = n
			break
		}
	}
	if idx < 0 {
		p.msg.Tools = append(p.msg.Tools, Tool{ID: i.ID, Name: name, Start: nowMs()})
		idx = len(p.msg.Tools) - 1
	}
	t := &p.msg.Tools[idx]
	t.Input, t.Arguments, t.Cwd = input, string(args), i.Cwd
	if i.StartedAtMs > 0 {
		t.Start = i.StartedAtMs
	}
	if output != "" {
		t.Output = tail(output, toolTail)
	}
	t.Error = i.Status == "failed"
	if done {
		t.End = nowMs()
		if i.CompletedAtMs > 0 {
			t.End = i.CompletedAtMs
		}
	}
}
func (p *codexProc) request(m codexRPC) {
	tool := ""
	switch m.Method {
	case "item/commandExecution/requestApproval":
		tool = "Bash"
	case "item/fileChange/requestApproval":
		tool = "Edit"
	case "item/permissions/requestApproval":
		tool = "Permissions"
	case "item/tool/requestUserInput", "mcpServer/elicitation/request":
		if p.requestMCP(m) {
			return
		}
		fallthrough
	default:
		_ = p.write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "Unsupported approval or input request " + m.Method + "; denied by exo"}})
		return
	}
	id := p.askID(m.ID)
	var item struct {
		ItemID    string            `json:"itemId"`
		Cwd       string            `json:"cwd"`
		Reason    string            `json:"reason"`
		Available []json.RawMessage `json:"availableDecisions"`
		Payload   struct {
			Command     string          `json:"command,omitempty"`
			Permissions json.RawMessage `json:"permissions,omitempty"`
			Additional  json.RawMessage `json:"additionalPermissions,omitempty"`
			Network     json.RawMessage `json:"networkApprovalContext,omitempty"`
			GrantRoot   string          `json:"grantRoot,omitempty"`
		}
	}
	_ = json.Unmarshal(m.Params, &item)
	_ = json.Unmarshal(m.Params, &item.Payload)
	args, _ := json.Marshal(item.Payload)
	q := NewAsk(id, tool, args)
	q.CallID, q.Cwd, q.Detail = item.ItemID, item.Cwd, item.Reason
	native := codexApproval{id: m.ID, method: m.Method, permissions: item.Payload.Permissions}
	if len(item.Available) != 0 {
		native.denyOnly = true
		native.deny = "cancel"
		for _, decision := range item.Available {
			switch string(decision) {
			case `"accept"`:
				native.denyOnly = false
			case `"decline"`:
				native.deny = "decline"
			}
		}
		q.DenyOnly = native.denyOnly
	}
	p.pending[id] = native
	p.owner.host.Event(p.id, Event{Kind: "ask", Ask: &q})
}

type codexUsage struct {
	Input  int64 `json:"inputTokens"`
	Cached int64 `json:"cachedInputTokens"`
	Output int64 `json:"outputTokens"`
}

func (p *codexProc) usage(total, last codexUsage) {
	t := Turn{Input: max(0, total.Input-total.Cached), CacheRead: total.Cached, Output: total.Output}
	if p.baseline {
		p.before = Turn{Input: max(0, t.Input-max(0, last.Input-last.Cached)), CacheRead: max(0, t.CacheRead-last.Cached), Output: max(0, t.Output-last.Output)}
		p.baseline = false
	}
	p.totals = Turn{Input: max(t.Input, p.totals.Input), CacheRead: max(t.CacheRead, p.totals.CacheRead), Output: max(t.Output, p.totals.Output)}
}
func codexDelta(a, b Turn) Turn {
	return Turn{Input: max(0, a.Input-b.Input), Output: max(0, a.Output-b.Output), CacheRead: max(0, a.CacheRead-b.CacheRead)}
}
func (p *codexProc) rateLimits(raw json.RawMessage) {
	if p.id == "" {
		return
	}
	p.owner.host.SetQuota(p.id, codexQuota(raw))
}

func codexQuota(raw json.RawMessage) Quota {
	var r struct {
		RateLimits struct {
			Primary, Secondary *struct {
				Used    float64 `json:"usedPercent"`
				Minutes int     `json:"windowDurationMins"`
				Reset   int64   `json:"resetsAt"`
			} `json:",inline"`
		} `json:"rateLimits"`
	}
	_ = json.Unmarshal(raw, &r)
	q := Quota{Status: "allowed"}
	for _, w := range []*struct {
		Used    float64 `json:"usedPercent"`
		Minutes int     `json:"windowDurationMins"`
		Reset   int64   `json:"resetsAt"`
	}{r.RateLimits.Primary, r.RateLimits.Secondary} {
		if w != nil {
			q.Windows = append(q.Windows, QuotaWindow{Name: fmt.Sprintf("%dm", w.Minutes), Used: w.Used / 100, Resets: w.Reset * 1000})
		}
	}
	return q
}

// price values a turn at public standard-tier API rates, since the app-server
// reports tokens only. The catalog knows exact model IDs; other models and
// account-specific pricing stay explicitly unknown. Without an exo home there
// is nowhere to cache a download, so the catalog stays at its snapshot.
func (cx *Codex) price(t Turn) Turn {
	cx.priceOnce.Do(func() {
		if cx.prices != nil {
			return
		}
		path, fetch := "", pricing.Fetch(nil)
		if home := cx.host.Settings("codex").Home; home != "" {
			path, fetch = filepath.Join(home, "codex", "prices.json"), pricing.Download
		}
		cx.prices = pricing.Open(path, fetch)
	})
	r, ok := cx.prices.Lookup(t.Model)
	t.CostUnknown = !ok
	if ok {
		t.Cost = r.Cost(t.Input, t.CacheRead, t.Output, t.CacheWrite)
	}
	return t
}

func codexMissingThread(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not found") || strings.Contains(s, "no rollout found") || strings.Contains(s, "does not exist")
}

// UI approval IDs are process-scoped: app-server request numbers restart at
// zero, so a delayed answer from an earlier process must not approve a new one.
func (p *codexProc) askID(raw json.RawMessage) string {
	if p.approvalPrefix == "" {
		return string(raw)
	}
	return p.approvalPrefix + ":" + string(raw)
}

func (cx *Codex) DefaultEffort(model, directory string) (string, error) {
	ms, err := cx.catalog()
	if err != nil {
		return "", err
	}
	for _, m := range ms {
		if m.Model == model {
			return m.Default, nil
		}
	}
	return "", fmt.Errorf("Codex model %s is unavailable", model)
}

func (cx *Codex) Text(ctx context.Context, model, system, prompt string) (string, Turn, error) {
	// Keep native authentication, including OS keyring storage, with the CLI.
	status := textProcess(ctx, "codex", "login", "status")
	status.Dir = os.TempDir()
	auth, err := status.CombinedOutput()
	if ctx.Err() != nil {
		return "", Turn{}, ctx.Err()
	}
	if err != nil {
		return "", Turn{}, errors.New("Codex is not signed in: run codex login")
	}
	billing := BillingAPI
	if strings.Contains(string(auth), "ChatGPT") {
		billing = BillingSubscription
	}
	instructions, _ := json.Marshal(system)
	out, err := textCommand(ctx, "codex", prompt, "exec", "--model", model, "--json", "--ephemeral",
		"--ignore-user-config", "--skip-git-repo-check", "--sandbox", "read-only",
		"-c", "approval_policy=\"never\"", "-c", "project_doc_max_bytes=0", "-c", "web_search=\"disabled\"",
		"-c", "features.shell_tool=false", "-c", "features.multi_agent=false", "-c", "features.apps=false",
		"-c", "features.skills=false", "-c", "features.code_mode=false", "-c", "features.js_repl=false",
		"-c", "features.browser_use=false", "-c", "features.computer_use=false",
		"-c", "developer_instructions="+string(instructions), "-")
	if err != nil {
		return "", Turn{}, err
	}
	turn := Turn{Model: model, Billing: billing}
	text, complete := "", false
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var event struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage struct {
				Input  int64 `json:"input_tokens"`
				Cached int64 `json:"cached_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "", Turn{}, err
		}
		switch event.Type {
		case "item.started", "item.completed":
			switch event.Item.Type {
			case "agent_message":
				if event.Type == "item.completed" {
					text = event.Item.Text
				}
			case "reasoning":
			default:
				return "", Turn{}, errors.New("Codex text request attempted to use a tool")
			}
		case "turn.completed":
			complete = true
			turn.Input, turn.CacheRead, turn.Output = max(0, event.Usage.Input-event.Usage.Cached), event.Usage.Cached, event.Usage.Output
		case "turn.failed", "error":
			return "", Turn{}, fmt.Errorf("Codex text request: %s", tail(event.Error.Message+event.Message, msgTail))
		}
	}
	if !complete {
		return "", Turn{}, errors.New("Codex text request ended without a completed turn")
	}
	return text, cx.price(turn), nil
}
