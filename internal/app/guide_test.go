package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuideQueuesWorkForSeparateWorker(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, run, _ := mergeSetup(t)
	a.cfg.Roster = []Slot{{Name: "fast", Agent: "fake", Model: "fast"}, {Name: "strong", Agent: "fake", Model: "strong"}}
	a.cfg.ModelRoles = ModelRoles{Guide: []string{"strong"}, Worker: []string{"fast"}}
	a.cfg.Flows = map[string]FlowConfig{FlowText: {Use: "missing"}}
	a.cfg.ChatLifetimeMinutes = 1

	guide, err := a.openGuide(c.Project)
	if err != nil || guide.Role != roleGuide || guide.Model != "strong" || len(run.sent) != 0 {
		t.Fatalf("opening the guide should select its model without dispatching a turn: %+v, %v", guide, err)
	}
	if again, err := a.openGuide(c.Project); err != nil || again.ID != guide.ID {
		t.Fatalf("opening the guide should reuse its conversation: %+v, %v", again, err)
	}
	if err := a.Close(guide.ID); err != nil {
		t.Fatal(err)
	}
	guide, err = a.openGuide(c.Project)
	if err != nil || !guide.open() || guide.Model != "strong" {
		t.Fatalf("reopening should keep the guide and model: %+v, %v", guide, err)
	}
	if _, err := a.Send(guide.ID, Reply{Action: "propose"}); err == nil {
		t.Fatal("the guide can propose implementation in its own conversation")
	}
	if _, err := a.Merge(guide.ID); err == nil || !strings.Contains(err.Error(), "guide") {
		t.Fatalf("the guide should be barred from merging: %v", err)
	}
	args := json.RawMessage(`{"name":"queue","arguments":{"title":"Improve output","abstract":"Show the final count so users can verify completeness."}}`)
	result, _ := a.mcpCall(guide.ID, "tools/call", args)
	if result.(map[string]any)["isError"] != false {
		t.Fatal(result)
	}
	items, err := a.workItems()
	if err != nil || len(items) != 1 {
		t.Fatalf("guide work was not saved: %+v, %v", items, err)
	}
	w := items[0]
	if w.Origin != OriginGuide || w.SourceChat != guide.ID || w.Approval != nil || w.State != "pending" {
		t.Fatalf("wrong guide request: %+v", w)
	}
	if _, err := a.Send(guide.ID, Reply{Text: "What should we tackle next?"}); err != nil {
		t.Fatal(err)
	}
	if prompt := <-run.sent; !strings.Contains(prompt, w.Title) || !strings.Contains(prompt, "current project base") {
		t.Fatal(prompt)
	}
	if _, err := a.editTask(taskEdit{Action: "start", ID: w.ID, Updated: w.Updated}); err == nil {
		t.Fatal("guide work started without human approval")
	}
	approved := decideWork(t, a, w, "approve")
	started := decideWork(t, a, approved, "start")
	worker, ok := a.chat(started.Chat)
	if !ok || worker.Role != roleWorker || worker.Model != "fast" || worker.ID == guide.ID || worker.Parent != guide.ID {
		t.Fatalf("wrong worker: %+v", worker)
	}
	if prompt := <-run.sent; !strings.Contains(prompt, w.Abstract) {
		t.Fatal(prompt)
	}
	a.waitSetup(guide.ID)
	a.waitSetup(worker.ID)
	a.persist(guide.ID, "test")
	a.persist(worker.ID, "test")
}
