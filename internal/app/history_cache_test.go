package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"exocortex/internal/history"
)

func TestEndedMessagesLoadOnDemandAndSurviveMetadataSaves(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	a.hub = &Hub{}
	msgs := []Msg{{Role: "user", Text: "find the aardvark", Time: 1}, {Role: "assistant", Text: "the aardvark was found", Time: 2}}
	for _, c := range []Chat{{ID: "ended", Ref: newChatRef(), Project: "p", Title: "Original title", Status: StatusClosed}, {ID: "live", Ref: newChatRef(), Project: "p", Status: StatusIdle}} {
		if err := a.storeChat(c, msgs, []Turn{{Time: 1, Input: 7}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.msgs["ended"]; ok || len(a.msgs) != 1 || len(a.msgs["live"]) != 2 {
		t.Fatalf("startup retained ended transcript: %v", a.msgs)
	}
	view, ok := a.syncChat("ended")
	if !ok || len(view.Messages) != 2 || view.Messages[1].Text != msgs[1].Text {
		t.Fatalf("history read: %+v %v", view, ok)
	}
	a.chats["ended"].Short = "Renamed"
	if !a.persist("ended", "metadata") {
		t.Fatal("metadata save failed")
	}
	view, ok = a.syncChat("ended")
	if !ok || len(view.Messages) != 2 {
		t.Fatal("metadata save lost transcript")
	}
	if _, ok = a.msgs["ended"]; ok {
		t.Fatal("history read populated live cache")
	}
	if hits, e := a.searchHistory("aardvark", history.Filter{Project: "p"}, 10); e != nil || len(hits) != 1 || hits[0].Title != "Renamed" {
		t.Fatalf("body index lost: %+v %v", hits, e)
	}
	if len(savedUsage(t, a, "ended")) != 1 {
		t.Fatal("metadata save lost usage")
	}
	if b, e := a.exportHistory("ended", "jsonl"); e != nil || len(b) == 0 {
		t.Fatalf("export failed %s %v", b, e)
	}
}

func TestLegacyImportedChatRemainsReadableAndSearchable(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	a.hub = &Hub{}
	c := Chat{ID: "imp-old", Title: "Imported chat", Project: "p", Agent: "claude", Status: StatusImported}
	c.Source, c.Origin = "old-session", "feature"
	msg := Msg{Role: "user", Text: "Check the capybara report", Time: 1}
	if err := a.storeChat(c, []Msg{msg}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	view, ok := a.syncChat(c.ID)
	if !ok || view.Chat.open() || len(view.Messages) != 1 || view.Messages[0].Text != msg.Text {
		t.Fatalf("could not read imported chat: %+v", view)
	}
	if view.Chat.Source != c.Source || view.Chat.Origin != c.Origin {
		t.Fatalf("import provenance lost: %+v", view.Chat)
	}
	if hits, err := a.searchHistory("capybara", history.Filter{Project: c.Project}, 10); err != nil || len(hits) != 1 || hits[0].Chat != c.ID {
		t.Fatalf("imported transcript missing from search: %+v %v", hits, err)
	}
	if _, err := a.Reopen(c.ID); err == nil {
		t.Fatal("imported chat could be reopened")
	}
}

func TestEndedMetadataEventsPreserveMessageCount(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	a.hub = &Hub{}
	c := Chat{ID: "ended", Ref: newChatRef(), Project: "p", Status: StatusClosed}
	if err := a.storeChat(c, []Msg{{Role: "user", Text: "hello"}, {Role: "assistant", Text: "reply"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	sub := a.hub.add()
	defer a.hub.drop(sub)
	if view, ok := a.syncChat(c.ID); !ok || len(view.Messages) != 2 {
		t.Fatal("could not read ended chat")
	}
	for len(sub.ch) > 0 {
		<-sub.ch
	}
	a.chats[c.ID].Short = "New name"
	a.publish(c.ID)
	ev := nextEvent(t, sub)
	if ev.Count != 2 || len(ev.Msgs) != 0 || ev.Chat == nil || ev.Chat.Short != "New name" {
		t.Fatalf("metadata cleared history: %+v", ev)
	}
	if _, ok := a.msgs[c.ID]; ok {
		t.Fatal("metadata event loaded transcript cache")
	}
}

func TestStartupDoesNotDecodeEndedMessages(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	db, _ := a.historyDB()
	c := Chat{ID: "ended", Ref: newChatRef(), Project: "p", Status: StatusClosed}
	b, _ := json.Marshal(c)
	if err := db.Save(c.ID, history.Record{Chat: b, Messages: []json.RawMessage{json.RawMessage(`{"role":"user","text":123}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := a.loadChats(); err != nil {
		t.Fatal("startup decoded ended message", err)
	}
	if _, err := a.chatMessages(c.ID); err == nil {
		t.Fatal("malformed message did not fail when explicitly read")
	}
	if _, ok := a.msgs[c.ID]; ok {
		t.Fatal("failed read created a cache")
	}
}

func TestCloseEvictsAndReopenRestoresMessages(t *testing.T) {
	isolatedGitHooks(t)
	p := Project{Slug: "p", Repo: t.TempDir(), Path: ".", Base: "main"}
	gitInit(t, p.Repo)
	if err := os.WriteFile(filepath.Join(p.Repo, "README.md"), []byte("# Fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, p.Repo, "base")
	a := historyApp(t, p)
	a.hub = &Hub{}
	a.runners = map[string]Runner{"pi": quietRunner{}}
	branch, dir, err := createWorktree(p, "cached", "main")
	if err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "cached", Ref: newChatRef(), Project: "p", Agent: "pi", Status: StatusIdle, Branch: branch, Worktree: dir, Session: "saved-native-session"}
	a.chats[c.ID] = c
	a.msgs[c.ID] = []Msg{{Role: "user", Text: "earlier question", Time: 1}, {Role: "assistant", Text: "earlier reply", Time: 2}}
	a.syncChat(c.ID)
	if err = a.Close(c.ID); err != nil {
		t.Fatal(err)
	}
	a.waitCleanup(c.ID)
	if _, ok := a.msgs[c.ID]; ok {
		t.Fatal("closed chat retained message cache")
	}
	if s := a.sent.chats[c.ID]; s != nil && (s.count != 2 || s.last.Text != "") {
		t.Fatalf("stream retained transcript or lost count: %+v", s)
	}
	opened, err := a.Reopen(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if setup := a.waitSetup(c.ID); setup != "" {
		t.Fatal(setup)
	}
	if len(a.msgs[c.ID]) != 2 || a.msgs[c.ID][1].Text != "earlier reply" || opened.Session != "saved-native-session" {
		t.Fatal("reopening did not restore agent conversation")
	}
	view, ok := a.syncChat(c.ID)
	if !ok || len(view.Messages) != 2 {
		t.Fatal("reopening broke chat event sync")
	}
}

func TestFailedCloseSaveKeepsMessages(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	a.hub = &Hub{}
	a.runners = map[string]Runner{"pi": quietRunner{}}
	c := &Chat{ID: "failed-save", Project: "p", Agent: "pi", Status: StatusIdle}
	a.chats[c.ID] = c
	a.msgs[c.ID] = []Msg{{Role: "user", Text: "unsaved input"}}
	db, _ := a.historyDB()
	db.Close()
	a.finish(c.ID, StatusClosed, "")
	a.waitCleanup(c.ID)
	if len(a.msgs[c.ID]) != 1 {
		t.Fatal("failed save discarded unsaved messages")
	}
	a.closeHistory()
	if !a.persist(c.ID, "retry") {
		t.Fatal("retry failed")
	}
	a.evictEndedMessages(c.ID)
	if _, ok := a.msgs[c.ID]; ok {
		t.Fatal("successful retry could not release messages")
	}
	if msgs, e := a.chatMessages(c.ID); e != nil || len(msgs) != 1 {
		t.Fatalf("retry lost messages: %+v %v", msgs, e)
	}
}
