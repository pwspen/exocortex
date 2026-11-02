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
	raw := opencodeConfig([]string{"go"})
	var cfg struct {
		Permission struct {
			Bash map[string]string `json:"bash"`
		} `json:"permission"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	b := cfg.Permission.Bash
	if b["*"] != "ask" || b["go"] != "allow" || b["go *"] != "allow" {
		t.Fatalf("got %v", b)
	}
	// The last matching rule wins, so the catch-all has to come first.
	if !strings.HasPrefix(raw, `{"permission":{"bash":{"*":"ask",`) {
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
