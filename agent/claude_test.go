package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaudeAllow(t *testing.T) {
	if got := claudeAllow([]string{"git status", "go"}); !slices.Equal(got, []string{"Bash(git status:*)", "Bash(go:*)"}) {
		t.Fatalf("got %v", got)
	}
}

func TestClaudeToolsAreTimed(t *testing.T) {
	c := &Chat{ID: "c"}
	cl, _ := claudeHost()
	p := &claudeProc{pending: map[string]json.RawMessage{}}
	before := nowMs()
	cl.line(*c, p, []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`))
	if tool := p.msg.Tools[0]; tool.Start < before || tool.End != 0 {
		t.Fatalf("after tool_use %+v", tool)
	}
	cl.line(*c, p, []byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`))
	if tool := p.msg.Tools[0]; tool.End < tool.Start {
		t.Fatalf("after tool_result %+v", tool)
	}
}

func TestClaudeReportsWhatTheModelIsProducing(t *testing.T) {
	c := Chat{ID: "c"}
	cl, h := claudeHost()
	p := &claudeProc{pending: map[string]json.RawMessage{}}
	for _, l := range []string{
		`{"type":"stream_event","event":{"type":"message_start"}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use","name":"Edit"}}}`,
		`{"type":"stream_event","parent_tool_use_id":"t0","event":{"type":"content_block_start","content_block":{"type":"text"}}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Edit","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
	} {
		cl.line(c, p, []byte(l))
	}
	if got, want := h.phases(), []string{"thinking", "writing", "calling Edit", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("phases %q, want %q", got, want)
	}
}

func TestClaudeEfforts(t *testing.T) {
	for _, family := range []string{"OPUS", "SONNET", "HAIKU", "FABLE"} {
		t.Setenv("ANTHROPIC_DEFAULT_"+family+"_MODEL", "")
	}
	cl := &Claude{}
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"opus", []string{"low", "medium", "high", "xhigh", "max"}},
		{"sonnet[1m]", []string{"low", "medium", "high", "xhigh", "max"}},
		{"haiku", []string{"low", "medium", "high", "xhigh", "max"}},
		{"best", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-opus-4-6", []string{"low", "medium", "high", "max"}},
		{"anthropic.claude-sonnet-4-6-v1:0", []string{"low", "medium", "high", "max"}},
		{"claude-opus-4-7[1m]", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-haiku-5-5", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-fable-5-1", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-sonnet-4-5-20250929", []string{}},
		{"claude-haiku-4-5", []string{}},
		{"claude-opus-4-60", []string{}},
		{"custom-deployment", []string{}},
	} {
		got, err := cl.Efforts(tc.model, "")
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, %v; want %v", tc.model, got, err, tc.want)
		}
	}
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "claude-sonnet-4-5")
	if got, _ := cl.Efforts("opusplan", ""); len(got) != 0 {
		t.Fatalf("opusplan should only offer levels both models support: %v", got)
	}
}

func TestClaudeEffortEnv(t *testing.T) {
	env := []string{"PATH=/bin", "CLAUDE_CODE_EFFORT_LEVEL=low", "OTHER=1"}
	if got := claudeEffortEnv(env, ""); !reflect.DeepEqual(got, env) {
		t.Fatal("Default changed inherited settings")
	}
	if got := claudeEffortEnv(env, "high"); !reflect.DeepEqual(got, []string{"PATH=/bin", "OTHER=1", "CLAUDE_CODE_EFFORT_LEVEL=high"}) {
		t.Fatalf("explicit effort did not replace the inherited value: %v", got)
	}
	if env[1] != "CLAUDE_CODE_EFFORT_LEVEL=low" {
		t.Fatal("changed input environment")
	}
}

func TestClaudeEffortChangeResumesSession(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXO_HOME", root)
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ncat >/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cl, h := claudeHost()
	h.settings.IdleMinutes = 30
	c := Chat{ID: "c", Model: "opus", Worktree: root, Dir: root, Effort: "low"}
	defer func() {
		cl.mu.Lock()
		p := cl.procs[c.ID]
		cl.mu.Unlock()
		cl.Forget(c.ID)
		if p != nil {
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
				t.Fatal("fake Claude did not exit")
			}
		}
	}()
	session, err := cl.Send(c, nil, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	first := cl.procs[c.ID]
	// Simulate a completed turn, without sending any real model requests.
	first.mu.Lock()
	first.ending = true
	first.mu.Unlock()
	c.Session, c.Effort = session, "high"
	got, err := cl.Send(c, nil, "next", nil)
	if err != nil {
		t.Fatal(err)
	}
	second := cl.procs[c.ID]
	if got != session || first == second || second.effort != "high" || !slices.Contains(second.cmd.Env, "CLAUDE_CODE_EFFORT_LEVEL=high") {
		t.Fatal("effort change did not relaunch the same session with the new override")
	}
	if !slices.Contains(second.cmd.Args, "--resume") || !slices.Contains(second.cmd.Args, session) {
		t.Fatal("effort change dropped the session history")
	}
	select {
	case <-first.done:
	default:
		t.Fatal("old process was not allowed to flush before resume")
	}
	second.mu.Lock()
	second.ending = true
	second.mu.Unlock()
	c.Effort = ""
	if _, err := cl.Send(c, nil, "default", nil); err != nil {
		t.Fatal(err)
	}
	if cl.procs[c.ID].effort != "" {
		t.Fatal("clearing effort kept the old override")
	}
}

func TestClaudeCrashReport(t *testing.T) {
	report := "Bun v1.3.0 (Linux arm64)\nMemory: 512 MB | Machine: 3.78 GB\n" +
		"panic(main thread): abort() called\n" + strings.Repeat("    at crash_frame (runtime:123)\n", 40) +
		"oh no: Bun has crashed. This indicates a bug in Bun, not your code."
	for _, tc := range []struct {
		name, output, want string
	}{
		{"banner after startup diagnostics", strings.Repeat("startup warning\n", 200) + report,
			"exit status 134\n" + strings.Repeat("startup warning\n", 200) + report},
		{"long line before crash", strings.Repeat("x", 128<<10) + "\n" + report,
			"exit status 134\n[earlier stderr omitted]\n" + strings.Repeat("x", (64<<10)-1-len(report)) + "\n" + report},
		{"no diagnostics", "", "exit status 134"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, data := range map[string]string{
				// Close stdout first to exercise stderr draining after its EOF.
				"claude":    "#!/bin/sh\nexec 1>&-\ncat crash.txt >&2\nexit 134\n",
				"crash.txt": tc.output,
			} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			cl, h := claudeHost()
			p, err := cl.start(Chat{ID: "crash", Model: "opus", Dir: root, Worktree: root}, "session", false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.cmd.Process.Kill() })
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
				t.Fatal("fake Claude did not exit; stderr may not have been drained")
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.events) != 1 || h.events[0].Kind != "end" {
				t.Fatalf("expected one failure event, got %+v", h.events)
			}
			if got := h.events[0].Err; got != tc.want {
				t.Fatalf("crash report differs: got %d bytes, want %d; includes banner: %t; includes final line: %t",
					len(got), len(tc.want), strings.Contains(got, "Bun v1.3.0"), strings.HasSuffix(got, report))
			}
		})
	}
}

func TestClaudeTurnsTakesTheDifference(t *testing.T) {
	prev := map[string]Turn{"opus": {Cost: 1, Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40}}
	now := map[string]Turn{
		"opus":  {Cost: 1.5, Input: 12, Output: 25, CacheRead: 60, CacheWrite: 40},
		"haiku": {Cost: 0.25, Input: 1, Output: 2},
	}
	got := claudeTurns(prev, now, BillingSubscription)
	want := []Turn{
		{Model: "haiku", Billing: BillingSubscription, Cost: 0.25, Input: 1, Output: 2},
		{Model: "opus", Billing: BillingSubscription, Cost: 0.5, Input: 2, Output: 5, CacheRead: 30},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeTurnsSkipsModelsThatDidNothing(t *testing.T) {
	same := map[string]Turn{"opus": {Cost: 1, Output: 5}}
	if got := claudeTurns(same, same, BillingAPI); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeTurnsHandlesARestartedCounter(t *testing.T) {
	prev := map[string]Turn{"opus": {Cost: 5, Output: 100}}
	now := map[string]Turn{"opus": {Cost: 0.5, Output: 10}}
	got := claudeTurns(prev, now, BillingAPI)
	if len(got) != 1 || got[0].Cost != 0.5 || got[0].Output != 10 {
		t.Fatalf("got %+v", got)
	}
}

// result is shaped like Claude Code 2.1.302's: modelUsage is cumulative and
// usage is this turn's.
func result(cost float64, output int) []byte {
	return fmt.Appendf(nil, `{"type":"result","total_cost_usd":%g,"usage":{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":7,"cache_creation_input_tokens":0},
		"modelUsage":{"claude-haiku-5-5":{"inputTokens":2,"outputTokens":%d,"cacheReadInputTokens":7,"cacheCreationInputTokens":0,"costUSD":%g}}}`, cost, output, cost)
}

func claudeHost() (*Claude, *fakeHost) {
	h := &fakeHost{}
	return &Claude{host: h, procs: map[string]*claudeProc{}}, h
}

func TestClaudeResumeDoesNotCountTheSessionTwice(t *testing.T) {
	c := Chat{ID: "c"}
	cl, h := claudeHost()
	first := &claudeProc{pending: map[string]json.RawMessage{}}
	cl.line(c, first, []byte(`{"type":"system","subtype":"init","apiKeySource":"none"}`))
	cl.line(c, first, result(0.5, 10))
	cl.line(c, first, result(0.75, 20))
	// A new process, whose counters carry on from where the last one stopped.
	resumed := &claudeProc{pending: map[string]json.RawMessage{}, totals: first.totals}
	cl.line(c, resumed, []byte(`{"type":"system","subtype":"init","apiKeySource":"none"}`))
	cl.line(c, resumed, result(1, 30))
	turns := h.turns()
	if n := len(turns); n != 3 {
		t.Fatalf("%d turns", n)
	}
	cost := 0.0
	for _, t := range turns {
		cost += t.Cost
	}
	if cost != 1 || turns[2].Billing != BillingSubscription {
		t.Fatalf("cost %v, billing %q", cost, turns[2].Billing)
	}
	if got := turns[2]; got.Cost != 0.25 || got.Output != 10 || got.Model != "claude-haiku-5-5" {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeForkStartsFromABaseline(t *testing.T) {
	c := Chat{ID: "c"}
	cl, h := claudeHost()
	p := &claudeProc{pending: map[string]json.RawMessage{}, baseline: true}
	cl.line(c, p, []byte(`{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}`))
	cl.line(c, p, result(5, 100))
	cl.line(c, p, result(5.5, 110))
	turns := h.turns()
	if len(turns) != 2 || turns[0].Cost+turns[1].Cost != 0.5 {
		t.Fatalf("turns %+v", turns)
	}
	if got := turns[0]; got.Cost != 0 || got.Output != 3 || got.Billing != BillingAPI {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeRateLimitEvent(t *testing.T) {
	c := Chat{ID: "c"}
	cl, h := claudeHost()
	p := &claudeProc{pending: map[string]json.RawMessage{}}
	cl.line(c, p, []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.29,"resetsAt":1793604600},"seven_day":{"utilization":0.37,"resetsAt":1793595600}}}}`))
	cl.line(c, p, []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}`))
	want := []QuotaWindow{{Name: "five_hour", Used: 0.29, Resets: 1793604600000}, {Name: "seven_day", Used: 0.37, Resets: 1793595600000}}
	if len(h.quotas) != 2 || !reflect.DeepEqual(h.quotas[0], Quota{Status: "allowed", Windows: want}) || h.quotas[1].Status != "rejected" {
		t.Fatalf("got %+v", h.quotas)
	}
}

func TestClaudeManagedServerRules(t *testing.T) {
	cad := ManagedServer{Name: "cad", Command: []string{"cad-cli", "mcp"}, Allowed: []string{"measure"}}
	settings, err := chatSettings("exo", "/work", nil, nil, []ManagedServer{browser("exo", "playwright-mcp"), cad})
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"mcp__playwright__browser_navigate", "mcp__playwright__browser_click", "mcp__playwright__browser_snapshot", "mcp__playwright__browser_console_messages", "mcp__cad__measure"} {
		if !strings.Contains(settings, `"`+rule+`"`) {
			t.Fatalf("missing rule %s", rule)
		}
	}
	for _, tool := range []string{"browser_evaluate", "browser_run_code_unsafe", "extrude"} {
		if strings.Contains(settings, tool) {
			t.Fatalf("%s inherited approval", tool)
		}
	}
}

// Managed servers load beside exo's, and a repo server with the same name
// gives way rather than loading twice.
func TestClaudeLeanArgsManagedServers(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte(`{"mcpServers":{"cad":{"command":"theirs"},"docs":{"command":"docs"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	servers := []ManagedServer{browser("exo", "playwright-mcp", "chat"), {Name: "cad", URL: "http://127.0.0.1:9000/mcp", Token: true}}
	args := leanArgs(dir, "http://127.0.0.1:7777/mcp", "token", servers)
	configs := slices.DeleteFunc(args[slices.Index(args, "--mcp-config")+1:], func(arg string) bool { return strings.HasPrefix(arg, "--") })
	if len(configs) != 2 {
		t.Fatalf("args %q", args)
	}
	project, exo := configs[0], configs[1]
	if !strings.Contains(exo, `"playwright":{"args":["playwright-mcp","chat"],"command":"exo"}`) || !strings.Contains(exo, `"cad":{"headers":{"Authorization":"Bearer token"},"type":"http","url":"http://127.0.0.1:9000/mcp"}`) {
		t.Fatalf("exo config %s", exo)
	}
	if strings.Contains(project, "theirs") || !strings.Contains(project, `"docs"`) {
		t.Fatalf("project config %s", project)
	}
}

type stdinBuffer struct{ strings.Builder }

func (*stdinBuffer) Close() error { return nil }

type closeCounter struct {
	stdinBuffer
	closed atomic.Int32
}

func (c *closeCounter) Close() error {
	c.closed.Add(1)
	return nil
}

func TestClaudeIdleNeverClosesATurnInProgress(t *testing.T) {
	cl, _ := claudeHost()
	stdin := &closeCounter{}
	p := &claudeProc{pending: map[string]json.RawMessage{}, stdin: stdin}
	// No idle limit: the result must not arm a timer that fires at once.
	cl.line(Chat{ID: "c"}, p, result(0, 1))
	if p.idle != nil {
		t.Fatal("an idle limit of 0 armed a timer")
	}
	// The timer fires while a long turn waits on an approval.
	p.mu.Lock()
	p.rest(time.Millisecond)
	p.ending = false
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if stdin.closed.Load() != 0 {
		t.Fatal("idle timer closed stdin mid-turn")
	}
	p.mu.Lock()
	p.ending = true
	p.rest(time.Millisecond)
	p.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for stdin.closed.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("idle process was never released")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestClaudeAnswersAPermissionRequest(t *testing.T) {
	cl, h := claudeHost()
	stdin := &stdinBuffer{}
	p := &claudeProc{pending: map[string]json.RawMessage{}, stdin: stdin}
	cl.procs["c"] = p
	cl.line(Chat{ID: "c"}, p, []byte(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls /tmp"},"tool_use_id":"t1"}}`))
	if len(h.events) != 1 || h.events[0].Kind != "ask" || h.events[0].Ask.CallID != "t1" {
		t.Fatalf("got %+v", h.events)
	}
	done := make(chan error, 1)
	go func() { done <- cl.Answer(Chat{ID: "c"}, "r1", Answer{Decision: "allow"}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Answer deadlocked")
	}
	if !strings.Contains(stdin.String(), `"request_id":"r1"`) || !strings.Contains(stdin.String(), `"behavior":"allow"`) {
		t.Fatalf("wrote %q", stdin.String())
	}
	if last := h.events[len(h.events)-1]; last.Kind != "ask_done" || last.Decision != "allow" {
		t.Fatalf("got %+v", last)
	}
	if cl.Answer(Chat{ID: "c"}, "r1", Answer{Decision: "deny"}) == nil {
		t.Fatal("answered the same request twice")
	}
}
