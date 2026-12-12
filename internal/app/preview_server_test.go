package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestPreviewServeArgs(t *testing.T) {
	if got := strings.Join(previewServeArgs(8443, true), " "); got != "serve --bg --https=8443 http://127.0.0.1:8443" {
		t.Errorf("on: %q", got)
	}
	if got := strings.Join(previewServeArgs(8443, false), " "); got != "serve --https=8443 off" {
		t.Errorf("off: %q", got)
	}
}

func TestPreviewURL(t *testing.T) {
	if url, warn := previewURL("home.tail.ts.net", 4000, nil); url != "https://home.tail.ts.net:4000/" || warn != "" {
		t.Errorf("tailnet: %q %q", url, warn)
	}
	if url, warn := previewURL("", 4000, nil); url != "http://127.0.0.1:4000/" || !strings.Contains(warn, "no public host") {
		t.Errorf("no host: %q %q", url, warn)
	}
	if url, warn := previewURL("home", 4000, fmt.Errorf("serve denied")); url != "http://127.0.0.1:4000/" || !strings.Contains(warn, "serve denied") {
		t.Errorf("serve failed: %q %q", url, warn)
	}
}

func TestRememberPreviewPort(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	var off []int
	var mu sync.Mutex
	previewUnserve = func(port int) {
		mu.Lock()
		off = append(off, port)
		mu.Unlock()
		_ = rememberPreviewPort(port, false)
	}
	defer func() { previewUnserve = unservePreview }()
	for _, p := range []int{4001, 4002, 4001} {
		if err := rememberPreviewPort(p, true); err != nil {
			t.Fatal(err)
		}
	}
	clearPreviewServes()
	if fmt.Sprint(off) != "[4001 4002]" {
		t.Errorf("a restart withdraws each remembered port once: %v", off)
	}
	clearPreviewServes()
	if len(off) != 2 {
		t.Errorf("withdrawn ports are forgotten: %v", off)
	}
}

// fakeJust puts a stand-in just first on PATH: it runs the first body line of
// the named recipe from ./justfile, which is all these tests' recipes have.
func fakeJust(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nline=$(awk -v r=\"$1\" '$0 ~ \"^\"r\":\" {getline; sub(/^[ \\t]+/, \"\"); print; exit}' justfile)\n" +
		"[ -n \"$line\" ] || { echo \"no recipe $1\" >&2; exit 2; }\nexec sh -c \"$line\"\n"
	if err := os.WriteFile(filepath.Join(dir, "just"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// writeJustfile gives the folder a justfile whose preview recipe is body.
func writeJustfile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "justfile"), []byte("preview:\n    "+body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// previewApp is an App whose chat runs on this machine, with a worktree whose
// preview recipe writes its pid and then sleeps, standing in for a server
// that exo must stop.
func previewApp(t *testing.T) (*App, string, string) {
	t.Helper()
	t.Setenv("EXO_TEST_CLI", "1")
	t.Setenv("EXO_HOME", t.TempDir())
	fakeJust(t)
	wt := t.TempDir()
	pidfile := filepath.Join(wt, "pid")
	writeJustfile(t, wt, "echo $$ > "+pidfile+"; exec sleep 60")
	c := &Chat{ID: "c1", Project: "p", Worktree: wt, Status: StatusIdle}
	a := &App{cfg: Config{Listen: "127.0.0.1:7777"}, projects: []Project{{Slug: "p", Repo: t.TempDir()}},
		chats: map[string]*Chat{c.ID: c}, sandboxes: newSandboxes(), hub: &Hub{}}
	t.Cleanup(func() { a.stopPreview(c.ID) })
	return a, c.ID, pidfile
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting for " + what)
}

func TestPreviewLifecycle(t *testing.T) {
	a, id, pidfile := previewApp(t)
	a.cfg.PublicHost = "home.tail.ts.net"
	var mu sync.Mutex
	var served, unserved []int
	previewServe = func(port int) error {
		mu.Lock()
		defer mu.Unlock()
		served = append(served, port)
		return nil
	}
	previewUnserve = func(port int) {
		mu.Lock()
		defer mu.Unlock()
		unserved = append(unserved, port)
	}
	defer func() { previewServe, previewUnserve = servePreview, unservePreview }()

	sub := a.hub.add()
	pv, err := a.StartPreview(id)
	if err != nil {
		t.Fatal(err)
	}
	if !pv.Running || pv.Up {
		t.Fatalf("a started preview runs before it answers: %+v", pv)
	}
	c, _ := a.chat(id)
	if c.Port == 0 {
		t.Fatal("a chat made before ports gets one on first use")
	}
	waitFor(t, "the command to start", func() bool { _, err := os.Stat(pidfile); return err == nil })
	if a.previewOf(id).Up {
		t.Fatal("nothing listens yet, so the preview isn't up")
	}

	// Something answers on the port: the preview is up and mapped on the tailnet.
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(c.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.0 200 OK\r\n\r\nhi"))
			conn.Close()
		}
	}()
	waitFor(t, "the preview to come up", func() bool { return a.previewOf(id).Up })
	pv = a.previewOf(id)
	want := fmt.Sprintf("https://home.tail.ts.net:%d/", c.Port)
	if pv.URL != want || pv.Warn != "" {
		t.Errorf("the person gets the tailnet URL: %+v", pv)
	}
	mu.Lock()
	if fmt.Sprint(served) != fmt.Sprint([]int{c.Port}) {
		t.Errorf("the port is mapped once: %v", served)
	}
	mu.Unlock()
	if got := previewReport(c.Port, pv); !strings.Contains(got, "127.0.0.1:"+strconv.Itoa(c.Port)) || !strings.Contains(got, want) {
		t.Errorf("the agent hears both URLs: %q", got)
	}
	waitFor(t, "the preview event", func() bool {
		for {
			select {
			case b := <-sub.ch:
				if strings.Contains(string(b), `"preview":{`) && strings.Contains(string(b), want) {
					return true
				}
			default:
				return false
			}
		}
	})

	// Stopping ends the server inside, not just exo's client, and unmaps the port.
	raw, _ := os.ReadFile(pidfile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	a.stopPreview(id)
	pv = a.previewOf(id)
	if pv.Running || pv.Up || pv.URL != "" || pv.Error != "Stopped." {
		t.Errorf("after stop: %+v", pv)
	}
	waitFor(t, "the server to be gone", func() bool { return syscall.Kill(pid, 0) != nil })
	mu.Lock()
	if fmt.Sprint(unserved) != fmt.Sprint([]int{c.Port}) {
		t.Errorf("the mapping is withdrawn: %v", unserved)
	}
	mu.Unlock()
	if _, ok := a.previews.Load(id); ok {
		t.Error("a stopped preview is forgotten")
	}
}

func TestPreviewReportsAFailedCommand(t *testing.T) {
	a, id, _ := previewApp(t)
	wt, _ := a.chat(id)
	writeJustfile(t, wt.Worktree, "echo no such server >&2; exit 3")
	if _, err := a.StartPreview(id); err != nil {
		t.Fatal(err)
	}
	pv := a.awaitPreview(id)
	if pv.Running || !strings.Contains(pv.Error, "exit status 3") || !strings.Contains(pv.Error, "no such server") {
		t.Errorf("the exit and its output are reported: %+v", pv)
	}
	if got := previewReport(wt.Port, pv); !strings.HasPrefix(got, "Not running. The preview command exited") {
		t.Errorf("report: %q", got)
	}
}

func TestPreviewNeedsARecipe(t *testing.T) {
	a, id, _ := previewApp(t)
	wt, _ := a.chat(id)
	if err := os.WriteFile(filepath.Join(wt.Worktree, "justfile"), []byte("build:\n    make\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartPreview(id); err == nil || !strings.Contains(err.Error(), "no preview recipe") {
		t.Errorf("a justfile without a preview recipe says so: %v", err)
	}
	if err := os.Remove(filepath.Join(wt.Worktree, "justfile")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartPreview(id); err == nil || !strings.Contains(err.Error(), "no justfile") {
		t.Errorf("a repo without a justfile says so: %v", err)
	}
	a.chats[id].Sandbox, a.chats[id].Agent = SandboxPodman, "claude"
	if _, err := a.chatPort(id); err == nil || !strings.Contains(err.Error(), "new chat") {
		t.Errorf("an old container can't gain a port: %v", err)
	}
}

func TestRecipeEndsItsGroupWhenStdinCloses(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	fakeJust(t)
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "pid")
	writeJustfile(t, dir, "echo $$ > "+pidfile+"; exec sleep 60")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "recipe", "preview")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "EXO_TEST_CLI=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the command to start", func() bool { _, err := os.Stat(pidfile); return err == nil })
	raw, _ := os.ReadFile(pidfile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("a stopped run exits clean: %v", err)
	}
	waitFor(t, "the sleep to be gone", func() bool { return syscall.Kill(pid, 0) != nil })
}

func TestRecipePassesTheExitStatus(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	fakeJust(t)
	dir := t.TempDir()
	writeJustfile(t, dir, "exit 4")
	cmd := exec.Command(self, "recipe", "preview")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "EXO_TEST_CLI=1")
	// exo holds the supervisor's stdin open while the command may run.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 4 {
		t.Errorf("exit status: %v", err)
	}
}
