package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlanApprovalStartsTask(t *testing.T) {
	run := answerRunner{answered: make(chan string, 4)}
	c := &Chat{ID: "c", Agent: "fake", Status: StatusWorking}
	a := &App{chats: map[string]*Chat{"c": c}, msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{subs: map[chan []byte]bool{}}}
	if !c.ideating() {
		t.Fatal("a new chat should start out ideating")
	}

	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "1", Kind: "permission", Tool: "ExitPlanMode"}})
	if err := a.Answer("c", "1", Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	<-run.answered
	if !c.ideating() {
		t.Fatal("a rejected plan should leave the chat ideating")
	}

	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "2", Kind: "permission", Tool: "ExitPlanMode"}})
	if err := a.Answer("c", "2", Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	<-run.answered
	if c.ideating() || !c.Task {
		t.Fatal("an approved plan should start implementing that one task")
	}

	if err := a.SetMode("c", false); err != nil {
		t.Fatal(err)
	}
	if !c.ideating() || c.Task {
		t.Fatal("the toggle should switch back to ideating")
	}
	if err := a.SetMode("c", true); err != nil {
		t.Fatal(err)
	}
	if c.ideating() || c.Task {
		t.Fatal("the toggle should implement until switched back, not for one task")
	}
}

func TestStopBlock(t *testing.T) {
	dir := t.TempDir()
	if _, err := git(dir, "init", "-q"); err != nil {
		t.Skip("no git")
	}
	if stopBlock([]byte(`{"permission_mode":"acceptEdits"}`), dir) != nil {
		t.Fatal("a clean worktree should let the turn end")
	}
	start := worktreeState(dir)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if worktreeState(dir) == start {
		t.Fatal("a new untracked file should change the fingerprint")
	}
	if stopBlock([]byte(`{"permission_mode":"acceptEdits"}`), dir) == nil {
		t.Fatal("uncommitted work should send the agent back to commit")
	}
	if stopBlock([]byte(`{"permission_mode":"plan"}`), dir) != nil {
		t.Fatal("ideating turns aren't asked to commit")
	}
	if stopBlock([]byte(`{"permission_mode":"acceptEdits","stop_hook_active":true}`), dir) != nil {
		t.Fatal("the hook should send the agent back only once")
	}
}

func TestWantsDirections(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Chat
		auto bool
		want bool
	}{
		{"ideating", Chat{}, false, false},
		{"toggled", Chat{Mode: ModeImplement}, false, true},
		{"picked task", Chat{Mode: ModeImplement, Task: true}, false, false},
		{"exo's nudge", Chat{Mode: ModeImplement}, true, false},
	} {
		if got := wantsDirections(tc.c, tc.auto); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
