package app

import (
	"strings"
	"testing"
	"time"
)

// guideApproveApp has a guide and a worker chat in project p, a guide in q,
// and a pending item in p filed by the worker.
func guideApproveApp(t *testing.T) (*App, sendRunner, WorkItem) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	run := sendRunner{sent: make(chan string, 4)}
	a := &App{cfg: defaultConfig(), msgs: map[string][]Msg{}, runners: map[string]Runner{"claude": run}, hub: &Hub{},
		projects: []Project{{Slug: "p"}, {Slug: "q"}}, chats: map[string]*Chat{
			"g": {ID: "g", Project: "p", Agent: "claude", Role: roleGuide, Status: StatusIdle},
			"w": {ID: "w", Project: "p", Agent: "claude", Status: StatusIdle},
			"o": {ID: "o", Project: "q", Agent: "claude", Role: roleGuide, Status: StatusIdle},
		}}
	a.cfg.Approval.Threshold = 0
	t.Cleanup(a.closeHistory)
	// A turn's end runs afterTurn in the background, which writes history into
	// the temporary home; let it finish before that home is removed.
	t.Cleanup(func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if _, busy := a.finishing.Load("g"); !busy {
				return
			}
		}
	})
	w, err := a.proposeWork("w", "Add x", "Implement x.")
	if err != nil {
		t.Fatal(err)
	}
	return a, run, w
}

func TestGuideApproveIsOfferedToGuidesAlone(t *testing.T) {
	a, _, w := guideApproveApp(t)
	if !offered(a, "g", toolApprove) || offered(a, "w", toolApprove) {
		t.Fatal("approve is offered to guide chats only")
	}
	if _, isErr := chatTool(a, "w", toolApprove, `{"id":"`+w.ID+`","note":"go"}`); !isErr {
		t.Fatal("a non-guide chat can't call approve")
	}
	if err := a.SetToolPolicy(toolApprove, PolicyPrompt); err == nil {
		t.Fatal("approve can't be left to the harness")
	}
	if err := a.SetToolPolicy(toolApprove, PolicyHidden); err != nil || offered(a, "g", toolApprove) {
		t.Fatalf("hidden removes approve from the guide's tools: %v", err)
	}
}

func TestGuideApproveAllowedQueuesWithTheNote(t *testing.T) {
	a, _, w := guideApproveApp(t)
	if err := a.SetToolPolicy(toolApprove, PolicyAllow); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]string{
		"without a note":     `{"id":"` + w.ID + `"}`,
		"another project":    `{"id":"` + w.ID + `","note":"go"}`,
		"an unknown item":    `{"id":"nope","note":"go"}`,
		"a non-pending item": "",
	} {
		chat := "g"
		switch name {
		case "another project":
			chat = "o"
		case "a non-pending item":
			done, err := a.approvePlan(Chat{ID: "g", Project: "p"}, "Done thing", "Done", nil, true)
			if err != nil {
				t.Fatal(err)
			}
			args = `{"id":"` + done.ID + `","note":"go"}`
		}
		if _, isErr := chatTool(a, chat, toolApprove, args); !isErr {
			t.Fatalf("approve accepted %s", name)
		}
	}
	text, isErr := chatTool(a, "g", toolApprove, `{"id":"`+w.ID+`","note":" We agreed x should reuse the y helper. "}`)
	if isErr || !strings.Contains(text, "approved and ready") {
		t.Fatalf("got %q", text)
	}
	got, err := a.workForEdit(w.ID, 0)
	if err == nil {
		t.Fatal("the approval bumped Updated")
	}
	want := "Implement x.\n\nNote from the guide when approving:\nWe agreed x should reuse the y helper."
	if got.State != "queued" || got.Abstract != want || !got.approvedScope() || got.Approval.Source != "guide" || got.Approval.By != "g" {
		t.Fatalf("the guide's approval isn't recorded: %+v", got)
	}
	a.classify(&got, nowMs())
	if got.Lane != LaneReady {
		t.Fatalf("approved work isn't Ready: %s", got.Lane)
	}
	// The person's own approvals stay as they were.
	other, err := a.proposeWork("w", "Add z", "Implement z.")
	if err != nil {
		t.Fatal(err)
	}
	mine := decideWork(t, a, other, "approve")
	if mine.Approval.Source != "queue" || mine.Approval.By != "" {
		t.Fatalf("the person's approval changed: %+v", mine.Approval)
	}
}

func TestGuideApproveHeldForThePerson(t *testing.T) {
	a, run, w := guideApproveApp(t)
	text, isErr := chatTool(a, "g", toolApprove, `{"id":"`+w.ID+`","note":"Reuse the y helper."}`)
	if isErr || !strings.Contains(text, "exo call ") {
		t.Fatalf("the call is held: %q", text)
	}
	if got, _ := a.workForEdit(w.ID, w.Updated); got.State != "pending" {
		t.Fatalf("holding changed the item: %+v", got)
	}
	a.event("g", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "mcp__exo__approve", Output: text}}}})
	a.event("g", Event{Kind: "end"})
	c, _ := a.chat("g")
	if len(c.Calls) != 1 || c.Calls[0].Title != "approving ‘Add x’" {
		t.Fatalf("the turn ends on the held call, got %+v", c.Calls)
	}
	for _, want := range []string{"**Add x**", "> Reuse the y helper.", "Implement x."} {
		if !strings.Contains(c.Calls[0].Detail, want) {
			t.Errorf("the card should show %q: %s", want, c.Calls[0].Detail)
		}
	}
	if err := a.Answer("g", c.Calls[0].ID, Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-run.sent:
		if !strings.Contains(got, "declined approving ‘Add x’") {
			t.Fatalf("got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the guide hears the decision")
	}
	if got, _ := a.workForEdit(w.ID, w.Updated); got.State != "pending" {
		t.Fatalf("declining changed the item: %+v", got)
	}

	a.mu.Lock()
	a.chats["g"].Calls = nil
	a.chats["g"].set(StatusWorking)
	a.mu.Unlock()
	text, _ = chatTool(a, "g", toolApprove, `{"id":"`+w.ID+`","note":"Reuse the y helper."}`)
	a.event("g", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "mcp__exo__approve", Output: text}}}})
	a.event("g", Event{Kind: "end"})
	c, _ = a.chat("g")
	if err := a.Answer("g", c.Calls[0].ID, Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-run.sent:
		if !strings.Contains(got, "The person approved approving ‘Add x’") || !strings.Contains(got, "approved and ready") {
			t.Fatalf("got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the guide hears the result")
	}
	got, _ := a.workForEdit(w.ID, 0)
	if got.State != "queued" || got.Approval.Source != "guide" || got.Approval.By != "g" || !strings.Contains(got.Abstract, "Note from the guide when approving:\nReuse the y helper.") {
		t.Fatalf("the approved card didn't queue the item: %+v", got)
	}
}

func TestGuideApproveRefusesWorkEditedSinceItsCard(t *testing.T) {
	a, _, w := guideApproveApp(t)
	text, _ := chatTool(a, "g", toolApprove, `{"id":"`+w.ID+`","note":"Reuse the y helper."}`)
	a.event("g", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "mcp__exo__approve", Output: text}}}})
	a.event("g", Event{Kind: "end"})
	c, _ := a.chat("g")
	if len(c.Calls) != 1 {
		t.Fatalf("the call is held, got %+v", c.Calls)
	}
	if _, err := a.editTask(taskEdit{Action: "edit", ID: w.ID, Updated: w.Updated, Title: "Add x", Abstract: "Implement x and drop y."}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.runCall("g", c.Calls[0]); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("approving the card authorized an edit it didn't show: %v", err)
	}
	if got, _ := a.workForEdit(w.ID, 0); got.State != "pending" || got.Approval != nil {
		t.Fatalf("the edited item was approved: %+v", got)
	}
}
