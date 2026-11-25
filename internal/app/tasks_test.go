package app

import (
	"encoding/json"
	"strings"
	"testing"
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

func enableWorkTestSync(t *testing.T, a *App) {
	t.Helper()
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare", "-b", "main")
	gitRun(t, a.projects[0].Repo, "remote", "add", "origin", "https://github.com/me/x")
	gitRun(t, a.projects[0].Repo, "config", "url."+bare+".insteadOf", "https://github.com/me/x")
	fakeGh(t, "", `{"isPrivate":true,"owner":{"login":"me"}}`)
	a.projects[0].Sync = true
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
	enableWorkTestSync(t, a)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.cfg.Flows = map[string]FlowConfig{FlowText: {Use: "missing"}}
	w, err := a.proposeWork(c.ID, "Return to x", "Make the human-requested change")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	started := decideWork(t, a, w, "start")
	if st := a.syncState(a.projects[0]); st == nil || st.Synced == 0 {
		t.Fatalf("work started without a successful base sync: %+v", st)
	}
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
	a.closeHistory()
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	rows, _ := a.workItems()
	if rows[0].Chat != child.ID || len(run.sent) != 0 {
		t.Fatal("restart duplicated execution")
	}
}

func TestWorkReservationBlocksOtherDecisionsDuringLaunch(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "x", "Implement x")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	reserved, launch, err := a.claimWork(taskEdit{ID: w.ID, Updated: w.Updated, Action: "start"})
	if err != nil || launch == nil {
		t.Fatalf("could not claim work: %v", err)
	}
	if got := readWork(t, a); got.Lane != LaneStarting || got.CanRetry || got.Chat != reserved.Chat {
		t.Fatalf("reservation looks interrupted while launch is in progress: %+v", got)
	}
	for _, action := range []string{"retry-start", "dismiss"} {
		if _, err := a.editTask(taskEdit{ID: reserved.ID, Updated: reserved.Updated, Action: action}); err == nil {
			t.Fatalf("%s changed work during launch", action)
		}
	}
}

func TestApproveAndStartNotesJoinTheApprovedAbstract(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "x", "Implement x")
	if err != nil {
		t.Fatal(err)
	}
	w, err = a.editTask(taskEdit{Action: "approve", ID: w.ID, Updated: w.Updated, Note: " Check whether x already exists. "})
	if err != nil {
		t.Fatal(err)
	}
	want := "Implement x\n\nNote from the person when approving:\nCheck whether x already exists."
	if w.Abstract != want || !w.approvedScope() {
		t.Fatalf("approval note not in the approved scope: %+v", w)
	}
	first := w.Approval.ID
	reserved, launch, err := a.claimWork(taskEdit{Action: "start", ID: w.ID, Updated: w.Updated, Note: "Use the new API."})
	if err != nil || launch == nil {
		t.Fatalf("could not claim work: %v", err)
	}
	got := readWork(t, a)
	if !strings.HasSuffix(got.Abstract, "\nUse the new API.") || reserved.Abstract != got.Abstract || !got.approvedScope() || got.Approval.ID == first || len(got.ApprovalHistory) != 1 {
		t.Fatalf("start note did not re-approve the abstract it extends: %+v", got)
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
	if len(rows) != 1 || !c.ideating() || len(run.sent) != 0 || rows[0].State != "queued" || !strings.Contains(rows[0].Abstract, "Keep existing output") {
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
	enableWorkTestSync(t, a)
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
	a.closeHistory()
	if err := a.loadChats(); err != nil {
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
func TestOldImplementActionIsRejected(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	if _, err := a.Send(c.ID, Reply{Action: "implement", Text: "Use your judgment"}); err == nil {
		t.Fatal("retired action accepted")
	}
	if !c.ideating() || c.approved() || len(run.sent) != 0 {
		t.Fatal("old client bypassed scope approval")
	}
}

func readWork(t *testing.T, a *App) WorkItem {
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

func TestWorkLanesFollowStateAndChats(t *testing.T) {
	a := taskTestApp(t)
	w, err := a.proposeWork("c", "Return to x", "Implement x after y")
	if err != nil {
		t.Fatal(err)
	}
	if got := readWork(t, a); got.Lane != LaneDecide || got.Origin != OriginChat {
		t.Fatalf("pending request not in decide: %+v", got)
	}
	w = decideWork(t, a, w, "approve")
	a.chats["c"].Status = StatusMerged
	if got := readWork(t, a); got.Lane != LaneReady {
		t.Fatalf("recent approved work left ready: %+v", got)
	}
	// Unstarted work from an ended chat ages out of view without a write.
	w.Updated = nowMs() - staleAfter.Milliseconds() - 1
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	if got := readWork(t, a); got.Lane != LaneStale || got.State != "queued" {
		t.Fatalf("old work not stale: %+v", got)
	}
	a.chats["c"].Status = StatusIdle
	if got := readWork(t, a); got.Lane != LaneReady {
		t.Fatalf("work from an open chat went stale: %+v", got)
	}
	w.State, w.Chat = "active", "reserved"
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	if got := readWork(t, a); got.Lane != LaneStalled || !got.CanRetry {
		t.Fatalf("interrupted preparation is unrecoverable: %+v", got)
	}
	a.chats["reserved"] = &Chat{ID: "reserved", Project: "p", Status: StatusWorking, QueueTask: w.ID}
	if got := readWork(t, a); got.Lane != LaneInFlight || got.Status != StatusWorking {
		t.Fatalf("running execution not in flight: %+v", got)
	}
	if _, err := a.editTask(taskEdit{Action: "dismiss", ID: w.ID, Updated: w.Updated}); err == nil {
		t.Fatal("dismissed work with an open execution chat")
	}
	a.chats["reserved"].Status = StatusClosed
	if got := readWork(t, a); got.Lane != LaneStalled || got.Status != "closed" {
		t.Fatalf("closed execution not stalled: %+v", got)
	}
	if got := decideWork(t, a, w, "dismiss"); got.State != "dismissed" {
		t.Fatalf("stalled work not closable: %+v", got)
	}
	if got := readWork(t, a); got.Lane != LaneClosed {
		t.Fatalf("dismissed work still shown: %+v", got)
	}
}

func TestWorkOriginForOlderItems(t *testing.T) {
	for _, c := range []struct {
		w    WorkItem
		want string
	}{
		{WorkItem{ID: reconcilePrefix + "p-1"}, OriginSync},
		{WorkItem{Approval: &Approval{Source: "proposal"}}, OriginHuman},
		{WorkItem{ApprovalHistory: []Approval{{Source: "queue"}}, Approval: &Approval{Source: "proposal"}}, OriginChat},
		{WorkItem{}, OriginChat},
		{WorkItem{Origin: OriginGuide}, OriginGuide},
	} {
		if got := workOrigin(c.w); got != c.want {
			t.Errorf("%+v: got %s, want %s", c.w, got, c.want)
		}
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
	if got := readWork(t, a); got.Status != "needs_you" || got.Lane != LaneStalled {
		t.Fatal("merging y falsely completed x")
	}
}

func TestWorkSlotPinKeepsApprovalAndPicksHarness(t *testing.T) {
	a := taskTestApp(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}, {Name: "other", Agent: "codex"}}
	a.cfg.ModelRoles.Worker = []string{"test"}
	w, err := a.proposeWork("c", "Return to x", "Implement x after y")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	if _, err := a.editTask(taskEdit{Action: "slot", ID: w.ID, Updated: w.Updated, Slot: "missing"}); err == nil {
		t.Fatal("pinned an unknown slot")
	}
	pinned, err := a.editTask(taskEdit{Action: "slot", ID: w.ID, Updated: w.Updated, Slot: "other"})
	if err != nil || pinned.Slot != "other" || !pinned.approvedScope() || pinned.State != "queued" {
		t.Fatal(pinned, err)
	}
	if s, here := a.workSlotLocked(pinned, "fake"); here || s.Name != "other" {
		t.Fatal("pinned work offered to another harness")
	}
	if s, here := a.workSlotLocked(pinned, "codex"); !here || s.Name != "other" {
		t.Fatal(s)
	}
	a.cfg.Roster = a.cfg.Roster[:1]
	if s, here := a.workSlotLocked(pinned, "fake"); !here || s.Name != "test" {
		t.Fatal("a removed pin should fall back to the Worker role", s)
	}
}
