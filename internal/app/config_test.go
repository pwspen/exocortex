package app

import (
	"path/filepath"
	"slices"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestValidateRoster(t *testing.T) {
	good := []Slot{{Name: "fast", Agent: "claude", Model: "haiku"}, {Name: "local", Agent: "pi", Model: "ollama/qwen3:latest"}}
	fillIcons(good)
	if err := validateRoster(good); err != nil {
		t.Fatal(err)
	}
	other := []Slot{{Name: "a", Agent: "pi", Model: "openrouter/~anthropic/claude-haiku-latest"}, {Name: "b", Agent: "claude", Model: "claude-sonnet-5-5[1m]"}}
	fillIcons(other)
	if err := validateRoster(other); err != nil {
		t.Fatal(err)
	}
	shared := []Slot{{Name: "a", Agent: "claude", Model: "haiku", Icon: "x", Color: "teal"}, {Name: "b", Agent: "claude", Model: "opus", Icon: "plus", Color: "teal"}}
	if err := validateRoster(shared); err != nil {
		t.Errorf("shared color: %v", err)
	}
	bad := map[string][]Slot{
		"one slot":       good[:1],
		"duplicate name": {{Name: "Fast", Agent: "claude", Model: "haiku"}, {Name: "fast", Agent: "claude", Model: "opus"}},
		"blank name":     {{Name: " ", Agent: "claude", Model: "haiku"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"unknown agent":  {{Name: "a", Agent: "missing", Model: "x"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"flag as model":  {{Name: "a", Agent: "claude", Model: "--dangerous"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"space in model": {{Name: "a", Agent: "claude", Model: "a b"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"no provider":    {{Name: "a", Agent: "pi", Model: "qwen3"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"empty model":    {{Name: "a", Agent: "claude", Model: ""}, {Name: "b", Agent: "claude", Model: "opus"}},
		"trailing slash": {{Name: "a", Agent: "pi", Model: "ollama/"}, {Name: "b", Agent: "claude", Model: "opus"}},
		"same icon":      {{Name: "a", Agent: "claude", Model: "haiku", Icon: "x"}, {Name: "b", Agent: "claude", Model: "opus", Icon: "x"}},
		"unknown icon":   {{Name: "a", Agent: "claude", Model: "haiku", Icon: "moon"}, {Name: "b", Agent: "claude", Model: "opus"}},
	}
	for name, roster := range bad {
		fillIcons(roster)
		if validateRoster(roster) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFillIconsKeepsChosenOnes(t *testing.T) {
	roster := []Slot{{Name: "a"}, {Name: "b", Icon: "circle"}, {Name: "c", Icon: "star", Color: "teal"}, {Name: "d", Icon: "x"}}
	fillIcons(roster)
	var icons, colors []string
	for _, s := range roster {
		icons, colors = append(icons, s.Icon), append(colors, s.Color)
	}
	if !slices.Equal(icons, []string{"triangle", "circle", "star", "x"}) {
		t.Errorf("icons = %v", icons)
	}
	// b's circle used to be teal, which c already wears.
	if !slices.Equal(colors, []string{"gold", "violet", "teal", "orange"}) {
		t.Errorf("colors = %v", colors)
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
	roster := []Slot{{Name: "a", Agent: "claude", Model: "haiku"}, {Name: "b", Agent: "claude", Model: "opus"}}
	roles := ModelRoles{Guide: []string{"b", "a"}, Worker: []string{"a"}}
	if err := saveModels(roster, &roles); err != nil {
		t.Fatal(err)
	}
	if err := saveModels(roster, nil); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.IdleMinutes != 99 || len(got.Roster) != 2 ||
		!slices.Equal(got.ModelRoles.Guide, roles.Guide) || !slices.Equal(got.ModelRoles.Worker, roles.Worker) {
		t.Errorf("%+v", got)
	}
	roles.Guide = []string{"missing"}
	if err := saveModels(roster, &roles); err == nil {
		t.Fatal("accepted a role with an unknown roster slot")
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
