package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLandKeepsResolvedMerge covers a chat that hit a conflict with its base and
// resolved it by merging the base. Rebasing would replay its first commit alone and
// conflict again; landing must keep the resolution instead.
func TestLandKeepsResolvedMerge(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	write := func(dir, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write(repo, "base\n")
	commitAll(t, repo, "start")
	wt := filepath.Join(t.TempDir(), "wt")
	run(repo, "worktree", "add", "-q", "-b", "chat", wt, "main")

	write(repo, "main again\n")
	commitAll(t, repo, "main conflict")
	write(wt, "chat again\n")
	commitAll(t, wt, "chat conflict")
	if _, err := git(wt, "merge", "-q", "main"); err == nil {
		t.Fatal("expected a conflict")
	}
	write(wt, "resolved\n")
	commitAll(t, wt, "merge main")
	// The base moves on without touching f.txt, so the chat no longer contains it.
	if err := os.WriteFile(filepath.Join(repo, "g.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "main other")

	sha, err := land(repo, "main", wt, "chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := advance(repo, "main", sha); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "f.txt")); string(got) != "resolved\n" {
		t.Fatalf("main has %q, want the chat's resolution", got)
	}
	if _, err := os.Stat(filepath.Join(repo, "g.txt")); err != nil {
		t.Fatal("main lost its own later commit")
	}

	// A conflict the chat never resolved still fails, and leaves the worktree clean.
	write(repo, "main later\n")
	commitAll(t, repo, "main later")
	write(wt, "chat later\n")
	commitAll(t, wt, "chat later")
	if _, err := land(repo, "main", wt, "chat"); err == nil {
		t.Fatal("an unresolved conflict should fail")
	}
	if dirty(wt) {
		t.Fatal("a failed land should leave the worktree clean")
	}
}
