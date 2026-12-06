package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A command is started on Home, asked for its tools and stopped; what it
// prints on stderr explains a failure.
func TestProbeCommand(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_TEST_MCP", "1")
	probe, err := probeServer(context.Background(), MCPServer{Name: "cad", Command: []string{self}})
	if err != nil || probe.Name != "fake" || len(probe.Tools) != 1 || probe.Tools[0].Name != "echo" || !probe.Tools[0].ReadOnly {
		t.Fatalf("got %+v, %v", probe, err)
	}
	if _, err := probeServer(context.Background(), MCPServer{Name: "cad", Command: []string{"no-such-mcp-command"}}); err == nil || !strings.Contains(err.Error(), "couldn't start") {
		t.Fatalf("missing command: %v", err)
	}
	if _, err := probeServer(context.Background(), MCPServer{Name: "cad", Command: []string{"sh", "-c", "echo no license >&2; exit 1"}}); err == nil || !strings.Contains(err.Error(), "no license") {
		t.Fatalf("failing command: %v", err)
	}
	probe, err = probeServer(context.Background(), MCPServer{Name: "cad", Command: []string{"cad", "--root", "${dir}"}})
	if err != nil || probe.Skipped == "" || probe.Tools == nil {
		t.Fatalf("a chat placeholder should skip the probe, got %+v, %v", probe, err)
	}
}

// A URL is probed over streamable HTTP, an event-stream answer and a session
// id included, and something else on the port is named for what it is.
func TestProbeURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", func(w http.ResponseWriter, r *http.Request) {
		var m rpcMessage
		_ = json.NewDecoder(r.Body).Decode(&m)
		switch m.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s1")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"protocolVersion\":\"2025-06-18\",\"serverInfo\":{\"name\":\"docs\",\"version\":\"2\"}}}\n\n", m.ID)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "s1" {
				http.Error(w, "no session", http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"search","annotations":{"readOnlyHint":true}},{"name":"write"}]}}`, m.ID)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	probe, err := probeServer(context.Background(), MCPServer{Name: "docs", URL: srv.URL + "/mcp"})
	if err != nil || probe.Name != "docs" || len(probe.Tools) != 2 || !probe.Tools[0].ReadOnly || probe.Tools[1].ReadOnly {
		t.Fatalf("got %+v, %v", probe, err)
	}
	if _, err := probeServer(context.Background(), MCPServer{Name: "docs", URL: srv.URL + "/other"}); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("wrong path: %v", err)
	}

	// An app's own control port answers in raw JSON, not HTTP.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(`{"error":"unauthorized","ok":false}` + "\n"))
			_ = conn.Close()
		}
	}()
	if _, err := probeServer(context.Background(), MCPServer{Name: "cad", URL: "http://" + ln.Addr().String()}); err == nil || !strings.Contains(err.Error(), "control port") {
		t.Fatalf("control port: %v", err)
	}
}

// Servers come from each client's config, named for exo, without what
// exo already has and without env or headers.
func TestImportableServers(t *testing.T) {
	home := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".claude.json", `{"mcpServers":{"SolidCraft":{"type":"stdio","command":"/Apps/solidcraft-cli","args":["mcp"],"env":{"KEY":"x"}},
		"playwright":{"command":"npx","args":["pw"]}},
		"projects":{"/p/shop":{"mcpServers":{"docs":{"type":"http","url":"http://127.0.0.1:9/mcp","headers":{"Authorization":"x"}}}}}}`)
	write(".cursor/mcp.json", `{"mcpServers":{"cad-again":{"command":"/Apps/solidcraft-cli","args":["mcp"]},"exo":{"command":"exo"}}}`)
	write(".codex/config.toml", "[mcp_servers.notes]\ncommand = \"notes-mcp\"\nargs = [\"--stdio\"]\n[mcp_servers.notes.env]\nTOKEN = \"x\"\n")
	if got := importableServers(t.TempDir(), nil); got == nil {
		t.Fatal("nothing found should be an empty list, not null")
	}
	got := importableServers(home, builtinServers)
	var lines []string
	for _, s := range got {
		lines = append(lines, fmt.Sprintf("%s %s %q %s %v %v", s.Source, s.Name, s.Command, s.URL, s.Host, s.Dropped))
	}
	want := []string{
		`Claude Code solidcraft ["/Apps/solidcraft-cli" "mcp"]  true [env]`,
		`Claude Code in shop docs [] http://127.0.0.1:9/mcp false [headers]`,
		`Codex notes ["notes-mcp" "--stdio"]  true [env]`,
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(lines, "\n"))
	}
}
