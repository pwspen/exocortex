package app

import (
	"encoding/json"
	"testing"
)

func eventsApp(t *testing.T) (*App, *subscriber) {
	t.Helper()
	a := &App{chats: map[string]*Chat{"c": {ID: "c", Status: StatusWorking}},
		msgs: map[string][]Msg{"c": {{Role: "user", Text: "go", Time: 1}}}, hub: &Hub{}}
	s := a.hub.add()
	return a, s
}

func nextEvent(t *testing.T, s *subscriber) chatEvent {
	t.Helper()
	select {
	case b := <-s.ch:
		var ev chatEvent
		if err := json.Unmarshal(b, &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	default:
		t.Fatal("no event")
		return chatEvent{}
	}
}

func noEvent(t *testing.T, s *subscriber) {
	t.Helper()
	select {
	case b := <-s.ch:
		t.Fatalf("unexpected event %s", b)
	default:
	}
}

func TestStreamedOutputSendsOnlyWhatChanged(t *testing.T) {
	a, s := eventsApp(t)
	view, _ := a.syncChat("c")
	if view.Seq != 0 || len(view.Messages) != 1 {
		t.Fatalf("sync = %+v", view)
	}
	noEvent(t, s)

	big := Tool{ID: "t1", Name: "Bash", Input: "ls", Output: string(make([]byte, 4000))}
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Time: 2, Text: "Hel", Tools: []Tool{big}}})
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Time: 2, Text: "Hello", Tools: []Tool{big}}})
	a.flush("c", false, nil)
	ev := nextEvent(t, s)
	if ev.Seq != 1 || ev.Chat != nil || ev.Count != 2 || len(ev.Msgs) != 1 || ev.Msgs[0].Msg == nil || ev.Msgs[0].Index != 1 {
		t.Fatalf("new message = %+v", ev)
	}
	noEvent(t, s)

	done := big
	done.End = 5
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Time: 2, Text: "Hello there", Tools: []Tool{done, {ID: "t2", Name: "Read"}}}})
	a.flush("c", false, nil)
	ev = nextEvent(t, s)
	ch := ev.Msgs[0]
	if ev.Seq != 2 || ev.Chat != nil || ch.Msg != nil || ch.Index != 1 || ch.Append != " there" || len(ch.Tools) != 2 || ch.Tools[0].End != 5 || ch.Tools[1].At != 1 {
		t.Fatalf("growth = %+v", ev)
	}

	// The batch timer firing after a flush has nothing left to send.
	a.flush("c", false, nil)
	noEvent(t, s)

	// Text that no longer extends what was sent goes whole.
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Time: 2, Text: "Rewritten"}})
	a.publish("c")
	ev = nextEvent(t, s)
	if ev.Seq != 3 || ev.Chat == nil || ev.Msgs[0].Msg == nil || ev.Msgs[0].Msg.Text != "Rewritten" {
		t.Fatalf("rewrite = %+v", ev)
	}

	view, _ = a.syncChat("c")
	if view.Seq != 3 || view.Messages[1].Text != "Rewritten" {
		t.Fatalf("sync after = %+v", view)
	}
}

func TestSyncChatSendsPendingOutputFirst(t *testing.T) {
	a, s := eventsApp(t)
	a.syncChat("c")
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Time: 2, Text: "Hi"}})
	view, _ := a.syncChat("c")
	ev := nextEvent(t, s)
	if view.Seq != ev.Seq || len(view.Messages) != 2 {
		t.Fatalf("sync %d with %d messages, event %d", view.Seq, len(view.Messages), ev.Seq)
	}
}

func TestPhaseIsSentWhenItChangesAndClearsAtTheEnd(t *testing.T) {
	a, s := eventsApp(t)
	a.syncChat("c")
	a.event("c", Event{Kind: "phase", Phase: Phase{Kind: "calling", Tool: "Edit"}})
	a.flush("c", false, nil)
	ev := nextEvent(t, s)
	if ev.Chat != nil || ev.Phase == nil || ev.Phase.Kind != "calling" || ev.Phase.Tool != "Edit" {
		t.Fatalf("phase = %+v", ev)
	}
	if view, _ := a.syncChat("c"); view.Phase == nil || view.Phase.Tool != "Edit" {
		t.Fatalf("sync = %+v", view.Phase)
	}
	a.event("c", Event{Kind: "phase", Phase: Phase{Kind: "calling", Tool: "Edit"}})
	a.flush("c", false, nil)
	noEvent(t, s)

	a.chats["c"].set(StatusIdle)
	a.publish("c")
	if ev = nextEvent(t, s); ev.Phase == nil || ev.Phase.Kind != "" {
		t.Fatalf("cleared = %+v", ev.Phase)
	}
	a.event("c", Event{Kind: "phase", Phase: Phase{Kind: "writing"}})
	if a.chats["c"].phase.Kind != "" {
		t.Fatal("an idle chat took a phase")
	}
}

func TestTakenBackMessagesShrinkTheCount(t *testing.T) {
	a, s := eventsApp(t)
	a.syncChat("c")
	a.msgs["c"] = append(a.msgs["c"], Msg{Role: "user", Text: "more", Time: 3})
	a.publish("c")
	nextEvent(t, s)
	a.msgs["c"] = a.msgs["c"][:1]
	a.publish("c")
	ev := nextEvent(t, s)
	if ev.Count != 1 || len(ev.Msgs) != 1 || ev.Msgs[0].Index != 0 || ev.Msgs[0].Msg == nil {
		t.Fatalf("taken back = %+v", ev)
	}
}

func TestHubCutsOffAPageThatFellBehind(t *testing.T) {
	h := &Hub{}
	slow, fast := h.add(), h.add()
	for range hubBuffer + 1 {
		h.send([]byte("x"))
		<-fast.ch
	}
	select {
	case <-slow.gone:
	default:
		t.Fatal("a full page stays subscribed")
	}
	select {
	case <-fast.gone:
		t.Fatal("a page keeping up was cut off")
	default:
	}
	h.send([]byte("x"))
	h.drop(slow)
}
