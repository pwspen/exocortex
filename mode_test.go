package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"exocortex/agent"
)

// sendRunner records what the agent was sent.
type sendRunner struct {
	Runner
	sent chan string
}

func (r sendRunner) Send(_ agent.Chat, _ []Msg, text string, _ []Image) (string, error) {
	r.sent <- text
	return "", nil
}

// endTurn ends a turn that called one of exo's tools, the way a harness reports it.
func endTurn(a *App, tool string, input string) {
	res, _ := a.mcpCall("", "tools/call", json.RawMessage(`{"name":"`+tool+`","arguments":`+input+`}`))
	out := res.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "execute", Output: out}}}})
	a.event("c", Event{Kind: "end"})
}

func TestPickedPlanStartsTask(t *testing.T) {
	run := sendRunner{sent: make(chan string, 4)}
	c := &Chat{ID: "c", Agent: "fake", Status: StatusIdle}
	a := &App{chats: map[string]*Chat{"c": c}, msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{subs: map[chan []byte]bool{}}}
	if !c.ideating() {
		t.Fatal("a new chat should start out ideating")
	}
	if _, err := a.Send("c", Reply{Picks: []int{0}}); err == nil {
		t.Fatal("picking with nothing proposed should fail")
	}

	endTurn(a, "ask", `{"question":"Which?","options":[{"label":"A","detail":"a"},{"label":"B","detail":"b"}]}`)
	if c.Proposal == nil || c.Proposal.Plan || len(c.Proposal.Options) != 2 {
		t.Fatalf("the turn should end on the question, got %+v", c.Proposal)
	}
	if _, err := a.Send("c", Reply{Text: "go on", Picks: []int{1}}); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; !strings.HasPrefix(got, "Picked: B\nb\n\n") || !strings.HasSuffix(got, "go on") {
		t.Fatalf("got %q", got)
	}
	if !c.ideating() || c.Proposal != nil {
		t.Fatal("answering a question should leave the chat ideating and clear it")
	}

	endTurn(a, "propose", `{"plans":[{"title":"Do it","detail":"Three paragraphs."}]}`)
	if c.Proposal == nil || !c.Proposal.Plan {
		t.Fatal("a single plan should be offered")
	}
	if _, err := a.Send("c", Reply{Picks: []int{0}}); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; strings.Contains(got, plansPrompt) {
		t.Fatal("a picked plan shouldn't ask for plans again")
	}
	if c.ideating() || !c.Task {
		t.Fatal("a picked plan should start implementing that one task")
	}

	a.mu.Lock()
	c.Status = StatusIdle
	a.mu.Unlock()
	if _, err := a.Send("c", Reply{Text: "more", Plans: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; !strings.HasPrefix(got, plansPrompt) {
		t.Fatalf("asking for plans should add the prompt, got %q", got)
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

func TestWantsPlans(t *testing.T) {
	for _, tc := range []struct {
		name   string
		c      Chat
		auto   bool
		picked bool
		want   bool
	}{
		{"ideating", Chat{}, false, false, false},
		{"toggled", Chat{Mode: ModeImplement}, false, false, true},
		{"picked task", Chat{Mode: ModeImplement, Task: true}, false, false, false},
		{"picking now", Chat{Mode: ModeImplement}, false, true, false},
		{"exo's nudge", Chat{Mode: ModeImplement}, true, false, false},
	} {
		if got := wantsPlans(tc.c, tc.auto, tc.picked); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
