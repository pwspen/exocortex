package app

import (
	"path/filepath"
	"slices"
	"testing"

	"exocortex/agent"
	"exocortex/internal/jsonfile"
)

func TestDefaultAllowlist(t *testing.T) {
	if len(defaultAllowlist) == 0 {
		t.Fatal("empty allowlist")
	}
	// Saving the defaults has to compare equal to them, or the list stops following updates.
	got, err := normalizeAllowlist(defaultAllowlist)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, defaultAllowlist) {
		t.Errorf("allowlist.json is not normalized: %v", defaultAllowlist)
	}
	if slices.Contains(defaultAllowlist, "git") {
		t.Error("bare git allows git push")
	}
}

func TestNormalizeAllowlist(t *testing.T) {
	got, err := normalizeAllowlist([]string{"  git   status ", "", "ls", "ls", "./run.sh"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"./run.sh", "git status", "ls"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	empty, err := normalizeAllowlist(nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("got %#v, %v", empty, err)
	}
	for _, bad := range []string{"*", "git *", "rm)", "ls; rm", "a && b", "a | b", "$(x)", "`x`", "-rf"} {
		if _, err := normalizeAllowlist([]string{bad}); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestSetAllowlist(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: cfg}
	if !slices.Equal(a.allowed(), defaultAllowlist) {
		t.Fatalf("got %v", a.allowed())
	}
	if err := a.SetAllowlist([]string{"ls", "git status"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"git status", "ls"}; !slices.Equal(a.allowed(), want) {
		t.Fatalf("got %v", a.allowed())
	}
	if c, _ := loadConfig(); !slices.Equal(c.allowed(), a.allowed()) {
		t.Fatalf("saved %v", c.allowed())
	}
	// Emptied on purpose, the list stays empty after a reload.
	if err := a.SetAllowlist(nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := loadConfig(); len(a.allowed()) != 0 || len(c.allowed()) != 0 {
		t.Fatalf("got %v, saved %v", a.allowed(), c.allowed())
	}
	// Choosing the defaults stores nothing, so the list follows them from then on.
	if err := a.SetAllowlist(defaultAllowlist); err != nil {
		t.Fatal(err)
	}
	if c, _ := loadConfig(); c.Allowlist != nil || a.cfg.Allowlist != nil {
		t.Fatalf("saved %v", c.Allowlist)
	}
	if err := a.SetAllowlist([]string{"rm *"}); err == nil {
		t.Fatal("accepted a wildcard")
	}
}

func TestLoadConfigChecksAllowlist(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	c.Allowlist = []string{"rm *"}
	if err := jsonfile.Write(filepath.Join(exoHome(), "config.json"), c); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(); err == nil {
		t.Fatal("loaded a bad entry")
	}
}

type answerRunner struct {
	Runner
	answered chan string
}

func (r answerRunner) Answer(_ agent.Chat, ask string, a Answer) error {
	r.answered <- ask + ":" + a.Decision
	return nil
}

func TestAutoApprove(t *testing.T) {
	run := answerRunner{answered: make(chan string, 4)}
	c := &Chat{ID: "c", Agent: "fake", Status: StatusWorking, AskWeb: true}
	a := &App{chats: map[string]*Chat{"c": c}, msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{}}

	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "1", Kind: "permission", Tool: "Bash"}})
	if len(c.Asks) != 1 || c.Status != StatusBlocked {
		t.Fatal("with the classifier on, a command outside the list should wait")
	}
	if err := a.SetAutoApprove("c", true); err != nil {
		t.Fatal(err)
	}
	if got := <-run.answered; got != "1:allow" || len(c.Asks) != 0 {
		t.Fatalf("switching the classifier off should let the waiting command through, got %q", got)
	}

	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "2", Kind: "permission", Tool: "bash"}})
	if got := <-run.answered; got != "2:allow" {
		t.Fatalf("got %q", got)
	}
	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "3", Kind: "permission", Tool: "Write"}})
	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "4", Kind: "permission", Tool: "WebFetch"}})
	a.mu.RLock()
	n := len(c.Asks)
	a.mu.RUnlock()
	if n != 2 {
		t.Fatalf("only shell commands skip the approval, %d asks left", n)
	}
}

func TestAskWeb(t *testing.T) {
	run := answerRunner{answered: make(chan string, 4)}
	c := &Chat{ID: "c", Agent: "fake", Status: StatusWorking}
	a := &App{chats: map[string]*Chat{"c": c}, msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{}}

	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "1", Kind: "permission", Tool: "WebSearch"}})
	if got := <-run.answered; got != "1:allow" {
		t.Fatalf("web searches should run without asking by default, got %q", got)
	}
	if err := a.SetAskWeb("c", true); err != nil {
		t.Fatal(err)
	}
	a.event("c", Event{Kind: "ask", Ask: &Ask{ID: "2", Kind: "permission", Tool: "WebFetch"}})
	if len(c.Asks) != 1 {
		t.Fatal("with asking on, a fetch should wait")
	}
	if err := a.SetAskWeb("c", false); err != nil {
		t.Fatal(err)
	}
	if got := <-run.answered; got != "2:allow" {
		t.Fatalf("switching asking off should let the waiting fetch through, got %q", got)
	}
}
