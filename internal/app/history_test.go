package app

import (
	"encoding/json"
	"exocortex/internal/history"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"exocortex/internal/jsonfile"
)

func historyApp(t *testing.T, p Project) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, msgs: map[string][]Msg{}}
	t.Cleanup(a.closeHistory)
	return a
}

func legacyHistory(t *testing.T) (*App, Project, string) {
	t.Helper()
	isolatedGitHooks(t)
	p := Project{Slug: "p", Repo: t.TempDir(), Base: "main"}
	gitInit(t, p.Repo)
	if err := os.WriteFile(filepath.Join(p.Repo, "README.md"), []byte("source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, p.Repo, "source")
	// An orphan logs branch, matching the old storage without provisioning new logs.
	tree, e := gitLine(p.Repo, "hash-object", "-t", "tree", "/dev/null")
	if e != nil {
		t.Fatal(e)
	}
	sha, e := gitLine(p.Repo, "commit-tree", tree, "-m", "logs")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = git(p.Repo, "update-ref", "refs/heads/"+logsBranch, sha); e != nil {
		t.Fatal(e)
	}
	dir := legacyLogsDir(p.Repo)
	if _, e = git(p.Repo, "worktree", "add", dir, logsBranch); e != nil {
		t.Fatal(e)
	}
	c := Chat{ID: "chat", Project: p.Slug, Title: "merge repair", Status: StatusClosed, Agent: "pi", Updated: 10, Approval: &Approval{Scope: "fix checks"}}
	chat := filepath.Join(dir, p.Slug, c.ID)
	if e = jsonfile.Write(filepath.Join(chat, "chat.json"), c); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(chat, "messages.jsonl"), []byte("{\"role\":\"user\",\"text\":\"repair checks\",\"time\":1}\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e = writeUsage(chat, []Turn{{Agent: "pi", Cost: 1, Time: 2}}); e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(filepath.Join(chat, "raw"), 0o700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(chat, "raw", "session.jsonl"), []byte("resume artifact\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	commitAll(t, dir, "record chat")
	// Uncommitted attachments must be preserved too.
	if e = os.MkdirAll(filepath.Join(chat, "images"), 0o700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(chat, "images", "a.png"), []byte("image"), 0o600); e != nil {
		t.Fatal(e)
	}
	return historyApp(t, p), p, chat
}

func TestHistoryMigrationAndRestart(t *testing.T) {
	a, p, _ := legacyHistory(t)
	base, _ := gitLine(p.Repo, "rev-parse", "main")
	if err := a.migrateLogs(); err != nil {
		t.Fatal(err)
	}
	if branchExists(p.Repo, logsBranch) {
		t.Fatal("logs branch remains pushable")
	}
	if _, err := os.Stat(legacyLogsDir(p.Repo)); !os.IsNotExist(err) {
		t.Fatalf("legacy worktree remains: %v", err)
	}
	if now, _ := gitLine(p.Repo, "rev-parse", "main"); now != base {
		t.Fatal("source branch changed")
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	c := a.chats["chat"]
	if c == nil || !publicRef.MatchString(c.Ref) || len(mustChatMessages(t, a, c.ID)) != 1 || len(savedUsage(t, a, c.ID)) != 1 || c.Approval.Scope != "fix checks" {
		t.Fatalf("lost records: %+v", c)
	}
	for name, want := range map[string]string{"raw/session.jsonl": "resume artifact\n", "images/a.png": "image"} {
		b, e := os.ReadFile(filepath.Join(chatAssetsDir(c.ID), name))
		if e != nil || string(b) != want {
			t.Fatalf("asset %s: %q %v", name, b, e)
		}
	}
	backups, _ := filepath.Glob(filepath.Join(exoHome(), "history", "recovery", "*", "*", "logs.bundle"))
	if len(backups) != 1 {
		t.Fatalf("backups: %v", backups)
	}
	if _, err := git(p.Repo, "bundle", "verify", backups[0]); err != nil {
		t.Fatal(err)
	}
	ref := c.Ref
	a.closeHistory()
	if err := a.migrateLogs(); err != nil {
		t.Fatal(err)
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	if a.chats["chat"].Ref != ref {
		t.Fatal("reference changed after restart")
	}
	if hits, e := a.searchHistory("repair", history.Filter{Project: "p"}, 10); e != nil || len(hits) != 1 {
		t.Fatalf("search %+v %v", hits, e)
	}
}

func TestHistoryMigrationRefusesCorruption(t *testing.T) {
	a, p, dir := legacyHistory(t)
	if err := os.WriteFile(filepath.Join(dir, "messages.jsonl"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a.migrateLogs() == nil {
		t.Fatal("corrupt history accepted")
	}
	if !branchExists(p.Repo, logsBranch) {
		t.Fatal("source removed after failed import")
	}
	if b, e := os.ReadFile(filepath.Join(dir, "messages.jsonl")); e != nil || string(b) != "broken" {
		t.Fatal("source modified")
	}
}

func TestHistoryReadExportAndAgentParity(t *testing.T) {
	a := searchApp(t)
	a.projects = []Project{{Slug: "p", Repo: t.TempDir()}, {Slug: "q", Repo: t.TempDir()}}
	a.chats["w"] = &Chat{ID: "w", Project: "p", Status: StatusIdle, Worktree: "/wt"}
	saveSearchChats(t, a)
	page, e := a.readHistory(historyRequest{Ref: a.chats["a"].Ref, Limit: 1})
	if e != nil || len(page.Messages) != 1 || page.Next == nil {
		t.Fatalf("page %+v %v", page, e)
	}
	next, e := a.readHistory(historyRequest{Ref: "a", Offset: *page.Next, Limit: 1})
	if e != nil || len(next.Messages) != 1 || next.Messages[0].Time != 11 || next.Next != nil {
		t.Fatalf("next %+v %v", next, e)
	}
	if _, e = a.readChatCall("wrong", []byte(`{"dir":"/wt","ref":"a"}`)); e == nil {
		t.Fatal("wrong chat token accepted")
	}
	out, e := a.searchCall("w", []byte(`{"dir":"/wt","query":"merge","status":"merged"}`))
	if e != nil {
		t.Fatal(e)
	}
	var got []SearchHit
	if e = json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatal(e)
	}
	want, e := a.searchHistory("merge", history.Filter{Project: "p"}, 5)
	if e != nil || len(got) != len(want) || got[0].Chat != want[0].Chat {
		t.Fatalf("parity: %s %+v %v", out, want, e)
	}
	m := Msg{Role: "assistant", Text: "done ![secret](/api/chats/a/images/x.png)", Time: 99, Tools: []Tool{{Output: "private-tool"}}, Images: []string{"private-image"}}
	// Store an attachment through its real message type without exposing it in exports.
	if err := a.storeChat(*a.chats["a"], []Msg{m}, nil); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"markdown", "jsonl"} {
		b, e := a.exportHistory("a", format)
		if e != nil || strings.Contains(string(b), "private-tool") || strings.Contains(string(b), "private-image") || strings.Contains(string(b), "x.png") {
			t.Fatalf("export %s: %s %v", format, b, e)
		}
	}
}

func TestHistoryMigrationRetryVerifiesEarlierImports(t *testing.T) {
	a, p, _ := legacyHistory(t)
	dir := filepath.Join(legacyLogsDir(p.Repo), "p", "zchat")
	c := Chat{ID: "zchat", Project: "p", Status: StatusClosed}
	if err := jsonfile.Write(filepath.Join(dir, "chat.json"), c); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "messages.jsonl"), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a.migrateLogs() == nil {
		t.Fatal("corrupt second chat accepted")
	}
	db, _ := a.historyDB()
	before, err := db.Resolve("chat")
	if err != nil {
		t.Fatal("first chat was not imported before failure", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "messages.jsonl"), []byte("{\"role\":\"user\",\"text\":\"retry works\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = a.migrateLogs(); err != nil {
		t.Fatal(err)
	}
	after, err := db.Resolve("chat")
	if err != nil || string(before) != string(after) {
		t.Fatal("retry changed earlier import", err)
	}
	if branchExists(p.Repo, logsBranch) {
		t.Fatal("retry did not retire branch")
	}
}

func TestFlowMigrationDoesNotReopenImportedFiles(t *testing.T) {
	a := historyApp(t, Project{})
	dir := filepath.Join(exoHome(), "flows", FlowSpeech)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeUsage(dir, []Turn{{Cost: 2, Time: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := a.migrateFlowUsage(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage.jsonl"), []byte("corrupt obsolete file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.migrateFlowUsage(); err != nil {
		t.Fatal("completed import reopened legacy file", err)
	}
	report, err := a.usageReport("all", time.Now())
	if err != nil || report.Total.Turns != 1 {
		t.Fatalf("import changed: %+v %v", report, err)
	}
}

func mustChatMessages(t *testing.T, a *App, id string) []Msg {
	t.Helper()
	msgs, err := a.chatMessages(id)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}
