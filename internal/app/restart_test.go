package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServeUIHeaders(t *testing.T) {
	a := &App{}
	h := a.serveUI(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for path, cache := range map[string]string{
		"/":                         "no-cache",
		"/app.js":                   "no-cache",
		"/chunks/parakeet-AB12.js":  "public, max-age=31536000, immutable",
		"/ort/1.24.1/ort.jsep.wasm": "public, max-age=31536000, immutable",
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
		{[]string{"web/src/speech/stt.ts", "internal/deps/deps.go"}, "backend"},
		{[]string{"web/src/chat/chat.md"}, ""},
		{[]string{""}, ""},
	} {
		if got := restartNeeded(tc.files); got != tc.want {
			t.Errorf("restartNeeded(%q) = %q, want %q", tc.files, got, tc.want)
		}
	}
}
