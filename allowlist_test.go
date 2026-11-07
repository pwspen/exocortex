package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

func TestClaudeAllow(t *testing.T) {
	if got := claudeAllow([]string{"git status", "go"}); !slices.Equal(got, []string{"Bash(git status:*)", "Bash(go:*)"}) {
		t.Fatalf("got %v", got)
	}
}

func TestOpenCodeConfig(t *testing.T) {
	raw := opencodeConfig([]string{"go"}, "127.0.0.1:7777", map[string]bool{"ask": true, "runpod_rent": false})
	var cfg struct {
		Permission struct {
			Bash     map[string]string `json:"bash"`
			Question string            `json:"question"`
			Any      string            `json:"exo_*"`
			Ask      string            `json:"exo_ask"`
			Rent     string            `json:"exo_runpod_rent"`
		} `json:"permission"`
		MCP struct {
			Servers map[string]struct {
				URL string `json:"url"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	b := cfg.Permission.Bash
	if b["*"] != "ask" || b["go"] != "allow" || b["go *"] != "allow" {
		t.Fatalf("got %v", b)
	}
	if cfg.Permission.Question != "deny" || cfg.MCP.Servers["exo"].URL != "http://127.0.0.1:7777/mcp" {
		t.Fatalf("exo's tools should replace OpenCode's question tool: %s", raw)
	}
	if p := cfg.Permission; p.Any != "ask" || p.Ask != "allow" || p.Rent != "ask" {
		t.Fatalf("exo's tools should follow their policies, asking for unknown ones: %s", raw)
	}
	// The last matching rule wins, so each catch-all has to come first.
	if !strings.Contains(raw, `"bash":{"*":"ask",`) || strings.Index(raw, `"exo_*"`) > strings.Index(raw, `"exo_ask"`) {
		t.Fatalf("catch-all is not first: %s", raw)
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
	if err := writeJSON(filepath.Join(exoHome(), "config.json"), c); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(); err == nil {
		t.Fatal("loaded a bad entry")
	}
}

func TestAgentBusy(t *testing.T) {
	a := &App{chats: map[string]*Chat{
		"self":   {Agent: "opencode", Status: StatusWorking},
		"idle":   {Agent: "opencode", Status: StatusIdle},
		"claude": {Agent: "claude", Status: StatusWorking},
	}}
	if a.agentBusy("opencode", "self") {
		t.Fatal("counted the sender, an idle chat or another agent")
	}
	a.chats["blocked"] = &Chat{Agent: "opencode", Status: StatusBlocked}
	if !a.agentBusy("opencode", "self") {
		t.Fatal("a chat waiting on an approval is mid-turn")
	}
}

type answerRunner struct {
	Runner
	answered chan string
}

func (r answerRunner) Answer(_ Chat, ask string, a Answer) error {
	r.answered <- ask + ":" + a.Decision
	return nil
}

func TestAutoApprove(t *testing.T) {
	run := answerRunner{answered: make(chan string, 4)}
	c := &Chat{ID: "c", Agent: "fake", Status: StatusWorking}
	a := &App{chats: map[string]*Chat{"c": c}, msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{subs: map[chan []byte]bool{}}}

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
