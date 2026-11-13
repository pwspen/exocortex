package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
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
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run}, hub: &Hub{}}
	return a, fake, run
}

func callTool(t *testing.T, a *App, tool, args string) (string, bool) {
	t.Helper()
	res, _ := a.mcpCall("", "tools/call", json.RawMessage(`{"name":"`+tool+`","arguments":`+args+`}`))
	m := res.(map[string]any)
	return m["content"].([]any)[0].(map[string]any)["text"].(string), m["isError"].(bool)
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
	if got := <-run.sent; !strings.HasSuffix(got, "\n\nThe person declined a.\n\nThe person declined b.") {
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
	for _, tool := range a.gatewayList("c") {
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
	if err := saveSecret(runpodSecret, ""); err != nil || len(a.gatewayList("c")) != 0 || a.runpodMeter() != nil {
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
