package app

import (
	"slices"
	"strings"
	"testing"

	"exocortex/fields"
)

// promptForm is a whole prompts form, every editable field empty but the given.
func promptForm(project bool, set map[string]string) map[string]any {
	values := map[string]any{}
	for _, f := range promptFields(project) {
		values[f.Key] = set[f.Key]
	}
	return values
}

func TestSegmentRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range segments {
		if seen[s.Key] || s.Key == "" || s.Label == "" {
			t.Fatalf("segment needs a unique key and a label: %+v", s)
		}
		seen[s.Key] = true
		if s.editable() == (s.Text == "") {
			t.Fatalf("editable segments have text and locked ones only a reason: %+v", s)
		}
		if !s.editable() && s.Lock == "" {
			t.Fatalf("a locked segment needs its reason: %+v", s)
		}
	}
	global := promptFields(false)
	project := promptFields(true)
	if len(global) <= len(project) || slices.ContainsFunc(project, func(f fields.Field) bool { return f.Key == promptDecideSystem }) {
		t.Fatalf("project forms leave out exo's own model prompts: %d global, %d project", len(global), len(project))
	}
	for _, key := range []string{partCheckPolicy, partReadmeStack, partHarness} {
		if slices.ContainsFunc(global, func(f fields.Field) bool { return f.Key == key }) {
			t.Fatalf("%s can't be edited", key)
		}
	}
}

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
	if err := a.SaveSettings("prompts", promptForm(false, map[string]string{promptGuideSystem: " Be terse. "})); err != nil {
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
	p.Prompts = map[string]string{promptGuideSystem: "Project voice", promptDecideSystem: "Decide my way"}
	if got := a.rolePrompt(p, promptGuideSystem); got != "Project voice" {
		t.Fatalf("project override lost: %q", got)
	}
	if got := a.rolePrompt(p, promptDecideSystem); got != decideSystem {
		t.Fatalf("a global segment should ignore a project's value: %q", got)
	}
	if a.SaveSettings("prompts", map[string]any{promptGuideSystem: "x"}) == nil {
		t.Fatal("accepted a partial section")
	}
}

func TestProjectPromptsOverrideAndShowEffectiveDefault(t *testing.T) {
	a := settingsApp(t)
	a.projects = []Project{{Slug: "p", Name: "P"}}
	if err := a.SaveSettings("prompts", promptForm(false, map[string]string{promptGuideRefill: "Refill {batch} now"})); err != nil {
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
		if f.Key == promptDecideSystem {
			t.Fatal("a project can't override exo's own model prompts")
		}
	}
	values := promptForm(true, map[string]string{promptWorkerStart: "Do it."})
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
	if a.SetProjectPrompts("p", promptForm(false, nil)) == nil {
		t.Fatal("accepted a global-only key for a project")
	}
	if _, err := a.ProjectPrompts("missing"); err == nil {
		t.Fatal("found a missing project")
	}
	if err := a.SetProjectPrompts("p", promptForm(true, nil)); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.project("p"); p.Prompts != nil {
		t.Fatalf("clearing every override should drop the map: %+v", p.Prompts)
	}
}

func TestSystemPromptAssemblesByRole(t *testing.T) {
	a := settingsApp(t)
	p := Project{Slug: "p", Prompts: map[string]string{promptCost: "Read sparingly."}}
	worker := a.systemPrompt(Chat{}, p, "Policy: checks on.\n\n", "# README\nRules.")
	for _, want := range []string{"exo search and read_chat", "Policy: checks on.", "Read sparingly.", folderGuidance, browserGuide, "# README\nRules."} {
		if !strings.Contains(worker, want) {
			t.Fatalf("worker prompt lacks %q:\n%s", want, worker)
		}
	}
	if strings.Contains(worker, "grep first") || strings.Contains(worker, guidePrompt) || strings.Contains(worker, "\n\n\n") {
		t.Fatalf("worker prompt should use the project's text once per segment and no guide text:\n%s", worker)
	}
	if i, j := strings.Index(worker, "Policy:"), strings.Index(worker, "# README"); i < 0 || j < i {
		t.Fatal("the README stack should close the prompt")
	}
	guide := a.systemPrompt(Chat{Role: roleGuide}, p, "Policy: checks on.", "# README")
	if !strings.HasPrefix(guide, guidePrompt) || !strings.Contains(guide, folderGuidance) || strings.Contains(guide, browserGuide) || !strings.HasSuffix(guide, "# README") {
		t.Fatalf("guide prompt is its own text, folder guidance, policy and READMEs:\n%s", guide)
	}
	if strings.Contains(worker, "kept in exo rather than the repository") {
		t.Fatal("a project without a private goal sends no goal segment")
	}
	p.Goal = "Land the three upstream patches."
	for _, prompt := range []string{a.systemPrompt(Chat{}, p, "Policy", "# README"), a.systemPrompt(Chat{Role: roleGuide}, p, "Policy", "# README"), a.agentGuide(p, "Policy")} {
		if i, j := strings.Index(prompt, "Policy"), strings.Index(prompt, "Land the three upstream patches."); i < 0 || j < i {
			t.Fatalf("the private goal follows the check policy:\n%s", prompt)
		}
	}
}

func TestCommitNudgeByLevel(t *testing.T) {
	a := settingsApp(t)
	if err := a.SaveSettings("prompts", promptForm(false, map[string]string{promptCommitNudge: "Commit now."})); err != nil {
		t.Fatal(err)
	}
	p := Project{Prompts: map[string]string{promptCommitStyle: "One line is fine."}}
	if got := a.commitNudge(p); got != "Commit now.\n\nOne line is fine." {
		t.Fatalf("got %q", got)
	}
	if got := hookCommitNudge(); got != "Commit now. "+commitDescriptionGuidance {
		t.Fatalf("the stop hook reads the global texts only: %q", got)
	}
}

func TestToolDescriptionsFollowRoleAndProject(t *testing.T) {
	a := settingsApp(t)
	a.projects = []Project{{Slug: "p", Prompts: map[string]string{promptToolAsk: "Ask nicely."}}}
	a.chats = map[string]*Chat{"w": {ID: "w", Project: "p"}, "g": {ID: "g", Project: "p", Role: roleGuide}}
	byName := func(tools []map[string]any) map[string]string {
		out := map[string]string{}
		for _, tool := range tools {
			out[tool["name"].(string)] = tool["description"].(string)
		}
		return out
	}
	worker := byName(a.describedTools("w"))
	if worker[toolAsk] != "Ask nicely." || worker[toolQueue] != promptDefault(promptToolQueue) || worker[toolPropose] == "" || worker[toolSearch] == "" || worker[toolReadChat] == "" {
		t.Fatalf("worker tools: %+v", worker)
	}
	guide := byName(a.describedTools("g"))
	if _, has := guide[toolPropose]; has || guide[toolQueue] != promptDefault(promptToolQueueGuide) || guide[toolAsk] != "Ask nicely." {
		t.Fatalf("guide tools: %+v", guide)
	}
	if mcpTools[0]["description"] != nil {
		t.Fatal("descriptions come from the registry, not the schema")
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
