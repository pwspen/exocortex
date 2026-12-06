package agent

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type codexBuffer struct{ bytes.Buffer }

func (*codexBuffer) Close() error { return nil }
func TestCodexNativeApprovals(t *testing.T) {
	h := &fakeHost{}
	cx := &Codex{host: h}
	buf := &codexBuffer{}
	p := &codexProc{owner: cx, id: "chat", chat: Chat{ID: "chat"}, stdin: buf, pending: map[string]codexApproval{}}
	cx.procs = map[string]*codexProc{"chat": p}
	for _, method := range []string{"item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval"} {
		p.request(codexRPC{ID: json.RawMessage(`"approval"`), Method: method, Params: json.RawMessage(`{"command":"curl example.test","reason":"network","permissions":{"network":{"enabled":true}}}`)})
		if len(p.pending) != 1 {
			t.Fatal("not queued")
		}
		if err := cx.Answer(Chat{ID: "chat"}, `"approval"`, Answer{Decision: "deny"}); err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if json.Unmarshal(buf.Bytes(), &response) != nil {
			t.Fatal(buf.String())
		}
		buf.Reset()
	}
}

func TestCodexMCPProcessPolicy(t *testing.T) {
	cx := fakeCodex(t)
	cx.host.(*fakeHost).tools = map[string]bool{"queue": true, "host_run": true, "prompted": false}
	chat := Chat{Servers: []ManagedServer{browser("/path with spaces/exo", "playwright-mcp", "chat"), {Name: "cad", URL: "http://127.0.0.1:9000/mcp", Token: true, Allowed: []string{"measure"}}}}
	args, env, cleanup, err := cx.processConfig(&codexProc{id: "chat", chat: chat}, hostRun{})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	config := args[len(args)-5]
	if got := args[len(args)-3]; !strings.Contains(got, `mcp_servers.playwright={command="/path with spaces/exo",args=["playwright-mcp","chat"]`) ||
		!strings.Contains(got, `default_tools_approval_mode="prompt"`) || !strings.Contains(got, `"browser_navigate"={approval_mode="approve"}`) || strings.Contains(got, "browser_run_code_unsafe") {
		t.Fatalf("bad Playwright server config: %s", got)
	}
	if got := args[len(args)-1]; !strings.Contains(got, `mcp_servers.cad={url="http://127.0.0.1:9000/mcp",bearer_token_env_var="EXO_CODEX_MCP_TOKEN",`) || !strings.Contains(got, `"measure"={approval_mode="approve"}`) || strings.Contains(got, "token\"") {
		t.Fatalf("bad URL server config: %s", got)
	}
	for _, want := range []string{`mcp_servers.exo={`, `"queue"={approval_mode="approve"}`, `"host_run"={approval_mode="approve"}`, `"prompted"={approval_mode="prompt"}`} {
		if !strings.Contains(config, want) {
			t.Fatalf("missing %s in %s", want, config)
		}
	}
	if strings.Contains(config, "token\"") || len(env) != 1 || env[0] != "EXO_CODEX_MCP_TOKEN=token" {
		t.Fatal("MCP token must stay in the child environment", args, env)
	}
}

func codexMCPRequest(method, server, tool string) codexRPC {
	params := map[string]any{"threadId": "thread", "turnId": "turn"}
	if method == "mcpServer/elicitation/request" {
		params["serverName"], params["mode"], params["message"] = server, "form", "Run the tool?"
		params["_meta"] = map[string]any{"codex_approval_kind": "mcp_tool_call", "tool_name": tool, "tool_params": map[string]string{"command": "first"}}
		params["requestedSchema"] = map[string]any{"type": "object", "properties": map[string]any{}}
	} else {
		params["isBlocking"], params["itemId"] = true, "call"
		params["questions"] = []any{map[string]any{"id": "mcp_tool_call_approval_call", "header": "Approve app tool call?", "question": "Allow the MCP server to run the tool?", "options": []any{
			map[string]string{"label": "Allow", "description": "Run the tool and continue."},
			map[string]string{"label": "Cancel", "description": "Cancel this tool call."},
		}}}
	}
	raw, _ := json.Marshal(params)
	return codexRPC{ID: json.RawMessage(`7`), Method: method, Params: raw}
}

func codexApprovalFixture() (*Codex, *codexProc, *fakeHost, *codexBuffer) {
	h := &fakeHost{tools: map[string]bool{"queue": true, "host_run": true, "prompted": false}}
	cx := &Codex{host: h}
	buf := &codexBuffer{}
	p := &codexProc{owner: cx, id: "chat", approvalPrefix: "process", session: "thread", turn: "turn", active: true, stdin: buf, pending: map[string]codexApproval{}}
	cx.procs = map[string]*codexProc{"chat": p}
	return cx, p, h, buf
}

func codexApprovalResponse(t *testing.T, buf *codexBuffer) map[string]any {
	t.Helper()
	var rpc map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rpc); err != nil {
		t.Fatal(err, buf.String())
	}
	buf.Reset()
	if rpc["id"] != float64(7) || rpc["error"] != nil {
		t.Fatal("unexpected RPC response", rpc)
	}
	return rpc["result"].(map[string]any)
}

func TestCodexMCPPreapprovedTools(t *testing.T) {
	for _, tool := range []string{"queue", "host_run"} {
		t.Run(tool, func(t *testing.T) {
			_, p, h, buf := codexApprovalFixture()
			p.handle(codexMCPRequest("mcpServer/elicitation/request", MCPServer, tool))
			if len(p.pending) != 0 || len(h.events) != 1 || h.events[0].Decision != "allow" || codexApprovalResponse(t, buf)["action"] != "accept" {
				t.Fatal("preapproved tool did not reach the gateway")
			}
		})
	}
}

func TestCodexMCPConfirmations(t *testing.T) {
	for _, method := range []string{"item/tool/requestUserInput", "mcpServer/elicitation/request"} {
		for _, decision := range []string{"allow", "deny"} {
			t.Run(method+"/"+decision, func(t *testing.T) {
				cx, p, h, buf := codexApprovalFixture()
				p.handle(codexMCPRequest(method, MCPServer, "prompted"))
				if len(p.pending) != 1 || len(h.events) != 1 || h.events[0].Ask == nil || h.events[0].Ask.Kind != "mcp" || buf.Len() != 0 {
					t.Fatal("confirmation must wait for a visible, non-command approval", h.events, buf.String())
				}
				if err := cx.Answer(Chat{ID: "chat"}, h.events[0].Ask.ID, Answer{Decision: decision}); err != nil {
					t.Fatal(err)
				}
				result := codexApprovalResponse(t, buf)
				if method == "mcpServer/elicitation/request" {
					want := "decline"
					if decision == "allow" {
						want = "accept"
					}
					if result["action"] != want {
						t.Fatal(result)
					}
				} else {
					answer := result["answers"].(map[string]any)["mcp_tool_call_approval_call"].(map[string]any)["answers"].([]any)[0]
					if decision == "allow" && answer != "Allow" || decision == "deny" && answer != "Cancel" {
						t.Fatal(result)
					}
				}
				if len(p.pending) != 0 || h.events[len(h.events)-1].Kind != "ask_done" {
					t.Fatal("approval was not cleared")
				}
			})
		}
	}
}

func TestCodexMCPApprovalIsSingleUse(t *testing.T) {
	for _, method := range []string{"item/tool/requestUserInput", "mcpServer/elicitation/request"} {
		cx, p, h, buf := codexApprovalFixture()
		req := codexMCPRequest(method, "other", "queue")
		p.handle(req)
		if len(h.events) != 1 || buf.Len() != 0 {
			t.Fatal("another server inherited exo's permissions")
		}
		if err := cx.Answer(Chat{ID: "chat"}, h.events[0].Ask.ID, Answer{Decision: "allow"}); err != nil {
			t.Fatal(err)
		}
		codexApprovalResponse(t, buf)
		p.handle(req)
		if len(p.pending) != 1 || buf.Len() != 0 {
			t.Fatal("repeat call reused a prior decision")
		}
	}
}

func TestCodexMCPInterruptedApproval(t *testing.T) {
	for _, method := range []string{"item/tool/requestUserInput", "mcpServer/elicitation/request"} {
		t.Run(method, func(t *testing.T) {
			cx, p, h, buf := codexApprovalFixture()
			req := codexMCPRequest(method, MCPServer, "prompted")
			p.handle(req)
			id := h.events[0].Ask.ID
			p.handle(codexRPC{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"thread","turn":{"id":"turn","status":"interrupted"}}`)})
			if len(p.pending) != 0 || cx.Answer(Chat{ID: "chat"}, id, Answer{Decision: "allow"}) == nil || buf.Len() != 0 {
				t.Fatal("interrupted approval remained actionable")
			}
		})
	}
}

func TestCodexUnsupportedInput(t *testing.T) {
	for _, params := range []string{
		`{"threadId":"thread","questions":[{"id":"question","question":"Pick a framework"}]}`,
		`{"threadId":"thread","serverName":"exo","mode":"url","message":"Sign in","url":"https://example.test"}`,
		`{"threadId":"thread","serverName":"exo","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"queue"},"requestedSchema":{"type":"object","properties":{"secret":{"type":"string"}}}}`,
		`{"threadId":"other","serverName":"exo","mode":"form"}`,
	} {
		_, p, h, buf := codexApprovalFixture()
		method := "mcpServer/elicitation/request"
		if strings.Contains(params, "questions") {
			method = "item/tool/requestUserInput"
		}
		p.handle(codexRPC{ID: json.RawMessage(`7`), Method: method, Params: json.RawMessage(params)})
		if len(p.pending) != 0 || len(h.events) != 0 || !strings.Contains(buf.String(), "Unsupported approval or input request "+method) {
			t.Fatal("unsupported input must fail explicitly", buf.String())
		}
	}
}

func TestCodexApprovalIDsCannotCrossRestarts(t *testing.T) {
	h := &fakeHost{}
	cx := &Codex{host: h}
	p := &codexProc{owner: cx, id: "chat", approvalPrefix: "new-process", stdin: &codexBuffer{}, pending: map[string]codexApproval{}}
	cx.procs = map[string]*codexProc{"chat": p}
	p.request(codexRPC{ID: json.RawMessage(`0`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"command":"write","reason":"approval"}`)})
	if err := cx.Answer(Chat{ID: "chat"}, "old-process:0", Answer{Decision: "allow"}); err == nil {
		t.Fatal("old process approval accepted")
	}
	if err := cx.Answer(Chat{ID: "chat"}, "new-process:0", Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
}

func TestCodexManagedServerPolicy(t *testing.T) {
	for _, tc := range []struct {
		server, tool   string
		managed, allow bool
	}{
		{"playwright", "browser_navigate", true, true},
		{"playwright", "browser_click", true, true},
		{"playwright", "browser_console_messages", true, true},
		{"playwright", "browser_snapshot", true, true},
		{"playwright", "browser_evaluate", true, false},
		{"playwright", "browser_run_code_unsafe", true, false},
		{"playwright", "browser_navigate", false, false},
		{"other", "browser_navigate", true, false},
	} {
		_, p, h, buf := codexApprovalFixture()
		if tc.managed {
			p.chat.Servers = []ManagedServer{browser("exo", "playwright-mcp")}
		}
		p.handle(codexMCPRequest("mcpServer/elicitation/request", tc.server, tc.tool))
		if len(h.events) != 1 || (h.events[0].Decision == "allow") != tc.allow || (buf.Len() > 0) != tc.allow {
			t.Fatalf("%s/%s, managed %v: %+v", tc.server, tc.tool, tc.managed, h.events)
		}
	}
}

func TestCodexPermissionGrantScope(t *testing.T) {
	cx, p, h, buf := codexApprovalFixture()
	p.handle(codexRPC{ID: json.RawMessage(`7`), Method: "item/permissions/requestApproval",
		Params: json.RawMessage(`{"itemId":"grant-item","cwd":"/work","permissions":{"network":{"enabled":true}}}`)})
	q := h.events[0].Ask
	if q.Kind != "permissions" || q.Scope != "turn" || q.Cwd != "/work" || !strings.Contains(string(q.Args), `"network"`) {
		t.Fatalf("grant review: %+v", q)
	}
	if err := cx.Answer(Chat{ID: p.id}, q.ID, Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	if r := codexApprovalResponse(t, buf); r["scope"] != "turn" {
		t.Fatal(r)
	}
	p.handle(codexRPC{ID: json.RawMessage(`7`), Method: "item/commandExecution/requestApproval",
		Params: json.RawMessage(`{"command":"ls","availableDecisions":["acceptForSession","cancel"]}`)})
	q = h.events[len(h.events)-1].Ask
	if !q.DenyOnly || cx.Answer(Chat{ID: p.id}, q.ID, Answer{Decision: "allow"}) == nil {
		t.Fatal("a session grant was presented as a single-use approval")
	}
	if err := cx.Answer(Chat{ID: p.id}, q.ID, Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	if r := codexApprovalResponse(t, buf); r["decision"] != "cancel" {
		t.Fatal(r)
	}
}
