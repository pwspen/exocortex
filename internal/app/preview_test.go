package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, msgs: map[string][]Msg{}}
	t.Cleanup(a.closeHistory)
	if err := a.storeChat(c, nil, nil); err != nil {
		t.Fatal(err)
	}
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
	db, _ := a.historyDB()
	b, err := db.Resolve(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &original); err != nil {
		t.Fatal(err)
	}
	if original.Session != c.Session || original.Worktree != c.Worktree {
		t.Fatal("source chat changed")
	}
}

func TestPreviewSeedsEmptyWithoutProjects(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	if _, err := git(repo, "init"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "preview.json")
	if err := seedPreview(repo, path); err != nil {
		t.Fatalf("a repo the source home doesn't know still previews: %v", err)
	}
	var s previewSnapshot
	if err := jsonfile.Read(path, &s); err != nil || s.Version != 1 || len(s.Projects) != 0 {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestContainedPreviewLoadsRefreshedExport(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	if _, err := git(repo, "init"); err != nil {
		t.Fatal(err)
	}
	repo, err := repoRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	path := snapshotPath(repo)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := loadPreview(repo, repo, true)
	if err != nil || len(s.Chats) != 0 {
		t.Fatalf("missing export: %+v, %v", s, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("missing export should stay missing, got %v", err)
	}
	for _, title := range []string{"Original", "Refreshed"} {
		export := previewSnapshot{Version: 1, Chats: []previewChat{{Title: title, Status: StatusClosed}}}
		if err := jsonfile.Write(path, export); err != nil {
			t.Fatal(err)
		}
		s, err := loadPreview(repo, repo, true)
		if err != nil || len(s.Chats) != 1 || s.Chats[0].Title != title {
			t.Fatalf("expected %q, got %+v, %v", title, s, err)
		}
	}
}
