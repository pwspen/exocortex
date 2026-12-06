package app

import (
	"slices"
	"sync"
	"testing"

	"exocortex/agent"
)

func TestCommandPrefixAndAllowedCommand(t *testing.T) {
	for line, want := range map[string]string{
		"git push origin main": "git push", "ls -la": "ls", "npm -v": "npm", "cargo clippy -- -D warnings": "cargo clippy",
		"solidcraft-cli mcp": "solidcraft-cli", "go test ./... | tail -3": "", "echo $(whoami)": "", "ls > out": "", "  ": "", "--help": "",
	} {
		if got := commandPrefix(line); got != want {
			t.Errorf("commandPrefix(%q) = %q, want %q", line, got, want)
		}
	}
	allowed := []string{"git push", "git status"}
	for line, want := range map[string]bool{
		"git push origin && git status": true, "git push": true, "git pushy": false, "git push; rm -rf /": false,
		"git status > f": false, "git status 2>&1": true, "git status &": false, "git status | wc": false,
	} {
		if got := allowedCommand(line, allowed); got != want {
			t.Errorf("allowedCommand(%q) = %v", line, got)
		}
	}
}

// answering records what the core answers for a chat's asks.
type answering struct {
	quietRunner
	mu      sync.Mutex
	answers []string
}

func (r *answering) Answer(_ agent.Chat, call string, ans Answer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers = append(r.answers, call+":"+ans.Decision)
	return nil
}

// Allowing a command for the chat answers it, keeps its prefix, and answers
// later commands with that prefix before any review; other commands still wait.
func TestAllowForChatRemembersThePrefix(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	run := &answering{}
	a := &App{chats: map[string]*Chat{"c": {ID: "c", Agent: "fake", Project: "p"}}, projects: []Project{{Slug: "p"}},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run}, hub: &Hub{}}
	a.event("c", Event{Kind: "ask", Ask: shellAsk("q1", "git push origin main")})
	c, _ := a.chat("c")
	if len(c.Asks) != 1 || c.Asks[0].Prefix != "git push" {
		t.Fatalf("the first ask should wait with its prefix: %+v", c.Asks)
	}
	if err := a.AllowForChat("c", "q1"); err != nil {
		t.Fatal(err)
	}
	c, _ = a.chat("c")
	if !slices.Equal(c.Allowed, []string{"git push"}) || !slices.Equal(run.answers, []string{"q1:allow"}) {
		t.Fatalf("allowed %q answers %q", c.Allowed, run.answers)
	}
	a.event("c", Event{Kind: "ask", Ask: shellAsk("q2", "git push --force-with-lease")})
	a.event("c", Event{Kind: "ask", Ask: shellAsk("q3", "git status && git push")})
	a.event("c", Event{Kind: "ask", Ask: shellAsk("q4", "git reset --hard")})
	c, _ = a.chat("c")
	if !slices.Equal(run.answers, []string{"q1:allow", "q2:allow"}) {
		t.Fatalf("answers %q", run.answers)
	}
	// The fake runner never reports ask_done, so answered asks stay listed; what
	// matters is that q2 was never delivered and the others were.
	var waiting []string
	for _, q := range c.Asks {
		waiting = append(waiting, q.ID)
	}
	if slices.Contains(waiting, "q2") || !slices.Contains(waiting, "q3") || !slices.Contains(waiting, "q4") {
		t.Fatalf("waiting %q", waiting)
	}
	if err := a.AllowForChat("c", "q3"); err == nil {
		t.Fatal("a chained command has no prefix to allow")
	}
}
