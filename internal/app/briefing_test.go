package app

import (
	"slices"
	"strings"
	"testing"
)

func TestBriefingCoversEveryEditableSegment(t *testing.T) {
	a := settingsApp(t)
	view, err := a.Briefing("")
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]bool{}
	for _, c := range view.Cases {
		if c.Label == "" || c.Help == "" || len(c.Segments) == 0 {
			t.Fatalf("a case needs a label, help and segments: %+v", c)
		}
		for _, s := range c.Segments {
			shown[s.Key] = true
			if s.Label == "" || s.Where == "" {
				t.Fatalf("segment %q needs its label and place: %+v", s.Key, s)
			}
			if s.Editable && (s.Text == "" || s.Placeholder != s.Text || s.Lock != "") {
				t.Fatalf("global level: editable text is the default, as placeholder too: %+v", s)
			}
		}
	}
	for _, s := range segments {
		if !shown[s.Key] {
			t.Fatalf("segment %q appears in no case", s.Key)
		}
	}
	if len(view.Fields) != len(rolePrompts) || view.Values[promptGuideSystem] != "" || view.Project != "" {
		t.Fatalf("global form: %d fields, %+v", len(view.Fields), view.Values)
	}
}

func TestBriefingForProjectRendersLockedPartsAndLevels(t *testing.T) {
	a := settingsApp(t)
	root := t.TempDir()
	write(t, root, "README.md", "# Root\nRules here.\n")
	gitInit(t, root)
	if err := a.SaveSettings("prompts", promptForm(false, map[string]string{promptCost: "Global cost."})); err != nil {
		t.Fatal(err)
	}
	a.projects = []Project{
		{Slug: "p", Name: "P", Repo: root, Path: ".", Prompts: map[string]string{promptModes: "Project modes."}},
		{Slug: "old", Name: "Old", Archived: true},
		{Slug: chatsProject, Name: "Chats"},
	}
	view, err := a.Briefing("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Projects) != 1 || view.Projects[0].Slug != "p" {
		t.Fatalf("pickable projects: %+v", view.Projects)
	}
	if view.Project != "p" || len(view.Fields) != len(promptFields(true)) || view.Values[promptModes] != "Project modes." {
		t.Fatalf("project form: %+v", view.Values)
	}
	find := func(caseID, key string) BriefingSegment {
		i := slices.IndexFunc(view.Cases, func(c BriefingCase) bool { return c.ID == caseID })
		j := slices.IndexFunc(view.Cases[i].Segments, func(s BriefingSegment) bool { return s.Key == key })
		return view.Cases[i].Segments[j]
	}
	if s := find("worker_system", partCheckPolicy); s.Editable || !strings.Contains(s.Text, "Current exo check policy") || s.Lock == "" || s.Tokens == 0 {
		t.Fatalf("check policy renders live and stays locked: %+v", s)
	}
	if s := find("worker_system", partReadmeStack); !strings.Contains(s.Text, "Rules here.") {
		t.Fatalf("README stack renders from the project: %+v", s)
	}
	if s := find("worker_system", promptModes); s.Text != "Project modes." || s.Placeholder != promptDefault(promptModes) || !s.Editable {
		t.Fatalf("project override with the global as placeholder: %+v", s)
	}
	if s := find("worker_system", promptCost); s.Text != "Global cost." || s.Placeholder != "Global cost." {
		t.Fatalf("global text shows as both text and placeholder: %+v", s)
	}
	if s := find("models", promptDecideSystem); s.Editable || !s.Global || s.Text != decideSystem {
		t.Fatalf("global segments can't be edited per project: %+v", s)
	}
	if s := find("worker_system", partHarness); s.Where != placeOutside || s.Text != "" || s.Lock == "" {
		t.Fatalf("what the harness adds is shown as outside exo: %+v", s)
	}
	if _, err := a.Briefing("old"); err != nil {
		t.Fatal("archived projects can still be inspected")
	}
	for _, slug := range []string{chatsProject, "missing"} {
		if _, err := a.Briefing(slug); err == nil {
			t.Fatalf("%q should have no briefing", slug)
		}
	}
}
