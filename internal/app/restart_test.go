package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeUIHeaders(t *testing.T) {
	a := &App{}
	h := a.serveUI(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for path, cache := range map[string]string{
		"/":                    "no-cache",
		"/app.js":              "no-cache",
		"/chunks/chat-AB12.js": "public, max-age=31536000, immutable",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if got := w.Header().Get("Cache-Control"); got != cache {
			t.Errorf("%s: Cache-Control = %q, want %q", path, got, cache)
		}
		if w.Header().Get("Cross-Origin-Embedder-Policy") != "require-corp" ||
			w.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" {
			t.Errorf("%s: not cross-origin isolated: %v", path, w.Header())
		}
	}
}

func TestRestartNeeded(t *testing.T) {
	for _, tc := range []struct {
		files []string
		want  string
	}{
		{[]string{"README.md", "loc.svg"}, ""},
		{[]string{"web/src/app/main.tsx", "loc.svg"}, "frontend"},
		{[]string{"web/src/chat/chat.css", "internal/app/server.go"}, "backend"},
		{[]string{"internal/app/allowlist.json"}, "backend"},
		{[]string{"web/assets.go"}, "backend"},
		{[]string{"web/src/chat/sync.ts", "internal/deps/deps.go"}, "backend"},
		{[]string{"web/src/chat/chat.md"}, ""},
		{[]string{""}, ""},
	} {
		if got := restartNeeded(tc.files); got != tc.want {
			t.Errorf("restartNeeded(%q) = %q, want %q", tc.files, got, tc.want)
		}
	}
}

func TestServiceLabelKnowsLaunchdAndSystemd(t *testing.T) {
	for _, v := range []string{"XPC_SERVICE_NAME", "EXO_SERVICE_LABEL", "INVOCATION_ID"} {
		t.Setenv(v, "")
	}
	if got := serviceLabel(); got != "" {
		t.Fatalf("a shell start is not a service: %q", got)
	}
	t.Setenv("EXO_SERVICE_LABEL", "dev.exo.serve")
	if got := serviceLabel(); got != "" {
		t.Fatalf("the label alone, as the script exports it, is not a service: %q", got)
	}
	t.Setenv("INVOCATION_ID", "abc")
	if got := serviceLabel(); got != "dev.exo.serve" {
		t.Fatalf("systemd start: %q", got)
	}
	t.Setenv("XPC_SERVICE_NAME", "dev.exo.mac")
	if got := serviceLabel(); got != "dev.exo.mac" {
		t.Fatalf("launchd start: %q", got)
	}
}

func TestScopeArgvOnlyUnderSystemd(t *testing.T) {
	argv := []string{"podman", "start", "exo-x"}
	scoped := "/usr/bin/systemd-run --user --scope --quiet --collect podman start exo-x"
	for _, c := range []struct {
		goos, invocation, run, want string
	}{
		{"linux", "abc", "/usr/bin/systemd-run", scoped},
		{"linux", "", "/usr/bin/systemd-run", "podman start exo-x"},
		{"linux", "abc", "", "podman start exo-x"},
		{"darwin", "abc", "/usr/bin/systemd-run", "podman start exo-x"},
	} {
		if got := strings.Join(scopeArgv(c.goos, c.invocation, c.run, argv), " "); got != c.want {
			t.Errorf("%s invocation=%q run=%q: %q, want %q", c.goos, c.invocation, c.run, got, c.want)
		}
	}
}
