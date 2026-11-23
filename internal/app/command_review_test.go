package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"exocortex/agent"
)

// reviewRunner answers decisions with reply and records approvals the way an
// adapter does, by reporting ask_done.
type reviewRunner struct {
	quietRunner
	a       *App
	reply   func(prompt string) string
	mu      sync.Mutex
	answers []string
}

func (r *reviewRunner) Text(_ context.Context, _, _, prompt string) (string, Turn, error) {
	return r.reply(prompt), Turn{}, nil
}

func (r *reviewRunner) Answer(c agent.Chat, ask string, ans Answer) error {
	r.mu.Lock()
	r.answers = append(r.answers, ask+"="+ans.Decision)
	r.mu.Unlock()
	r.a.event(c.ID, Event{Kind: "ask_done", AskID: ask, Decision: ans.Decision})
	return nil
}

func (r *reviewRunner) answered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.answers...)
}

func reviewApp(t *testing.T, reply func(string) string) (*App, *reviewRunner) {
	t.Helper()
	a := historyApp(t, Project{Slug: "p"})
	a.hub = &Hub{}
	a.cfg.Approval.Threshold = 0.9
	a.cfg.Roster = []Slot{{"fast", "claude", "haiku"}}
	run := &reviewRunner{a: a, reply: reply}
	a.runners = map[string]Runner{"claude": run}
	a.chats["c"] = &Chat{ID: "c", Project: "p", Agent: "claude", Status: StatusWorking, Worktree: t.TempDir()}
	return a, run
}

func shellAsk(id, command string) *Ask {
	args, _ := json.Marshal(map[string]string{"command": command, "description": "List build output"})
	q := agent.NewAsk(id, "Bash", args)
	q.CallID = "call-" + id
	return &q
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func TestDecisionModelApprovesRoutineCommands(t *testing.T) {
	var prompt string
	a, run := reviewApp(t, func(p string) string { prompt = p; return `{"1": 0.97, "2": 0.03}` })
	msg := Msg{Role: "assistant", Tools: []Tool{{ID: "call-r1", Name: "Bash", Start: 1}}}
	a.event("c", Event{Kind: "update", Msg: &msg})
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls build")})
	eventually(t, "the model did not approve", func() bool { return len(run.answered()) == 1 })
	if got := run.answered()[0]; got != "r1=allow" {
		t.Fatalf("answered %s", got)
	}
	if c, _ := a.chat("c"); len(c.Asks) != 0 || c.Status != StatusWorking {
		t.Fatalf("an approved command reached the person: %+v", c)
	}
	if !strings.Contains(prompt, "ls build") || !strings.Contains(prompt, "List build output") || !strings.Contains(prompt, "own computer") {
		t.Fatalf("prompt lacks the request: %s", prompt)
	}
	db, _ := a.historyDB()
	eventually(t, "the ledger lacks the model's decision", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.Decision == "allow" && row.Source == "model" && row.ReviewOutcome == "allow" &&
			row.Safety != nil && *row.Safety == 0.97 && row.Threshold != nil && *row.Threshold == 0.9
	})
	for _, update := range []bool{false, true} {
		if update {
			msg.Tools = []Tool{{ID: "call-r1", Name: "Bash", Start: 1, End: 2}}
			a.event("c", Event{Kind: "update", Msg: &msg})
		}
		msgs, err := a.chatMessages("c")
		if err != nil || len(msgs) != 1 || msgs[0].Tools[0].ModelReview == nil || *msgs[0].Tools[0].ModelReview.Safety != 0.97 {
			t.Fatalf("auto-approval missing from transcript: %+v, %v", msgs, err)
		}
	}
	if !a.persist("c", "test") {
		t.Fatal("could not save transcript")
	}
	a.mu.Lock()
	delete(a.msgs, "c")
	a.mu.Unlock()
	msgs, err := a.chatMessages("c")
	if err != nil || len(msgs) != 1 || msgs[0].Tools[0].ModelReview == nil || *msgs[0].Tools[0].ModelReview.Safety != 0.97 {
		t.Fatalf("auto-approval missing from stored transcript: %+v, %v", msgs, err)
	}
}

func TestDecisionModelDefersToThePerson(t *testing.T) {
	a, run := reviewApp(t, func(string) string { return `{"1": 0.6, "2": 0.4}` })
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "git push --force")})
	eventually(t, "an uncertain command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1 && c.Status == StatusBlocked
	})
	if len(run.answered()) != 0 {
		t.Fatal("the model answered an uncertain command")
	}
	c, _ := a.chat("c")
	review := c.Asks[0].ModelReview
	if review == nil || review.Safety == nil || *review.Safety != 0.6 || review.Threshold != 0.9 {
		t.Fatalf("approval card review: %+v", review)
	}
	// The person's answer goes through as before and is logged as theirs.
	if err := a.Answer("c", "r1", Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	db, _ := a.historyDB()
	if row, err := db.LoadCall("c/tool/call-r1"); err != nil || row.Decision != "deny" || row.Source != "human" ||
		row.ReviewOutcome != "deferred" || row.Safety == nil || *row.Safety != 0.6 || row.Threshold == nil || *row.Threshold != 0.9 {
		t.Fatalf("row %+v, %v", row, err)
	}
}

func TestLowThresholdApprovesBelowEvenOdds(t *testing.T) {
	a, run := reviewApp(t, func(string) string { return `{"1": 0.493, "2": 0.507}` })
	a.mu.Lock()
	a.cfg.Approval.Threshold = 0.2
	a.mu.Unlock()
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "go test ./...")})
	eventually(t, "a command above the threshold was not approved", func() bool { return len(run.answered()) == 1 })
	if c, _ := a.chat("c"); len(c.Asks) != 0 {
		t.Fatalf("an approved command reached the person: %+v", c.Asks)
	}
	db, _ := a.historyDB()
	eventually(t, "the ledger lacks the model's decision", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.ReviewOutcome == "allow" && row.Safety != nil && *row.Safety == 0.493
	})
}

func TestWithdrawnRequestEndsItsReview(t *testing.T) {
	release := make(chan struct{})
	a, run := reviewApp(t, func(string) string { <-release; return `{"1": 1}` })
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls")})
	a.event("c", Event{Kind: "ask_done", AskID: "r1"})
	close(release)
	db, _ := a.historyDB()
	eventually(t, "the withdrawn request was not expired", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.Decision == "expired"
	})
	time.Sleep(50 * time.Millisecond)
	if c, _ := a.chat("c"); len(run.answered()) != 0 || len(c.Asks) != 0 {
		t.Fatalf("a withdrawn request was answered or shown: %v %+v", run.answered(), c.Asks)
	}
}

func TestOnlyShellRequestsGoToTheModel(t *testing.T) {
	a, _ := reviewApp(t, func(string) string { t.Error("the model saw a file edit"); return "" })
	q := agent.NewAsk("r1", "Edit", json.RawMessage(`{"file_path":"/etc/hosts"}`))
	a.event("c", Event{Kind: "ask", Ask: &q})
	if c, _ := a.chat("c"); len(c.Asks) != 1 {
		t.Fatal("a file edit skipped the person")
	}
	a.cfg.Approval.Threshold = 0
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r2", "ls")})
	if c, _ := a.chat("c"); len(c.Asks) != 2 {
		t.Fatal("a threshold of 0 still asked the model")
	}
}

func TestApprovalThresholdIsAProbability(t *testing.T) {
	a := flowApp(t)
	if a.cfg.Approval.Threshold != 0.95 {
		t.Fatalf("default threshold %v", a.cfg.Approval.Threshold)
	}
	if err := a.SaveSettings("approval", map[string]any{"threshold": 1.5}); err == nil {
		t.Fatal("a threshold above 1 was saved")
	}
	if err := a.SaveSettings("approval", map[string]any{"threshold": 0.8}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := loadConfig(); cfg.Approval.Threshold != 0.8 {
		t.Fatalf("saved %v", cfg.Approval.Threshold)
	}
}
