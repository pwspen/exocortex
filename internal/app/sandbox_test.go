package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

type setupTestSandbox struct {
	hostSandbox
	failures int32
	calls    atomic.Int32
}

func (*setupTestSandbox) Contained() bool { return true }

func (s *setupTestSandbox) Command(_ Chat, dir string, _ []string, _ ...string) (*exec.Cmd, error) {
	script := "echo setup progress >&2"
	if s.calls.Add(1) <= s.failures {
		script = "echo install output; echo bootstrap failed >&2; exit 1"
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	return cmd, nil
}

func TestFailedSetupCanRecover(t *testing.T) {
	for _, failures := range []int32{0, 1, 2} {
		t.Run(fmt.Sprint(failures), func(t *testing.T) {
			sb := &setupTestSandbox{failures: failures}
			p := Project{Slug: "p", Path: "."}
			c := &Chat{ID: "c", Project: p.Slug, Agent: "claude", Sandbox: "fixture", Worktree: t.TempDir()}
			a := &App{projects: []Project{p}, chats: map[string]*Chat{c.ID: c}, sandboxes: map[string]Sandbox{"fixture": sb}}
			a.startSetup(c.ID, p, c.Worktree)
			got := a.waitSetup(c.ID)
			if failures < 2 {
				if got != "" {
					t.Fatalf("setup did not recover: %s", got)
				}
			} else {
				for _, want := range []string{"exit status 1", "install output", "bootstrap failed"} {
					if !strings.Contains(got, want) {
						t.Fatalf("setup failure lost %q: %s", want, got)
					}
				}
			}
			if want := min(failures+1, 2); sb.calls.Load() != want {
				t.Fatalf("setup ran %d times, want %d", sb.calls.Load(), want)
			}
			// A later validation can recover a persistent failure; once setup
			// passes, subsequent validations must leave dependencies alone.
			if got := a.waitSetup(c.ID); got != "" {
				t.Fatalf("later validation did not recover: %s", got)
			}
			if got := a.waitSetup(c.ID); got != "" || sb.calls.Load() != failures+1 {
				t.Fatalf("successful setup reran: %d calls, %s", sb.calls.Load(), got)
			}
		})
	}
}

// A .git an agent writes in a subfolder, or in place of the worktree's own,
// mustn't steer exo's git to its config.
func TestPinWorktreeIgnoresPlantedGit(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "init")
	id := "2611071346-ddaed861"
	_, dir, err := createWorktree(Project{Repo: repo}, id, "main")
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if out, err := git(sub, "init", "-q"); err == nil {
		t.Fatalf("git init in a pinned subfolder should land in the worktree, not make a repo: %s", out)
	}
	if err := os.MkdirAll(filepath.Join(sub, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitDir, err := gitLine(sub, "rev-parse", "--absolute-git-dir")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(repo, ".git", "worktrees", id); gitDir != want {
		t.Fatalf("got %s, want %s", gitDir, want)
	}
	if pinWorktree(repo) != nil || pinWorktree(filepath.Join(repo, ".exo", "wt", "c")) != nil {
		t.Fatal("only chat worktrees are pinned")
	}
}

func TestContainerCommandHidesValues(t *testing.T) {
	o := newOCI("sh")
	cmd, err := o.Command(Chat{ID: "x"}, "/w", []string{"CLAUDE_CODE_OAUTH_TOKEN=secret"}, "claude", "-p")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(cmd.Args, func(a string) bool { return strings.Contains(a, "secret") }) {
		t.Fatalf("a value is in the arguments: %v", cmd.Args)
	}
	if !slices.Contains(cmd.Args, "CLAUDE_CODE_OAUTH_TOKEN") || !slices.Contains(cmd.Env, "CLAUDE_CODE_OAUTH_TOKEN=secret") {
		t.Fatalf("the name goes in the arguments and the value in the environment: %v", cmd.Args)
	}
	if got := o.MCP("127.0.0.1:7777"); got != "http://host.containers.internal:7777/mcp" {
		t.Fatal(got)
	}
}

func TestSandboxChoice(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{sandboxes: newSandboxes()}
	if _, ok := a.sandbox(Chat{Agent: "claude"}).(hostSandbox); !ok {
		t.Fatal("chats from before sandboxes run on the host")
	}
	if err := a.SetSandbox("nope"); err == nil {
		t.Fatal("only catalog entries can be chosen")
	}
	a.cfg.Sandbox = SandboxPodman
	if a.newChatSandbox("pi") != SandboxPodman || a.newChatSandbox("claude") != SandboxPodman || a.newChatSandbox("codex") != SandboxPodman {
		t.Fatal("all supported agents take the sandbox setting")
	}
	if !a.sandbox(Chat{Agent: "codex", Sandbox: SandboxPodman}).Contained() {
		t.Fatal("a podman Codex chat is contained")
	}
	if !a.sandbox(Chat{Agent: "claude", Sandbox: SandboxPodman}).Contained() {
		t.Fatal("a podman chat is contained")
	}
	if !a.sandbox(Chat{Agent: "pi", Sandbox: SandboxPodman}).Contained() {
		t.Fatal("pi runs in its container")
	}
	if _, err := a.sandbox(Chat{Agent: "claude", Sandbox: SandboxPodman}).ClaudeEnv(); err == nil {
		t.Fatal("a container needs a saved token")
	}
	if err := SetClaudeToken("tok"); err != nil {
		t.Fatal(err)
	}
	if env, err := a.sandbox(Chat{Agent: "claude", Sandbox: SandboxPodman}).ClaudeEnv(); err != nil || env[0] != "CLAUDE_CODE_OAUTH_TOKEN=tok" {
		t.Fatalf("got %v, %v", env, err)
	}
}

// A container running the old exo keeps it, and the next exec gets the new one.
func TestReplaceFileSwapsUnderReaders(t *testing.T) {
	src, dir := filepath.Join(t.TempDir(), "exo-linux"), t.TempDir()
	publish := func(body string) {
		t.Helper()
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := replaceFile(src, dir, "exo"); err != nil {
			t.Fatal(err)
		}
	}
	publish("old")
	old, err := os.Open(filepath.Join(dir, "exo"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	publish("new")
	if b, _ := io.ReadAll(old); string(b) != "old" {
		t.Fatalf("an open copy changed under its reader: %q", b)
	}
	st, err := os.Stat(filepath.Join(dir, "exo"))
	if b, _ := os.ReadFile(filepath.Join(dir, "exo")); err != nil || string(b) != "new" || st.Mode()&0o111 == 0 {
		t.Fatalf("got %q, %v", b, err)
	}
	if names, _ := os.ReadDir(dir); len(names) != 1 {
		t.Fatalf("temp files were left behind: %v", names)
	}
}

func TestPrepareHomeHasAgentFolders(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	home := t.TempDir()
	if err := newOCI("podman").prepareHome(home, Project{Repo: "/r"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"claude", "codex"} {
		if st, err := os.Stat(filepath.Join(home, d)); err != nil || !st.IsDir() {
			t.Fatal("missing", d)
		}
	}
}
