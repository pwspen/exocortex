package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain keeps tests that don't set EXO_HOME away from the real ~/.exo,
// where the API token would otherwise be made.
func TestMain(m *testing.M) {
	// Exercise the real CLI startup in a subprocess with its own EXO_HOME.
	if os.Getenv("EXO_TEST_CLI") == "1" {
		Main()
		os.Exit(0)
	}
	dir, err := os.MkdirTemp("", "exo-test-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("EXO_HOME", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func guarded(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	(&App{}).guard(ok).ServeHTTP(w, r)
	return w
}

func TestAPINeedsToken(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	tok, err := apiToken()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(tokenPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the token file is private: %v %v", st, err)
	}
	if w := guarded(t, httptest.NewRequest("GET", "http://127.0.0.1:7777/api/state", nil)); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token is refused, got %d", w.Code)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:7777/api/state", nil)
	r.AddCookie(&http.Cookie{Name: tokenCookie, Value: tok})
	if w := guarded(t, r); w.Code != http.StatusOK {
		t.Fatalf("the cookie gets in, got %d", w.Code)
	}
	r = httptest.NewRequest("GET", "http://127.0.0.1:7777/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	if w := guarded(t, r); w.Code != http.StatusOK {
		t.Fatalf("the bearer token gets in, got %d", w.Code)
	}
	r = httptest.NewRequest("GET", "http://127.0.0.1:7777/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+mcpToken("x"))
	if w := guarded(t, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("an MCP token isn't the API token, got %d", w.Code)
	}
	w := guarded(t, httptest.NewRequest("GET", "http://127.0.0.1:7777/?token="+tok, nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || !strings.Contains(w.Header().Get("Set-Cookie"), "HttpOnly") {
		t.Fatalf("the sign-in link sets the cookie and drops the token: %d %v", w.Code, w.Header())
	}
	if w := guarded(t, httptest.NewRequest("GET", "http://127.0.0.1:7777/?token=nope", nil)); w.Code != http.StatusForbidden {
		t.Fatalf("a wrong link is refused, got %d", w.Code)
	}
	if h := guarded(t, httptest.NewRequest("GET", "http://127.0.0.1:7777/", nil)).Header(); h.Get("X-Frame-Options") != "DENY" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("the app can't be framed: %v", h)
	}
}

func TestContainersOnlyReachMCP(t *testing.T) {
	r := httptest.NewRequest("GET", "http://host.containers.internal:7777/api/state", nil)
	tok, _ := apiToken()
	r.Header.Set("Authorization", "Bearer "+tok)
	if w := guarded(t, r); w.Code != http.StatusForbidden {
		t.Fatalf("a container can't reach the API even with the token, got %d", w.Code)
	}
	r = httptest.NewRequest("POST", "http://host.containers.internal:7777/mcp", strings.NewReader("{}"))
	if w := guarded(t, r); w.Code != http.StatusOK {
		t.Fatalf("a container reaches MCP, got %d", w.Code)
	}
}

func TestMCPToken(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	r := httptest.NewRequest("POST", "/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+mcpToken("2611071346-ddaed861"))
	if chat, ok := mcpChat(r); !ok || chat != "2611071346-ddaed861" {
		t.Fatalf("a chat's token names it: %q %v", chat, ok)
	}
	forged := strings.Replace(mcpToken("a"), "a.", "b.", 1)
	r.Header.Set("Authorization", "Bearer "+forged)
	if _, ok := mcpChat(r); ok {
		t.Fatal("one chat's token can't be relabeled as another's")
	}
	w := httptest.NewRecorder()
	(&App{}).serveMCP(w, httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("MCP without a token is refused, got %d", w.Code)
	}
}

func TestSiteStaysInProject(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Project{Repo: repo, Path: "."}
	for site, ok := range map[string]bool{"": true, "site": true, "..": false, "../..": false, "/": false} {
		if err := os.WriteFile(filepath.Join(repo, "exo.json"), []byte(`{"site":"`+site+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		r, err := openSite(p)
		if (err == nil) != ok {
			t.Errorf("site %q: opened %v, want %v", site, err == nil, ok)
		}
		if r != nil {
			_ = r.Close()
		}
	}
	if err := os.Symlink(root, filepath.Join(repo, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "exo.json"), []byte(`{"site":"out"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := openSite(p); err == nil {
		_ = r.Close()
		t.Error("a link out of the project isn't a site")
	}
}
