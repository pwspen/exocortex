package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func mcpPost(t *testing.T, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	t.Setenv("EXO_HOME", t.TempDir())
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+mcpToken(""))
	(&App{}).serveMCP(w, r)
	var out map[string]any
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, out
}

func TestMCP(t *testing.T) {
	_, out := mcpPost(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if res := out["result"].(map[string]any); res["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize should echo the client's version: %v", out)
	}
	if code, _ := mcpPost(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		t.Fatalf("a notification gets 202, got %d", code)
	}
	_, out = mcpPost(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	// exo's five own tools, the public GPU catalog, the preview server and project services.
	if tools := out["result"].(map[string]any)["tools"].([]any); len(tools) != 8 {
		t.Fatalf("got %v", tools)
	}
	call := func(args string) map[string]any {
		_, out := mcpPost(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"propose","arguments":`+args+`}}`)
		return out["result"].(map[string]any)
	}
	if res := call(`{"plans":[]}`); res["isError"] != true {
		t.Fatal("no plans should be an error")
	}
	six := `{"plans":[` + strings.Repeat(`{"title":"x","detail":"y"},`, 5) + `{"title":"x","detail":"y"}]}`
	four := `{"plans":[` + strings.Repeat(`{"title":"x","detail":"y"},`, 3) + `{"title":"x","detail":"y"}]}`
	if res := call(four); res["isError"] != true {
		t.Fatal("plans must stop at three")
	}
	if res := call(six); res["isError"] != true {
		t.Fatal("six plans should be an error")
	}
	if res := call(`{"plans":[{"title":"Do it","detail":"Why."}]}`); res["isError"] != false {
		t.Fatalf("one plan is enough: %v", res)
	}
	if _, out := mcpPost(t, `{"jsonrpc":"2.0","id":4,"method":"nope"}`); out["error"] == nil {
		t.Fatal("an unknown method should be an error")
	}
}

func TestTurnProposal(t *testing.T) {
	var ps pending[Proposal]
	first := ps.add(Proposal{Options: []Option{{Label: "A"}}}, time.Hour)
	last := ps.add(Proposal{Plan: true, Options: []Option{{Label: "B"}}}, time.Hour)
	m := Msg{Tools: []Tool{
		{Name: "execute", Output: "Shown. (exo proposal " + first + ")"},
		{Name: "mcp__exo__propose", Output: "Shown. (exo proposal " + last + ")"},
		{Name: "Read", Output: "(exo proposal 000000000000)"},
	}}
	p := turnProposal(&ps, m)
	if p == nil || !p.Plan || p.Options[0].Label != "B" {
		t.Fatalf("the turn's last proposal should win, got %+v", p)
	}
	if turnProposal(&ps, m) != nil {
		t.Fatal("a proposal is claimed once")
	}
	if got := toolInput("Read", json.RawMessage(`{"file_path":"a.go"}`)); got != "a.go" {
		t.Fatalf("got %q", got)
	}
}

// Claude Code drops every tool of a server if one schema's required is null.
func TestToolSchemasListRequiredAsArrays(t *testing.T) {
	schemas := map[string]any{}
	for _, tool := range append(slices.Clone(mcpTools), searchTool, readChatTool) {
		schemas[tool["name"].(string)] = tool["inputSchema"]
	}
	for _, in := range integrations {
		for _, tool := range in.Tools {
			schemas[tool.Name] = tool.Schema
		}
	}
	for name, schema := range schemas {
		b, err := json.Marshal(schema)
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]json.RawMessage
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		if r, ok := s["required"]; ok && !strings.HasPrefix(string(r), "[") {
			t.Errorf("%s: required is %s", name, r)
		}
	}
}
