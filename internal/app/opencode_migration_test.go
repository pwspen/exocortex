package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"exocortex/agent"
	"exocortex/internal/jsonfile"
)

func TestOpenCodeRosterMigration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EXO_HOME", home)
	path := filepath.Join(home, "config.json")
	data := `{"roster":[{"name":"local","agent":"opencode","model":"ollama/qwen3:latest"},{"name":"fast","agent":"claude","model":"haiku"}],"opencode_port":4097,"idle_minutes":42}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	want := Slot{Name: "local", Agent: "pi", Model: "ollama/qwen3:latest"}
	if got.Roster[0] != want || got.Roster[1].Agent != "claude" || got.IdleMinutes != 42 {
		t.Fatalf("config %+v", got)
	}
	if _, ok := agent.Kinds["opencode"]; ok {
		t.Fatal("retired adapter still registered")
	}
	if err := saveModels(got.Roster); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	if strings.Contains(string(saved), "opencode") {
		t.Fatalf("obsolete config persisted: %s", saved)
	}
	again, err := loadConfig()
	if err != nil || !reflect.DeepEqual(again.Roster, got.Roster) {
		t.Fatalf("not idempotent: %+v %v", again, err)
	}
}

func TestOpenCodeHistoryMigration(t *testing.T) {
	p := Project{Slug: "p", Repo: t.TempDir()}
	now := nowMs()
	for _, status := range []string{StatusWorking, StatusClosed} {
		c := Chat{ID: status, Project: p.Slug, Agent: "opencode", Model: "ollama/qwen3:latest", Session: "native-session", Effort: "variant", Fork: true, Status: status, Sandbox: SandboxHost, Cost: 2, Updated: now,
			Asks: []Ask{{ID: "stale"}}, Proposal: &Proposal{Plan: true, Options: []Option{{Label: "Keep this"}}}, Approval: &Approval{ID: "approved", Scope: "Keep this scope"}}
		dir := chatLogDir(p, c.ID)
		if err := jsonfile.Write(filepath.Join(dir, "chat.json"), c); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "messages.jsonl"), []byte(`{"role":"user","text":"earlier"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, msgs: map[string][]Msg{}, turns: map[string][]Turn{}, cfg: Config{Budget: Budget{20, "day"}}}
	a.loadChats()
	c := a.chats[StatusWorking]
	if c.Agent != "pi" || c.Model != "ollama/qwen3:latest" || c.Session != "" || c.Effort != "" || c.Fork || len(c.Asks) != 0 || c.Status != StatusInterrupted || c.Billing != BillingAPI {
		t.Fatalf("migration %+v", c)
	}
	if c.Proposal == nil || c.Approval.Scope != "Keep this scope" || c.Cost != 2 || len(a.msgs[c.ID]) != 1 || c.Sandbox != SandboxHost {
		t.Fatalf("lost chat state: %+v", c)
	}
	if old := a.chats[StatusClosed]; old.Agent != "opencode" || old.Session != "native-session" || old.Billing != BillingAPI {
		t.Fatalf("ended chat changed: %+v", old)
	}
	for _, turns := range a.turns {
		if len(turns) != 1 || turns[0].Agent != "opencode" || turns[0].Billing != BillingAPI || turns[0].Cost != 2 {
			t.Fatalf("usage %+v", turns)
		}
	}
	before := *c
	c.migrateOpenCode()
	if !reflect.DeepEqual(before, *c) {
		t.Fatal("migration changed a pi chat")
	}
	// Save as persist does, then reload: old turns must retain their attribution.
	if err := jsonfile.Write(filepath.Join(chatLogDir(p, c.ID), "chat.json"), c); err != nil {
		t.Fatal(err)
	}
	turns := append(a.turns[c.ID], Turn{Agent: "pi", Time: now, Model: c.Model, Billing: BillingAPI, Cost: 1, Input: 7})
	if err := writeUsage(chatLogDir(p, c.ID), turns); err != nil {
		t.Fatal(err)
	}
	a.loadChats()
	if a.turns[c.ID][0].Agent != "opencode" || a.turns[c.ID][1].Agent != "pi" {
		t.Fatalf("attribution %+v", a.turns[c.ID])
	}
	if meter := a.meter(time.Now()); meter.Spent != 5 || meter.Tokens["pi"].Input != 7 {
		t.Fatalf("meter %+v", meter)
	}
}

func TestReopenOpenCodeChatWithPi(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "init")
	p := Project{Slug: "p", Repo: repo, Base: "main"}
	branch, dir, err := createWorktree(p, "old", "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git(repo, "worktree", "remove", "--force", dir); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "old", Project: "p", Agent: "opencode", Model: "ollama/qwen3:latest", Session: "old-session", Status: StatusClosed, Branch: branch, Sandbox: SandboxHost}
	a := &App{projects: []Project{p}, chats: map[string]*Chat{c.ID: c}, msgs: map[string][]Msg{}, turns: map[string][]Turn{}, runners: map[string]Runner{"pi": quietRunner{}}, hub: &Hub{subs: map[chan []byte]bool{}}}
	got, err := a.Reopen(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.waitSetup(c.ID)
	if got.Agent != "pi" || got.Session != "" || got.Status != StatusIdle || got.Worktree != dir {
		t.Fatalf("reopened %+v", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal("pi missing guidance link:", err)
	}
}
