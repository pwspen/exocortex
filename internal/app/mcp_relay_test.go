package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// fakeMCPServer is a stdio MCP server with one tool, echo, marked read-only,
// that repeats its arguments, and a crash method that exits without answering.
func fakeMCPServer() {
	sc := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var m rpcMessage
		if json.Unmarshal(sc.Bytes(), &m) != nil || !m.isRequest() {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		switch m.Method {
		case "initialize":
			reply["result"] = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			reply["result"] = map[string]any{"tools": []map[string]any{{"name": "echo", "inputSchema": map[string]any{"type": "object"},
				"annotations": map[string]any{"readOnlyHint": true}}}}
		case "tools/call":
			reply["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": string(m.Params)}}}
		case "crash":
			os.Exit(3)
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "no such method"}
		}
		_ = out.Encode(reply)
	}
}

func TestRelayFrontsAServerOnHome(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_TEST_MCP", "1")
	a := &App{
		cfg:   Config{Listen: "127.0.0.1:7777", MCPServers: []MCPServer{{Name: "cad", Host: true, Command: []string{self}, Projects: []string{"shop"}}}},
		chats: map[string]*Chat{"c1": {ID: "c1", Project: "shop"}, "c2": {ID: "c2", Project: "other"}},
	}
	defer a.stopRelays()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp/servers/{name}", a.serveRelay)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	post := func(token, name, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp/servers/"+name, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	c1 := mcpToken("c1")
	if code, _ := post("c1.wrong", "cad", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusUnauthorized {
		t.Fatalf("bad token got %d", code)
	}
	if code, _ := post(mcpToken("c2"), "cad", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusNotFound {
		t.Fatalf("a chat of another project got %d", code)
	}
	if code, _ := post(c1, "other", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusNotFound {
		t.Fatalf("an unknown server got %d", code)
	}
	code, out := post(c1, "cad", `{"jsonrpc":"2.0","id":"init-1","method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if code != http.StatusOK || out["id"] != "init-1" || !strings.Contains(fmt.Sprint(out["result"]), "fake") {
		t.Fatalf("initialize got %d %v", code, out)
	}
	if code, _ := post(c1, "cad", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		t.Fatalf("initialized notification got %d", code)
	}
	// Concurrent calls from two clients get their own answers back, whatever ids they used.
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"n":%d}}}`, i)
			code, out := post(c1, "cad", body)
			if code != http.StatusOK || fmt.Sprint(out["id"]) != "7" || !strings.Contains(fmt.Sprint(out["result"]), fmt.Sprintf(`"n":%d`, i)) {
				t.Errorf("call %d got %d %v", i, code, out)
			}
		}()
	}
	wg.Wait()
	if _, out := post(c1, "cad", `{"jsonrpc":"2.0","id":2,"method":"nope"}`); !strings.Contains(fmt.Sprint(out["error"]), "no such method") {
		t.Fatalf("server error not passed through: %v", out)
	}
	// A server that dies fails the waiting call and is started again next time.
	if _, out := post(c1, "cad", `{"jsonrpc":"2.0","id":3,"method":"crash"}`); !strings.Contains(fmt.Sprint(out["error"]), "exited") {
		t.Fatalf("crash got %v", out)
	}
	if code, out := post(c1, "cad", `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`); code != http.StatusOK || !strings.Contains(fmt.Sprint(out["result"]), "echo") {
		t.Fatalf("after a crash got %d %v", code, out)
	}
}

func TestValidateHostServers(t *testing.T) {
	if err := validateServers([]MCPServer{{Name: "cad", Host: true, Command: []string{"${exo}", "x", "${home}"}}}); err != nil {
		t.Fatal(err)
	}
	for want, s := range map[string]MCPServer{
		"needs a command": {Name: "cad", Host: true, URL: "http://127.0.0.1:1/mcp"},
		"only use":        {Name: "cad", Host: true, Command: []string{"x", "${dir}"}},
	} {
		if err := validateServers([]MCPServer{s}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

// A server on Home reaches the chat as exo's relay URL with the chat's token,
// never as a command to start where the chat runs.
func TestChatServersRelayHostServers(t *testing.T) {
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", MCPServers: []MCPServer{{Name: "cad", Host: true, Command: []string{"cad-cli"}, Allowed: []string{"measure"}}}}}
	got := a.chatServers(Chat{ID: "c1", Project: "shop"}, "/wt", hostSandbox{})
	if len(got) != 1 || got[0].URL != "http://127.0.0.1:7777/mcp/servers/cad" || !got[0].Token || got[0].Command != nil || got[0].Allowed[0] != "measure" {
		t.Fatalf("got %+v", got)
	}
}
