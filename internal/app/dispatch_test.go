package app

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dispatchReading(now time.Time, short, week float64) Quota {
	return Quota{Status: "allowed", Windows: []QuotaWindow{{Name: "300m", Used: short, Resets: now.Add(time.Hour).UnixMilli()}, {Name: "10080m", Used: week, Resets: now.Add(4 * 24 * time.Hour).UnixMilli()}}}
}

func TestPacedShareAndRecordedMovement(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	now := time.Now()
	p := Project{Slug: "p", DailyShare: map[string]int{"codex": 50}}
	a := &App{projects: []Project{p}, hub: &Hub{}, chats: map[string]*Chat{"g": {ID: "g", Project: "p", Agent: "codex", Role: roleGuide}, "w": {ID: "w", Project: "p", Agent: "codex", Role: roleWorker}}}
	a.setQuota("g", dispatchReading(now, .2, .5))
	a.setQuota("g", dispatchReading(now, .2, .52))
	a.setQuota("w", dispatchReading(now, .2, .53))
	saved := loadQuota()
	a.quota, a.pacing = saved.Quota, saved.Pacing
	d := a.quotaForLocked(p, "codex", now)
	if math.Abs(d.Used-.03) > 1e-9 || math.Abs(d.Target-.05) > 1e-9 || d.Reason != "" {
		t.Fatal(d)
	}
	a.setQuota("w", dispatchReading(now, .2, .549))
	if got := a.quotaForLocked(p, "codex", now); got.Reason != "Daily allocation reached" {
		t.Fatal(got)
	}
	a.setQuota("w", dispatchReading(now, .94, .549))
	if got := a.quotaForLocked(p, "codex", now); got.Reason != "Holding the interactive reserve" {
		t.Fatal(got)
	}
	if got := a.quotaForLocked(p, "codex", now.Add(24*time.Hour)); got.Used != 0 || !strings.Contains(got.Reason, "fresh") {
		t.Fatal(got)
	}
}

func TestDispatchResumesApprovedDirtyWork(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, source, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "worker", Agent: "codex"}}
	a.runners["codex"] = run
	p := &a.projects[0]
	if err := a.setDailyShare(p.Slug, "codex", 100); err != nil {
		t.Fatal(err)
	}
	saved, err := loadProjects()
	if err != nil || saved[0].DailyShare["codex"] != 100 {
		t.Fatal(saved, err)
	}
	now := time.Now()
	a.saveQuotaLocked("codex", "", dispatchReading(now, .1, .2))
	w, err := a.proposeWork(source.ID, "One", "Make one scoped change")
	if err != nil {
		t.Fatal(err)
	}
	a.dispatchOnce(now)
	if len(run.sent) != 0 {
		t.Fatal("started pending work")
	}
	w = decideWork(t, a, w, "approve")
	a.dispatchOnce(now)
	if len(run.sent) != 1 || !strings.Contains(<-run.sent, w.Abstract) {
		t.Fatal("missing approved start")
	}
	items, err := a.workItems()
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := a.chat(items[0].Chat)
	if !worker.Scheduled || worker.Approval.ID != w.Approval.ID {
		t.Fatal(worker)
	}
	a.waitSetup(worker.ID)
	second, err := a.proposeWork(source.ID, "Two", "Another scoped change")
	if err != nil {
		t.Fatal(err)
	}
	decideWork(t, a, second, "approve")
	a.dispatchOnce(now)
	if len(run.sent) != 0 {
		t.Fatal("parallel worker")
	}
	write(t, worker.Worktree, "unfinished", "retained")
	a.setQuota(worker.ID, Quota{Status: "rejected"})
	a.event(worker.ID, Event{Kind: "end", Err: "quota", Turns: []Turn{{Billing: BillingSubscription, Input: 12, Output: 3}}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, busy := a.finishing.Load(worker.ID); !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn did not settle")
		}
		time.Sleep(time.Millisecond)
	}
	paused, _ := a.chat(worker.ID)
	if paused.QuotaPause == "" || paused.Status != StatusInterrupted || !paused.approved() {
		t.Fatal(paused)
	}
	rows, err := a.dispatchReport(p.Slug)
	if err != nil || len(rows) != 1 || rows[0].WorkerTokens != 15 || rows[0].GuideTokens != 0 {
		t.Fatal(rows, err)
	}
	a.dispatchOnce(now)
	if len(run.sent) != 0 {
		t.Fatal("started during rejection")
	}
	a.setQuota(worker.ID, dispatchReading(now, .2, .21))
	a.dispatchOnce(now)
	if len(run.sent) != 1 || !strings.Contains(<-run.sent, w.Abstract) {
		t.Fatal("did not resume approved scope")
	}
	resumed, _ := a.chat(worker.ID)
	if resumed.Status != StatusWorking || resumed.Worktree != worker.Worktree || resumed.QueueTask != w.ID || resumed.Approval.ID != w.Approval.ID {
		t.Fatal(resumed)
	}
	if b, err := os.ReadFile(filepath.Join(resumed.Worktree, "unfinished")); err != nil || string(b) != "retained" {
		t.Fatal(string(b), err)
	}
	a.persist(worker.ID, "test")
}

func TestFinishMarginIsBounded(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	now := time.Now()
	a, c, run, _ := mergeSetup(t)
	c.Agent = "codex"
	a.runners["codex"] = run
	c.Status, c.Role, c.Scheduled = StatusWorking, roleWorker, true
	a.projects[0].DailyShare = map[string]int{"codex": 100}
	a.quota = Quota{ByAgent: map[string]Quota{"codex": dispatchReading(now, .92, .2)}}
	a.pacing.ReadAt = map[string]int64{"codex": now.UnixMilli()}
	a.monitorQuota(now)
	if c.QuotaPause != "" || c.graceSince == 0 {
		t.Fatal("no finish margin")
	}
	a.monitorQuota(now.Add(finishGrace))
	if c.QuotaPause == "" {
		t.Fatal("finish margin has no deadline")
	}
}

func TestGuideDispatchWaitsForEmptyQueueAndLimitsBatch(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	now := time.Now()
	c.Agent = "codex"
	a.runners["codex"] = run
	a.cfg.Roster = []Slot{{Name: "guide", Agent: "codex"}}
	a.projects[0].DailyShare = map[string]int{"codex": 50}
	c.Role = roleGuide
	a.msgs[c.ID] = []Msg{{Role: "user", Text: "Prioritize startup latency"}}
	a.saveQuotaLocked("codex", "", dispatchReading(now, .1, .3))
	w, err := a.proposeWork(c.ID, "Preexisting", "Previously discussed scope")
	if err != nil {
		t.Fatal(err)
	}
	a.dispatchOnce(now)
	if len(run.sent) != 0 {
		t.Fatal("guide ran while approval was pending")
	}
	w = decideWork(t, a, w, "dismiss")
	// The preexisting proposal was from a previous day.
	w.Created = now.Add(-24 * time.Hour).UnixMilli()
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	a.dispatchOnce(now)
	if len(run.sent) != 1 || !strings.Contains(<-run.sent, "up to three") {
		t.Fatal("guide did not replenish")
	}
	for _, title := range []string{"one", "two", "three"} {
		w, err := a.proposeWork(c.ID, title, title)
		if err != nil || w.Approval != nil || w.State != "pending" {
			t.Fatal(w, err)
		}
		decideWork(t, a, w, "dismiss")
	}
	if _, err := a.proposeWork(c.ID, "four", "four"); err == nil {
		t.Fatal("batch was unbounded")
	}
	a.mu.Lock()
	c.set(StatusIdle)
	a.mu.Unlock()
	a.dispatchOnce(now)
	if len(run.sent) != 0 {
		t.Fatal("guide ran twice today")
	}
	a.persist(c.ID, "test")
}

func TestDailySharesValidateAcrossProjects(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: defaultConfig(), projects: []Project{{Slug: "one"}, {Slug: "two"}}}
	if err := a.setDailyShare("one", "claude", 75); err != nil {
		t.Fatal(err)
	}
	if err := a.setDailyShare("two", "claude", 26); err == nil {
		t.Fatal("over-allocated one harness")
	}
	if err := a.setDailyShare("two", "claude", 25); err != nil {
		t.Fatal(err)
	}
	if err := a.setDailyShare("one", "claude", 0); err != nil {
		t.Fatal(err)
	}
	ps, err := loadProjects()
	if err != nil || ps[0].DailyShare["claude"] != 0 || ps[1].DailyShare["claude"] != 25 {
		t.Fatal(ps, err)
	}
}
