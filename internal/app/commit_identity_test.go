package app

import (
	"strings"
	"testing"
)

func TestWorktreeIdentityFollowsRules(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	p := Project{Slug: "p", Repo: t.TempDir(), Base: "main", Path: "."}
	gitInit(t, p.Repo)
	write(t, p.Repo, "base.txt", "base\n")
	commitAll(t, p.Repo, "base")
	_, dir, err := createWorktree(p, "chat", "main")
	if err != nil {
		t.Fatal(err)
	}
	r := CommitRules{AuthorName: "Pat Spencer", AuthorEmail: "pat@users.noreply.github.com"}
	if err := writeIdentity(dir, r); err != nil {
		t.Fatal(err)
	}
	ident, err := gitLine(dir, "var", "GIT_AUTHOR_IDENT")
	if err != nil || !strings.HasPrefix(ident, "Pat Spencer <pat@users.noreply.github.com> ") {
		t.Fatalf("worktree author: %q %v", ident, err)
	}
	if out, _ := gitLine(p.Repo, "config", "--get", "user.email"); out == r.AuthorEmail {
		t.Fatal("the main checkout must keep its own identity")
	}
	// A rebase in the worktree, as the check's fix runs, commits as the project.
	write(t, dir, "change.txt", "change\n")
	if _, err := gitEnv(dir, []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}, "add", "change.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := gitEnv(dir, []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}, "commit", "-q", "--no-verify", "-m", "by someone else"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(dir, "rebase", "-q", "--exec", "git commit --amend --no-edit --reset-author", "main"); err != nil {
		t.Fatal(err)
	}
	if who, _ := gitLine(dir, "log", "-1", "--format=%an <%ae> %cn <%ce>"); who != "Pat Spencer <pat@users.noreply.github.com> Pat Spencer <pat@users.noreply.github.com>" {
		t.Fatalf("recommitted as %q", who)
	}
	// Clearing the rule clears the worktree config.
	if err := writeIdentity(dir, CommitRules{}); err != nil {
		t.Fatal(err)
	}
	if out, err := git(dir, "config", "--worktree", "--get", "user.email"); err == nil {
		t.Fatalf("identity should be unset, got %q", out)
	}
	if err := writeIdentity(dir, CommitRules{}); err != nil {
		t.Fatalf("unsetting twice is fine: %v", err)
	}

	// Saving the project's rules reaches a live chat's worktree without a restart.
	a := &App{projects: []Project{p}, checks: map[string]*CheckResult{}, hub: &Hub{},
		chats: map[string]*Chat{"c": {ID: "c", Project: "p", Status: StatusIdle, Worktree: dir}}}
	values := commitRulesSection.Values(r)
	if err := a.SetCommitRules("p", values); err != nil {
		t.Fatal(err)
	}
	if out, _ := gitLine(dir, "config", "--worktree", "--get", "user.email"); out != r.AuthorEmail {
		t.Fatalf("rule change didn't reach the worktree: %q", out)
	}
}

func TestIdentityPrefixQuotes(t *testing.T) {
	if got := (CommitRules{}).identityPrefix(); got != "" {
		t.Fatalf("no rule, no prefix: %q", got)
	}
	got := CommitRules{AuthorName: "Pat O'Brien", AuthorEmail: "pat@example.com"}.identityPrefix()
	want := `GIT_AUTHOR_NAME='Pat O'\''Brien' GIT_AUTHOR_EMAIL=pat@example.com GIT_COMMITTER_NAME='Pat O'\''Brien' GIT_COMMITTER_EMAIL=pat@example.com `
	if got != want {
		t.Fatalf("got %q", got)
	}
}
