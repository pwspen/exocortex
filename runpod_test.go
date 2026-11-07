package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunPod answers the parts of RunPod's API that exo uses, and records the
// pods it is asked to create and delete.
type fakeRunPod struct {
	mu      sync.Mutex
	today   float64
	created []map[string]any
	deleted []string
}

func (f *fakeRunPod) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer rp-key" {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/v2/catalog/gpus":
		_, _ = w.Write([]byte(`{"gpus":[
			{"id":"NVIDIA H100","name":"H100","memory":80,"price":{"secure":2.5,"community":2},"availability":"NONE"},
			{"id":"NVIDIA RTX 4090","name":"RTX 4090","memory":24,"price":{"secure":0.69,"community":0.34},"availability":"HIGH"}]}`))
	case r.Method == "GET" && r.URL.Path == "/v2/billing":
		_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{map[string]any{"totalAmount": f.today}}})
	case r.Method == "POST" && r.URL.Path == "/v2/pods":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.created = append(f.created, body)
		_, _ = w.Write([]byte(`{"id":"pod1","status":"PROVISIONING","cost":0.69}`))
	case r.Method == "GET" && r.URL.Path == "/v2/pods":
		_, _ = w.Write([]byte(`{"pods":[{"id":"pod1","status":"RUNNING","cost":0.69}]}`))
	case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/v2/pods/"):
		f.deleted = append(f.deleted, strings.TrimPrefix(r.URL.Path, "/v2/pods/"))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func runpodApp(t *testing.T) (*App, *fakeRunPod, sendRunner) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	fake := &fakeRunPod{today: 1}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := runpodAPI
	runpodAPI = srv.URL
	t.Cleanup(func() { runpodAPI = old })
	if err := saveSecret(runpodSecret, "rp-key"); err != nil {
		t.Fatal(err)
	}
	run := sendRunner{sent: make(chan string, 4)}
	a := &App{cfg: defaultConfig(), chats: map[string]*Chat{"c": {ID: "c", Agent: "fake", Status: StatusIdle}},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run}, hub: &Hub{subs: map[chan []byte]bool{}}}
	return a, fake, run
}

func callTool(t *testing.T, a *App, tool, args string) (string, bool) {
	t.Helper()
	res, _ := a.mcpCall("", "tools/call", json.RawMessage(`{"name":"`+tool+`","arguments":`+args+`}`))
	m := res.(map[string]any)
	return m["content"].([]any)[0].(map[string]any)["text"].(string), m["isError"].(bool)
}

func TestRentNeedsApproval(t *testing.T) {
	a, fake, run := runpodApp(t)
	if got := a.harnessAllowed(); !got["runpod_rent"] || !got["runpod_gpus"] || !got[toolPropose] {
		t.Fatalf("held and allowed tools run without the harness asking: %v", got)
	}
	if text, isErr := callTool(t, a, "runpod_gpus", `{}`); isErr || !strings.Contains(text, "RTX 4090") || strings.Contains(text, "H100") {
		t.Fatalf("out-of-stock GPUs should be left out: %q", text)
	}
	for args, want := range map[string]string{
		`{"gpu":"NVIDIA RTX 4090","hours":9,"purpose":"x"}`:  "at most 4",
		`{"gpu":"NVIDIA H100","hours":1,"purpose":"x"}`:      "out of stock",
		`{"gpu":"NVIDIA RTX 4090","hours":4,"count":8}`:      "daily cap",
		`{"gpu":"NVIDIA RTX 4090","hours":1,"cloud":"moon"}`: "unknown cloud",
	} {
		if text, isErr := callTool(t, a, "runpod_rent", args); !isErr || !strings.Contains(text, want) {
			t.Errorf("%s: got %q, want an error about %q", args, text, want)
		}
	}

	text, isErr := callTool(t, a, "runpod_rent", `{"gpu":"NVIDIA RTX 4090","hours":2,"purpose":"Train the model."}`)
	if isErr || !strings.Contains(text, "exo call ") {
		t.Fatalf("a valid rental is held: %q", text)
	}
	if len(fake.created) != 0 {
		t.Fatal("nothing is rented before the person approves")
	}
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "mcp__exo__runpod_rent", Output: text}}}})
	a.event("c", Event{Kind: "end"})
	c, _ := a.chat("c")
	if len(c.Calls) != 1 || !strings.Contains(c.Calls[0].Title, "RTX 4090") || !strings.Contains(c.Calls[0].Detail, "$1.38") {
		t.Fatalf("the turn should end on the held call, got %+v", c.Calls)
	}
	if rank, why := attention(&c); rank != 0 || why != "Waiting on your approval" {
		t.Fatalf("got %d %q", rank, why)
	}

	if err := a.Decide("c", c.Calls[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; !strings.Contains(got, "The person approved renting 1× RTX 4090") || !strings.Contains(got, "ssh runpod-pod1") {
		t.Fatalf("got %q", got)
	}
	env := fake.created[0]["env"].(map[string]any)
	if pub, _ := os.ReadFile(sshKeyPath() + ".pub"); env["PUBLIC_KEY"] != strings.TrimSpace(string(pub)) {
		t.Fatalf("the pod should get exo's own key, got %v", env)
	}
	if !a.runpod.renting("c") {
		t.Fatal("the pod should belong to the chat")
	}
	home, _ := os.UserHomeDir()
	if b, _ := os.ReadFile(filepath.Join(home, ".ssh", "config")); !strings.Contains(string(b), "Include") {
		t.Fatalf("~/.ssh/config should include exo's aliases: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(sshDir(), "config")); !strings.Contains(string(b), "Host runpod-pod1") || !strings.Contains(string(b), "pod-proxy pod1") {
		t.Fatalf("got %q", b)
	}

	a.checkPods(time.Now())
	if m := a.runpodMeter(); m.Pods != 1 || m.Burn != 0.69 || m.Orphans != 0 || m.Today != 1 {
		t.Fatalf("got %+v", m)
	}
	a.checkPods(time.Now().Add(3 * time.Hour))
	if len(fake.deleted) != 1 || a.runpod.renting("c") {
		t.Fatalf("a pod past its hours is terminated, deleted %v", fake.deleted)
	}
	if err := a.StopPod("someone-elses"); err == nil || len(fake.deleted) != 1 {
		t.Fatal("exo only stops pods it rented")
	}
}

func TestDecideWaitsForEveryCall(t *testing.T) {
	a, _, run := runpodApp(t)
	a.chats["c"].Calls = []Call{{ID: "1", Tool: "runpod_stop", Title: "a"}, {ID: "2", Tool: "runpod_stop", Title: "b"}}
	if err := a.Decide("c", "1", false); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-run.sent:
		t.Fatalf("the agent hears back once both are decided, got %q", got)
	default:
	}
	if err := a.Decide("c", "2", false); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; got != "The person declined a.\n\nThe person declined b." {
		t.Fatalf("got %q", got)
	}
	if c, _ := a.chat("c"); len(c.Calls) != 0 {
		t.Fatal("decided calls are cleared")
	}
	if got := unansweredCalls([]Call{{Title: "x", Decision: "approve"}, {Title: "y"}}); !strings.Contains(got, ": y.") {
		t.Fatalf("got %q", got)
	}
}

func TestToolPolicies(t *testing.T) {
	a, _, _ := runpodApp(t)
	if err := a.SetToolPolicy("runpod_gpus", "nonsense"); err == nil {
		t.Fatal("an unknown policy is refused")
	}
	if err := a.SetToolPolicy("runpod_stop", PolicyHidden); err != nil {
		t.Fatal(err)
	}
	if err := a.SetToolPolicy("runpod_gpus", PolicyPrompt); err != nil {
		t.Fatal(err)
	}
	for _, tool := range a.gatewayList() {
		if tool["name"] == "runpod_stop" {
			t.Fatal("a hidden tool isn't offered")
		}
	}
	if _, isErr := callTool(t, a, "runpod_stop", `{"pod":"x"}`); !isErr {
		t.Fatal("a hidden tool can't be called")
	}
	if allowed := a.harnessAllowed(); allowed["runpod_gpus"] {
		t.Fatal("a prompt tool is left to the harness")
	}
	cfg, err := loadConfig()
	if err != nil || cfg.ToolPolicies["runpod_stop"] != PolicyHidden {
		t.Fatalf("the policy should be saved, got %v %v", cfg.ToolPolicies, err)
	}
	if err := a.SetToolPolicy("runpod_stop", PolicyAllow); err != nil || a.cfg.ToolPolicies["runpod_stop"] != "" {
		t.Fatal("setting the default clears the override")
	}
	if err := saveSecret(runpodSecret, ""); err != nil || len(a.gatewayList()) != 0 || a.runpodMeter() != nil {
		t.Fatal("removing the key turns the integration off")
	}
}

func TestGuardRefusesPagesOnMCP(t *testing.T) {
	a := &App{}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	r := httptest.NewRequest("POST", "http://127.0.0.1:7777/mcp", strings.NewReader("{}"))
	r.Header.Set("Origin", "http://127.0.0.1:7777")
	w := httptest.NewRecorder()
	a.guard(ok).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a browser request to the gateway is refused, got %d", w.Code)
	}
	r.Header.Del("Origin")
	w = httptest.NewRecorder()
	a.guard(ok).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("an agent's MCP client gets through, got %d", w.Code)
	}
}

func TestDurText(t *testing.T) {
	for h, want := range map[float64]string{4: "4h", 1.5: "1h 30m", 0.75: "45m"} {
		if got := hoursText(h); got != want {
			t.Errorf("%g: got %q, want %q", h, got, want)
		}
	}
}
