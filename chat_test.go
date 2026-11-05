package main

import "testing"

func TestOpenChatsKeepStartOrder(t *testing.T) {
	a := &App{chats: map[string]*Chat{
		"b": {ID: "b", Status: StatusWorking, Created: 2, Updated: 90},
		"a": {ID: "a", Status: StatusIdle, Unseen: true, Created: 1, Updated: 10},
		"m": {ID: "m", Status: StatusMerged, Created: 0},
		"c": {ID: "c", Status: StatusBlocked, Created: 3, Updated: 50},
	}, msgs: map[string][]Msg{}}
	got := a.OpenChats()
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "c" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Rank != 3 || got[1].Rank != -1 || got[2].Rank != 0 {
		t.Fatalf("ranks %d %d %d", got[0].Rank, got[1].Rank, got[2].Rank)
	}
}

func TestActivityShowsToolWhileWorking(t *testing.T) {
	msgs := []Msg{{Role: "assistant", Text: "Looking.\n\n- Found it", Tools: []Tool{{Name: "Bash", Input: "go test ./..."}}}}
	if got := activity(&Chat{Status: StatusWorking}, msgs); got != "Bash go test ./..." {
		t.Fatalf("working: %q", got)
	}
	if got := activity(&Chat{Status: StatusIdle}, msgs); got != "Found it" {
		t.Fatalf("idle: %q", got)
	}
	if got := activity(&Chat{Status: StatusWorking}, []Msg{{Role: "user", Text: "hi"}}); got != "" {
		t.Fatalf("user last: %q", got)
	}
}

func TestSetMovesSinceOnlyOnChange(t *testing.T) {
	c := &Chat{Status: StatusIdle, Since: 1}
	c.set(StatusIdle)
	if c.Since != 1 {
		t.Fatal("same status moved Since")
	}
	c.set(StatusWorking)
	if c.Since == 1 || c.Status != StatusWorking {
		t.Fatalf("got %+v", c)
	}
}
