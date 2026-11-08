package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"exocortex/agent"
)

func TestApprovalSurvivesCompletionAndJSON(t *testing.T) {
	c := Chat{Mode: ModeImplement, Title: "existing authorized work"}
	c.migrateApproval()
	if !c.approved() || c.Approval.Source != "legacy-build" {
		t.Fatal("legacy authorization lost")
	}
	first := *c.Approval
	c.recordApproval(approval("proposal", "chosen plan and user note"))
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored Chat
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if !restored.approved() || restored.Approval.Scope != "chosen plan and user note" || !reflect.DeepEqual(restored.ApprovalHistory[0], first) {
		t.Fatalf("approval lost: %+v", restored)
	}
	completed := *restored.Approval
	completed.Completed = nowMs()
	restored.Approval = &completed
	if restored.approved() || restored.Approval.Scope == "" {
		t.Fatal("completion must retain scope without authorizing another task")
	}
}

func TestDeferredApprovalResumesSameChatAfterQuota(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.cfg.ParallelAgents = 1
	c.Proposal = &Proposal{Plan: true, Options: []Option{{Label: "Focused", Description: "Keep the scope small"}}}
	a.quota = Quota{ByAgent: map[string]Quota{"fake": {Windows: []agent.QuotaWindow{{Used: 1, Resets: nowMs() + 100000}}}}}
	if _, err := a.Send(c.ID, Reply{Action: "now", Picks: []int{0}, Text: "Also preserve history"}); err != nil {
		t.Fatal(err)
	}
	if !c.Deferred || !c.ideating() || !c.approved() || len(run.sent) != 0 {
		t.Fatalf("approval started early: %+v", c)
	}
	if !strings.Contains(c.Approval.Scope, "preserve history") {
		t.Fatal("note lost")
	}
	a.taskTick(nowMs())
	if len(run.sent) != 0 {
		t.Fatal("dispatched with exhausted quota")
	}
	a.quota = Quota{}
	a.taskTick(nowMs())
	if c.Deferred || c.ideating() || c.Status != StatusWorking || len(a.chats) != 1 || len(run.sent) != 1 {
		t.Fatalf("did not resume same chat: %+v", c)
	}
	if got := <-run.sent; !strings.Contains(got, "Keep the scope small") || !strings.Contains(got, "preserve history") {
		t.Fatal(got)
	}
	a.taskTick(nowMs())
	if len(run.sent) != 0 {
		t.Fatal("dispatched twice")
	}
	a.persist(c.ID, "test")
}

func TestDeferredApprovalPauseCancelAndReplacement(t *testing.T) {
	for _, action := range []string{"cancel", "propose", "implement"} {
		t.Run(action, func(t *testing.T) {
			t.Setenv("EXO_HOME", t.TempDir())
			a, c, run, _ := mergeSetup(t)
			a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
			c.Proposal = &Proposal{Plan: true, Options: []Option{{Label: "Plan", Description: "Original scope"}}}
			if _, err := a.Send(c.ID, Reply{Action: "later", Picks: []int{0}}); err != nil {
				t.Fatal(err)
			}
			id := c.QueueTask
			if err := a.editTask(taskEdit{Action: "pause", ID: id}); err != nil {
				t.Fatal(err)
			}
			a.taskTick(nowMs())
			if len(run.sent) != 0 {
				t.Fatal("paused work dispatched")
			}
			if err := a.editTask(taskEdit{Action: "resume", ID: id}); err != nil {
				t.Fatal(err)
			}
			if action == "cancel" {
				if err := a.editTask(taskEdit{Action: action, ID: id}); err != nil {
					t.Fatal(err)
				}
				if c.approved() {
					t.Fatal("cancelled authorization remains active")
				}
			} else {
				if _, err := a.Send(c.ID, Reply{Action: action, Text: "Reconsider the approach"}); err != nil {
					t.Fatal(err)
				}
				<-run.sent
				if action == "propose" && !c.ideating() {
					t.Fatal("requesting plans retained Build")
				}
				if action == "implement" && (c.ideating() || c.Approval.Source != "best-idea") {
					t.Fatal("direct authorization missing")
				}
			}
			if a.tasks.Items[0].State != "cancelled" || c.Deferred || c.QueueTask != "" {
				t.Fatal("stale queue entry survived")
			}
			a.persist(c.ID, "test")
		})
	}
}
