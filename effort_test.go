package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestClaudeEfforts(t *testing.T) {
	for _, family := range []string{"OPUS", "SONNET", "HAIKU", "FABLE"} {
		t.Setenv("ANTHROPIC_DEFAULT_"+family+"_MODEL", "")
	}
	cl := &Claude{}
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"opus", []string{"low", "medium", "high", "xhigh", "max"}},
		{"sonnet[1m]", []string{"low", "medium", "high", "xhigh", "max"}},
		{"haiku", []string{"low", "medium", "high", "xhigh", "max"}},
		{"best", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-opus-4-6", []string{"low", "medium", "high", "max"}},
		{"anthropic.claude-sonnet-4-6-v1:0", []string{"low", "medium", "high", "max"}},
		{"claude-opus-4-7[1m]", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-haiku-5-5", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-fable-5-1", []string{"low", "medium", "high", "xhigh", "max"}},
		{"claude-sonnet-4-5-20250929", []string{}},
		{"claude-haiku-4-5", []string{}},
		{"claude-opus-4-60", []string{}},
		{"custom-deployment", []string{}},
	} {
		got, err := cl.Efforts(tc.model, "")
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, %v; want %v", tc.model, got, err, tc.want)
		}
	}
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "claude-sonnet-4-5")
	if got, _ := cl.Efforts("opusplan", ""); len(got) != 0 {
		t.Fatalf("opusplan should only offer levels both models support: %v", got)
	}
}

func TestClaudeEffortEnv(t *testing.T) {
	env := []string{"PATH=/bin", "CLAUDE_CODE_EFFORT_LEVEL=low", "OTHER=1"}
	if got := claudeEffortEnv(env, ""); !reflect.DeepEqual(got, env) {
		t.Fatal("Default changed inherited settings")
	}
	if got := claudeEffortEnv(env, "high"); !reflect.DeepEqual(got, []string{"PATH=/bin", "OTHER=1", "CLAUDE_CODE_EFFORT_LEVEL=high"}) {
		t.Fatalf("explicit effort did not replace the inherited value: %v", got)
	}
	if env[1] != "CLAUDE_CODE_EFFORT_LEVEL=low" {
		t.Fatal("changed input environment")
	}
}

func TestEffortModel(t *testing.T) {
	for _, tc := range []struct {
		model, effort, variant string
	}{
		{"openai/gpt#low", "", "low"},
		{"openrouter/anthropic/claude", "high", "high"},
		{"openai/gpt#low", "max", "max"},
		{"openai/gpt", "", ""},
	} {
		ref := effortModel(Chat{Model: tc.model, Effort: tc.effort})
		if ref["variant"] != tc.variant || strings.Contains(ref["id"], "#") || ref["providerID"] == "" {
			t.Errorf("%+v: %v", tc, ref)
		}
	}
}

func TestOpenCodeEfforts(t *testing.T) {
	a := &App{}
	directory := filepath.Join(t.TempDir(), "nested package")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/model" {
			if got := r.URL.Query().Get("location[directory]"); got != directory {
				t.Errorf("catalog directory = %q, want %q", got, directory)
			}
			_, _ = w.Write([]byte(`{"data":[
				{"id":"gpt","providerID":"openai","enabled":true,"variants":[{"id":"high"},{"id":"low"},{"id":"deep"},{"id":"xhigh"}]},
				{"id":"local","providerID":"ollama","enabled":true,"variants":[]}
			]}`))
		}
	}))
	defer srv.Close()
	o := &OpenCode{app: a, url: srv.URL, config: opencodeConfig(a.allowed(), a.cfg.Listen, a.harnessAllowed())}
	got, err := o.Efforts("openai/gpt#high", directory)
	if err != nil || !reflect.DeepEqual(got, []string{"low", "high", "xhigh"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := o.Efforts("ollama/local", directory); err != nil || len(got) != 0 {
		t.Fatalf("non-reasoning model: %v, %v", got, err)
	}
	if _, err := o.Efforts("openai/missing", directory); err == nil {
		t.Fatal("missing model should not silently look unsupported")
	}
}

func TestOpenCodeSendsEffortBeforePrompt(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, effort := range []string{"", "high"} {
			a := &App{projects: []Project{{Slug: "p", Repo: t.TempDir(), Path: "."}}}
			c := Chat{ID: "c", Project: "p", Model: "openai/gpt", Effort: effort, Worktree: t.TempDir()}
			if existing {
				c.Session = "s"
			}
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.Method+" "+r.URL.Path)
				switch {
				case r.Method == "POST" && (r.URL.Path == "/api/session" || strings.HasSuffix(r.URL.Path, "/model")):
					var body struct{ Model map[string]string }
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body.Model["variant"] != effort {
						t.Errorf("model = %v, want effort %q", body.Model, effort)
					}
					_, _ = w.Write([]byte(`{"data":{"id":"s"}}`))
				case strings.HasSuffix(r.URL.Path, "/prompt"):
					// Stop before the watcher: this test needs no agent or polling.
					http.Error(w, "test prompt", http.StatusBadRequest)
				case strings.HasSuffix(r.URL.Path, "/message"):
					_, _ = w.Write([]byte(`{"data":[],"cursor":{}}`))
				}
			}))
			o := &OpenCode{app: a, url: srv.URL, config: opencodeConfig(a.allowed(), a.cfg.Listen, a.harnessAllowed())}
			_, err := o.Send(c, nil, "hello", nil)
			srv.Close()
			if err == nil || !strings.Contains(err.Error(), "test prompt") {
				t.Fatalf("unexpected result: %v", err)
			}
			model := slices.Index(calls, "POST /api/session/s/model")
			prompt := slices.Index(calls, "POST /api/session/s/prompt")
			if model < 0 || prompt <= model {
				t.Fatalf("effort was not selected before the prompt: %v", calls)
			}
		}
	}
}

type effortStub struct {
	Runner
	levels []string
	err    error
}

func (r effortStub) Efforts(_, _ string) ([]string, error) { return r.levels, r.err }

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
		hub:     &Hub{subs: map[chan []byte]bool{}}}
	if err := a.SetEffort("c", "high"); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.chat("c"); got.Effort != "high" {
		t.Fatal("effort was not saved on the chat")
	}
	if err := a.SetEffort("c", "max"); err == nil {
		t.Fatal("accepted unsupported effort")
	}
	for _, status := range []string{StatusWorking, StatusBlocked, StatusClosed, StatusMerged, "imported"} {
		a.mu.Lock()
		c.Status = status
		a.mu.Unlock()
		if err := a.SetEffort("c", "low"); err == nil {
			t.Errorf("accepted effort change while %s", status)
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

func TestClaudeEffortChangeResumesSession(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EXO_HOME", root)
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ncat >/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := &App{cfg: Config{IdleMinutes: 30}, projects: []Project{{Slug: "p", Repo: root, Path: "."}}}
	cl := &Claude{app: a, procs: map[string]*claudeProc{}}
	c := Chat{ID: "c", Project: "p", Model: "opus", Worktree: root, Effort: "low"}
	defer func() {
		cl.mu.Lock()
		p := cl.procs[c.ID]
		cl.mu.Unlock()
		cl.Forget(c.ID)
		if p != nil {
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
				t.Fatal("fake Claude did not exit")
			}
		}
	}()
	session, err := cl.Send(c, nil, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	first := cl.procs[c.ID]
	// Simulate a completed turn, without sending any real model requests.
	first.mu.Lock()
	first.ending = true
	first.mu.Unlock()
	c.Session, c.Effort = session, "high"
	got, err := cl.Send(c, nil, "next", nil)
	if err != nil {
		t.Fatal(err)
	}
	second := cl.procs[c.ID]
	if got != session || first == second || second.effort != "high" || !slices.Contains(second.cmd.Env, "CLAUDE_CODE_EFFORT_LEVEL=high") {
		t.Fatal("effort change did not relaunch the same session with the new override")
	}
	if !slices.Contains(second.cmd.Args, "--resume") || !slices.Contains(second.cmd.Args, session) {
		t.Fatal("effort change dropped the session history")
	}
	select {
	case <-first.done:
	default:
		t.Fatal("old process was not allowed to flush before resume")
	}
	second.mu.Lock()
	second.ending = true
	second.mu.Unlock()
	c.Effort = ""
	if _, err := cl.Send(c, nil, "default", nil); err != nil {
		t.Fatal(err)
	}
	if cl.procs[c.ID].effort != "" {
		t.Fatal("clearing effort kept the old override")
	}
}

func TestInvalidNewChatEffortHasNoSideEffects(t *testing.T) {
	repo := t.TempDir()
	a := &App{projects: []Project{{Slug: "p", Repo: repo}}, cfg: Config{Roster: []Slot{{Name: "s", Agent: "fake", Model: "m"}}},
		runners: map[string]Runner{"fake": effortStub{levels: []string{"low"}}}}
	if _, err := a.NewChat("p", "s", "max", Reply{Text: "hi"}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("want effort error before any worktree creation, got %v", err)
	}
	entries, err := os.ReadDir(repo)
	if err != nil || len(entries) != 0 {
		t.Fatalf("invalid request changed project: %v, %v", entries, err)
	}
}
