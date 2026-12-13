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
	"time"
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

func TestContainerCommandsCommitAsTheRepoIdentity(t *testing.T) {
	repo := t.TempDir()
	if _, err := git(repo, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	o := newOCI("sh")
	cmd, err := o.Command(Chat{ID: "x", Worktree: repo}, repo, nil, "git", "commit")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd.Args, "GIT_AUTHOR_NAME") || !slices.Contains(cmd.Env, "GIT_COMMITTER_EMAIL=exo@localhost") {
		t.Fatalf("a repo without an identity commits as exo: %v", cmd.Args)
	}
	if _, err := git(repo, "config", "user.name", "Ada"); err != nil {
		t.Fatal(err)
	}
	cmd, _ = o.Command(Chat{ID: "x", Worktree: repo}, repo, []string{"GIT_AUTHOR_NAME=Override"}, "git", "commit")
	if !slices.Contains(cmd.Env, "GIT_COMMITTER_NAME=Ada") || cmd.Env[len(cmd.Env)-1] != "GIT_AUTHOR_NAME=Override" {
		t.Fatalf("the repo's identity is used and callers can override it: %v", cmd.Env)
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
	runner := func(agent string, p Project, asked string) string {
		r, err := a.runnerFor(agent, p, asked)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if runner("pi", Project{}, "") != SandboxPodman || runner("claude", Project{}, "") != SandboxPodman || runner("codex", Project{}, "") != SandboxPodman {
		t.Fatal("all supported agents take the sandbox setting")
	}
	if runner("claude", Project{Runner: SandboxHost}, "") != SandboxHost {
		t.Fatal("a project's runner beats the setting")
	}
	if runner("claude", Project{Runner: SandboxHost}, SandboxPodman) != SandboxPodman {
		t.Fatal("the runner asked for beats the project's")
	}
	if runner("unknown-agent", Project{Runner: SandboxPodman}, "") != SandboxHost {
		t.Fatal("an agent exo doesn't know stays here")
	}
	if _, err := a.runnerFor("claude", Project{}, "nope"); err == nil {
		t.Fatal("only catalog runners can be asked for")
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

func TestExistingContainerRefreshesChecker(t *testing.T) {
	for _, running := range []string{"true", "false"} {
		t.Run("running="+running, func(t *testing.T) {
			t.Setenv("EXO_HOME", t.TempDir())
			root := t.TempDir()
			gitInit(t, root)
			const source = "package fixture\nfunc untouched( ) { missing() }\n"
			write(t, root, "go.mod", "module fixture\n\ngo 1.23\n")
			write(t, root, "main.go", source)
			p := Project{Slug: "p", Repo: root, Path: ".", CheckPolicy: CheckPolicy{Disabled: slices.Clone(checkNames)}}
			if err := saveProjects([]Project{p}); err != nil {
				t.Fatal(err)
			}
			c := Chat{ID: "existing", Agent: "claude", Sandbox: SandboxPodman, Worktree: root}
			home := filepath.Join(sandboxDir(), c.ID)
			o := newOCI(filepath.Join(t.TempDir(), "podman-fixture"))
			if err := o.prepareHome(home, p); err != nil {
				t.Fatal(err)
			}
			mounted := filepath.Join(sandboxDir(), "bin", "exo")
			if err := os.MkdirAll(filepath.Dir(mounted), 0o755); err != nil {
				t.Fatal(err)
			}
			// The old service left a checker that ignores the saved policy.
			write(t, filepath.Dir(mounted), "exo", "#!/bin/sh\nprintf 'stale formatter ran' > main.go\necho '{\"ok\":false}'\n")
			if err := os.Chmod(mounted, 0o755); err != nil {
				t.Fatal(err)
			}
			// Supply this service's CLI beside its executable, as make does.
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			arch := "refresh-test-" + running
			companion := self + "-linux-" + arch
			if err := os.Symlink(self, companion); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(companion) })
			t.Setenv("EXO_REFRESH_TEST_ARCH", arch)
			t.Setenv("EXO_REFRESH_TEST_RUNNING", running)
			t.Setenv("EXO_REFRESH_TEST_BIN", mounted)
			t.Setenv("EXO_REFRESH_TEST_HOME", home)
			// Simulate an existing container and its mounted binary. Unexpected
			// image builds or container creation fail instead of using Podman.
			script := `#!/bin/sh
case "$1" in
  info) echo "$EXO_REFRESH_TEST_ARCH" ;;
  container) echo "$EXO_REFRESH_TEST_RUNNING" ;;
  start) test "$EXO_REFRESH_TEST_RUNNING" = false ;;
  exec)
    if test "$2" = --user; then
      test "$3" = 0 && test "$5" = sh && test "$6" = -c || exit 44
      case "$7" in *'commit-message'*'prepare-commit-msg'*) exit 0 ;; *) exit 43 ;; esac
    fi
    shift 2
    cd "$2" || exit 1
    shift 2
    while test "$1" = -e; do shift 2; done
    shift
    test "$1" = /opt/exo/exo || exit 2
    shift
    EXO_HOME="$EXO_REFRESH_TEST_HOME" EXO_TEST_CLI=1 exec "$EXO_REFRESH_TEST_BIN" "$@"
    ;;
  *) exit 42 ;;
esac
`
			if err := os.WriteFile(o.tool, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			a := &App{projects: []Project{p}, sandboxes: map[string]Sandbox{SandboxPodman: o}}
			for _, formatOnly := range []bool{false, true} {
				result := a.chatCheckSteps(c, p, root, true, formatOnly)
				want := len(checkNames)
				if formatOnly {
					want = 1
				}
				if !result.OK || len(result.Steps) != want {
					t.Fatalf("existing container used stale checker (formatOnly=%v): %+v", formatOnly, result)
				}
				for _, step := range result.Steps {
					if !step.Skipped {
						t.Fatalf("disabled check ran: %+v", step)
					}
				}
			}
			if got, _ := os.ReadFile(filepath.Join(root, "main.go")); string(got) != source {
				t.Fatalf("disabled formatter changed source: %q", got)
			}
		})
	}
}

func TestPrepareHomeHasAgentFolders(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	home := t.TempDir()
	if err := newOCI("podman").prepareHome(home, Project{Repo: "/r"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"claude", "codex", "pi", "cache"} {
		if st, err := os.Stat(filepath.Join(home, d)); err != nil || !st.IsDir() {
			t.Fatal("missing", d)
		}
	}
}

func TestChecksWaitForTheRebasedHead(t *testing.T) {
	repo := t.TempDir()
	commit := func(msg string) string {
		if _, err := git(repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", msg); err != nil {
			t.Fatal(err)
		}
		sha, _ := gitLine(repo, "rev-parse", "HEAD")
		return sha
	}
	if _, err := git(repo, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	commit("a")
	_, _ = git(repo, "checkout", "-q", "-b", "side")
	rebased := commit("b")
	_, _ = git(repo, "checkout", "-q", "main")

	done := make(chan time.Time)
	go func() { awaitHead(repo, rebased, false); done <- time.Now() }()
	time.Sleep(300 * time.Millisecond)
	moved := time.Now()
	_, _ = git(repo, "checkout", "-q", "side")
	if got := <-done; got.Before(moved) {
		t.Fatal("checks started before git saw the rebased commit")
	}

	old := headWait
	headWait = 200 * time.Millisecond
	t.Cleanup(func() { headWait = old })
	start := time.Now()
	awaitHead(repo, "0000000000000000000000000000000000000000", false)
	if time.Since(start) > 2*time.Second {
		t.Fatal("checks run anyway once the wait is over")
	}
}

func TestChecksWaitForTheRebasedFiles(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.go", "package f\n")
	commitAll(t, repo, "init")
	head, _ := gitLine(repo, "rev-parse", "HEAD")
	// The share briefly lists a file the rebase rewrote as missing.
	if err := os.Rename(filepath.Join(repo, "f.go"), filepath.Join(t.TempDir(), "f.go")); err != nil {
		t.Fatal(err)
	}
	done := make(chan time.Time)
	go func() { awaitHead(repo, head, true); done <- time.Now() }()
	time.Sleep(300 * time.Millisecond)
	back := time.Now()
	write(t, repo, "f.go", "package f\n")
	if got := <-done; got.Before(back) {
		t.Fatal("checks started while a committed file was missing")
	}
}

func TestContainerGitFolderIsWritableButNotWhatRuns(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.txt", "x\n")
	commitAll(t, repo, "init")
	wt := filepath.Join(t.TempDir(), "chat")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "chat", wt).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	o := newOCI("podman")
	o.exoBin = t.TempDir()
	args, err := o.createArgs(Chat{ID: "c", Worktree: wt}, Project{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	common, err := filepath.EvalSymlinks(filepath.Join(repo, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	mounts := map[string]string{}
	for i, a := range args {
		if i > 0 && args[i-1] == "-v" {
			src, mode, _ := strings.Cut(a, ":")
			_, mode, _ = strings.Cut(mode, ":")
			mounts[src] = mode
		}
	}
	admin := filepath.Join(common, "worktrees", "chat")
	want := map[string]string{common: "", admin: ""}
	for _, p := range []string{"config", "config.worktree", "hooks", "info", "modules", "worktrees"} {
		want[filepath.Join(common, p)] = "ro"
	}
	for _, p := range []string{"commondir", "gitdir", "config.worktree"} {
		want[filepath.Join(admin, p)] = "ro"
	}
	for p, mode := range want {
		got, ok := mounts[p]
		if !ok || got != mode {
			t.Errorf("%s mounted %q (present %v), want %q", p, got, ok, mode)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("mount target missing: %v", err)
		}
	}
}
