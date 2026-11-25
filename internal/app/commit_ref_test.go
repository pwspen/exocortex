package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitReferenceSurvivesRebaseAndResolves(t *testing.T) {
	isolatedGitHooks(t)
	p := Project{Slug: "p", Repo: t.TempDir(), Base: "main", Path: "."}
	gitInit(t, p.Repo)
	if e := os.WriteFile(filepath.Join(p.Repo, "base.txt"), []byte("base"), 0o600); e != nil {
		t.Fatal(e)
	}
	commitAll(t, p.Repo, "base")
	a := historyApp(t, p)
	_, dir, e := createWorktree(p, "chat", "main")
	if e != nil {
		t.Fatal(e)
	}
	c := Chat{ID: "chat", Ref: newChatRef(), Project: "p", Status: StatusClosed}
	if e = a.storeChat(c, nil, nil); e != nil {
		t.Fatal(e)
	}
	a.chats[c.ID] = &c
	if e = writeChatRef(dir, c.Ref); e != nil {
		t.Fatal(e)
	}
	if e = installCommitRefHook(p.Repo); e != nil {
		t.Fatal(e)
	}
	hook, _ := repoHookPath(p.Repo, "prepare-commit-msg")
	if e = os.WriteFile(filepath.Join(dir, "change.txt"), []byte("change"), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, e = git(dir, "add", "change.txt"); e != nil {
		t.Fatal(e)
	}
	// EXO_TEST_CLI dispatches only the CLI, avoiding the test runner in hooks.
	if _, e = gitEnv(dir, []string{"EXO_TEST_CLI=1"}, "-c", "core.hooksPath="+filepath.Dir(hook), "commit", "--no-verify", "-qm", "change"); e != nil {
		t.Fatal(e)
	}
	before, _ := gitLine(dir, "rev-parse", "HEAD")
	body, _ := git(dir, "show", "-s", "--format=%B", "HEAD")
	if commitChatRef(body) != c.Ref || strings.Count(body, "Exo-Chat:") != 1 {
		t.Fatalf("trailer: %s", body)
	}
	if e = os.WriteFile(filepath.Join(p.Repo, "other.txt"), []byte("other"), 0o600); e != nil {
		t.Fatal(e)
	}
	commitAll(t, p.Repo, "advance base")
	sha, e := land("main", dir, CommitRules{})
	if e != nil {
		t.Fatal(e)
	}
	if before == sha {
		t.Fatal("fixture did not rebase")
	}
	body, _ = git(dir, "show", "-s", "--format=%B", "HEAD")
	if commitChatRef(body) != c.Ref {
		t.Fatalf("rebase lost reference: %s", body)
	}
	if e = advanceFrom(p.Repo, "main", sha, ""); e != nil {
		t.Fatal(e)
	}
	found, e := a.resolveHistory(historyRequest{Commit: sha, Project: "p"})
	if e != nil || found.ID != c.ID {
		t.Fatalf("lookup %+v %v", found, e)
	}
	commits, e := projectHistory(p, 0)
	if e != nil {
		t.Fatal(e)
	}
	a.linkCommitChats(p, commits)
	if commits[0].Chat != c.ID {
		t.Fatalf("history: %+v", commits[0])
	}
	// Main has no worktree chat reference, so ordinary commits stay untagged.
	body, _ = git(p.Repo, "show", "-s", "--format=%B", "HEAD~1")
	if commitChatRef(body) != "" {
		t.Fatal("unrelated commit tagged")
	}
}

func TestCommitHookDoesNotChangeSharedOrCustomHooks(t *testing.T) {
	isolatedGitHooks(t)
	p := t.TempDir()
	gitInit(t, p)
	shared := filepath.Join(os.Getenv("GIT_CONFIG_VALUE_0"), "prepare-commit-msg")
	if e := os.WriteFile(shared, []byte("shared"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := installCommitRefHook(p); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(shared); string(b) != "shared" {
		t.Fatal("shared hook replaced")
	}
	local, _ := repoHookPath(p, "prepare-commit-msg")
	if e := os.WriteFile(local, []byte("custom"), 0o600); e != nil {
		t.Fatal(e)
	}
	if installCommitRefHook(p) == nil {
		t.Fatal("custom hook not reported")
	}
	if b, _ := os.ReadFile(local); string(b) != "custom" {
		t.Fatal("custom hook replaced")
	}
}
