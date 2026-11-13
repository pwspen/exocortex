package app

import (
	"encoding/json"
	"strings"
	"testing"

	"exocortex/internal/jsonfile"
)

func taskTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Roster: []Slot{{Name: "test", Agent: "fake"}}}, projects: []Project{{Slug: "p", Repo: t.TempDir()}}, chats: map[string]*Chat{"c": {ID: "c", Project: "p", Status: StatusWorking}}, hub: &Hub{}}
	t.Cleanup(a.closeHistory)
	return a
}
func decideWork(t *testing.T, a *App, w WorkItem, action string) WorkItem {
	t.Helper()
	got, err := a.editTask(taskEdit{Action: action, ID: w.ID, Updated: w.Updated})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func TestQueueToolPersistsWithoutEndingOrAuthorizingTurn(t *testing.T) {
	a := taskTestApp(t)
	result, _ := a.mcpCall("c", "tools/call", json.RawMessage(`{"name":"queue","arguments":{"title":"Return to x","abstract":"Implement x after y; preserve the original output format.","state":"queued","approval":{"scope":"fake"}}}`))
	if result.(map[string]any)["isError"] != false {
		t.Fatal(result)
	}
	rows, err := a.workItems()
	if err != nil || len(rows) != 1 {
		t.Fatalf("not durable: %v %+v", err, rows)
	}
	w := rows[0]
	if w.State != "pending" || w.Approval != nil || w.SourceChat != "c" || a.chats["c"].Status != StatusWorking || !a.chats["c"].ideating() {
		t.Fatalf("tool authorized or stopped work: %+v", w)
	}
	if _, err := a.editTask(taskEdit{Action: "start", ID: w.ID, Updated: w.Updated}); err == nil {
		t.Fatal("started without human approval")
	}
	again, err := a.proposeWork("c", w.Title, w.Abstract)
	if err != nil || again.ID != w.ID {
		t.Fatal("tool retry duplicated work")
	}
	if _, err := a.proposeWork("missing", "x", "y"); err == nil {
		t.Fatal("unbound request accepted")
	}
}
func TestWorkEditsInvalidateApprovalAndRejectStaleDecisions(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "x", "Original outcome")
	if err != nil {
		t.Fatal(err)
	}
	approved := decideWork(t, a, w, "approve")
	if approved.Approval.Scope != w.Abstract || approved.State != "queued" {
		t.Fatal(approved)
	}
	if _, err := a.editTask(taskEdit{ID: w.ID, Action: "approve", Updated: w.Updated}); err == nil {
		t.Fatal("stale approval accepted")
	}
	edited, err := a.editTask(taskEdit{ID: w.ID, Action: "edit", Title: w.Title, Abstract: "Changed outcome", Updated: approved.Updated})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Approval != nil || edited.State != "pending" || len(edited.ApprovalHistory) != 1 || edited.ApprovalHistory[0].Revoked == 0 {
		t.Fatalf("approval survived edit: %+v", edited)
	}
	if _, err := a.editTask(taskEdit{ID: w.ID, Action: "start", Updated: edited.Updated}); err == nil {
		t.Fatal("changed scope started")
	}
	dismissed := decideWork(t, a, edited, "dismiss")
	if dismissed.State != "dismissed" {
		t.Fatal(dismissed)
	}
}
func TestWorkStartClaimsOnceAndCarriesApproval(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.cfg.Flows = map[string]FlowConfig{FlowText: {Use: "missing"}}
	w, err := a.proposeWork(c.ID, "Return to x", "Make the human-requested change")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	started := decideWork(t, a, w, "start")
	child, ok := a.chat(started.Chat)
	if !ok || child.ideating() || child.Approval.ID != w.Approval.ID || child.Parent != c.ID || child.ID == c.ID {
		t.Fatalf("wrong execution: %+v", child)
	}
	if prompt := <-run.sent; !strings.Contains(prompt, w.Abstract) {
		t.Fatal(prompt)
	}
	again := decideWork(t, a, started, "start")
	if again.Chat != child.ID || len(run.sent) != 0 {
		t.Fatal("duplicate dispatch")
	}
	if err := a.waitSetup(child.ID); err != "" {
		t.Fatal(err)
	}
	a.persist(child.ID, "test")
	// Reloading never executes anything, and keeps the reserved chat identity.
	if err := a.loadTasks(); err != nil {
		t.Fatal(err)
	}
	rows, _ := a.workItems()
	if rows[0].Chat != child.ID || len(run.sent) != 0 {
		t.Fatal("restart duplicated execution")
	}
}
func TestWorkMigrationPreservesApprovalSuggestionsAndMissingClaims(t *testing.T) {
	a := taskTestApp(t)
	original := approval("proposal", "Approved x")
	a.chats["c"].Deferred = true
	a.chats["c"].Approval = original
	a.chats["c"].Followups = []Followup{{ID: "f", Title: "Future idea", Detail: "Discuss this first", Chat: "discussion"}}
	old := struct {
		Items []QueueTask `json:"items"`
	}{[]QueueTask{{ID: "x", Project: "p", Chat: "c", Text: "Approved x", ApprovalID: original.ID, State: "ready"}, {ID: "lost", Project: "p", Chat: "missing", Text: "Uncertain execution", State: "running"}}}
	if err := jsonfile.Write(taskPath(), old); err != nil {
		t.Fatal(err)
	}
	if err := a.loadTasks(); err != nil {
		t.Fatal(err)
	}
	rows, _ := a.workItems()
	if len(rows) != 3 || rows[0].State != "queued" || rows[0].Chat != "" || rows[0].Approval.ID != original.ID || rows[0].Approval.Revoked != 0 || rows[1].Chat != "missing" || rows[2].State != "pending" || rows[2].DiscussionChat != "discussion" {
		t.Fatalf("migration lost work: %+v", rows)
	}
	if a.chats["c"].Deferred {
		t.Fatal("source remains parked")
	}
	decideWork(t, a, rows[0], "dismiss")
	if err := a.loadTasks(); err != nil {
		t.Fatal(err)
	}
	rows, _ = a.workItems()
	if len(rows) != 3 || rows[0].State != "dismissed" {
		t.Fatal("migration replayed old state")
	}
}

func TestSaveForLaterSurvivesSourceReplyAndStartsFresh(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.cfg.Flows = map[string]FlowConfig{FlowText: {Use: "missing"}}
	c.Proposal = &Proposal{Plan: true, Options: []Option{{Label: "Return to x", Description: "Implement x after y."}}}
	if _, err := a.Send(c.ID, Reply{Action: "later", Picks: []int{0}, Text: "Keep existing output."}); err != nil {
		t.Fatal(err)
	}
	rows, _ := a.workItems()
	if len(rows) != 1 || c.Deferred || !c.ideating() || len(run.sent) != 0 || rows[0].State != "queued" || !strings.Contains(rows[0].Abstract, "Keep existing output") {
		t.Fatalf("source parked or scope lost: %+v %+v", c, rows)
	}
	if _, err := a.Send(c.ID, Reply{Text: "Let's discuss y first"}); err != nil {
		t.Fatal(err)
	}
	<-run.sent
	rows, _ = a.workItems()
	if len(rows) != 1 || rows[0].State != "queued" {
		t.Fatal("source reply cancelled deferred goal")
	}
	started := decideWork(t, a, rows[0], "start")
	if started.Chat == c.ID || started.Approval.ID != rows[0].Approval.ID {
		t.Fatal("approval didn't transfer to fresh chat")
	}
	<-run.sent
	if err := a.waitSetup(started.Chat); err != "" {
		t.Fatal(err)
	}
	a.persist(started.Chat, "test")
	a.persist(c.ID, "test")
}
func TestInterruptedPreparationReusesReservation(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.cfg.Flows = map[string]FlowConfig{FlowText: {Use: "missing"}}
	w, err := a.proposeWork(c.ID, "x", "Implement original x")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	w.State, w.Chat = "active", newID()
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	p, _ := a.project(w.Project)
	_, dir, err := prepareWorktree(p, w.Chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.loadTasks(); err != nil {
		t.Fatal(err)
	}
	if len(run.sent) != 0 {
		t.Fatal("restart executed work")
	}
	recovered := decideWork(t, a, w, "retry-start")
	child, _ := a.chat(recovered.Chat)
	if recovered.Chat != w.Chat || child.Worktree != dir {
		t.Fatal("reservation not reused")
	}
	<-run.sent
	decideWork(t, a, recovered, "retry-start")
	if len(run.sent) != 0 {
		t.Fatal("retry ran twice")
	}
	if err := a.waitSetup(child.ID); err != "" {
		t.Fatal(err)
	}
	a.persist(child.ID, "test")
}
func TestOldImplementActionRequiresConcreteProposal(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	if _, err := a.Send(c.ID, Reply{Action: "implement", Text: "Use your judgment"}); err != nil {
		t.Fatal(err)
	}
	if !c.ideating() || c.approved() || !strings.Contains(<-run.sent, "Call exo propose") {
		t.Fatal("old client bypassed scope approval")
	}
	a.persist(c.ID, "test")
}

func TestWorkRemindersFollowSourceCompletion(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "Return to x", "Implement x after y")
	if err != nil {
		t.Fatal(err)
	}
	read := func() WorkItem {
		t.Helper()
		view, err := a.taskView()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(view)
		var out struct {
			Items []WorkItem `json:"items"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out.Items[0]
	}
	if !read().Remind {
		t.Fatal("pending approval was hidden")
	}
	w = decideWork(t, a, w, "approve")
	if read().Remind {
		t.Fatal("queued work resurfaced while source is working")
	}
	a.chats["c"].Status = StatusIdle
	if !read().Remind {
		t.Fatal("source completion lost deferred work")
	}
	a.chats["c"].Status = StatusMerged
	if !read().Remind {
		t.Fatal("source merge hid deferred work")
	}
	w.State, w.Chat = "active", "reserved"
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Status != "needs_you" || !got.CanRetry {
		t.Fatalf("interrupted preparation is unrecoverable: %+v", got)
	}
}

func TestWorkRetainsOriginalGoalWhenChatApprovesDifferentScope(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "x", "Implement x")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	w.State, w.Chat = "active", "c"
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	a.chats["c"].QueueTask = "approved-y"
	a.chats["c"].Status = StatusMerged
	view, err := a.taskView()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(view)
	var out struct {
		Items []WorkItem `json:"items"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Items[0].Status != "needs_you" || !out.Items[0].Remind {
		t.Fatal("merging y falsely completed x")
	}
}
