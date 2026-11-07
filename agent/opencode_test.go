package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestOpenCodeConfig(t *testing.T) {
	raw := opencodeConfig([]string{"go"}, "http://127.0.0.1:7777/mcp", "token", map[string]bool{"ask": true, "runpod_rent": false})
	var cfg struct {
		Permission struct {
			Bash     map[string]string `json:"bash"`
			Question string            `json:"question"`
			Any      string            `json:"exo_*"`
			Ask      string            `json:"exo_ask"`
			Rent     string            `json:"exo_runpod_rent"`
		} `json:"permission"`
		MCP struct {
			Servers map[string]struct {
				URL string `json:"url"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	b := cfg.Permission.Bash
	if b["*"] != "ask" || b["go"] != "allow" || b["go *"] != "allow" {
		t.Fatalf("got %v", b)
	}
	if cfg.Permission.Question != "deny" || cfg.MCP.Servers["exo"].URL != "http://127.0.0.1:7777/mcp" {
		t.Fatalf("exo's tools should replace OpenCode's question tool: %s", raw)
	}
	if p := cfg.Permission; p.Any != "ask" || p.Ask != "allow" || p.Rent != "ask" {
		t.Fatalf("exo's tools should follow their policies, asking for unknown ones: %s", raw)
	}
	// The last matching rule wins, so each catch-all has to come first.
	if !strings.Contains(raw, `"bash":{"*":"ask",`) || strings.Index(raw, `"exo_*"`) > strings.Index(raw, `"exo_ask"`) {
		t.Fatalf("catch-all is not first: %s", raw)
	}
}

func TestEffortModel(t *testing.T) {
	for _, tc := range []struct {
		model, effort, variant string
	}{
		{"openai/gpt#low", "", "low"},
		{"openrouter/anthropic/claude", "high", "high"},
		{"openai/gpt#low", "max", "max"},
		{"openai/gpt", "", ""},
	} {
		ref := effortModel(Chat{Model: tc.model, Effort: tc.effort})
		if ref["variant"] != tc.variant || strings.Contains(ref["id"], "#") || ref["providerID"] == "" {
			t.Errorf("%+v: %v", tc, ref)
		}
	}
}

func TestOpenCodeEfforts(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "nested package")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/model" {
			if got := r.URL.Query().Get("location[directory]"); got != directory {
				t.Errorf("catalog directory = %q, want %q", got, directory)
			}
			_, _ = w.Write([]byte(`{"data":[
				{"id":"gpt","providerID":"openai","enabled":true,"variants":[{"id":"high"},{"id":"low"},{"id":"deep"},{"id":"xhigh"}]},
				{"id":"local","providerID":"ollama","enabled":true,"variants":[]}
			]}`))
		}
	}))
	defer srv.Close()
	o := fakeOpenCode(srv.URL)
	got, err := o.Efforts("openai/gpt#high", directory)
	if err != nil || !reflect.DeepEqual(got, []string{"low", "high", "xhigh"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := o.Efforts("ollama/local", directory); err != nil || len(got) != 0 {
		t.Fatalf("non-reasoning model: %v, %v", got, err)
	}
	if _, err := o.Efforts("openai/missing", directory); err == nil {
		t.Fatal("missing model should not silently look unsupported")
	}
}

func TestOpenCodeSendsEffortBeforePrompt(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, effort := range []string{"", "high"} {
			dir := t.TempDir()
			c := Chat{ID: "c", Model: "openai/gpt", Effort: effort, Worktree: dir, Dir: dir}
			if existing {
				c.Session = "s"
			}
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.Method+" "+r.URL.Path)
				switch {
				case r.Method == "POST" && (r.URL.Path == "/api/session" || strings.HasSuffix(r.URL.Path, "/model")):
					var body struct{ Model map[string]string }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body.Model["variant"] != effort {
						t.Errorf("model = %v, want effort %q", body.Model, effort)
					}
					_, _ = w.Write([]byte(`{"data":{"id":"s"}}`))
				case strings.HasSuffix(r.URL.Path, "/prompt"):
					// Stop before the watcher: this test needs no agent or polling.
					http.Error(w, "test prompt", http.StatusBadRequest)
				case strings.HasSuffix(r.URL.Path, "/message"):
					_, _ = w.Write([]byte(`{"data":[],"cursor":{}}`))
				}
			}))
			o := fakeOpenCode(srv.URL)
			_, err := o.Send(c, nil, "hello", nil)
			srv.Close()
			if err == nil || !strings.Contains(err.Error(), "test prompt") {
				t.Fatalf("unexpected result: %v", err)
			}
			model := slices.Index(calls, "POST /api/session/s/model")
			prompt := slices.Index(calls, "POST /api/session/s/prompt")
			if model < 0 || prompt <= model {
				t.Fatalf("effort was not selected before the prompt: %v", calls)
			}
		}
	}
}

func TestOcTurnsGroupsByModel(t *testing.T) {
	msg := func(kind, model string, cost float64, in, out int64) ocMessage {
		m := ocMessage{Type: kind, Cost: cost}
		m.Model.Provider, m.Model.ID = "openrouter", model
		m.Tokens.Input, m.Tokens.Output, m.Tokens.Reasoning = in, out, 1
		m.Tokens.Cache.Read = 100
		return m
	}
	got := ocTurns([]ocMessage{msg("assistant", "a", 0.5, 1, 2), msg("idle", "", 0, 0, 0), msg("assistant", "a", 0.25, 3, 4), msg("assistant", "b", 1, 5, 6)})
	want := []Turn{
		{Model: "openrouter/a", Billing: BillingAPI, Cost: 0.75, Input: 4, Output: 8, CacheRead: 200},
		{Model: "openrouter/b", Billing: BillingAPI, Cost: 1, Input: 5, Output: 7, CacheRead: 100},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestOcTurnReadsContent(t *testing.T) {
	state := `{"status":"completed","input":{"code":"tools.exo.propose()"},"content":[{"type":"text","text":"Shown. (exo proposal 0123456789ab)"}]}`
	var msg ocMessage
	if err := json.Unmarshal([]byte(`{"type":"assistant","content":[{"type":"tool","name":"execute","state":`+state+`}]}`), &msg); err != nil {
		t.Fatal(err)
	}
	m := fakeOpenCode("").turn([]ocMessage{msg}, Msg{})
	if len(m.Tools) != 1 || !strings.Contains(m.Tools[0].Output, "exo proposal 0123456789ab") {
		t.Fatalf("OpenCode 2 puts tool results in content, got %+v", m.Tools)
	}
}

func fakeOpenCode(url string) *OpenCode {
	o := &OpenCode{host: &fakeHost{}, url: url}
	allow, tools := o.host.Allowed()
	mcp, token := o.host.MCP("")
	o.config = opencodeConfig(allow, mcp, token, tools)
	return o
}
