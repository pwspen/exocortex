package main

import (
	"strings"
	"testing"
)

func searchApp() *App {
	return &App{
		cfg: Config{Search: SearchConfig{AgentResults: 5, MaxResults: 30}},
		chats: map[string]*Chat{
			"a": {ID: "a", Project: "p", Title: "Fix the flaky merge", Status: StatusMerged, Updated: 1},
			"b": {ID: "b", Project: "p", Title: "Dictation hotkey", Status: StatusClosed, Updated: 2},
			"c": {ID: "c", Project: "q", Title: "Merge button styling", Status: StatusMerged, Updated: 3},
			"d": {ID: "d", Project: "p", Title: "Open chat about merges", Status: StatusIdle, Updated: 4},
		},
		msgs: map[string][]Msg{
			"a": {{Role: "user", Text: "the merge sometimes fails when checks race", Time: 10},
				{Role: "assistant", Text: "Found it: runChecks raced the worktree setup.", Time: 11}},
			"b": {{Role: "user", Text: "make the dictation hotkey configurable", Time: 20},
				{Role: "user", Text: "merge merge merge", Time: 21, Auto: true}},
			"c": {{Role: "assistant", Text: "The merge button is now green.", Time: 30}},
			"d": {{Role: "user", Text: "merge everything", Time: 40}},
		},
	}
}

func hitIDs(hits []SearchHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Chat)
	}
	return out
}

func TestSearchRanksEndedChats(t *testing.T) {
	a := searchApp()
	hits, err := a.Search("merge fails", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	// The open chat and exo's own messages aren't searched.
	if got := strings.Join(hitIDs(hits), ","); got != "a,c" {
		t.Fatalf("hits = %s, want a,c", got)
	}
	if hits[0].Msg != 10 {
		t.Errorf("best chunk of a should hold both words, got msg %d", hits[0].Msg)
	}
	if hits, _ = a.Search("flaky", "", 0); len(hits) != 1 || hits[0].Msg != 0 {
		t.Errorf("title match: got %+v", hits)
	}
	if hits, _ = a.Search("merge", "q", 0); strings.Join(hitIDs(hits), ",") != "c" {
		t.Errorf("project filter: got %v", hitIDs(hits))
	}
}

func TestSearchPrefixAndPlural(t *testing.T) {
	a := searchApp()
	hits, _ := a.Search("runche", "", 0)
	if len(hits) != 1 || hits[0].Chat != "a" || hits[0].Msg != 11 {
		t.Fatalf("prefix: got %+v", hits)
	}
	// A finished word isn't a prefix any more.
	if hits, _ = a.Search("runche ", "", 0); len(hits) != 0 {
		t.Errorf("finished word matched as prefix: %v", hitIDs(hits))
	}
	if hits, _ = a.Search("hotkeys", "", 0); len(hits) != 1 || hits[0].Chat != "b" {
		t.Errorf("plural: got %v", hitIDs(hits))
	}
}

func TestSearchFollowsReopenAndChanges(t *testing.T) {
	a := searchApp()
	if hits, _ := a.Search("dictation", "", 0); len(hits) != 1 {
		t.Fatalf("got %v", hitIDs(hits))
	}
	a.chats["b"].Status = StatusIdle
	if hits, _ := a.Search("dictation", "", 0); len(hits) != 0 {
		t.Fatalf("reopened chat still found: %v", hitIDs(hits))
	}
	a.chats["b"].Status, a.chats["b"].Updated = StatusClosed, 5
	a.msgs["b"] = append(a.msgs["b"], Msg{Role: "assistant", Text: "Added a parakeet fallback.", Time: 22})
	if hits, _ := a.Search("parakeet", "", 0); len(hits) != 1 || hits[0].Chat != "b" {
		t.Fatalf("changed chat not reindexed: %v", hitIDs(hits))
	}
	for range 5 {
		a.chats["b"].Updated++
		a.Search("x", "", 0)
	}
	if a.search.deadDocs > a.search.live {
		t.Errorf("index never compacted: %d dead, %d live", a.search.deadDocs, a.search.live)
	}
}

func TestSnippet(t *testing.T) {
	text := strings.Repeat("filler words here ", 20) + "the Merge failed\n\non main " + strings.Repeat("tail ", 60)
	parts := snippet(text, map[string]bool{"merge": true})
	var b strings.Builder
	hits := 0
	for _, p := range parts {
		b.WriteString(p.Text)
		if p.Hit {
			hits++
			if p.Text != "Merge" {
				t.Errorf("hit = %q", p.Text)
			}
		}
	}
	s := b.String()
	if hits != 1 || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") || !strings.Contains(s, "the Merge failed on main") {
		t.Errorf("snippet = %q", s)
	}
	if len(s) > snippetBytes+10 {
		t.Errorf("snippet is %d bytes", len(s))
	}
}

func TestSearchCounts(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	if got := defaultConfig().Search; got != (SearchConfig{AgentResults: 5, MaxResults: 30}) {
		t.Errorf("defaults = %+v", got)
	}
	a := searchApp()
	a.projects = []Project{{Slug: "p", Repo: t.TempDir()}}
	a.chats["w"] = &Chat{ID: "w", Project: "p", Status: StatusIdle, Worktree: "/wt"}
	for _, id := range []string{"e", "f", "g"} {
		a.chats[id] = &Chat{ID: id, Project: "p", Title: "merge " + id, Status: StatusMerged}
	}
	agent := func(args string) int {
		out, err := a.searchCall("", []byte(args))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(out, "messages.jsonl")
	}
	if err := a.SetSearchConfig(SearchConfig{AgentResults: 2, MaxResults: 3}); err != nil {
		t.Fatal(err)
	}
	if n := agent(`{"dir":"/wt","query":"merge"}`); n != 2 {
		t.Errorf("agent default gave %d chats, want 2", n)
	}
	if n := agent(`{"dir":"/wt","query":"merge","limit":9}`); n != 3 {
		t.Errorf("agent limit over the max gave %d chats, want 3", n)
	}
	if hits, _ := a.Search("merge", "", 0); len(hits) != 3 {
		t.Errorf("page search gave %d chats, want 3", len(hits))
	}
	if got, err := loadConfig(); err != nil || got.Search != (SearchConfig{AgentResults: 2, MaxResults: 3}) {
		t.Errorf("saved %+v %v", got.Search, err)
	}
	for _, bad := range []SearchConfig{{0, 3}, {2, 0}, {4, 3}} {
		if a.SetSearchConfig(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
