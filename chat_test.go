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

func TestClaudeToolsAreTimed(t *testing.T) {
	c := &Chat{ID: "c", Status: StatusWorking}
	cl, _ := claudeApp(t, c)
	p := &claudeProc{pending: map[string]pendingAsk{}}
	before := nowMs()
	cl.line(*c, p, []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`))
	if tool := p.msg.Tools[0]; tool.Start < before || tool.End != 0 {
		t.Fatalf("after tool_use %+v", tool)
	}
	cl.line(*c, p, []byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`))
	if tool := p.msg.Tools[0]; tool.End < tool.Start {
		t.Fatalf("after tool_result %+v", tool)
	}
}
