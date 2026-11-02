package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSession(t *testing.T) {
	lines := []string{
		`{"type":"custom-title","customTitle":"x"}`,
		`not json at all`,
		`{"type":"user","cwd":"/r","gitBranch":"feat","timestamp":"2026-10-01T10:00:00.000Z","message":{"role":"user","content":"Hello there"}}`,
		`{"type":"assistant","timestamp":"2026-10-01T10:00:01.000Z","message":{"model":"claude-x","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"Looking"}]}}`,
		`{"type":"assistant","timestamp":"2026-10-01T10:00:02.000Z","message":{"model":"claude-x","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"a.go"}}]}}`,
		`{"type":"user","timestamp":"2026-10-01T10:00:03.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"file body","is_error":false}]}}`,
		`{"type":"assistant","timestamp":"2026-10-01T10:00:04.000Z","message":{"model":"claude-x","content":[{"type":"text","text":"Done"}]}}`,
		`{"type":"user","isMeta":true,"message":{"content":"caveat"}}`,
		`{"type":"user","isCompactSummary":true,"message":{"content":"summary"}}`,
		`{"type":"user","isSidechain":true,"message":{"content":"subagent"}}`,
		`{"type":"user","timestamp":"2026-10-01T10:00:05.000Z","message":{"content":"<command-name>/clear</command-name>"}}`,
		`{"type":"user","timestamp":"2026-10-01T10:00:06.000Z","message":{"content":[{"type":"text","text":"Look <system-reminder>hidden</system-reminder>"},{"type":"image","source":{"data":"AAAA"}}]}}`,
	}
	path := filepath.Join(t.TempDir(), "abc.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := parseSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.id != "abc" || s.cwd != "/r" || s.branch != "feat" || s.model != "claude-x" || s.images != 1 {
		t.Errorf("%+v", s)
	}
	if len(s.msgs) != 3 {
		t.Fatalf("%d messages: %+v", len(s.msgs), s.msgs)
	}
	a := s.msgs[1]
	if a.Text != "Looking\n\nDone" || len(a.Tools) != 1 || a.Tools[0].Output != "file body" || a.Tools[0].Input != "a.go" {
		t.Errorf("%+v", a)
	}
	if s.msgs[2].Text != "Look" {
		t.Errorf("%q", s.msgs[2].Text)
	}
}

func TestSessionInProject(t *testing.T) {
	whole := Project{Repo: "/r/repo", Path: "."}
	sub := Project{Repo: "/r/repo", Path: "api"}
	cases := []struct {
		cwd  string
		p    Project
		want bool
	}{
		{"/r/repo", whole, true},
		{"/r/repo/deep/er", whole, true},
		{"/r/repo/.claude/worktrees/x", whole, true},
		{"/r/repo/.exo/wt/x", whole, false},
		{"/r/repo-two", whole, false},
		{"/r", whole, false},
		{"/r/repo/api/v1", sub, true},
		{"/r/repo/web", sub, false},
		{"/r/repo/apiary", sub, false},
	}
	for _, c := range cases {
		if got := sessionInProject(c.cwd, c.p); got != c.want {
			t.Errorf("%s in %+v: %v", c.cwd, c.p, got)
		}
	}
}

func TestCleanUserText(t *testing.T) {
	for in, want := range map[string]string{
		"plain": "plain",
		"<task-notification>x</task-notification>":    "",
		"a <system-reminder>b</system-reminder>":      "a",
		"<b>bold</b> is fine in the middle of a line": "<b>bold</b> is fine in the middle of a line",
	} {
		if got := cleanUserText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestSessionsForSkipsExoWorktrees(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := "/r/repo"
	body := `{"type":"user","cwd":"/r/repo","timestamp":"2026-10-01T10:00:00.000Z","message":{"content":"hello"}}` + "\n"
	for _, dir := range []string{"-r-repo", "-r-repo--exo-wt-imp-1"} {
		path := filepath.Join(home, ".claude", "projects", dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "abc.jsonl"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := sessionsFor(Project{Repo: repo, Path: "."})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("found %d sessions", len(got))
	}
}
