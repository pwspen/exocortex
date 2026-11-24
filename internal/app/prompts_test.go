package app

import (
	"strings"
	"testing"
)

func TestRolePromptsFallBackByLevel(t *testing.T) {
	a := settingsApp(t)
	view, err := a.Settings("prompts")
	if err != nil || len(view.Fields) != len(rolePrompts) || view.Values[promptGuideSystem] != "" {
		t.Fatalf("got %+v, %v", view, err)
	}
	for _, f := range view.Fields {
		if f.Placeholder == "" || f.Kind != "multiline" {
			t.Fatalf("field %s needs its default as a multiline placeholder: %+v", f.Key, f)
		}
	}
	p := Project{Slug: "p"}
	if got := a.rolePrompt(p, promptGuideSystem); got != guidePrompt {
		t.Fatalf("default lost: %q", got)
	}
	values := map[string]any{promptGuideSystem: " Be terse. ", promptGuideRefill: "", promptWorkerStart: "", promptWorkerResume: ""}
	if err := a.SaveSettings("prompts", values); err != nil {
		t.Fatal(err)
	}
	if got := a.rolePrompt(p, promptGuideSystem); got != "Be terse." {
		t.Fatalf("global not applied: %q", got)
	}
	if got := a.rolePrompt(p, promptWorkerStart); got != workerStartPrompt {
		t.Fatalf("empty global should keep the default: %q", got)
	}
	if again, _ := loadConfig(); again.Prompts[promptGuideSystem] != "Be terse." || len(again.Prompts) != 1 {
		t.Fatalf("saved %+v", again.Prompts)
	}
	p.Prompts = map[string]string{promptGuideSystem: "Project voice"}
	if got := a.rolePrompt(p, promptGuideSystem); got != "Project voice" {
		t.Fatalf("project override lost: %q", got)
	}
	if a.SaveSettings("prompts", map[string]any{promptGuideSystem: "x"}) == nil {
		t.Fatal("accepted a partial section")
	}
}

func TestProjectPromptsOverrideAndShowEffectiveDefault(t *testing.T) {
	a := settingsApp(t)
	a.projects = []Project{{Slug: "p", Name: "P"}}
	if err := a.SaveSettings("prompts", map[string]any{promptGuideSystem: "", promptGuideRefill: "Refill {batch} now", promptWorkerStart: "", promptWorkerResume: ""}); err != nil {
		t.Fatal(err)
	}
	view, err := a.ProjectPrompts("p")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range view.Fields {
		want := promptDefault(f.Key)
		if f.Key == promptGuideRefill {
			want = "Refill {batch} now"
		}
		if f.Placeholder != want {
			t.Fatalf("%s placeholder %q, want the effective text %q", f.Key, f.Placeholder, want)
		}
	}
	values := map[string]any{promptGuideSystem: "", promptGuideRefill: "", promptWorkerStart: "Do it.", promptWorkerResume: ""}
	if err := a.SetProjectPrompts("p", values); err != nil {
		t.Fatal(err)
	}
	p, _ := a.project("p")
	if p.Prompts[promptWorkerStart] != "Do it." || len(p.Prompts) != 1 {
		t.Fatalf("saved %+v", p.Prompts)
	}
	if got := a.rolePrompt(p, promptWorkerStart); got != "Do it." {
		t.Fatalf("project override lost: %q", got)
	}
	if got := a.rolePrompt(p, promptGuideRefill); got != "Refill {batch} now" {
		t.Fatalf("project should fall back to the global: %q", got)
	}
	if a.SetProjectPrompts("p", map[string]any{"nope": "x"}) == nil {
		t.Fatal("accepted an unknown prompt key")
	}
	if _, err := a.ProjectPrompts("missing"); err == nil {
		t.Fatal("found a missing project")
	}
	values[promptWorkerStart] = ""
	if err := a.SetProjectPrompts("p", values); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.project("p"); p.Prompts != nil {
		t.Fatalf("clearing every override should drop the map: %+v", p.Prompts)
	}
}

func TestRefillMessageFillsBatch(t *testing.T) {
	got := refillMessage(guideRefillPrompt, 3)
	if !strings.Contains(got, "propose up to 3 tasks") || strings.Contains(got, batchToken) {
		t.Fatalf("got %q", got)
	}
	if refillMessage("No count here.", 3) != "No count here." {
		t.Fatal("text without the token should pass through")
	}
}
