package app

import (
	"strings"
	"testing"
)

func TestStartedWorkSwitchesItsChat(t *testing.T) {
	a := taskTestApp(t)
	claude := fallbackRunner{sent: make(chan string, 2), forgot: make(chan string, 2)}
	a.runners = map[string]Runner{"claude": claude, "codex": claude}
	a.cfg.Roster = append([]Slot{{Name: "sonnet", Agent: "claude", Model: "sonnet"}}, bothAgents...)
	w, err := a.proposeWork("c", "Return to x", "Implement x")
	if err != nil {
		t.Fatal(err)
	}
	w = decideWork(t, a, w, "approve")
	x := &Chat{ID: "x", Project: "p", Slot: "opus", Agent: "claude", Model: "opus", Session: "s1", Status: StatusWorking, QueueTask: w.ID}
	a.chats["x"] = x
	w.State, w.Chat = "active", "x"
	if err := a.saveWork(w); err != nil {
		t.Fatal(err)
	}
	pin := func(slot string) (WorkItem, error) {
		return a.editTask(taskEdit{Action: "slot", ID: w.ID, Updated: w.Updated, Slot: slot})
	}
	if _, err := pin("gpt"); err == nil {
		t.Fatal("switched a chat mid-turn")
	}
	x.Status = StatusIdle
	if _, err := pin(""); err == nil {
		t.Fatal("started work has no Worker default to fall back to")
	}

	got, err := pin("sonnet")
	if err != nil || got.Slot != "sonnet" || x.Model != "sonnet" || x.Session != "s1" || x.Replay || len(claude.forgot) != 0 {
		t.Fatalf("the same harness should resume its session on the new model: %+v %v", x, err)
	}
	if _, err := pin("gpt"); err != nil {
		t.Fatal(err)
	}
	if x.Agent != "codex" || x.Session != "" || !x.Replay || <-claude.forgot != "x" || !strings.Contains(x.Notice, "new cache write") {
		t.Fatalf("another harness should start fresh with the conversation: %+v", x)
	}
	if view := readWork(t, a); view.Slot != "gpt" || view.Updated != w.Updated {
		t.Fatalf("the row shows its chat's slot without changing the work: %+v", view)
	}

	// Work whose chat was never saved keeps the pin for its retry.
	delete(a.chats, "x")
	got, err = pin("opus")
	if err != nil || got.Slot != "opus" || readWork(t, a).Slot != "opus" {
		t.Fatal(got, err)
	}
}

func TestAnyIdleChatSwitchesItsModel(t *testing.T) {
	a := taskTestApp(t)
	claude := fallbackRunner{sent: make(chan string, 2), forgot: make(chan string, 2)}
	a.runners = map[string]Runner{"claude": claude, "codex": claude}
	a.cfg.Roster = append([]Slot{{Name: "sonnet", Agent: "claude", Model: "sonnet"}}, bothAgents...)
	g := &Chat{ID: "g", Project: "p", Role: roleGuide, Slot: "opus", Agent: "claude", Model: "opus", Session: "s1", Status: StatusWorking}
	a.chats["g"] = g
	if _, err := a.SwitchChat("g", "sonnet"); err == nil {
		t.Fatal("switched a chat mid-turn")
	}
	g.Status = StatusIdle
	if _, err := a.SwitchChat("g", "nope"); err == nil {
		t.Fatal("switched to a slot that isn't on the roster")
	}
	got, err := a.SwitchChat("g", "sonnet")
	if err != nil || got.Slot != "sonnet" || g.Model != "sonnet" || g.Session != "s1" || g.Role != roleGuide {
		t.Fatalf("the guide should resume its session on the new model: %+v %v", g, err)
	}
}
