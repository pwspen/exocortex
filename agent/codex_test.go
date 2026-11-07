package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A standalone fake app-server exercises the real stdio/process boundary.
// No test invokes a real agent, reads a login, or performs inference.
func TestCodexProcess(t *testing.T) {
	if os.Getenv("EXO_FAKE_CODEX") != "1" {
		return
	}
	if os.Args[len(os.Args)-1] == "--version" {
		fmt.Println("codex-cli 0.167.0")
		os.Exit(0)
	}
	enc := json.NewEncoder(os.Stdout)
	scan := bufio.NewScanner(os.Stdin)
	initialized := false
	session := "native"
	turn := 0
	for scan.Scan() {
		var m codexRPC
		_ = json.Unmarshal(scan.Bytes(), &m)
		var params map[string]any
		_ = json.Unmarshal(m.Params, &params)
		result := any(map[string]any{})
		if m.Method == "initialized" {
			initialized = true
			continue
		}
		if m.Method != "initialize" && !initialized {
			os.Exit(9)
		}
		switch m.Method {
		case "account/read":
			result = map[string]any{"account": map[string]string{"type": "chatgpt"}}
		case "model/list":
			if _, ok := params["cursor"]; ok && params["cursor"] == "" {
				os.Exit(11)
			}
			result = map[string]any{"data": []any{map[string]any{"model": "fake-model", "defaultReasoningEffort": "medium", "supportedReasoningEfforts": []any{map[string]string{"reasoningEffort": "low"}, map[string]string{"reasoningEffort": "medium"}}}}}
		case "thread/start":
			result = map[string]any{"thread": map[string]string{"id": session}}
		case "thread/resume", "thread/fork":
			if params["threadId"] == "missing" {
				_ = enc.Encode(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "thread not found"}})
				continue
			}
			if m.Method == "thread/fork" {
				session = "fork"
			}
			result = map[string]any{"thread": map[string]string{"id": session}}
		case "thread/read":
			result = map[string]any{"thread": map[string]any{"id": session, "turns": []any{}}}
		case "turn/start":
			turn++
			result = map[string]any{"turn": map[string]string{"id": fmt.Sprint(turn)}}
		}
		_ = enc.Encode(map[string]any{"id": m.ID, "result": result})
		if m.Method == "turn/interrupt" {
			_ = enc.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": session, "turn": map[string]string{"id": fmt.Sprint(turn), "status": "interrupted"}}})
		}
		if m.Method == "turn/start" {
			content, _ := json.Marshal(params["input"])
			if strings.Contains(string(content), "CRASH") {
				os.Exit(7)
			}
			if strings.Contains(string(content), "HOLD") {
				continue
			}
			emit := func(method string, params any) { _ = enc.Encode(map[string]any{"method": method, "params": params}) }
			if turn == 1 && params["effort"] != "high" || turn > 1 && params["effort"] != "medium" {
				os.Exit(10)
			}
			emit("item/started", map[string]any{"threadId": session, "item": map[string]string{"id": "text", "type": "agentMessage", "text": ""}})
			emit("item/agentMessage/delta", map[string]any{"threadId": session, "itemId": "text", "delta": "hello"})
			emit("item/completed", map[string]any{"threadId": session, "item": map[string]any{"id": "text", "type": "agentMessage", "text": "hello"}})
			emit("thread/tokenUsage/updated", map[string]any{"threadId": session, "tokenUsage": map[string]any{"total": map[string]int{"inputTokens": 100 * turn, "cachedInputTokens": 20 * turn, "outputTokens": 10 * turn}, "last": map[string]int{"inputTokens": 100, "cachedInputTokens": 20, "outputTokens": 10}}})
			emit("turn/completed", map[string]any{"threadId": session, "turn": map[string]string{"id": fmt.Sprint(turn), "status": "completed"}})
		}
	}
	os.Exit(0)
}
func fakeCodex(t *testing.T) *Codex {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(self, "'", "'\"'\"'") + "' -test.run=^TestCodexProcess$ -- \"$@\"\n"
	if err = os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXO_FAKE_CODEX", "1")
	h := &fakeHost{}
	return &Codex{host: h}
}
func awaitCodex(t *testing.T, h *fakeHost, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.turns()) >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Codex turn didn't end")
}
func TestCodexLifecycle(t *testing.T) {
	cx := fakeCodex(t)
	h := cx.host.(*fakeHost)
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake-model", Effort: "high", Ideating: true}
	session, err := cx.Send(c, nil, "hello", []Image{{Mime: "image/png", Data: "aGVsbG8="}})
	if err != nil {
		t.Fatal(err)
	}
	c.Session = session
	awaitCodex(t, h, 1)
	c.Effort = ""
	if _, err = cx.Send(c, nil, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 2)
	for _, turn := range h.turns() {
		if turn.Input != 80 || turn.CacheRead != 20 || turn.Output != 10 || turn.Billing != BillingSubscription || !turn.CostUnknown {
			t.Fatalf("bad accounting %+v", turn)
		}
	}
	h.mu.Lock()
	for _, e := range h.events {
		if e.Msg != nil && e.Msg.Text != "hello" && e.Msg.Text != "" {
			t.Fatalf("duplicated text: %q", e.Msg.Text)
		}
	}
	h.mu.Unlock()
	if _, raw, err := cx.Raw(c); err != nil || !json.Valid(raw) {
		t.Fatalf("raw %s %v", raw, err)
	}
	cx.Forget(c.ID)
	c.Effort = "high"
	if _, err = cx.Send(c, nil, "reopen", nil); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 3)
	cx.Forget(c.ID)
	c.ID = "b"
	c.Fork = true
	if id, err := cx.Send(c, nil, "fork", nil); err != nil || id != "fork" {
		t.Fatalf("fork %s %v", id, err)
	}
	awaitCodex(t, h, 4)
	cx.Forget(c.ID)
	c.ID = "recover"
	c.Fork = false
	c.Session = "missing"
	if _, err = cx.Send(c, []Msg{{Role: "user", Text: "saved"}}, "recover", nil); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 5)
	cx.Forget(c.ID)
}
func TestCodexReconcileAndUsage(t *testing.T) {
	h := &fakeHost{}
	p := &codexProc{owner: &Codex{host: h}, chat: Chat{ID: "c"}, texts: map[string]string{}}
	p.item(json.RawMessage(`{"type":"commandExecution","id":"x","command":"pwd"}`), false)
	p.msg.Tools[0].Output = "streamed"
	p.item(json.RawMessage(`{"type":"commandExecution","id":"x","command":"pwd","aggregatedOutput":"streamed","status":"completed"}`), true)
	if len(p.msg.Tools) != 1 || p.msg.Tools[0].Output != "streamed" || p.msg.Tools[0].End == 0 {
		t.Fatalf("%+v", p.msg.Tools)
	}
	p.baseline = true
	p.usage(codexUsage{Input: 1000, Cached: 200, Output: 100}, codexUsage{Input: 100, Cached: 20, Output: 10})
	for range 2 {
		p.usage(codexUsage{Input: 1000, Cached: 200, Output: 100}, codexUsage{Input: 100, Cached: 20, Output: 10})
	}
	d := codexDelta(p.totals, p.before)
	if d.Input != 80 || d.Output != 10 || d.CacheRead != 20 {
		t.Fatalf("resume baseline: %+v", d)
	}
}

func TestCodexConcurrentCancellationAndCrash(t *testing.T) {
	cx := fakeCodex(t)
	h := cx.host.(*fakeHost)
	c := Chat{ID: "one", Dir: t.TempDir(), Model: "fake-model", Effort: "high", Ideating: true}
	if _, err := cx.Send(c, nil, "HOLD", nil); err != nil {
		t.Fatal(err)
	}
	other := c
	other.ID = "two"
	if _, err := cx.Send(other, nil, "HOLD", nil); err != nil {
		t.Fatal(err)
	}
	if cx.get(c.ID) == cx.get(other.ID) {
		t.Fatal("chats shared a process")
	}
	if err := cx.Stop(c); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 1)
	p := cx.get(other.ID)
	p.mu.Lock()
	active := p.active
	p.mu.Unlock()
	if !active {
		t.Fatal("interrupt crossed chats")
	}
	if err := cx.Stop(other); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 2)
	cx.Forget(c.ID)
	cx.Forget(other.ID)
	c.ID = "crash"
	_, _ = cx.Send(c, nil, "CRASH", nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		failed := false
		for _, e := range h.events {
			failed = failed || e.Kind == "end" && e.Err != ""
		}
		h.mu.Unlock()
		if failed {
			cx.Forget(c.ID)
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("crash did not end turn")
}
