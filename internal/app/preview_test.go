package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestPreviewGuard(t *testing.T) {
	t.Setenv("EXO_NO_AUTH", "1")
	a := &App{previewMode: true}
	calls := 0
	h := a.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, path string
		code         int
	}{{"GET", "/api/state", 204}, {"POST", "/api/chats", 403}, {"GET", "/mcp", 403}, {"POST", "/api/tasks", 403}} {
		r := httptest.NewRequest(tc.method, "http://127.0.0.1:7777"+tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("mutation reached handler: %d calls", calls)
	}
}

func TestPreviewSnapshot(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	if _, err := git(repo, "init"); err != nil {
		t.Fatal(err)
	}
	repo, err := repoRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	p := Project{Slug: "test", Name: "Test", Repo: repo}
	c := Chat{ID: "chat", Project: p.Slug, Title: "Example", Session: "secret-session", Source: "private-path", Worktree: "original-worktree", Status: "ready"}
	if err := jsonfile.Write(filepath.Join(chatLogDir(p, c.ID), "chat.json"), c); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, msgs: map[string][]Msg{}, turns: map[string][]Turn{}}
	if err := a.savePreview(repo); err != nil {
		t.Fatal(err)
	}
	var s previewSnapshot
	if err := jsonfile.Read(snapshotPath(repo), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Projects) != 1 || s.Projects[0].Repo != "" || len(s.Chats) != 1 || s.Chats[0].Title != "Example" {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
	var original Chat
	if err := jsonfile.Read(filepath.Join(chatLogDir(p, c.ID), "chat.json"), &original); err != nil {
		t.Fatal(err)
	}
	if original.Session != c.Session || original.Worktree != c.Worktree {
		t.Fatal("source chat changed")
	}
}
