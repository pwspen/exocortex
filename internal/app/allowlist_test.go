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
	if slices.Contains(allow, "uv add") || slices.Contains(allow, "mkdir") {
		t.Fatalf("a host chat should not get the container prefixes: %q", allow)
	}
}

// A contained chat's scratch files and installs can't touch this machine, so
// it also gets the container prefixes.
func TestContainedChatsGetTheContainerPrefixes(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	p := Project{Slug: "p", Repo: t.TempDir(), Path: "."}
	c := &Chat{ID: "c", Project: "p", Agent: "claude", Sandbox: "box", Worktree: t.TempDir()}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{"c": c}, sandboxes: map[string]Sandbox{"box": &setupTestSandbox{}}}
	allow, _ := host{a}.Allowed("c")
	for _, want := range []string{"git status", "cd", "mkdir", "python", "uv add", "uv init", "pip install"} {
		if !slices.Contains(allow, want) {
			t.Fatalf("missing %q in %q", want, allow)
		}
	}
	if slices.Contains(allow, "rm") || slices.Contains(allow, "git push") {
		t.Fatalf("destructive or publishing commands still need review: %q", allow)
	}
}
