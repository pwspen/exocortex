package app

import (
	"strings"
	"testing"
)

func TestEffectiveServersDistinguishNoneFromDefault(t *testing.T) {
	if got := effectiveServers(nil); len(got) != 1 || got[0].Name != "playwright" {
		t.Fatalf("nil list should be the built-ins, got %+v", got)
	}
	if got := effectiveServers([]MCPServer{}); len(got) != 0 {
		t.Fatalf("an empty list is an explicit choice of none, got %+v", got)
	}
}

func TestValidateServers(t *testing.T) {
	cad := MCPServer{Name: "cad", Command: []string{"cad-cli", "mcp"}, Allowed: []string{"measure"}}
	if err := validateServers([]MCPServer{cad, {Name: "docs", URL: "http://127.0.0.1:9000/mcp"}}); err != nil {
		t.Fatal(err)
	}
	for want, list := range map[string][]MCPServer{
		"lowercase":   {{Name: "CAD", Command: []string{"x"}}},
		"exo's own":   {{Name: "exo", URL: "http://127.0.0.1:1/mcp"}},
		"two MCP":     {cad, cad},
		"not both":    {{Name: "cad", Command: []string{"x"}, URL: "http://127.0.0.1:1/mcp"}},
		"or a URL":    {{Name: "cad"}},
		"https URL":   {{Name: "cad", URL: "file:///etc/passwd"}},
		"empty arg":   {{Name: "cad", Command: []string{"x", ""}}},
		"tool name":   {{Name: "cad", Command: []string{"x"}, Allowed: []string{"a b"}}},
		"invalid too": {{Name: "cad", Command: []string{"x"}, Allowed: []string{""}}},
	} {
		if err := validateServers(list); err == nil || !strings.Contains(err.Error(), strings.Fields(want)[0]) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

// A chat gets the servers its project has, with the command's placeholders
// filled in for where it runs and what the person allowed carried over.
func TestChatServersResolveForTheChat(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", MCPServers: []MCPServer{
		{Name: "playwright", Command: []string{"${exo}", "playwright-mcp", "${home}", "${chat}", "${dir}", "${mcp}"}, Allowed: []string{"browser_navigate"}},
		{Name: "cad", Command: []string{"cad-cli", "mcp", "--root", "${dir}"}, Projects: []string{"shop"}, Allowed: []string{"measure"}},
		{Name: "docs", URL: "http://127.0.0.1:9000/mcp", Projects: []string{"other"}},
	}}}
	got := a.chatServers(Chat{ID: "c1", Project: "shop"}, "/wt/shop", hostSandbox{})
	if len(got) != 2 || got[0].Name != "playwright" || got[1].Name != "cad" {
		t.Fatalf("got %+v", got)
	}
	exo, _ := hostSandbox{}.Exo()
	if pw := got[0].Command; len(pw) != 6 || pw[0] != exo || pw[2] != exoHome() || pw[3] != "c1" || pw[4] != "/wt/shop" || pw[5] != "http://127.0.0.1:7777/mcp" {
		t.Fatalf("playwright command %q", pw)
	}
	if cad := got[1]; strings.Join(cad.Command, " ") != "cad-cli mcp --root /wt/shop" || len(cad.Allowed) != 1 || cad.Allowed[0] != "measure" {
		t.Fatalf("cad %+v", cad)
	}
	if got := a.chatServers(Chat{ID: "c2", Project: "other"}, "/wt/other", hostSandbox{}); len(got) != 2 || got[1].Name != "docs" || got[1].URL == "" || got[1].Command != nil {
		t.Fatalf("other project got %+v", got)
	}
}
