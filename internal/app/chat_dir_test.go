package app

import (
	"path/filepath"
	"testing"
)

func worktreeChatApp(t *testing.T) (*App, Chat) {
	t.Helper()
	wt := t.TempDir()
	if _, err := git(wt, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "c1", Project: "p", Worktree: wt, Status: StatusIdle}
	a := &App{cfg: Config{Listen: "127.0.0.1:7777"}, projects: []Project{{Slug: "p", Repo: t.TempDir()}},
		chats: map[string]*Chat{c.ID: c}}
	return a, *c
}

func TestChatAtFindsTheWorktree(t *testing.T) {
	a, c := worktreeChatApp(t)
	if got, _, ok := a.chatAt(filepath.Join(c.Worktree, "web", "src")); !ok || got.ID != c.ID {
		t.Fatal("a folder inside the worktree belongs to its chat")
	}
	for _, dir := range []string{c.Worktree + "-other", "relative", "/"} {
		if _, _, ok := a.chatAt(dir); ok {
			t.Errorf("%q isn't the chat's worktree", dir)
		}
	}
	a.chats[c.ID].Status = StatusClosed
	if _, _, ok := a.chatAt(c.Worktree); ok {
		t.Error("a closed chat has no active worktree")
	}
}
