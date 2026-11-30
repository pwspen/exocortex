package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

	sha, err := land("main", wt, CommitRules{})
	if err != nil {
		t.Fatal(err)
	}
	if err := advanceFrom(repo, "main", sha, ""); err != nil {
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
	if _, err := land("main", wt, CommitRules{}); err == nil {
		t.Fatal("an unresolved conflict should fail")
	}
	if dirty(wt) {
		t.Fatal("a failed land should leave the worktree clean")
	}
}

// TestLandRebasesConflicts covers a chat with no merge of its own: a conflict
// goes back to the agent naming the file, without exo merging the base in, and
// once the agent resolves it by rebasing, rerere replays that resolution when
// the base moves on and the chat rebases again.
func TestLandRebasesConflicts(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, ".git", "rr-cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(repo, "f.txt", "base\n")
	commitAll(t, repo, "start")
	wt := filepath.Join(t.TempDir(), "wt")
	run(repo, "worktree", "add", "-q", "-b", "chat", wt, "main")
	write(repo, "f.txt", "main\n")
	commitAll(t, repo, "main conflict")
	write(wt, "f.txt", "chat\n")
	commitAll(t, wt, "chat conflict")
	before, _ := gitLine(wt, "rev-parse", "HEAD")

	_, err := land("main", wt, CommitRules{})
	var conflict *conflictError
	if !errors.As(err, &conflict) || !errors.Is(err, errConflict) || !slices.Equal(conflict.files, []string{"f.txt"}) {
		t.Fatalf("got %v, want a conflict in f.txt", err)
	}
	if after, _ := gitLine(wt, "rev-parse", "HEAD"); after != before || dirty(wt) {
		t.Fatal("a failed land should leave the branch as it was")
	}

	// The agent rebases and resolves, as conflictFix tells it to.
	if _, err := git(wt, "rebase", "main"); err == nil {
		t.Fatal("expected the agent's rebase to stop")
	}
	write(wt, "f.txt", "resolved\n")
	run(wt, "add", "f.txt")
	if _, err := gitEnv(wt, []string{"GIT_EDITOR=true"}, "rebase", "--continue"); err != nil {
		t.Fatal(err)
	}
	resolved, _ := gitLine(wt, "rev-parse", "HEAD")

	// Undo the agent's rebase and move the base on: landing replays the
	// original commit, and rerere resolves it the way the agent did.
	run(wt, "reset", "-q", "--hard", before)
	write(repo, "g.txt", "other\n")
	commitAll(t, repo, "main other")
	sha, err := land("main", wt, CommitRules{})
	if err != nil {
		t.Fatal(err)
	}
	if merges, _ := gitLine(wt, "rev-list", "--merges", "main.."+sha); merges != "" {
		t.Fatal("landing should rebase, not merge")
	}
	if got, _ := git(wt, "show", sha+":f.txt"); got != "resolved\n" {
		t.Fatalf("landed %q, want the resolution rerere recorded from %s", got, resolved)
	}
}

func TestProjectHistory(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("one\ntwo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "First\n\nFull description\nsecond line")
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("one\nthree\n"), 0644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "Second")
	p := Project{Repo: repo, Base: "main", Path: "."}
	rows, err := projectHistory(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Title != "Second" || rows[0].Adds != 1 || rows[0].Dels != 1 || rows[1].Body != "Full description\nsecond line" {
		t.Fatalf("history: %+v", rows)
	}
	rows, err = projectHistory(p, 1)
	if err != nil || len(rows) != 1 || rows[0].Title != "First" {
		t.Fatalf("page: %+v %v", rows, err)
	}
}

func TestAdvanceFromRejectsStaleBase(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.txt", "base\n")
	commitAll(t, repo, "base")
	old, _ := gitLine(repo, "rev-parse", "HEAD")
	write(t, repo, "f.txt", "advanced\n")
	commitAll(t, repo, "advanced")
	current, _ := gitLine(repo, "rev-parse", "HEAD")
	if _, err := git(repo, "checkout", "-q", "-b", "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := advanceFrom(repo, "main", old, old); err == nil {
		t.Fatal("overwrote an externally advanced base")
	}
	if got, _ := gitLine(repo, "rev-parse", "main"); got != current {
		t.Fatal("changed the base despite stale validation")
	}
	if err := advanceFrom(repo, "main", current, current); err != nil {
		t.Fatal(err)
	}
}

// TestAddRepoWithoutCommits covers adding a freshly initialized repo: exo gives
// it an empty first commit that leaves staged files staged, and chats can branch.
func TestAddRepoWithoutCommits(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q", "-b", "trunk").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := git(repo, "add", "f.txt"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveRepo(repo); err != nil {
		t.Fatal(err)
	}
	if got := baseBranch(repo); got != "trunk" {
		t.Fatalf("base is %q, want trunk", got)
	}
	if files, _ := gitLine(repo, "ls-tree", "-r", "--name-only", "trunk"); files != "" {
		t.Fatalf("first commit has %q, want nothing", files)
	}
	if staged, _ := gitLine(repo, "diff", "--cached", "--name-only"); staged != "f.txt" {
		t.Fatalf("staged %q, want f.txt", staged)
	}
	if _, _, err := createWorktree(Project{Repo: repo}, "c", "trunk"); err != nil {
		t.Fatal(err)
	}
	// A second add leaves the history alone.
	if _, _, err := resolveRepo(repo); err != nil {
		t.Fatal(err)
	}
	if n, _ := gitLine(repo, "rev-list", "--count", "trunk"); n != "1" {
		t.Fatalf("%s commits, want 1", n)
	}
}
