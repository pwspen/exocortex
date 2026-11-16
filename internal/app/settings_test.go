package app

import (
	"testing"
)

func settingsApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return &App{cfg: cfg}
}

func TestSettingsSections(t *testing.T) {
	a := settingsApp(t)
	view, err := a.Settings("search")
	if err != nil || view.Values["max_results"] != float64(a.cfg.Search.MaxResults) {
		t.Fatalf("got %+v, %v", view, err)
	}
	if err := a.SaveSettings("search", map[string]any{"agent_results": 2.0, "max_results": 3.0}); err != nil {
		t.Fatal(err)
	}
	if a.cfg.Search != (SearchConfig{AgentResults: 2, MaxResults: 3}) {
		t.Fatalf("got %+v", a.cfg.Search)
	}
	// Rules between fields stay in the section's own save.
	if a.SaveSettings("search", map[string]any{"agent_results": 5.0, "max_results": 3.0}) == nil {
		t.Fatal("agents got more than the maximum")
	}
	if a.SaveSettings("chats", map[string]any{"chat_lifetime_minutes": 1.5}) == nil {
		t.Fatal("accepted a fraction of a minute")
	}
	if err := a.SaveSettings("chats", map[string]any{"chat_lifetime_minutes": 0.0}); err != nil || a.cfg.ChatLifetimeMinutes != 0 {
		t.Fatalf("0 turns closing off: %v", err)
	}
	if _, err := a.Settings("nope"); err == nil {
		t.Fatal("found an unknown section")
	}
}

func TestAgentSettings(t *testing.T) {
	a := settingsApp(t)
	view, err := a.Settings("agent-claude")
	if err != nil || view.Values["subagent_model"] != "" || len(view.Fields) != 1 {
		t.Fatalf("got %+v, %v", view, err)
	}
	if a.SaveSettings("agent-claude", map[string]any{"subagent_model": "-x"}) == nil {
		t.Fatal("accepted a flag as the subagent model")
	}
	if err := a.SaveSettings("agent-claude", map[string]any{"subagent_model": " haiku "}); err != nil {
		t.Fatal(err)
	}
	if got := (host{a}).Settings("claude").Values["subagent_model"]; got != "haiku" {
		t.Fatalf("the adapter got %v", got)
	}
	if again, _ := loadConfig(); again.Agents["claude"]["subagent_model"] != "haiku" {
		t.Fatal("not saved")
	}
	if _, err := a.Settings("agent-pi"); err == nil {
		t.Fatal("pi has no fields of its own")
	}
}

func TestApprovalDefault(t *testing.T) {
	a := settingsApp(t)
	view, err := a.Settings("approval")
	if err != nil || view.Values["run_classifier"] != true || view.Values["ask_web"] != false {
		t.Fatalf("default: %+v, %v", view, err)
	}
	for _, enabled := range []bool{false, true} {
		if err := a.SaveSettings("approval", map[string]any{"run_classifier": enabled, "ask_web": enabled}); err != nil {
			t.Fatal(err)
		}
		again, err := loadConfig()
		if err != nil || again.AutoApproveDefault != !enabled || a.cfg.AutoApproveDefault != !enabled ||
			again.AskWebDefault != enabled || a.cfg.AskWebDefault != enabled {
			t.Fatalf("not persisted: %+v, %v", again, err)
		}
	}
}
