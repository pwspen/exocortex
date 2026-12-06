package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPiProcess is a fake pi in RPC mode, run by fakePi through a script on
// PATH. A prompt makes one tool call that exo must decide, then one reply.
func TestPiProcess(t *testing.T) {
	if os.Getenv("EXO_FAKE_PI") != "1" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	if len(args) > 0 && args[0] == "--version" {
		fmt.Println(os.Getenv("EXO_FAKE_PI_VERSION"))
		os.Exit(0)
	}
	if len(args) > 0 && args[0] == "auth" {
		fmt.Println("fake-resolved-key")
		os.Exit(0)
	}
	if os.Getenv("EXO_FAKE_CONTAINED") == "1" {
		if os.Getenv("EXO_PI_KEY") != "fake-resolved-key" || os.Getenv("PI_CODING_AGENT_DIR") != os.Getenv("EXO_FAKE_PI_HOME") {
			panic("missing private pi home or resolved key")
		}
	}
	session := filepath.Join(os.Getenv("EXO_FAKE_PI_DIR"), "new.jsonl")
	if i := slices.Index(args, "--session"); i >= 0 {
		session = args[i+1]
	}
	if i := slices.Index(args, "--fork"); i >= 0 {
		session = filepath.Join(os.Getenv("EXO_FAKE_PI_DIR"), "fork.jsonl")
	}
	_ = os.WriteFile(session, []byte(`{"type":"session"}`+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(os.Getenv("EXO_FAKE_PI_DIR"), "args"), []byte(strings.Join(args, "\n")), 0o600)
	enc := json.NewEncoder(os.Stdout)
	scan := bufio.NewScanner(os.Stdin)
	reply := func(m map[string]any, data any) {
		_ = enc.Encode(map[string]any{"type": "response", "id": m["id"], "command": m["type"], "success": true, "data": data})
	}
	tool := ""
	for scan.Scan() {
		var m map[string]any
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		switch m["type"] {
		case "get_state":
			reply(m, map[string]any{"sessionFile": session, "thinkingLevel": "medium"})
		case "get_available_thinking_levels":
			reply(m, map[string]any{"levels": []string{"off", "low", "medium", "high"}})
		case "set_model", "set_thinking_level":
			reply(m, nil)
		case "abort":
			reply(m, nil)
			_ = enc.Encode(map[string]any{"type": "agent_settled", "aborted": true})
		case "prompt":
			_ = os.WriteFile(filepath.Join(os.Getenv("EXO_FAKE_PI_DIR"), "prompt"), []byte(fmt.Sprint(m["message"])), 0o600)
			reply(m, map[string]any{"disposition": "started"})
			tool = os.Getenv("EXO_FAKE_PI_TOOL")
			call, _ := json.Marshal(map[string]any{"id": "t1", "tool": "bash", "input": map[string]string{"command": tool}})
			_ = enc.Encode(map[string]any{"type": "agent_start"})
			_ = enc.Encode(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
			_ = enc.Encode(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_start", "contentIndex": 0}})
			_ = enc.Encode(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": 1}})
			_ = enc.Encode(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "Look"}})
			_ = enc.Encode(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "toolcall_start", "contentIndex": 2,
				"partial": map[string]any{"content": []any{map[string]string{"type": "thinking"}, map[string]string{"type": "text"}, map[string]string{"type": "toolCall", "name": "bash"}}}}})
			_ = enc.Encode(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "provider": "fake", "model": "m",
				"content": []any{map[string]string{"type": "text", "text": "Looking."}}, "stopReason": "toolUse",
				"usage": map[string]any{"input": 10, "output": 5, "cacheRead": 100, "cacheWrite": 1, "cost": map[string]any{"total": 0.01}}}})
			_ = enc.Encode(map[string]any{"type": "extension_ui_request", "id": "trust", "method": "confirm", "title": "Trust?"})
			_ = enc.Encode(map[string]any{"type": "extension_ui_request", "id": "d1", "method": "select", "title": "exo:tool_call " + string(call), "options": []string{"allow", "deny"}})
		case "extension_ui_response":
			if m["id"] != "d1" {
				if m["cancelled"] != true {
					panic("other dialogs should be cancelled")
				}
				continue
			}
			result := fmt.Sprint(m["value"])
			_ = enc.Encode(map[string]any{"type": "tool_execution_start", "toolCallId": "t1", "toolName": "bash", "args": map[string]string{"command": tool}})
			_ = enc.Encode(map[string]any{"type": "tool_execution_end", "toolCallId": "t1", "toolName": "bash", "isError": result != "allow",
				"result": map[string]any{"content": []any{map[string]string{"type": "text", "text": result}}}})
			_ = enc.Encode(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
			_ = enc.Encode(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "provider": "fake", "model": "m",
				"content": []any{map[string]string{"type": "text", "text": "Done."}}, "stopReason": "stop",
				"usage": map[string]any{"input": 20, "output": 5, "cacheRead": 200, "cacheWrite": 2, "cost": map[string]any{"total": 0.02}}}})
			_ = enc.Encode(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
			_ = enc.Encode(map[string]any{"type": "agent_settled", "aborted": false})
		}
	}
	os.Exit(0)
}

func fakePi(t *testing.T, version string) (*Pi, *fakeHost, string) {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(self, "'", "'\"'\"'") + "' -test.run=^TestPiProcess$ -- \"$@\"\n"
	if err = os.WriteFile(filepath.Join(dir, "pi"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXO_FAKE_PI", "1")
	t.Setenv("EXO_FAKE_PI_DIR", dir)
	t.Setenv("EXO_FAKE_PI_VERSION", version)
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	h := &fakeHost{settings: Settings{Home: t.TempDir()}}
	return &Pi{host: h}, h, dir
}

func awaitEvent(t *testing.T, h *fakeHost, kind string) Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for _, e := range h.events {
			if e.Kind == kind {
				h.mu.Unlock()
				return e
			}
		}
		h.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no %s event", kind)
	return Event{}
}

func lastUpdate(h *fakeHost) Msg {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.events) - 1; i >= 0; i-- {
		if h.events[i].Kind == "update" {
			return *h.events[i].Msg
		}
	}
	return Msg{}
}

func TestPiAsksAndEnds(t *testing.T) {
	pi, h, dir := fakePi(t, "1.4.0")
	t.Setenv("EXO_FAKE_PI_TOOL", "rm -rf build")
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m", Effort: "high"}
	session, err := pi.Send(c, nil, "hello", []Image{{Mime: "image/png", Data: "aGk="}})
	if err != nil {
		t.Fatal(err)
	}
	defer pi.Forget("a")
	if session != filepath.Join(dir, "new.jsonl") {
		t.Fatalf("session %q", session)
	}
	ask := awaitEvent(t, h, "ask").Ask
	if ask.Tool != "Bash" || ask.Kind != "shell" || !strings.Contains(string(ask.Args), "rm -rf build") {
		t.Fatalf("ask %+v", ask)
	}
	if err = pi.Answer(c, ask.ID, Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	end := awaitEvent(t, h, "end")
	if end.Err != "" || end.Stopped || len(end.Turns) != 1 {
		t.Fatalf("end %+v", end)
	}
	if turn := end.Turns[0]; turn.Model != "fake/m" || turn.Input != 30 || turn.CacheRead != 300 || turn.Cost != 0.03 || turn.Billing != BillingAPI {
		t.Fatalf("turn %+v", turn)
	}
	if end.Context != 222 {
		t.Fatalf("context %d", end.Context)
	}
	if got, want := h.phases(), []string{"thinking", "writing", "calling bash", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("phases %q, want %q", got, want)
	}
	m := lastUpdate(h)
	if m.Text != "Looking.\n\nDone." || len(m.Tools) != 1 || m.Tools[0].Output != "allow" || m.Tools[0].Error {
		t.Fatalf("message %+v", m)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	for _, want := range []string{"--mode\nrpc", "--provider\nfake\n--model\nm", "--thinking\nhigh", "--append-system-prompt\nprompt"} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("args lack %q:\n%s", want, args)
		}
	}

	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	c.Session = session
	if _, err = pi.Send(c, nil, "again", nil); err != nil {
		t.Fatal(err)
	}
	again := awaitEvent(t, h, "ask")
	if again.Decision != "" {
		t.Fatal("repeat command reused a prior decision")
	}
	if err = pi.Answer(c, again.Ask.ID, Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	awaitEvent(t, h, "end")
}

func TestPiResumesAndRecovers(t *testing.T) {
	pi, h, dir := fakePi(t, "1.4.1")
	h.allow = []string{"go"}
	t.Setenv("EXO_FAKE_PI_TOOL", "go test ./...")
	old := filepath.Join(dir, "old.jsonl")
	if err := os.WriteFile(old, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m", Session: old}
	session, err := pi.Send(c, nil, "hi", nil)
	if err != nil {
		t.Fatal(err)
	}
	if session != old {
		t.Fatalf("resumed %q, want %q", session, old)
	}
	awaitEvent(t, h, "end")
	if _, data, err := pi.Raw(c); err != nil || !strings.Contains(string(data), `"session"`) {
		t.Fatalf("raw %q %v", data, err)
	}
	pi.Forget("a")

	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	c.Session = filepath.Join(dir, "gone.jsonl")
	if session, err = pi.Send(c, []Msg{{Role: "user", Text: "earlier"}}, "hi", nil); err != nil {
		t.Fatal(err)
	}
	defer pi.Forget("a")
	if session != filepath.Join(dir, "new.jsonl") {
		t.Fatalf("recovered into %q", session)
	}
	awaitEvent(t, h, "recovery")
	if awaitEvent(t, h, "session").Session != session {
		t.Fatal("the new session wasn't reported")
	}
	awaitEvent(t, h, "end")
}

func TestPiRefusesOldVersion(t *testing.T) {
	pi, _, _ := fakePi(t, "0.79.1")
	_, err := pi.Send(Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m"}, nil, "hi", nil)
	if err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("got %v", err)
	}
}

func TestPiEfforts(t *testing.T) {
	pi, _, _ := fakePi(t, "1.4.0")
	levels, err := pi.Efforts("fake/m", "")
	if err != nil || strings.Join(levels, ",") != "off,low,medium,high" {
		t.Fatalf("levels %v %v", levels, err)
	}
	if level, err := pi.DefaultEffort("fake/m", ""); err != nil || level != "medium" {
		t.Fatalf("default %q %v", level, err)
	}
}

func TestPiPolicy(t *testing.T) {
	wt := t.TempDir()
	c := Chat{Worktree: wt, Dir: filepath.Join(wt, "sub"), Servers: []ManagedServer{browser("exo", "playwright-mcp")}}
	allow := []string{"go", "git status", "tail"}
	tools := map[string]bool{"propose": true, "sky_gpus": false}
	in := func(k, v string) json.RawMessage { b, _ := json.Marshal(map[string]string{k: v}); return b }
	cases := []struct {
		chat  Chat
		tool  string
		input json.RawMessage
		want  string // allow, ask, or deny
	}{
		{c, "read", in("path", "/etc/passwd"), "allow"},
		{c, "bash", in("command", "go test ./... 2>&1 | tail -5"), "allow"},
		{c, "bash", in("command", "git status && git push"), "ask"},
		{c, "bash", in("command", "go run $(curl x)"), "ask"},
		{c, "bash", in("command", "go build > /tmp/x"), "ask"},
		{c, "bash", in("command", "gofmt -w ."), "ask"},
		{c, "edit", in("path", "main.go"), "allow"},
		{c, "write", in("path", "../../outside.go"), "ask"},
		{Chat{Worktree: wt, Dir: wt}, "edit", in("path", "main.go"), "allow"},
		{c, "mcp__exo__propose", in("x", "y"), "allow"},
		{c, "mcp__exo__sky_gpus", in("x", "y"), "ask"},
		{c, "mcp__other__thing", in("x", "y"), "ask"},
		{c, "mcp__playwright__browser_navigate", in("url", "http://127.0.0.1:3333"), "allow"},
		{c, "mcp__playwright__browser_click", in("target", "e1"), "allow"},
		{c, "mcp__playwright__browser_snapshot", nil, "allow"},
		{c, "mcp__playwright__browser_console_messages", in("level", "error"), "allow"},
		{c, "mcp__playwright__browser_evaluate", in("function", "() => 1"), "ask"},
		{Chat{}, "mcp__playwright__browser_navigate", in("url", "http://127.0.0.1:3333"), "ask"},
	}
	for _, tc := range cases {
		verdict, ask := piPolicy(tc.chat, allow, tools, tc.tool, tc.input)
		got := "deny"
		switch {
		case ask != nil:
			got = "ask"
		case verdict == "allow":
			got = "allow"
		}
		if got != tc.want {
			t.Errorf("%s %s: got %s, want %s", tc.tool, tc.input, got, tc.want)
		}
	}
}

func TestPiModels(t *testing.T) {
	table := "provider    model                 context\nopenrouter  ~anthropic/claude-haiku-latest  1M\nollama  qwen3:latest  32K\n"
	if got := strings.Join(piModels(table), ","); got != "openrouter/~anthropic/claude-haiku-latest,ollama/qwen3:latest" {
		t.Fatal(got)
	}
	provider, id := piModel("openrouter/~anthropic/claude-haiku-latest")
	if provider != "openrouter" || id != "~anthropic/claude-haiku-latest" {
		t.Fatal(provider, id)
	}
}

func TestPiBilling(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"anthropic":{"type":"oauth"},"openrouter":{"type":"api_key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if piBilling("anthropic/claude-opus-5-5") != BillingSubscription || piBilling("openrouter/x/y") != BillingAPI {
		t.Fatal("billing should follow the provider's login type")
	}
}

func TestPiDenialAndStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			pi, h, _ := fakePi(t, "1.4.0")
			t.Setenv("EXO_FAKE_PI_TOOL", "rm README.md")
			c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m"}
			if _, err := pi.Send(c, nil, "hello", nil); err != nil {
				t.Fatal(err)
			}
			defer pi.Forget(c.ID)
			ask := awaitEvent(t, h, "ask").Ask
			if stop {
				if err := pi.Stop(c); err != nil {
					t.Fatal(err)
				}
			} else if err := pi.Answer(c, ask.ID, Answer{Decision: "deny"}); err != nil {
				t.Fatal(err)
			}
			end := awaitEvent(t, h, "end")
			if end.Err != "" || end.Stopped != stop {
				t.Fatalf("end %+v", end)
			}
			if !stop {
				m := lastUpdate(h)
				if len(m.Tools) != 1 || !m.Tools[0].Error || !strings.Contains(m.Tools[0].Output, "denied") {
					t.Fatalf("tools %+v", m.Tools)
				}
			}
			if err := pi.Answer(c, ask.ID, Answer{Decision: "allow"}); err == nil {
				t.Fatal("completed approval should expire")
			}
		})
	}
}

func TestPiContainerAndDefaultEffort(t *testing.T) {
	pi, h, dir := fakePi(t, "1.4.0")
	home := t.TempDir()
	t.Setenv("EXO_FAKE_PI_HOME", home)
	t.Setenv("EXO_FAKE_PI_TOOL", "go test ./...")
	h.allow = []string{"go"}
	h.sandbox = localSandbox{contained: true, piHome: home}
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m", Effort: "high"}
	session, err := pi.Send(c, nil, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pi.Forget(c.ID)
	awaitEvent(t, h, "end")
	auth, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil || !strings.Contains(string(auth), "!printenv EXO_PI_KEY") || strings.Contains(string(auth), "fake-resolved-key") {
		t.Fatalf("auth %s: %v", auth, err)
	}
	old := pi.get(c.ID)
	c.Session, c.Effort = session, ""
	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	if _, err = pi.Send(c, nil, "again", nil); err != nil {
		t.Fatal(err)
	}
	awaitEvent(t, h, "end")
	if pi.get(c.ID) == old {
		t.Fatal("clearing effort must restart with default")
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.Contains(string(args), "--thinking") || !strings.Contains(string(args), "--session") {
		t.Fatalf("args %s", args)
	}
	old = pi.get(c.ID)
	c.Model = "other/m"
	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	if _, err = pi.Send(c, nil, "new provider", nil); err != nil {
		t.Fatal(err)
	}
	awaitEvent(t, h, "end")
	auth, _ = os.ReadFile(filepath.Join(home, "auth.json"))
	if pi.get(c.ID) == old || !strings.Contains(string(auth), `"other"`) {
		t.Fatalf("provider did not refresh: %s", auth)
	}
}

func TestPiRecoversTextWithoutSession(t *testing.T) {
	pi, h, dir := fakePi(t, "1.4.0")
	h.allow = []string{"go"}
	t.Setenv("EXO_FAKE_PI_TOOL", "go test ./...")
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake/m"}
	if _, err := pi.Send(c, []Msg{{Role: "user", Text: "earlier conversation"}}, "continue", nil); err != nil {
		t.Fatal(err)
	}
	defer pi.Forget(c.ID)
	awaitEvent(t, h, "end")
	awaitEvent(t, h, "recovery")
	text, err := os.ReadFile(filepath.Join(dir, "prompt"))
	if err != nil || !strings.Contains(string(text), "earlier conversation") || !strings.Contains(string(text), "continue") {
		t.Fatalf("prompt %s: %v", text, err)
	}
}
