package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadmeGoal(t *testing.T) {
	cases := []struct{ name, markdown, want string }{
		{"first paragraph after the title", "# exo\n\n```bash\ncurl install\n```\n\nYou have a fixed attention bandwidth.\nYour exoskeleton does not.\n\nSecond paragraph.", "You have a fixed attention bandwidth. Your exoskeleton does not."},
		{"a goal heading wins over the opening", "# tool\n\nA CLI for widgets.\n\n## Goal\n\nMake widgets boring.\n\n## Usage\n", "Make widgets boring."},
		{"purpose and why headings count", "# x\n\nIntro.\n\n### Why this exists\nBecause spreadsheets broke.\n", "Because spreadsheets broke."},
		{"badges, images, html and tables are skipped", "# x\n[![ci](b.svg)](u)\n![logo](l.png)\n<!-- note -->\n<p align=\"center\">x</p>\n| a | b |\n\nReal text here.\n", "Real text here."},
		{"an empty goal section falls back to the opening", "# x\n\nOpening line.\n\n## Goals\n\n## Install\n", "Opening line."},
		{"nothing but headings and code", "# x\n\n```\ncode\n```\n\n## Install\n", ""},
		{"no title at all", "Just a sentence.\n", "Just a sentence."},
	}
	for _, c := range cases {
		if got := readmeGoal(c.markdown); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	long := strings.Repeat("word ", 400)
	if got := readmeGoal("# x\n\n" + long); len(got) > goalMaxChars+3 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long goals are clipped at a word: %d chars", len(got))
	}
}

func TestProjectGoalPrefersReadmeThenRootThenPrivate(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "svc"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := Project{Repo: repo, Path: "svc", Goal: "Private aim."}
	if g := projectGoal(p); g != (Goal{Text: "Private aim.", Source: "private"}) {
		t.Fatalf("no README falls back to the private goal: %+v", g)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# repo\n\nRoot purpose.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if g := projectGoal(p); g != (Goal{Text: "Root purpose.", Source: "readme", File: "README.md"}) {
		t.Fatalf("a folder project reads the root README: %+v", g)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc", "README.md"), []byte("# svc\n\nService purpose.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if g := projectGoal(p); g != (Goal{Text: "Service purpose.", Source: "readme", File: "svc/README.md"}) {
		t.Fatalf("the project folder's README comes first: %+v", g)
	}
	if g := projectGoal(Project{Repo: repo, Path: "."}); g.File != "README.md" || g.Text != "Root purpose." {
		t.Fatalf("whole-repo project: %+v", g)
	}
	if g := projectGoal(Project{Repo: t.TempDir(), Path: "."}); g != (Goal{}) {
		t.Fatalf("nothing stated: %+v", g)
	}
}

func TestPrivateGoalSettings(t *testing.T) {
	a := settingsApp(t)
	a.projects = []Project{{Slug: "p", Repo: t.TempDir(), Path: "."}}
	view, err := a.ProjectGoalSettings("p")
	if err != nil || view.Values["goal"] != "" {
		t.Fatalf("empty form: %+v %v", view, err)
	}
	if err := a.SetProjectGoal("p", map[string]any{"goal": "  Ship it.  "}); err != nil {
		t.Fatal(err)
	}
	if a.projects[0].Goal != "Ship it." {
		t.Fatalf("saved %q", a.projects[0].Goal)
	}
	if err := a.SetProjectGoal("p", map[string]any{"goal": strings.Repeat("x", goalMaxChars+1)}); err == nil {
		t.Fatal("overlong goals are refused")
	}
	if err := a.SetProjectGoal("p", map[string]any{"other": "x"}); err == nil {
		t.Fatal("unknown fields are refused")
	}
	if err := a.SetProjectGoal(chatsProject, map[string]any{"goal": "x"}); err == nil {
		t.Fatal("the Chats workspace has no goal")
	}
	if privateGoalText(Project{}) != "" || !strings.Contains(privateGoalText(a.projects[0]), "Ship it.") {
		t.Fatal("the prompt segment follows the setting")
	}
}
