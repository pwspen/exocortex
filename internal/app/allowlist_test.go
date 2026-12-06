package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A project's exo.json adds prefixes from the main checkout; an edit in a chat's
// worktree changes nothing until it lands.
func TestProjectAllowlistComesFromTheMainCheckout(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo, wt := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "exo.json"), []byte(`{"allow":["npm run", " solidcraft-cli ", "", "git push"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "exo.json"), []byte(`{"allow":["rm -rf"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Project{Slug: "p", Repo: repo, Path: "."}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{"c": {ID: "c", Project: "p", Worktree: wt}}}
	allow, _ := host{a}.Allowed("c")
	if !slices.Contains(allow, "git status") || !slices.Contains(allow, "solidcraft-cli") || !slices.Contains(allow, "git push") || slices.Contains(allow, "rm -rf") {
		t.Fatalf("got %q", allow)
	}
	if n := slices.Index(allow, "npm run"); n < 0 || slices.Contains(allow[n+1:], "npm run") {
		t.Fatalf("a prefix exo already has should appear once: %q", allow)
	}
	if other, _ := (host{a}).Allowed("none"); !slices.Equal(other, defaultAllowlist) {
		t.Fatalf("an unknown chat should get the defaults, got %q", other)
	}
}
