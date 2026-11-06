package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLanes covers a landed chat, an open chat ahead of the base, and a real
// merge commit no chat accounts for.
func TestLanes(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	n := 0
	commit := func(msg string) string {
		t.Helper()
		n++
		if err := os.WriteFile(filepath.Join(repo, "f"+strings.Repeat("x", n)), []byte(msg), 0o644); err != nil {
			t.Fatal(err)
		}
		commitAll(t, repo, msg)
		sha, _ := gitLine(repo, "rev-parse", "HEAD")
		return sha
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := git(repo, args...); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	commit("start")
	commit("one")
	run("checkout", "-q", "-b", "side")
	commit("side work")
	run("checkout", "-q", "main")
	landed := commit("from a chat")
	run("-c", "user.name=t", "-c", "user.email=t@t", "merge", "-q", "--no-ff", "-m", "merge side", "side")
	run("checkout", "-q", "-b", "exo/chat/open")
	commit("open one")
	commit("open two")
	run("checkout", "-q", "main")

	p := Project{Repo: repo, Base: "main", Path: "."}
	log, _ := git(repo, "log", "--first-parent", "--reverse", "--format=%H", "main")
	var series []LOCPoint
	for i, sha := range strings.Fields(log) {
		series = append(series, LOCPoint{Commit: sha, Time: int64(i+1) * 1000})
	}
	chats := []Chat{
		{ID: "a", Short: "landed", Status: StatusMerged, Created: 2500, Commit: landed, Commits: []Commit{{SHA: landed}}},
		{ID: "b", Short: "open", Status: StatusIdle, Branch: "exo/chat/open"},
		{ID: "c", Short: "nothing", Status: StatusClosed},
	}
	got := lanes(p, series, chats)
	type short struct {
		Name     string
		From, To int
		Commits  []int
		Count    int
	}
	var have []short
	for _, l := range got {
		have = append(have, short{l.Name, l.From, l.To, l.Commits, l.Count})
	}
	want := []short{
		{"landed", 1, 2, []int{2}, 1},
		{"open", 3, -1, nil, 2},
		{"merge side", 1, 3, nil, 1},
	}
	if !reflect.DeepEqual(have, want) {
		t.Fatalf("got %+v, want %+v", have, want)
	}
}
