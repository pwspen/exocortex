package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"exocortex/internal/history"
	"exocortex/internal/jsonfile"
)

// bundleFixture is a home with one project whose repo has a chat branch, a
// stored chat in that repo's worktree folder and an attached image.
func bundleFixture(t *testing.T) (*App, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("EXO_HOME", home)
	repo := filepath.Join(t.TempDir(), "proj")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitInit(t, repo)
	write(t, repo, "f.txt", "one\n")
	// A file named like the base branch, which git finds ambiguous.
	write(t, repo, "main", "a file\n")
	commitAll(t, repo, "one")
	gitRun(t, repo, "checkout", "-qb", "exo/chat/c1")
	write(t, repo, "g.txt", "chat\n")
	commitAll(t, repo, "chat")
	gitRun(t, repo, "checkout", "-q", "main")
	gitRun(t, repo, "remote", "add", "origin", "https://github.com/me/proj")

	ps := []Project{{Slug: "proj", Name: "proj", Repo: repo, Path: ".", Base: "main"}}
	if err := saveProjects(ps); err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.ScanDirs = []string{"/nowhere/projects"}
	for name, body := range map[string]string{"config.json": "", "secrets.json": `{"k":"v"}`, "token": "tok"} {
		if body == "" {
			if err := jsonfile.Write(filepath.Join(home, name), cfg); err != nil {
				t.Fatal(err)
			}
			continue
		}
		write(t, home, name, body)
	}
	assets := filepath.Join(home, "history", "assets", "c1")
	if err := os.MkdirAll(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, assets, "img.png", "png")
	a := &App{cfg: cfg, projects: ps}
	s, err := a.historyDB()
	if err != nil {
		t.Fatal(err)
	}
	chat, _ := json.Marshal(Chat{ID: "c1", Project: "proj", Worktree: filepath.Join(repo, ".exo", "wt", "c1"), Status: StatusClosed})
	if err := s.Save("c1", history.Record{Chat: chat}); err != nil {
		t.Fatal(err)
	}
	return a, repo
}

func restoredWorktree(t *testing.T) string {
	t.Helper()
	s, err := history.Open(filepath.Join(exoHome(), "history", "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	raw, err := s.Resolve("c1")
	if err != nil {
		t.Fatal(err)
	}
	var c Chat
	_ = json.Unmarshal(raw, &c)
	return c.Worktree
}

func TestBackupRestoresIntoAnotherLayout(t *testing.T) {
	a, _ := bundleFixture(t)
	out, err := a.backup(t.TempDir())
	a.closeHistory()
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(out, "secrets.json")); info == nil || info.Mode().Perm() != 0o600 {
		t.Fatal("secrets aren't private in the bundle")
	}

	home2, repos2 := t.TempDir(), t.TempDir()
	t.Setenv("EXO_HOME", home2)
	if err := restore(out, repos2); err != nil {
		t.Fatal(err)
	}
	if err := restore(out, repos2); err == nil {
		t.Fatal("restoring into a used home should fail")
	}
	repo2 := filepath.Join(repos2, "proj")
	ps, _ := loadProjects()
	if len(ps) != 1 || ps[0].Repo != repo2 {
		t.Fatalf("projects %+v", ps)
	}
	if got := restoredWorktree(t); got != filepath.Join(repo2, ".exo", "wt", "c1") {
		t.Fatal("chat worktree:", got)
	}
	if gitRun(t, repo2, "rev-parse", "--abbrev-ref", "HEAD") != "main" || gitRun(t, repo2, "remote", "get-url", "origin") != "https://github.com/me/proj" {
		t.Fatal("base isn't checked out with origin set")
	}
	if _, err := os.Stat(filepath.Join(repo2, "f.txt")); err != nil {
		t.Fatal("base isn't checked out:", err)
	}
	gitRun(t, repo2, "rev-parse", "--verify", "-q", "refs/heads/exo/chat/c1")
	for _, name := range []string{"secrets.json", "token", filepath.Join("history", "assets", "c1", "img.png")} {
		if _, err := os.Stat(filepath.Join(home2, name)); err != nil {
			t.Error(err)
		}
	}
	cfg, _ := readConfig()
	if len(cfg.ScanDirs) != 1 || cfg.ScanDirs[0] != repos2 {
		t.Fatal("scan folders:", cfg.ScanDirs)
	}
}

func TestRestoreKeepsReposStillInPlace(t *testing.T) {
	a, repo := bundleFixture(t)
	out, err := a.backup(t.TempDir())
	a.closeHistory()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	if err := restore(out, ""); err != nil {
		t.Fatal(err)
	}
	ps, _ := loadProjects()
	if ps[0].Repo != repo || restoredWorktree(t) != filepath.Join(repo, ".exo", "wt", "c1") {
		t.Fatal("paths changed for a repo that never moved")
	}
	if gitRun(t, repo, "rev-parse", "--abbrev-ref", "HEAD") != "main" {
		t.Fatal("the kept repo was touched")
	}
}
