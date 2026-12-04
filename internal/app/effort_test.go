package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type effortStub struct {
	Runner
	levels []string
	err    error
}

func (r effortStub) Efforts(_, _ string) ([]string, error) { return r.levels, r.err }

func (r effortStub) DefaultEffort(_, _ string) (string, error) { return "high", r.err }

func TestSetEffort(t *testing.T) {
	// A non-directory repository makes asynchronous persistence fail immediately,
	// without creating logs or invoking any git hooks.
	repo := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(repo, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "c", Project: "p", Agent: "fake", Model: "m", Status: StatusIdle}
	a := &App{projects: []Project{{Slug: "p", Repo: repo}}, chats: map[string]*Chat{"c": c},
		runners: map[string]Runner{"fake": effortStub{levels: []string{"low", "high"}}},
		hub:     &Hub{}}
	if err := a.SetEffort("c", "high"); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.chat("c"); got.Effort != "high" {
		t.Fatal("effort was not saved on the chat")
	}
	if err := a.SetEffort("c", "max"); err == nil {
		t.Fatal("accepted unsupported effort")
	}
	for _, status := range []string{StatusWorking, StatusBlocked, "imported"} {
		a.mu.Lock()
		c.Status = status
		a.mu.Unlock()
		if err := a.SetEffort("c", "low"); err == nil {
			t.Errorf("accepted effort change while %s", status)
		}
	}
	// A reply reopens ended chats, so their next turn's effort can still be set.
	for _, status := range []string{StatusClosed, StatusMerged} {
		a.mu.Lock()
		c.Status = status
		a.mu.Unlock()
		if err := a.SetEffort("c", "low"); err != nil {
			t.Errorf("rejected effort change while %s: %v", status, err)
		}
	}
	errApp := &App{projects: a.projects, chats: map[string]*Chat{"c": {ID: "c", Project: "p", Agent: "fake", Status: StatusIdle}},
		runners: map[string]Runner{"fake": effortStub{err: errors.New("discovery unavailable")}}, hub: a.hub}
	if err := errApp.SetEffort("c", "low"); err == nil {
		t.Fatal("ignored discovery failure")
	}
	if err := errApp.SetEffort("c", ""); err != nil {
		t.Fatalf("should be able to restore Default even if discovery fails: %v", err)
	}
	if err := a.SetEffort("missing", "high"); err == nil {
		t.Fatal("accepted unknown chat")
	}
}

func TestInvalidNewChatEffortHasNoSideEffects(t *testing.T) {
	repo := t.TempDir()
	a := &App{projects: []Project{{Slug: "p", Repo: repo}}, cfg: Config{Roster: []Slot{{Name: "s", Agent: "fake", Model: "m"}}},
		runners: map[string]Runner{"fake": effortStub{levels: []string{"low"}}}}
	if _, err := a.NewChat("p", "s", "max", "", Reply{Text: "hi"}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("want effort error before any worktree creation, got %v", err)
	}
	entries, err := os.ReadDir(repo)
	if err != nil || len(entries) != 0 {
		t.Fatalf("invalid request changed project: %v, %v", entries, err)
	}
}

func TestEffortCatalogDefault(t *testing.T) {
	a := &App{runners: map[string]Runner{"fake": effortStub{levels: []string{"low", "high"}}}}
	got, err := a.effortCatalog(Chat{Agent: "fake", Model: "m"}, "")
	if err != nil || got.Default != "high" || len(got.Levels) != 2 {
		t.Fatalf("catalog = %+v, %v", got, err)
	}
}
