package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func lookApp(t *testing.T) (*App, Chat) {
	t.Helper()
	wt := t.TempDir()
	if _, err := git(wt, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "c1", Project: "p", Worktree: wt, Status: StatusIdle}
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", OpenCodePort: 4097}, projects: []Project{{Slug: "p", Repo: t.TempDir()}},
		chats: map[string]*Chat{c.ID: c}}
	return a, *c
}

func TestChatAtFindsTheWorktree(t *testing.T) {
	a, c := lookApp(t)
	if got, _, ok := a.chatAt(filepath.Join(c.Worktree, "web", "src")); !ok || got.ID != c.ID {
		t.Fatal("a folder inside the worktree belongs to its chat")
	}
	for _, dir := range []string{c.Worktree + "-other", "relative", "/"} {
		if _, _, ok := a.chatAt(dir); ok {
			t.Errorf("%q isn't the chat's worktree", dir)
		}
	}
	a.chats[c.ID].Status = StatusClosed
	if _, _, ok := a.chatAt(c.Worktree); ok {
		t.Error("a closed chat has no worktree to look at")
	}
}

func TestLookTargetKeepsToLoopback(t *testing.T) {
	a, c := lookApp(t)
	p := a.projects[0]
	for _, u := range []string{"http://example.com/", "file:///etc/passwd", "http://127.0.0.1:7777/", "http://localhost:4097/"} {
		if _, err := a.lookTarget(c, p, lookInput{URL: u}); err == nil {
			t.Errorf("%s should be refused", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1:5173/x", "http://localhost:3000/", "http://site.localhost:8080/"} {
		if got, err := a.lookTarget(c, p, lookInput{URL: u}); err != nil || got != u {
			t.Errorf("%s: %q %v", u, got, err)
		}
	}
	if _, err := a.lookTarget(c, p, lookInput{}); err == nil || !strings.Contains(err.Error(), "exo.json") {
		t.Errorf("without a preview command the error says where to add one: %v", err)
	}
	if res := a.look("", json.RawMessage(`{"dir":"/nowhere"}`)); res["isError"] != true {
		t.Error("a dir outside every chat is an error")
	}
}

func TestPreviewRestartsWhenFilesChange(t *testing.T) {
	a, c := lookApp(t)
	p := a.projects[0]
	cfg := `{"preview": "[ -f home.txt ] || echo $EXO_HOME > home.txt; exec python3 -m http.server $PORT --bind 127.0.0.1"}`
	if err := os.WriteFile(filepath.Join(c.Worktree, "exo.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	port, err := a.previews.ensure(hostSandbox{}, c, p)
	if err != nil {
		t.Skip("needs python3:", err)
	}
	resp, err := http.Get("http://127.0.0.1:" + itoa(port) + "/exo.json")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	home, _ := os.ReadFile(filepath.Join(c.Worktree, "home.txt"))
	if !strings.Contains(string(home), "exo-preview-") {
		t.Fatalf("the preview gets its own EXO_HOME, got %q", home)
	}
	// home.txt changed the worktree, so the next look restarts it.
	again, err := a.previews.ensure(hostSandbox{}, c, p)
	if err != nil {
		t.Fatal(err)
	}
	if same, _ := a.previews.ensure(hostSandbox{}, c, p); same != again {
		t.Fatal("an unchanged worktree keeps its preview")
	}
	a.previews.stopIdle(time.Now().Add(previewIdle + time.Minute))
	if _, err := http.Get("http://127.0.0.1:" + itoa(again) + "/"); err == nil {
		t.Fatal("an idle preview is stopped")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
