package app

import "testing"

func TestSeatReusesLowestFreeSeatPerProject(t *testing.T) {
	a := &App{chats: map[string]*Chat{
		"a": {ID: "a", Project: "p", Seat: 1, Status: StatusIdle},
		"b": {ID: "b", Project: "p", Seat: 3, Status: StatusWorking},
		"c": {ID: "c", Project: "p", Seat: 2, Status: StatusMerged},
		"d": {ID: "d", Project: "q", Seat: 2, Status: StatusIdle},
	}}
	fresh := &Chat{ID: "e", Project: "p", Status: StatusIdle}
	a.seat(fresh)
	if fresh.Seat != 2 {
		t.Fatalf("new chat took seat %d, want the freed seat 2", fresh.Seat)
	}
	a.chats["e"] = fresh
	kept := a.chats["b"]
	a.seat(kept)
	if kept.Seat != 3 {
		t.Fatalf("seated chat moved to %d", kept.Seat)
	}
	clash := &Chat{ID: "f", Project: "p", Seat: 1, Status: StatusIdle}
	a.seat(clash)
	if clash.Seat != 4 {
		t.Fatalf("clashing chat got seat %d, want 4", clash.Seat)
	}
}

func TestGuideHoldsNoSeat(t *testing.T) {
	a := &App{chats: map[string]*Chat{
		"g": {ID: "g", Project: "p", Seat: 1, Role: roleGuide, Status: StatusIdle},
	}}
	worker := &Chat{ID: "w", Project: "p", Status: StatusIdle}
	a.seat(worker)
	if worker.Seat != 1 {
		t.Fatalf("worker took seat %d, want 1 past the guide's stale seat", worker.Seat)
	}
	guide := a.chats["g"]
	a.seat(guide)
	if guide.Seat != 0 {
		t.Fatalf("guide kept seat %d", guide.Seat)
	}
}
