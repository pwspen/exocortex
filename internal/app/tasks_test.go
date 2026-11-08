package app

import (
	"math"
	"strings"
	"testing"

	"exocortex/agent"
	"exocortex/internal/jsonfile"
)

func TestTaskDispatchClaimsOnceAndStartsBuild(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	c.Status = StatusClosed
	a.cfg.ParallelAgents = 1
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.tasks.Items = []QueueTask{{ID: "t", Project: "p", Text: "Make the human-requested change", State: "ready"}}
	a.taskTick(1000)
	id := a.tasks.Items[0].Chat
	got, ok := a.chat(id)
	if !ok || got.ideating() || !got.Task || got.QueueTask != "t" {
		t.Fatalf("not dispatched in Build: %+v", got)
	}
	if prompt := <-run.sent; !strings.Contains(prompt, "human-requested change") {
		t.Fatalf("wrong task: %s", prompt)
	}
	a.taskTick(2000)
	if a.tasks.Items[0].Chat != id || len(run.sent) != 0 {
		t.Fatal("task dispatched twice")
	}
	// A claimed identity is recorded before the runner receives a prompt.
	var saved taskQueue
	if err := jsonfile.Read(taskPath(), &saved); err != nil || saved.Items[0].Chat != id {
		t.Fatalf("claim not durable: %v", err)
	}
	if err := a.waitSetup(id); err != "" {
		t.Fatal(err)
	}
	a.persist(id, "test")
}

func TestQueueFractionalTarget(t *testing.T) {
	for _, target := range []float64{1, 1.5, 2.25} {
		var clock queueClock
		running, until := 0, int64(0)
		for now := int64(1000); now < 3600000; now += 1000 {
			capacity := clock.step(now, target, running, true)
			// The extra task takes 17 seconds; never interrupt it to enforce a target.
			baseline := int(math.Floor(target))
			if running > baseline && now >= until {
				running = baseline
			}
			if running < capacity {
				running = capacity
				until = now + 17000
			}
		}
		got := clock.AgentSeconds / clock.Eligible
		if math.Abs(got-target) > .02 {
			t.Fatalf("target %v got %v", target, got)
		}
		credit := clock.Credit
		for now := int64(3600000); now < 7200000; now += 1000 {
			clock.step(now, target, 0, false)
		}
		if clock.Credit != credit {
			t.Fatal("idle time earned credit")
		}
	}
}

func taskTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	return &App{cfg: Config{ParallelAgents: 1, Roster: []Slot{{Name: "test", Agent: "fake"}}}, projects: []Project{{Slug: "p", Repo: t.TempDir()}}, chats: map[string]*Chat{}, hub: &Hub{subs: map[chan []byte]bool{}}}
}
func TestTaskAuthorizationDependenciesAndOrder(t *testing.T) {
	a := taskTestApp(t)
	for _, text := range []string{"first", "second"} {
		if err := a.editTask(taskEdit{Action: "add", Project: "p", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	first, second := a.tasks.Items[0].ID, a.tasks.Items[1].ID
	if taskReady(a.tasks.Items[0], a.tasks.Items) {
		t.Fatal("inbox dispatched")
	}
	if err := a.editTask(taskEdit{Action: "edit", ID: second, Project: "p", Text: "second", Dependencies: []string{first}}); err != nil {
		t.Fatal(err)
	}
	if err := a.editTask(taskEdit{Action: "edit", ID: first, Project: "p", Text: "first", Dependencies: []string{second}}); err == nil {
		t.Fatal("cycle accepted")
	}
	if err := a.editTask(taskEdit{Action: "ready", ID: second}); err == nil {
		t.Fatal("unapproved inbox ideas must not be authorized through Ready")
	}
	// Existing authorized tasks retain their dependency semantics.
	a.tasks.Items[1].State = "ready"
	if taskReady(a.tasks.Items[1], a.tasks.Items) {
		t.Fatal("unmerged dependency dispatched")
	}
	a.tasks.Items[0].State = "done"
	if !taskReady(a.tasks.Items[1], a.tasks.Items) {
		t.Fatal("merged dependency did not unblock")
	}
	if err := a.editTask(taskEdit{Action: "move", ID: second, Before: first}); err != nil {
		t.Fatal(err)
	}
	if a.tasks.Items[0].ID != second {
		t.Fatal("priority order unchanged")
	}
}
func TestTaskRecoveryNeverRedispatchesClaim(t *testing.T) {
	a := taskTestApp(t)
	a.tasks.Items = []QueueTask{{ID: "claimed", Chat: "missing", State: "running"}, {ID: "landed", Chat: "c", State: "running"}}
	a.chats["c"] = &Chat{ID: "c", Status: StatusMerged}
	if err := a.tasks.save(); err != nil {
		t.Fatal(err)
	}
	if err := a.loadTasks(); err != nil {
		t.Fatal(err)
	}
	if a.tasks.Items[0].State != "needs_you" || a.tasks.Items[0].Chat != "missing" || a.tasks.Items[1].State != "done" {
		t.Fatalf("bad recovery: %+v", a.tasks.Items)
	}
	if err := a.editTask(taskEdit{Action: "ready", ID: "claimed"}); err == nil {
		t.Fatal("claimed task could be dispatched twice")
	}
}
func TestTaskQuotaWaitAndRetryBound(t *testing.T) {
	a := taskTestApp(t)
	a.chats["c"] = &Chat{ID: "c", Agent: "fake", Status: StatusFailed, Limited: true, QueueTask: "t"}
	a.tasks.Items = []QueueTask{{ID: "t", Chat: "c", State: "running"}}
	a.quota = Quota{ByAgent: map[string]Quota{"fake": {Windows: []agent.QuotaWindow{{Used: 1, Resets: 100000}}}}}
	a.taskTick(1000)
	if a.tasks.Items[0].State != "waiting" || a.tasks.Items[0].RetryAt != 100000 {
		t.Fatalf("bad wait: %+v", a.tasks.Items[0])
	}
	a.tasks.Items[0].Retries = 3
	a.taskTick(2000)
	if a.tasks.Items[0].State != "needs_you" {
		t.Fatal("unbounded retries")
	}
	a.taskTick(200000)
	if a.tasks.Items[0].State != "needs_you" {
		t.Fatal("retry limit did not persist")
	}
}
func TestSerialQueueHoldsSlotThroughChecks(t *testing.T) {
	a := taskTestApp(t)
	a.chats["c"] = &Chat{ID: "c", Status: StatusIdle, QueueTask: "t"}
	a.tasks.Items = []QueueTask{{ID: "t", Chat: "c", State: "running"}, {ID: "next", Project: "p", Text: "next", State: "ready"}}
	a.finishing.Store("c", true)
	a.taskTick(1000)
	if a.tasks.Items[1].Chat != "" {
		t.Fatal("dispatched before checks and merge completed")
	}
	a.chats["c"].Status = StatusWorking
	a.finishing.Delete("c")
	a.taskTick(2000)
	if a.tasks.Items[1].Chat != "" {
		t.Fatal("serial queue dispatched a second worker")
	}
}
func TestTaskAutoMergeUsesCheckedMerge(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, _ := mergeSetup(t)
	a.cfg.ParallelAgents = 1
	c.QueueTask = "t"
	c.Checks = &CheckResult{OK: true}
	a.tasks.Items = []QueueTask{{ID: "t", Chat: c.ID, Project: "p", State: "running", AutoMerge: true}}
	a.taskTick(1000)
	if got, _ := a.chat(c.ID); got.Status != StatusMerged {
		t.Fatalf("not merged: %+v", got)
	}
	a.taskTick(2000)
	if a.tasks.Items[0].State != "done" {
		t.Fatal("merge not reconciled")
	}
	// A serial successor must branch from the result that just landed.
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.tasks.Items = append(a.tasks.Items, QueueTask{ID: "next", Project: "p", Text: "next", State: "ready", Dependencies: []string{"t"}})
	a.taskTick(3000)
	next, _ := a.chat(a.tasks.Items[1].Chat)
	p, _ := a.project("p")
	base, _ := gitLine(p.Repo, "rev-parse", p.Base)
	head, _ := gitLine(next.Worktree, "rev-parse", "HEAD")
	if head != base || head == "" {
		t.Fatal("serial successor did not start on landed base")
	}
	if err := a.waitSetup(next.ID); err != "" {
		t.Fatal(err)
	}
	a.persist(next.ID, "test")
}

func TestArchivedProjectDoesNotDispatch(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	c.Status = StatusClosed
	a.cfg.ParallelAgents = 1
	a.cfg.Roster = []Slot{{Name: "test", Agent: "fake"}}
	a.projects[0].Archived = true
	a.tasks.Items = []QueueTask{{ID: "t", Project: "p", Text: "Preserved task", State: "ready"}}
	a.taskTick(1000)
	if a.tasks.Items[0].Chat != "" || len(run.sent) != 0 {
		t.Fatal("archived task dispatched")
	}
	a.projects[0].Archived = false
	a.taskTick(2000)
	if a.tasks.Items[0].Chat == "" {
		t.Fatal("reactivated task did not dispatch")
	}
	<-run.sent
}
