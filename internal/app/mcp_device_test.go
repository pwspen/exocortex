package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDeviceTailnet answers whois for Home, 100.64.0.1, and a stranger,
// 100.64.0.2, on the same account.
func fakeDeviceTailnet(t *testing.T) {
	t.Helper()
	fakeTailnet(t)
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	script := `#!/bin/sh
case "$1" in
status) echo '{"Self":{"DNSName":"mac.ts.net.","UserID":7}}' ;;
whois)
  case "$3" in
  100.64.0.1) echo '{"Node":{"Name":"home.ts.net."},"UserProfile":{"ID":7,"LoginName":"me@example.com"}}' ;;
  100.64.0.2) echo '{"Node":{"Name":"laptop.ts.net."},"UserProfile":{"ID":7,"LoginName":"me@example.com"}}' ;;
  esac ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// deviceServer is an idle exo following home.ts.net whose Claude Code has a
// cad server, behind a stand-in for Tailscale Serve that says the caller is from.
func deviceServer(t *testing.T, from *string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_TEST_MCP", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	claude, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"cad": map[string]any{"command": self}, "web": map[string]any{"url": "http://127.0.0.1:1/mcp"}}})
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), claude, 0o600); err != nil {
		t.Fatal(err)
	}
	device := &App{role: roleIdle, homeAt: "home.ts.net"}
	t.Cleanup(device.stopRelays)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/device/mcp", device.serveDeviceOffers)
	mux.HandleFunc("POST /api/device/mcp/{name}", device.serveDeviceMCP)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-For", *from)
		r.Header.Set("Tailscale-User-Login", "me@example.com")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

// A chat reaches a server on a device through Home's relay, and the device
// answers only its Home and runs only what its own clients set up.
func TestRelayForwardsToADevice(t *testing.T) {
	fakeDeviceTailnet(t)
	from := "100.64.0.1"
	device := deviceServer(t, &from)
	a := &App{
		cfg:   Config{Listen: "127.0.0.1:7777", MCPServers: []MCPServer{{Name: "cad", Device: device}, {Name: "evil", Device: device}}},
		chats: map[string]*Chat{"c1": {ID: "c1", Project: "shop"}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp/servers/{name}", a.serveRelay)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	post := func(name, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp/servers/"+name, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+mcpToken("c1"))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, fmt.Sprint(out)
	}
	if code, out := post("cad", `{"jsonrpc":"2.0","id":"i","method":"initialize"}`); code != http.StatusOK || !strings.Contains(out, "fake") || !strings.Contains(out, "id:i") {
		t.Fatalf("initialize got %d %s", code, out)
	}
	if code, out := post("cad", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo","arguments":{"n":1}}}`); code != http.StatusOK || !strings.Contains(out, `"n":1`) {
		t.Fatalf("call got %d %s", code, out)
	}
	if code, _ := post("evil", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusNotFound {
		t.Fatalf("a name the device's clients don't have got %d", code)
	}
	from = "100.64.0.2"
	if code, _ := post("cad", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); code != http.StatusForbidden {
		t.Fatalf("a caller other than Home got %d", code)
	}
}

func TestDeviceImportsOfferCommandsOnly(t *testing.T) {
	fakeDeviceTailnet(t)
	from := "100.64.0.1"
	device := deviceServer(t, &from)
	got := deviceImports(t.Context(), []ServerDevice{{Host: device, Name: "mac"}}, nil)
	if len(got) != 1 || got[0].Name != "cad" || got[0].Device != device || got[0].Command != nil || !strings.Contains(got[0].Source, "Claude Code on mac") {
		t.Fatalf("got %+v", got)
	}
	if got := deviceImports(t.Context(), []ServerDevice{{Host: device}}, []MCPServer{{Name: "cad"}}); len(got) != 0 {
		t.Fatalf("a name Home has came back: %+v", got)
	}
}

func TestValidateDeviceServers(t *testing.T) {
	if err := validateServers([]MCPServer{{Name: "cad", Device: "mac.ts.net"}}); err != nil {
		t.Fatal(err)
	}
	for want, s := range map[string]MCPServer{
		"takes no command": {Name: "cad", Device: "mac.ts.net", Command: []string{"x"}},
		"tailnet name":     {Name: "cad", Device: "https://mac"},
	} {
		if err := validateServers([]MCPServer{s}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", MCPServers: []MCPServer{{Name: "cad", Device: "mac.ts.net"}}}}
	got := a.chatServers(Chat{ID: "c1"}, "/wt", hostSandbox{})
	if len(got) != 1 || got[0].URL != "http://127.0.0.1:7777/mcp/servers/cad" || !got[0].Token {
		t.Fatalf("got %+v", got)
	}
}
