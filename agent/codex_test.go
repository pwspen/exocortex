package agent

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
	// A contained app-server must be signed in with a token before anything
	// else, asks for a refresh once, and runs turns with the container as the
	// boundary. Outside one, a refresh request rewrites the login file.
	contained := os.Getenv("EXO_FAKE_CONTAINED") == "1"
	signedIn, refreshed := false, false
	var held map[string]any
	for scan.Scan() {
		var m codexRPC
		_ = json.Unmarshal(scan.Bytes(), &m)
		var params map[string]any
		_ = json.Unmarshal(m.Params, &params)
		result := any(map[string]any{})
		if m.Method == "" && string(m.ID) == `"refresh"` {
			var r codexTokens
			if json.Unmarshal(m.Result, &r) != nil || r.Access != os.Getenv("EXO_FAKE_NEW_TOKEN") || r.Account != "account" {
				os.Exit(14)
			}
			refreshed = true
			if held != nil {
				finishTurn(enc, session, turn, held)
			}
			continue
		}
		if contained && !signedIn && m.Method != "initialize" && m.Method != "initialized" && m.Method != "account/login/start" {
			os.Exit(13)
		}
		if m.Method == "initialized" {
			initialized = true
			continue
		}
		if m.Method != "initialize" && !initialized {
			os.Exit(9)
		}
		switch m.Method {
		case "account/login/start":
			if !contained || params["type"] != "chatgptAuthTokens" || params["accessToken"] != os.Getenv("EXO_FAKE_OLD_TOKEN") || params["chatgptAccountId"] != "account" {
				os.Exit(12)
			}
			signedIn = true
		case "account/read":
			if params["refreshToken"] == true {
				writeCodexLogin(os.Getenv("CODEX_HOME"), os.Getenv("EXO_FAKE_NEW_TOKEN"))
			}
			result = map[string]any{"account": map[string]string{"type": "chatgpt"}}
		case "account/rateLimits/read":
			result = map[string]any{"rateLimits": map[string]any{"primary": map[string]int{"usedPercent": 20, "windowDurationMins": 300, "resetsAt": 100000}}}
		case "model/list":
			if file := os.Getenv("EXO_FAKE_CATALOG_CALLS"); file != "" {
				f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				if err != nil {
					os.Exit(30)
				}
				_, _ = f.WriteString("discovery\n")
				_ = f.Close()
			}
			if _, ok := params["cursor"]; ok && params["cursor"] == "" {
				os.Exit(11)
			}
			result = map[string]any{"data": []any{map[string]any{"model": "fake-model", "defaultReasoningEffort": "medium", "supportedReasoningEfforts": []any{map[string]string{"reasoningEffort": "low"}, map[string]string{"reasoningEffort": "medium"}}}}}
		case "thread/start":
			if contained != (params["sandbox"] == "danger-full-access") {
				os.Exit(15)
			}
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
		if m.Method == "account/login/start" {
			_ = enc.Encode(map[string]any{"id": "refresh", "method": "account/chatgptAuthTokens/refresh", "params": map[string]any{"reason": "unauthorized", "previousAccountId": "account"}})
		}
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
			if policy, _ := params["sandboxPolicy"].(map[string]any); contained != (policy["type"] == "externalSandbox") {
				os.Exit(16)
			}
			if contained && !refreshed {
				held = params
				continue
			}
			finishTurn(enc, session, turn, params)
		}
	}
	os.Exit(0)
}

// finishTurn streams a turn's reply, usage and completion.
func finishTurn(enc *json.Encoder, session string, turn int, params map[string]any) {
	emit := func(method string, params any) { _ = enc.Encode(map[string]any{"method": method, "params": params}) }
	if turn == 1 && params["effort"] != "high" || turn > 1 && params["effort"] != "medium" {
		os.Exit(10)
	}
	emit("item/started", map[string]any{"threadId": session, "item": map[string]string{"id": "think", "type": "reasoning"}})
	emit("item/completed", map[string]any{"threadId": session, "item": map[string]string{"id": "think", "type": "reasoning"}})
	emit("item/started", map[string]any{"threadId": session, "item": map[string]string{"id": "text", "type": "agentMessage", "text": ""}})
	emit("item/agentMessage/delta", map[string]any{"threadId": session, "itemId": "text", "delta": "hello"})
	emit("item/completed", map[string]any{"threadId": session, "item": map[string]any{"id": "text", "type": "agentMessage", "text": "hello"}})
	emit("thread/tokenUsage/updated", map[string]any{"threadId": session, "tokenUsage": map[string]any{"total": map[string]int{"inputTokens": 100 * turn, "cachedInputTokens": 20 * turn, "outputTokens": 10 * turn}, "last": map[string]int{"inputTokens": 100, "cachedInputTokens": 20, "outputTokens": 10}}})
	emit("turn/completed", map[string]any{"threadId": session, "turn": map[string]string{"id": fmt.Sprint(turn), "status": "completed"}})
}

// writeCodexLogin writes a Codex login file holding an access token.
func writeCodexLogin(home, access string) {
	b, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]string{"access_token": access, "refresh_token": "refresh-secret", "account_id": "account"}})
	_ = os.WriteFile(filepath.Join(home, "auth.json"), b, 0o600)
}

// fakeJWT is an unsigned token that expires at exp.
func fakeJWT(exp time.Time, tag string) string {
	enc := base64.RawURLEncoding.EncodeToString
	claims, _ := json.Marshal(map[string]any{"exp": exp.Unix(), "tag": tag})
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(claims) + ".sig"
}

// A contained chat signs in with only the access token, answers the
// app-server's refresh request by refreshing the login here, and runs turns
// with the container as the boundary.
func TestCodexContained(t *testing.T) {
	cx := fakeCodex(t)
	h := cx.host.(*fakeHost)
	h.sandbox = localSandbox{contained: true}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	old, fresh := fakeJWT(time.Now().Add(time.Hour), "old"), fakeJWT(time.Now().Add(2*time.Hour), "new")
	t.Setenv("EXO_FAKE_OLD_TOKEN", old)
	t.Setenv("EXO_FAKE_NEW_TOKEN", fresh)
	writeCodexLogin(home, old)
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake-model", Effort: "high"}
	if _, err := cx.Send(c, nil, "hello", nil); err != nil {
		t.Fatal(err)
	}
	awaitCodex(t, h, 1)
	if p := cx.get("a"); p == nil || !p.contained || p.access != fresh {
		t.Fatal("the refreshed token wasn't handed over")
	}
	cx.Forget("a")
}

func TestCodexLoginRequirements(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if _, err := readCodexTokens(); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatal("a missing login file must say how to sign in", err)
	}
	_ = os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"OPENAI_API_KEY":"sk-test","tokens":null}`), 0o600)
	if _, err := readCodexTokens(); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatal("an API key login can't be passed on", err)
	}
	if !tokenExpiry("not-a-jwt").IsZero() || tokenExpiry(fakeJWT(time.Unix(2e9, 0), "x")).Unix() != 2e9 {
		t.Fatal("token expiry")
	}
}

func TestCodexPolicy(t *testing.T) {
	if codexPolicy(Chat{Worktree: "/w"}, false)["type"] != "workspaceWrite" {
		t.Fatal("host chats keep Codex's own sandbox")
	}
	if p := codexPolicy(Chat{}, true); p["type"] != "externalSandbox" || p["networkAccess"] != "enabled" {
		t.Fatal("a contained chat's container is its boundary", p)
	}
}

// A contained chat whose process is gone reads its rollout from its own
// Codex home, without starting anything.
func TestCodexRawFromDisk(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "07")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-11-07T20-00-00-thread1.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cx := &Codex{host: &fakeHost{sandbox: localSandbox{contained: true, codexHome: home}}}
	name, data, err := cx.Raw(Chat{ID: "a", Session: "thread1"})
	if err != nil || name != "codex-rollout.jsonl" || string(data) != "{}\n" {
		t.Fatal(name, string(data), err)
	}
	if _, _, err := cx.Raw(Chat{ID: "a", Session: "other"}); err == nil {
		t.Fatal("a missing rollout is an error")
	}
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
	c := Chat{ID: "a", Dir: t.TempDir(), Model: "fake-model", Effort: "high"}
	session, err := cx.Send(c, nil, "hello", []Image{{Mime: "image/png", Data: "aGVsbG8="}})
	if err != nil {
		t.Fatal(err)
	}
	c.Session = session
	awaitCodex(t, h, 1)
	if got, want := h.phases(), []string{"thinking", "waiting", "writing", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("phases %q, want %q", got, want)
	}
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
	c := Chat{ID: "one", Dir: t.TempDir(), Model: "fake-model", Effort: "high"}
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

func TestCodexCatalogSharesDiscoveryAndExpires(t *testing.T) {
	cx := fakeCodex(t)
	calls := filepath.Join(t.TempDir(), "catalog-calls")
	t.Setenv("EXO_FAKE_CATALOG_CALLS", calls)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := cx.Efforts("fake-model", ""); err != nil {
				t.Error(err)
			}
			if level, err := cx.DefaultEffort("fake-model", ""); err != nil || level != "medium" {
				t.Errorf("default %q: %v", level, err)
			}
		})
	}
	wg.Wait()
	if _, err := cx.Models(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "discovery\n" {
		t.Fatalf("want one discovery, got %q: %v", data, err)
	}
	cx.catalogMu.Lock()
	cx.modelsUntil = time.Time{}
	cx.catalogMu.Unlock()
	if _, err := cx.Models(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(calls)
	if err != nil || string(data) != "discovery\ndiscovery\n" {
		t.Fatalf("want a fresh discovery after expiry, got %q: %v", data, err)
	}
}

func TestCodexRefreshReadsAccountWithoutATurn(t *testing.T) {
	runner := fakeCodex(t)
	q, err := runner.ReadQuota()
	if err != nil || len(q.Windows) != 1 || q.Windows[0].Used != .2 || q.Windows[0].Name != "300m" || len(runner.host.(*fakeHost).turns()) != 0 {
		t.Fatal(q, err)
	}
}

func TestCodexPrice(t *testing.T) {
	cx := &Codex{host: &fakeHost{}}
	known := cx.price(Turn{Model: "gpt-6.1-sol", Input: 1_000_000, CacheRead: 1_000_000, Output: 1_000_000})
	if known.CostUnknown || known.Cost != 12.1 {
		t.Fatalf("snapshot price %+v", known)
	}
	unknown := cx.price(Turn{Model: "fake-model", Input: 5})
	if !unknown.CostUnknown || unknown.Cost != 0 {
		t.Fatalf("unknown model %+v", unknown)
	}
}
