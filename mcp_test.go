package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	if tools := out["result"].(map[string]any)["tools"].([]any); len(tools) != 4 {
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

func TestOcTurnReadsContent(t *testing.T) {
	state := `{"status":"completed","input":{"code":"tools.exo.propose()"},"content":[{"type":"text","text":"Shown. (exo proposal 0123456789ab)"}]}`
	var msg ocMessage
	if err := json.Unmarshal([]byte(`{"type":"assistant","content":[{"type":"tool","name":"execute","state":`+state+`}]}`), &msg); err != nil {
		t.Fatal(err)
	}
	m := ocTurn([]ocMessage{msg}, Msg{})
	if len(m.Tools) != 1 || !strings.Contains(m.Tools[0].Output, "exo proposal 0123456789ab") {
		t.Fatalf("OpenCode 2 puts tool results in content, got %+v", m.Tools)
	}
}
