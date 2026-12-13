package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"exocortex/agent"
)

type idleSandbox struct {
	hostSandbox
	starts, stops int
	start         func() error
	stop          func() error
}

func (*idleSandbox) Contained() bool { return true }
func (s *idleSandbox) Start(Chat, Project) error {
	s.starts++
	if s.start != nil {
		return s.start()
	}
	return nil
}
func (s *idleSandbox) Stop(string) error {
	s.stops++
	if s.stop != nil {
		return s.stop()
	}
	return nil
}
func (*idleSandbox) Command(_ Chat, _ string, _ []string, args ...string) (*exec.Cmd, error) {
	if slices.Contains(args, "sandbox-check") {
		return exec.Command("sh", "-c", `printf '%s' '{"ok":true}'`), nil
	}
	return exec.Command("sh", "-c", "exit 0"), nil
}

type idleRunner struct {
	quietRunner
	sb     *idleSandbox
	forgot int
	sent   agent.Chat
}

func (r *idleRunner) Forget(string) { r.forgot++ }
func (r *idleRunner) Send(c agent.Chat, _ []Msg, _ string, _ []Image) (string, error) {
	r.sent = c
	return c.Session, r.sb.Start(Chat{ID: c.ID}, Project{})
}

func idleApp(t *testing.T) (*App, *idleSandbox, *idleRunner, time.Time) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	now := time.Now()
	sb := &idleSandbox{}
	run := &idleRunner{sb: sb}
	a := &App{cfg: defaultConfig(), hub: &Hub{}, msgs: map[string][]Msg{},
		chats: map[string]*Chat{"c": {ID: "c", Agent: "claude", Sandbox: SandboxPodman,
			Status: StatusIdle, Session: "saved-session", Updated: now.Add(-time.Hour).UnixMilli()}},
		sandboxes: map[string]Sandbox{SandboxPodman: sb}, runners: map[string]Runner{"claude": run}}
	return a, sb, run, now
}

func TestIdleContainerUsesAgentTimeoutAndKeepsChat(t *testing.T) {
	a, sb, run, now := idleApp(t)
	// The existing agent setting is the only timeout; unread replies and plan
	// proposals can release resources without closing or changing the chat.
	c := a.chats["c"]
	c.Unseen, c.Proposal = true, &Proposal{Plan: true}
	c.Updated = now.UnixMilli()
	before := *c
	a.stopIdleSandboxes(now.Add(14 * time.Minute))
	if sb.stops != 0 {
		t.Fatal("stopped before the default agent timeout")
	}
	sb.stop = func() error {
		if run.forgot != 1 {
			t.Error("container stopped before the adapter forgot its exec client")
		}
		return nil
	}
	a.stopIdleSandboxes(now.Add(15 * time.Minute))
	a.stopIdleSandboxes(now.Add(30 * time.Minute))
	if sb.stops != 1 || run.forgot != 1 || !reflect.DeepEqual(*c, before) {
		t.Fatalf("idle shutdown changed the chat or repeated: stops=%d, forgot=%d, chat=%+v", sb.stops, run.forgot, c)
	}
}

func TestIdleContainerGuards(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(*App, time.Time) func()
	}{
		{"working", func(a *App, _ time.Time) func() { a.chats["c"].Status = StatusWorking; return nil }},
		{"blocked", func(a *App, _ time.Time) func() { a.chats["c"].Status = StatusBlocked; return nil }},
		{"approval", func(a *App, _ time.Time) func() { a.chats["c"].Asks = []Ask{{ID: "approval"}}; return nil }},
		{"finishing", func(a *App, _ time.Time) func() { a.finishing.Store("c", true); return nil }},
		{"queued setup", func(a *App, _ time.Time) func() {
			a.setups.Store("c", &worktreeSetup{done: make(chan struct{})})
			return nil
		}},
		{"recent turn", func(a *App, now time.Time) func() { a.chats["c"].Updated = now.UnixMilli(); return nil }},
		{"restart grace", func(a *App, now time.Time) func() { a.boot = now.UnixMilli(); return nil }},
		{"disabled", func(a *App, _ time.Time) func() { a.cfg.IdleMinutes = 0; return nil }},
		{"longer timeout", func(a *App, _ time.Time) func() { a.cfg.IdleMinutes = 120; return nil }},
		{"host", func(a *App, _ time.Time) func() { a.chats["c"].Sandbox = SandboxHost; return nil }},
		{"closed", func(a *App, _ time.Time) func() { a.chats["c"].Status = StatusClosed; return nil }},
		{"merging or sending", func(_ *App, _ time.Time) func() {
			l := repoLock("chat:c")
			l.Lock()
			return l.Unlock
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, sb, run, now := idleApp(t)
			if done := test.set(a, now); done != nil {
				defer done()
			}
			a.stopIdleSandboxes(now)
			if sb.stops != 0 || run.forgot != 0 {
				t.Fatal("stopped a protected container")
			}
		})
	}
}

func TestIdleContainerWaitsForSandboxWork(t *testing.T) {
	for _, work := range []string{"setup", "setup retry", "checks"} {
		t.Run(work, func(t *testing.T) {
			a, sb, _, now := idleApp(t)
			entered, release := make(chan struct{}), make(chan struct{})
			sb.start = func() error {
				if work == "setup retry" && sb.starts == 1 {
					return errors.New("fixture first setup failed")
				}
				close(entered)
				<-release
				return nil
			}
			c := *a.chats["c"]
			c.Worktree = t.TempDir()
			a.chats["c"].Worktree = c.Worktree
			a.projects = []Project{{Slug: "p", Repo: c.Worktree}}
			a.chats["c"].Project = "p"
			done := make(chan struct{})
			switch work {
			case "setup", "setup retry":
				a.startSetup("c", a.projects[0], c.Worktree)
				go func() { a.waitSetup("c"); close(done) }()
			case "checks":
				go func() { a.chatChecks(c, a.projects[0], c.Worktree, false); close(done) }()
			}
			<-entered
			a.stopIdleSandboxes(now.Add(time.Hour))
			stops := sb.stops
			close(release)
			<-done
			if stops != 0 {
				t.Fatal("stopped while sandbox work was running")
			}
			// Completion, rather than the old turn timestamp, starts the interval.
			a.stopIdleSandboxes(time.Now())
			if sb.stops != 0 {
				t.Fatal("stopped immediately after sandbox work finished")
			}
			sb.start = nil
			a.stopIdleSandboxes(time.Now().Add(16 * time.Minute))
			if sb.stops != 1 {
				t.Fatal("completed sandbox work kept the container awake forever")
			}
		})
	}
}

func TestIdleContainerSerializesResume(t *testing.T) {
	a, sb, run, now := idleApp(t)
	entered, release := make(chan struct{}), make(chan struct{})
	sb.stop = func() error { close(entered); <-release; return nil }
	stopped := make(chan struct{})
	go func() { a.stopIdleSandboxes(now); close(stopped) }()
	<-entered
	sent := make(chan error, 1)
	go func() { _, err := a.Send("c", Reply{Text: "continue"}); sent <- err }()
	select {
	case err := <-sent:
		close(release)
		<-stopped
		t.Fatalf("reply raced container shutdown: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	<-stopped
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if sb.starts != 1 || run.sent.Session != "saved-session" || a.chats["c"].Status != StatusWorking {
		t.Fatalf("reply did not resume the saved session: starts=%d, sent=%+v", sb.starts, run.sent)
	}
	// Another completed turn must be eligible for shutdown again.
	a.mu.Lock()
	a.chats["c"].Status = StatusInterrupted
	a.mu.Unlock()
	sb.stop = nil
	a.stopIdleSandboxes(time.Now().Add(16 * time.Minute))
	if sb.stops != 2 {
		t.Fatal("resumed container was never stopped again")
	}
}

func TestIdleContainerRetriesStopFailure(t *testing.T) {
	a, sb, _, now := idleApp(t)
	a.chats["c"].Status = StatusFailed
	sb.stop = func() error { return errors.New("fixture unavailable") }
	a.stopIdleSandboxes(now)
	sb.stop = nil
	a.stopIdleSandboxes(now.Add(time.Minute))
	if sb.stops != 2 {
		t.Fatal("a failed stop was never retried")
	}
}

func TestContainerStopRestartsExistingContainer(t *testing.T) {
	dir := t.TempDir()
	state, calls := filepath.Join(dir, "state"), filepath.Join(dir, "calls")
	t.Setenv("EXO_IDLE_TEST_STATE", state)
	t.Setenv("EXO_IDLE_TEST_CALLS", calls)
	t.Setenv("INVOCATION_ID", "") // start the fixture directly, not through systemd-run
	if err := os.WriteFile(state, []byte("true"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "podman-fixture")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$EXO_IDLE_TEST_CALLS"
case "$1" in
  stop) printf false > "$EXO_IDLE_TEST_STATE" ;;
  container) cat "$EXO_IDLE_TEST_STATE" ;;
  start) printf true > "$EXO_IDLE_TEST_STATE" ;;
  exec) test "$2 $3" = "--user 0" && test "$5" = sh && test "$6" = -c ;;
  *) exit 42 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	o := newOCI(bin)
	o.exoBin = dir // Already refreshed; this test exercises stop/start only.
	if err := o.Stop("c"); err != nil {
		t.Fatal(err)
	}
	if err := o.Start(Chat{ID: "c"}, Project{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	inspect := "container inspect --format {{.State.Running}} {{.State.ConmonPid}} exo-c\n"
	want := "stop --ignore -t 2 exo-c\n" + inspect + "start exo-c\n"
	if !strings.HasPrefix(string(data), want+"exec --user 0 exo-c sh -c ") || !strings.Contains(string(data), "commit-message \"$1\"") {
		t.Fatalf("rebuilt, replaced, or failed to refresh the idle container: %s", data)
	}
	data, _ = os.ReadFile(state)
	if strings.TrimSpace(string(data)) != "true" {
		t.Fatal("existing container did not restart")
	}
	if runtime.GOOS != "linux" {
		return
	}
	// Up, but its conmon died with an exo restart: stop and start it afresh.
	if err := os.WriteFile(state, []byte("true 2147483646"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(calls, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := o.Start(Chat{ID: "c"}, Project{}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(calls)
	if !strings.HasPrefix(string(data), inspect+"stop --ignore -t 2 exo-c\nstart exo-c\n") {
		t.Fatalf("orphaned container was not replaced: %s", data)
	}
}
