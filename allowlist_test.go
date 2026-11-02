package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestAllowlistEntries(t *testing.T) {
	if len(allowlist.Bash) == 0 {
		t.Fatal("empty allowlist")
	}
	for _, c := range allowlist.Bash {
		if c == "" || c != strings.TrimSpace(c) || strings.ContainsAny(c, "*?()") {
			t.Errorf("%q: entries are plain command prefixes", c)
		}
	}
	if slices.Contains(allowlist.Bash, "git") {
		t.Error("bare git allows git push")
	}
}

func TestClaudeAllow(t *testing.T) {
	if got := claudeAllow(); !slices.Contains(got, "Bash(git status:*)") || !slices.Contains(got, "Bash(go:*)") {
		t.Fatalf("got %v", got)
	}
}

func TestOpenCodeConfig(t *testing.T) {
	raw := opencodeConfig()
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
