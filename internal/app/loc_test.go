package app

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// fakeSCC puts a stand-in for scc where ensureSCC looks, so nothing is
// installed. It reports every non-blank line of each file as code.
func fakeSCC(t *testing.T) string {
	t.Helper()
	bin := sccPath()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
printf '[{"Name":"Any","Files":['
find . -type f | sed 's|^\./||' | {
  sep=
  while read -r f; do
    printf '%s{"Location":"%s","Code":%d}' "$sep" "$f" "$(grep -c . "$f")"
    sep=,
  done
}
printf ']}]'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func locRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitInit(t, dir)
	return dir
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSampleCommits(t *testing.T) {
	commits := func(n int) []locCommit {
		out := make([]locCommit, n)
		for i := range out {
			out[i] = locCommit{n: i + 1}
		}
		return out
	}
	if got := sampleCommits(commits(10), 400); len(got) != 10 {
		t.Fatalf("short history sampled: %d", len(got))
	}
	small, grown := sampleCommits(commits(1000), 400), sampleCommits(commits(1001), 400)
	if len(small) > 401 || small[0].n != 1 || small[len(small)-1].n != 1000 {
		t.Fatalf("sample of 1000: %d, %d..%d", len(small), small[0].n, small[len(small)-1].n)
	}
	// Growing history keeps the earlier picks, so their counts stay cached.
	for i := range len(small) - 1 {
		if small[i].n != grown[i].n {
			t.Fatalf("pick %d moved from %d to %d", i, small[i].n, grown[i].n)
		}
	}
	if grown[len(grown)-1].n != 1001 {
		t.Fatal("newest commit dropped")
	}
}

func TestDailyCommitsFromProjectHistory(t *testing.T) {
	dir := locRepo(t)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	older := today.AddDate(0, 0, -3)
	yesterday := today.AddDate(0, 0, -1)
	t.Setenv("GIT_AUTHOR_DATE", today.AddDate(0, 0, -60).Format(time.RFC3339))
	commit := func(when time.Time, file, body string) {
		t.Helper()
		t.Setenv("GIT_COMMITTER_DATE", when.Format(time.RFC3339))
		writeFiles(t, dir, map[string]string{file: body})
		commitAll(t, dir, body)
	}
	gitRun := func(args ...string) {
		t.Helper()
		if _, err := git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	commit(today.AddDate(0, 0, -30), "alpha/a.go", "outside window")
	commit(older, "alpha/a.go", "one")
	commit(older.In(time.FixedZone("UTC−07", -7*60*60)), "alpha/a.go", "two")
	gitRun("switch", "-c", "side")
	commit(older, "alpha/side.go", "side branch change")
	gitRun("switch", "main")
	commit(yesterday, "beta/b.go", "outside project")
	gitRun("merge", "--no-ff", "--no-edit", "side")
	commit(yesterday, "alpha/a.go", "three")

	l := newLOCIndex(filepath.Join(t.TempDir(), "loc.json"), nil)
	p := Project{Repo: dir, Path: "alpha", Base: "main"}
	h, err := l.History(p, p.Base)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{older.Format(time.DateOnly): 2, yesterday.Format(time.DateOnly): 2}
	got := map[string]int{}
	first, err := time.Parse(time.DateOnly, h.daily[0].Date)
	if err != nil {
		t.Fatal(err)
	}
	for i, day := range h.daily {
		if date := first.AddDate(0, 0, i).Format(time.DateOnly); day.Date != date {
			t.Fatalf("day %d = %q, want %q", i, day.Date, date)
		}
		if day.Count > 0 {
			got[day.Date] = day.Count
		}
	}
	if len(h.daily) != 30 || !maps.Equal(got, want) {
		t.Fatalf("30 daily commit counts = %v, want nonzero counts %v", h.daily, want)
	}
}

func TestLOCHistoryCountsCodeWithSCC(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	fakeSCC(t)
	dir := locRepo(t)
	writeFiles(t, dir, map[string]string{
		"main.go":         "package main\n\nfunc main() {}\n",
		"main_test.go":    "package main\n",
		"web/app.ts":      "export const a = 1;\n",
		"vendor/x/lib.go": "package x\n",
		"README.md":       "# Repo\n",
		"img.go":          "a\x00b\n",
	})
	commitAll(t, dir, "one")
	writeFiles(t, dir, map[string]string{"web/app.ts": "export const a = 1;\nexport const b = 2;\n"})
	commitAll(t, dir, "two")
	cache := filepath.Join(t.TempDir(), "loc.json")
	l := newLOCIndex(cache, func() (string, error) { return sccPath(), nil })
	p := Project{Repo: dir, Path: ".", Base: "main"}
	h, err := l.History(p, "main")
	if err != nil || len(h.points) != 0 || len(h.missing) != 2 || h.commits != 2 {
		t.Fatalf("before counting: %+v %v", h, err)
	}
	if s := l.snapshot(p, h.tree); !s.needsCount() {
		t.Fatalf("new tree already has file counts: %+v", s)
	}
	l.countSnapshot(p, h.tree)
	s := l.snapshot(p, h.tree)
	if !maps.Equal(s.Files, map[string]int{"main.go": 2, "web/app.ts": 2}) {
		t.Fatalf("snapshot should count exactly the chart's files: %+v", s)
	}
	if old := l.snapshot(p, h.missing[0].tree); !old.needsCount() {
		t.Fatalf("different tree should not reuse the current files: %+v", old)
	}
	if err := l.Fill(dir, h.missing); err != nil {
		t.Fatal(err)
	}
	if h, err = l.History(p, "main"); err != nil || len(h.missing) != 0 || len(h.points) != 2 {
		t.Fatalf("after counting: %+v %v", h, err)
	}
	last := h.points[1]
	if last.N != 2 || last.Total != 4 || last.ByLang["Go"] != 2 || last.ByLang["TypeScript"] != 2 {
		t.Fatalf("tests, vendored code, prose and binaries must not count: %+v", last)
	}
	// Counts are cached by tree, so they survive without scc.
	again := newLOCIndex(cache, func() (string, error) { return "", errors.New("no scc") })
	if h, err := again.History(p, "main"); err != nil || len(h.missing) != 0 || h.points[0].Total != 3 {
		t.Fatalf("cached history: %+v %v", h, err)
	}
	if s := again.snapshot(p, h.tree); s.needsCount() || s.Files["web/app.ts"] != 2 {
		t.Fatalf("file counts should be kept beside the cache: %+v", s)
	}
	frames, skipped := again.frames(h.points)
	want := []CodeFrame{
		{Commit: h.points[0].Commit, N: 1, Time: h.points[0].Time, Files: map[string]int{"main.go": 2, "web/app.ts": 1}},
		{Commit: h.points[1].Commit, N: 2, Time: h.points[1].Time, Files: map[string]int{"web/app.ts": 2}},
	}
	if skipped != 0 || len(frames) != 2 || !maps.Equal(frames[0].Files, want[0].Files) || !maps.Equal(frames[1].Files, want[1].Files) {
		t.Fatalf("frames should carry each commit's changed files: %+v skipped %d", frames, skipped)
	}
	if frames[1].Commit != want[1].Commit || frames[1].N != 2 {
		t.Fatalf("frames should name their commit: %+v", frames[1])
	}
	// A tree whose file counts vanished is left out and reported, not fatal.
	if err := os.Remove(again.filesPath(h.points[0].tree)); err != nil {
		t.Fatal(err)
	}
	if frames, skipped := again.frames(h.points); skipped != 1 || len(frames) != 1 || frames[0].Files["main.go"] != 2 {
		t.Fatalf("missing file counts should skip the frame and start the next in full: %+v %d", frames, skipped)
	}
}

func TestCodeFramesMarkRemovedFiles(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	fakeSCC(t)
	dir := locRepo(t)
	writeFiles(t, dir, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})
	commitAll(t, dir, "both")
	if err := os.Remove(filepath.Join(dir, "b.go")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir, "drop b")
	l := newLOCIndex(filepath.Join(t.TempDir(), "loc.json"), func() (string, error) { return sccPath(), nil })
	p := Project{Repo: dir, Path: ".", Base: "main"}
	h, err := l.History(p, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Fill(dir, h.missing); err != nil {
		t.Fatal(err)
	}
	if h, err = l.History(p, "main"); err != nil {
		t.Fatal(err)
	}
	frames, _ := l.frames(h.points)
	if len(frames) != 2 || !maps.Equal(frames[1].Files, map[string]int{"b.go": 0}) {
		t.Fatalf("a removed file should appear as 0: %+v", frames)
	}
}

func TestLOCHistoryOfMonorepoProject(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	fakeSCC(t)
	dir := locRepo(t)
	writeFiles(t, dir, map[string]string{"alpha/a.go": "package a\n", "beta/b.go": "package b\n"})
	commitAll(t, dir, "both")
	writeFiles(t, dir, map[string]string{"beta/b.go": "package b\n\nvar B = 1\n"})
	commitAll(t, dir, "beta only")
	l := newLOCIndex(filepath.Join(t.TempDir(), "loc.json"), func() (string, error) { return sccPath(), nil })
	p := Project{Repo: dir, Path: "alpha", Base: "main"}
	h, err := l.History(p, "main")
	if err != nil || h.commits != 1 || len(h.missing) != 1 {
		t.Fatalf("alpha's history should skip beta's commits: %+v %v", h, err)
	}
	if n, err := l.Count(dir, h.missing[0].tree); err != nil || n.Total != 1 {
		t.Fatalf("alpha counted %+v %v", n, err)
	}
	l.countSnapshot(p, h.tree)
	if got := l.snapshot(p, h.tree); !maps.Equal(got.Files, map[string]int{"a.go": 1}) {
		t.Fatalf("snapshot should be relative to the project folder: %+v", got)
	}
}

// A branch named like a folder made git refuse the revision. Seen on a real repo.
func TestLOCHistoryWithBranchNamedLikeFolder(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	fakeSCC(t)
	dir := locRepo(t)
	writeFiles(t, dir, map[string]string{"feature/a.py": "x = 1\n"})
	commitAll(t, dir, "init")
	if out, err := exec.Command("git", "-C", dir, "branch", "feature").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	l := newLOCIndex(filepath.Join(t.TempDir(), "loc.json"), func() (string, error) { return sccPath(), nil })
	p := Project{Repo: dir, Path: ".", Base: "feature"}
	h, err := l.History(p, p.Base)
	if err == nil {
		err = l.Fill(dir, h.missing)
	}
	if err == nil {
		h, err = l.History(p, p.Base)
	}
	if err != nil || len(h.points) != 1 || h.points[0].Total != 1 {
		t.Errorf("%+v %v", h, err)
	}
}

func TestHistoryWindowSamplesInsideDates(t *testing.T) {
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	var commits []locCommit
	for i := range 1000 {
		commits = append(commits, locCommit{sha: "earlier", n: i + 1, time: start.UnixMilli() - int64(1000-i)})
	}
	commits = append(commits, locCommit{sha: "first", n: 1001, time: start.UnixMilli()},
		locCommit{sha: "last", n: 1002, time: end.UnixMilli() - 1},
		locCommit{sha: "later", n: 1003, time: end.UnixMilli()})
	var h locHistory
	cs := (chartWindow{start, end}).sample(commits, &h)
	if len(cs) != 3 || cs[0] != commits[999] || cs[1] != commits[1000] || cs[2] != commits[1001] ||
		len(h.activity) != 1 || h.activity[0] != (commitDay{"2026-11-02", 2}) {
		t.Fatalf("window %+v activity %+v", cs, h.activity)
	}
	h = locHistory{}
	cs = (chartWindow{end, end.AddDate(0, 0, 1)}).sample(commits[:1002], &h)
	if len(cs) != 1 || cs[0] != commits[1001] || len(h.activity) != 0 {
		t.Fatalf("quiet window %+v activity %+v", cs, h.activity)
	}
}
