package app

import (
	"fmt"
	"strings"
	"testing"

	"exocortex/agent"
)

// fallbackRunner records what it was sent, with how many prior messages, and
// whether its process was let go.
type fallbackRunner struct {
	quietRunner
	sent   chan string
	forgot chan string
}

func (r fallbackRunner) Send(_ agent.Chat, msgs []Msg, text string, _ []Image) (string, error) {
	r.sent <- fmt.Sprintf("%d|%s", len(msgs), text)
	return "", nil
}

func (r fallbackRunner) Forget(id string) { r.forgot <- id }

func limitedChat(t *testing.T, on bool, roster []Slot) (*App, *Chat, fallbackRunner, fallbackRunner) {
	t.Setenv("EXO_HOME", t.TempDir())
	claude := fallbackRunner{sent: make(chan string, 2), forgot: make(chan string, 2)}
	codex := fallbackRunner{sent: make(chan string, 2), forgot: make(chan string, 2)}
	c := &Chat{ID: "c", Slot: "opus", Agent: "claude", Model: "opus", Session: "s1", Status: StatusFailed, Limited: true}
	a := &App{chats: map[string]*Chat{"c": c}, hub: &Hub{},
		msgs:    map[string][]Msg{"c": {{Role: "user", Text: "do it"}, {Role: "assistant", Text: "halfway there"}}},
		runners: map[string]Runner{"claude": claude, "codex": codex},
		cfg:     Config{ContinueOnQuota: on, Roster: roster}}
	a.quota.ByAgent = map[string]Quota{"claude": {Status: "rejected", Windows: []QuotaWindow{{Name: "five_hour", Used: 1, Resets: nowMs() + 3600000}}}}
	return a, c, claude, codex
}

var bothAgents = []Slot{{Name: "opus", Agent: "claude", Model: "opus"}, {Name: "gpt", Agent: "codex", Model: "gpt-5"}}

func TestQuotaFallbackMovesToAnotherAgent(t *testing.T) {
	a, c, claude, codex := limitedChat(t, true, bothAgents)
	if !a.quotaFallback("c") {
		t.Fatal("expected the chat to move")
	}
	got := <-codex.sent
	if !strings.HasPrefix(got, "0|") || !strings.Contains(got, "halfway there") || !strings.Contains(got, "ran out of quota") {
		t.Fatalf("the new agent should get the log pasted in, not as session history: %q", got)
	}
	if <-claude.forgot != "c" {
		t.Fatal("the exhausted agent's process should be let go")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if c.Agent != "codex" || c.Slot != "gpt" || c.Model != "gpt-5" || c.Session != "" || !c.QuotaFallback {
		t.Fatalf("got %+v", c)
	}
	if !strings.Contains(c.Notice, "new cache write") {
		t.Fatalf("the notice should warn about the cost: %q", c.Notice)
	}
	if m := a.msgs["c"][2]; !m.Auto {
		t.Fatalf("the hand-over should be marked as exo's: %+v", m)
	}
}

func TestQuotaFallbackOncePerMessage(t *testing.T) {
	a, c, _, codex := limitedChat(t, true, bothAgents)
	a.quotaFallback("c")
	<-codex.sent
	a.mu.Lock()
	c.Status, c.Limited = StatusFailed, true
	a.mu.Unlock()
	if a.quotaFallback("c") {
		t.Fatal("a chat should move only once before the person writes again")
	}
	if _, err := a.Send("c", Reply{Text: "try again"}); err != nil {
		t.Fatal(err)
	}
	<-codex.sent
	a.mu.RLock()
	defer a.mu.RUnlock()
	if c.QuotaFallback {
		t.Fatal("a message from the person should allow another move")
	}
}

func TestQuotaFallbackNeedsSettingAndAnotherAgent(t *testing.T) {
	for name, a := range map[string]*App{
		"off":        func() *App { a, _, _, _ := limitedChat(t, false, bothAgents); return a }(),
		"no other":   func() *App { a, _, _, _ := limitedChat(t, true, bothAgents[:1]); return a }(),
		"both empty": func() *App { a, _, _, _ := limitedChat(t, true, bothAgents); return a }(),
	} {
		if name == "both empty" {
			a.quota.ByAgent["codex"] = Quota{Windows: []QuotaWindow{{Name: "300m", Used: 1, Resets: nowMs() + 3600000}}}
		}
		if a.quotaFallback("c") || a.chats["c"].Agent != "claude" {
			t.Fatalf("%s: the chat should stay out of quota", name)
		}
	}
}
