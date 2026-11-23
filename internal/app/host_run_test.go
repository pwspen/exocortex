package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hostRunApp(t *testing.T) (*App, sendRunner, string) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	// A plain shell stands in for the person's own.
	t.Setenv("SHELL", "/bin/sh")
	wt := t.TempDir()
	run := sendRunner{sent: make(chan string, 4)}
	a := &App{cfg: defaultConfig(), msgs: map[string][]Msg{}, runners: map[string]Runner{"claude": run}, hub: &Hub{},
		sandboxes: map[string]Sandbox{"box": &idleSandbox{}}, chats: map[string]*Chat{
			"c": {ID: "c", Agent: "claude", Sandbox: "box", Worktree: wt, Status: StatusIdle},
			"h": {ID: "h", Agent: "claude", Worktree: wt, Status: StatusIdle},
		}}
	// These tests are about the person's approval. See review_test.go for the stages.
	a.cfg.Approval.Threshold = 0
	t.Cleanup(a.closeHistory)
	return a, run, wt
}

func chatTool(a *App, chat, tool, args string) (string, bool) {
	res, _ := a.mcpCall(chat, "tools/call", json.RawMessage(`{"name":"`+tool+`","arguments":`+args+`}`))
	m := res.(map[string]any)
	return m["content"].([]any)[0].(map[string]any)["text"].(string), m["isError"].(bool)
}

func offered(a *App, chat, name string) bool {
	for _, tool := range a.gatewayList(chat) {
		if tool["name"] == name {
			return true
		}
	}
	return false
}

func TestHostRunOnlyInContainers(t *testing.T) {
	a, _, _ := hostRunApp(t)
	if offered(a, "h", toolHostRun) {
		t.Fatal("a chat already on this machine isn't offered host_run")
	}
	if _, isErr := chatTool(a, "h", toolHostRun, `{"command":"true","why":"x"}`); !isErr {
		t.Fatal("a chat on this machine can't call host_run")
	}
	if !offered(a, "c", toolHostRun) || !a.harnessAllowed()[toolHostRun] {
		t.Fatal("a contained chat is offered host_run, and its harness only records the held call")
	}
}

func TestHostRunAlwaysNeedsApproval(t *testing.T) {
	a, _, _ := hostRunApp(t)
	if err := a.SetToolPolicy(toolHostRun, PolicyAllow); err == nil {
		t.Fatal("host_run can't be set to run without asking")
	}
	if err := a.SetToolPolicy(toolHostRun, PolicyPrompt); err == nil {
		t.Fatal("host_run can't be left to the harness's own approval")
	}
	a.cfg.ToolPolicies = map[string]string{toolHostRun: PolicyAllow}
	if got := a.policy(hostTools[0]); got != PolicyApprove {
		t.Fatalf("an edited config can't loosen host_run, got %q", got)
	}
	if err := a.SetToolPolicy(toolHostRun, PolicyHidden); err != nil || offered(a, "c", toolHostRun) {
		t.Fatalf("host_run can be turned off: %v", err)
	}
}

func TestHostRunHeldThenRun(t *testing.T) {
	a, run, wt := hostRunApp(t)
	if err := os.WriteFile(filepath.Join(wt, "build.sh"), []byte("#!/bin/sh\necho built\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, isErr := chatTool(a, "c", toolHostRun, `{"command":"true"}`); !isErr {
		t.Fatal("a call needs a reason")
	}
	text, isErr := chatTool(a, "c", toolHostRun, `{"command":"sleep 1\necho hi\n./build.sh\nexit 3","why":"Needs macOS."}`)
	if isErr || !strings.Contains(text, "exo call ") {
		t.Fatalf("the call is held: %q", text)
	}
	a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{{Name: "mcp__exo__host_run", Output: text}}}})
	a.event("c", Event{Kind: "end"})
	c, _ := a.chat("c")
	if len(c.Calls) != 1 {
		t.Fatalf("the turn ends on the held call, got %+v", c.Calls)
	}
	for _, want := range []string{"Needs macOS.", wt, "./build.sh\nexit 3", "Runs code from the worktree", "`./build.sh`"} {
		if !strings.Contains(c.Calls[0].Detail, want) {
			t.Errorf("the card should show %q: %s", want, c.Calls[0].Detail)
		}
	}
	id := c.Calls[0].ID
	if err := a.Answer("c", id, Answer{Decision: "allow"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Answer("c", id, Answer{Decision: "allow"}); err == nil {
		t.Fatal("a second click doesn't run it twice")
	}
	if _, err := a.Send("c", Reply{Text: "hello"}); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a reply waits until the agent hears how it went: %v", err)
	}
	select {
	case got := <-run.sent:
		if !strings.Contains(got, "Exit code 3") || !strings.Contains(got, "hi\nbuilt") {
			t.Fatalf("got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the agent hears how it went")
	}
	db, err := a.historyDB()
	if err != nil {
		t.Fatal(err)
	}
	row, err := db.LoadCall(id)
	if err != nil || row.Chat != "c" || row.Tool != toolHostRun || !strings.Contains(row.Args, "build.sh") ||
		row.Decision != "allow" || row.Decided == 0 || row.Started == 0 || row.Finished == 0 || !strings.Contains(row.Result, "built") {
		t.Fatalf("the log records the call, decision and result: %+v %v", row, err)
	}
}

func TestHostRunStopsAtItsLimit(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	start := time.Now()
	got, err := hostRun(t.TempDir(), "echo started; sleep 30", 300*time.Millisecond)
	if err != nil || !strings.Contains(got, "Stopped after") || !strings.Contains(got, "started") {
		t.Fatalf("got %q %v", got, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("the command and what it started are stopped")
	}
}

func TestTailWriterKeepsTheEnd(t *testing.T) {
	w := &tailWriter{max: 4}
	_, _ = w.Write([]byte("abc"))
	_, _ = w.Write([]byte("defg"))
	if w.String() != "defg" || !w.cut {
		t.Fatalf("got %q %v", w.String(), w.cut)
	}
}
