package app

import (
	"encoding/json"
	"exocortex/internal/history"
	"strings"
	"testing"
)

func searchApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{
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
	t.Cleanup(a.closeHistory)
	saveSearchChats(t, a)
	return a
}

func hitIDs(hits []SearchHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Chat)
	}
	return out
}

func TestSearchRanksEndedChats(t *testing.T) {
	a := searchApp(t)
	hits, err := a.searchHistory("merge fails", history.Filter{Project: ""}, 0)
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
	if hits, _ = a.searchHistory("flaky", history.Filter{Project: ""}, 0); len(hits) != 1 || hits[0].Msg != 0 {
		t.Errorf("title match: got %+v", hits)
	}
	if hits, _ = a.searchHistory("merge", history.Filter{Project: "q"}, 0); strings.Join(hitIDs(hits), ",") != "c" {
		t.Errorf("project filter: got %v", hitIDs(hits))
	}
}

func TestSearchPrefixAndPlural(t *testing.T) {
	a := searchApp(t)
	hits, _ := a.searchHistory("runche", history.Filter{Project: ""}, 0)
	if len(hits) != 1 || hits[0].Chat != "a" || hits[0].Msg != 11 {
		t.Fatalf("prefix: got %+v", hits)
	}
	// A finished word isn't a prefix any more.
	if hits, _ = a.searchHistory("runche ", history.Filter{Project: ""}, 0); len(hits) != 0 {
		t.Errorf("finished word matched as prefix: %v", hitIDs(hits))
	}
	if hits, _ = a.searchHistory("hotkeys", history.Filter{Project: ""}, 0); len(hits) != 1 || hits[0].Chat != "b" {
		t.Errorf("plural: got %v", hitIDs(hits))
	}
}

func TestSearchFollowsReopenAndChanges(t *testing.T) {
	a := searchApp(t)
	if hits, _ := a.searchHistory("dictation", history.Filter{Project: ""}, 0); len(hits) != 1 {
		t.Fatalf("got %v", hitIDs(hits))
	}
	a.chats["b"].Status = StatusIdle
	saveSearchChats(t, a)
	if hits, _ := a.searchHistory("dictation", history.Filter{Project: ""}, 0); len(hits) != 0 {
		t.Fatalf("reopened chat still found: %v", hitIDs(hits))
	}
	a.chats["b"].Status, a.chats["b"].Updated = StatusClosed, 5
	a.msgs["b"] = append(a.msgs["b"], Msg{Role: "assistant", Text: "Added a parakeet fallback.", Time: 22})
	saveSearchChats(t, a)
	if hits, _ := a.searchHistory("parakeet", history.Filter{Project: ""}, 0); len(hits) != 1 || hits[0].Chat != "b" {
		t.Fatalf("changed chat not reindexed: %v", hitIDs(hits))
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
	a := searchApp(t)
	a.projects = []Project{{Slug: "p", Repo: t.TempDir()}}
	a.chats["w"] = &Chat{ID: "w", Project: "p", Status: StatusIdle, Worktree: "/wt"}
	for _, id := range []string{"e", "f", "g"} {
		a.chats[id] = &Chat{ID: id, Project: "p", Title: "merge " + id, Status: StatusMerged}
	}
	saveSearchChats(t, a)
	agent := func(args string) int {
		out, err := a.searchCall("", []byte(args))
		if err != nil {
			t.Fatal(err)
		}
		var hits []SearchHit
		if err := json.Unmarshal([]byte(out), &hits); err != nil {
			t.Fatal(err)
		}
		return len(hits)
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
	if hits, _ := a.searchHistory("merge", history.Filter{Project: ""}, 0); len(hits) != 3 {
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

func saveSearchChats(t *testing.T, a *App) {
	t.Helper()
	for _, c := range a.chats {
		if c.Ref == "" {
			c.Ref = newChatRef()
		}
		if err := a.storeChat(*c, a.msgs[c.ID], nil); err != nil {
			t.Fatal(err)
		}
	}
}
