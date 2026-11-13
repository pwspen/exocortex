package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFollowupSuggestionsAreIdeasAndScanOnce(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	a.cfg = cfg
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		prompt := request.Messages[len(request.Messages)-1].Content
		if !strings.Contains(prompt, "Discuss a future shortcut") || !strings.Contains(prompt, "+chat") {
			t.Errorf("missing conversation or actual merged changes: %s", prompt)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `[{"id":"injected","title":"Shortcut","detail":"Explore the discussed shortcut","chat":"unauthorized"}]`}}}})
	}))
	defer server.Close()
	if err := a.SetProviderOverride(FlowText, "local-chat", ProviderOverride{URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetFlowProvider(FlowText, "local-chat"); err != nil {
		t.Fatal(err)
	}
	c.Status, c.FollowupState = StatusMerged, "pending"
	c.FollowupBase, _ = gitLine(repo, "rev-parse", "main")
	c.Commit, _ = gitLine(c.Worktree, "rev-parse", "HEAD")
	a.msgs[c.ID] = []Msg{{Role: "user", Text: "Discuss a future shortcut"}}
	if err := a.storeChat(*c, a.msgs[c.ID], nil); err != nil {
		t.Fatal(err)
	}
	delete(a.msgs, c.ID)
	a.suggestFollowups(c.ID)
	a.suggestFollowups(c.ID)
	a.resumeFollowups()
	if calls.Load() != 1 || c.FollowupState != "done" || len(c.Followups) != 1 {
		t.Fatalf("scan not idempotent: %d %+v", calls.Load(), c)
	}
	if c.Followups[0].Chat != "" || c.Followups[0].ID == "injected" || len(a.tasks.Items) != 0 {
		t.Fatal("model supplied executable state")
	}
}

func TestFollowupOpensOneUnapprovedLinkedChat(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	c.Status, c.Commit = StatusMerged, "merged-sha"
	c.Followups = []Followup{{ID: "idea", Title: "Later improvement", Detail: "Review the approach first"}}
	child, err := a.openFollowup(c.ID, "idea", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if !child.ideating() || child.approved() || child.Parent != c.ID || child.QueueTask != "" {
		t.Fatalf("follow-up was authorized: %+v", child)
	}
	prompt := <-run.sent
	if !strings.Contains(prompt, "Propose 1–3") || !strings.Contains(prompt, "merged-sha") || !strings.Contains(prompt, "Review the approach first") {
		t.Fatal(prompt)
	}
	again, err := a.openFollowup(c.ID, "idea", "explore")
	if err != nil || again.ID != child.ID || len(run.sent) != 0 {
		t.Fatal("follow-up duplicated")
	}
	if _, err := a.openFollowup(c.ID, "idea", "implement"); err == nil {
		t.Fatal("follow-up authorized itself")
	}
	a.waitSetup(child.ID)
	a.persist(child.ID, "test")
}

func TestFollowupParserRejectsMalformedSuggestions(t *testing.T) {
	for _, raw := range []string{`not json`, `[{}]`, `[{"title":"a","detail":"b"},{"title":"a","detail":"b"},{"title":"a","detail":"b"},{"title":"a","detail":"b"}]`} {
		if _, err := followupIdeas(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if ideas, err := followupIdeas(`[]`); err != nil || len(ideas) != 0 {
		t.Fatal("empty scan must stay empty")
	}
}
