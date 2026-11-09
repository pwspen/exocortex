package app

import (
	"path/filepath"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestValidateRoster(t *testing.T) {
	good := []Slot{{"fast", "claude", "haiku"}, {"local", "opencode", "ollama/qwen3:latest"}}
	if err := validateRoster(good); err != nil {
		t.Fatal(err)
	}
	if err := validateRoster([]Slot{{"a", "opencode", "openrouter/~anthropic/claude-haiku-latest"}, {"b", "claude", "claude-sonnet-5-5[1m]"}}); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]Slot{
		"one slot":       good[:1],
		"duplicate name": {{"Fast", "claude", "haiku"}, {"fast", "claude", "opus"}},
		"blank name":     {{" ", "claude", "haiku"}, {"b", "claude", "opus"}},
		"unknown agent":  {{"a", "missing", "x"}, {"b", "claude", "opus"}},
		"flag as model":  {{"a", "claude", "--dangerous"}, {"b", "claude", "opus"}},
		"space in model": {{"a", "claude", "a b"}, {"b", "claude", "opus"}},
		"no provider":    {{"a", "opencode", "qwen3"}, {"b", "claude", "opus"}},
		"empty model":    {{"a", "claude", ""}, {"b", "claude", "opus"}},
		"trailing slash": {{"a", "opencode", "ollama/"}, {"b", "claude", "opus"}},
	}
	for name, roster := range bad {
		if validateRoster(roster) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSaveModelsKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EXO_HOME", home)
	c := defaultConfig()
	c.IdleMinutes = 99
	if err := jsonfile.Write(filepath.Join(home, "config.json"), c); err != nil {
		t.Fatal(err)
	}
	roster := []Slot{{"a", "claude", "haiku"}, {"b", "claude", "opus"}}
	if err := saveModels(roster); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.IdleMinutes != 99 || len(got.Roster) != 2 {
		t.Errorf("%+v", got)
	}
}

func TestOldSubagentModelMoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EXO_HOME", home)
	c := defaultConfig()
	c.SubagentModel = "haiku"
	if err := jsonfile.Write(filepath.Join(home, "config.json"), c); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.SubagentModel != "" || got.Agents["claude"]["subagent_model"] != "haiku" {
		t.Fatalf("%+v", got.Agents)
	}
}

func TestSaveLifetime(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	if err := saveLifetime(30); err != nil {
		t.Fatal(err)
	}
	if got, err := loadConfig(); err != nil || got.ChatLifetimeMinutes != 30 {
		t.Fatalf("%d %v", got.ChatLifetimeMinutes, err)
	}
	if saveLifetime(-1) == nil {
		t.Error("accepted a negative lifetime")
	}
}
