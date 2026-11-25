package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func isolatedGitHooks(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", t.TempDir())
}

func TestChatsWorkspaceBootstrapSkipsCommitHooks(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	hook := filepath.Join(os.Getenv("GIT_CONFIG_VALUE_0"), "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho bootstrap-hook-ran >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := ensureChatsProject()
	if err != nil {
		t.Fatal(err)
	}
	if !hasCommits(p.Repo) {
		t.Fatal("bootstrap did not create the initial commit")
	}
	// Only the managed bootstrap skips hooks; ordinary commits still run them.
	_, err = git(p.Repo, "-c", "user.name=exo", "-c", "user.email=exo@localhost", "commit", "--allow-empty", "-qm", "Check hooks")
	if err == nil || !strings.Contains(err.Error(), "bootstrap-hook-ran") {
		t.Fatalf("ordinary commit did not run the hook: %v", err)
	}
}

func TestChatsWorkspaceIsManagedAndStable(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	// A container supplies its hooks globally, including in a brand new repo.
	hook := filepath.Join(os.Getenv("GIT_CONFIG_VALUE_0"), "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho unexpected bootstrap hook >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	real := Project{Slug: "real"}
	app := &App{projects: []Project{real}}
	if err := app.prepareChats(); err != nil {
		t.Fatal(err)
	}
	if len(app.projects) != 2 || app.projects[0].Slug != chatsProject || !reflect.DeepEqual(app.projects[1], real) {
		t.Fatalf("managed project not registered at startup: %+v", app.projects)
	}
	p := app.projects[0]
	head, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	again, err := ensureChatsProject()
	if err != nil || !reflect.DeepEqual(again, p) {
		t.Fatalf("%+v %v", again, err)
	}
	next, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	if head != next {
		t.Fatal("initialization added another commit")
	}
	branch, dir, err := createWorktree(p, "test", p.Base)
	if err != nil || branch == "" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := saveProjects([]Project{p, real}); err != nil {
		t.Fatal(err)
	}
	ps, err := loadProjects()
	if err != nil || len(ps) != 1 || !reflect.DeepEqual(ps[0], real) {
		t.Fatalf("%+v %v", ps, err)
	}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}}
	for _, err := range []error{a.RemoveProject(p.Slug), a.SetProjectArchived(p.Slug, true), a.UpdateProject(p.Slug, "other", false, false, false), a.ReorderProject(p.Slug, "")} {
		if err == nil {
			t.Fatal("managed project was mutable")
		}
	}
}

func TestStandaloneHandoff(t *testing.T) {
	isolatedGitHooks(t)
	a, source, run, _ := mergeSetup(t)
	t.Setenv("EXO_HOME", t.TempDir())
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	source.Project, source.Slot = chatsProject, "test"
	a.msgs[source.ID] = []Msg{{Role: "user", Text: "Build a timer"}, {Role: "assistant", Text: "What duration?"}}
	source.Status = StatusClosed
	if err := a.storeChat(*source, a.msgs[source.ID], nil); err != nil {
		t.Fatal(err)
	}
	delete(a.msgs, source.ID)
	next, err := a.Handoff(source.ID, "p")
	if err != nil {
		t.Fatal(err)
	}
	if next.Parent != source.ID || next.Project != "p" || next.Worktree == source.Worktree || !next.ideating() || next.Approval != nil {
		t.Fatalf("bad handoff: %+v", next)
	}
	prompt := <-run.sent
	for _, want := range []string{"Build a timer", "What duration?", "not new authorization"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("missing %q in %q", want, prompt)
		}
	}
	if source.Project != chatsProject || len(mustChatMessages(t, a, source.ID)) != 2 {
		t.Fatal("source was changed")
	}
	for _, status := range []string{StatusWorking, StatusBlocked} {
		source.Status = status
		if _, err := a.Handoff(source.ID, "p"); err == nil {
			t.Fatal("live source accepted")
		}
	}
	source.Status = StatusIdle
	for _, target := range []string{chatsProject, "missing"} {
		if _, err := a.Handoff(source.ID, target); err == nil {
			t.Fatal("bad destination accepted")
		}
	}
	if _, err := a.Handoff(next.ID, "p"); err == nil {
		t.Fatal("project chat accepted")
	}
}
