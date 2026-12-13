package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"exocortex/internal/jsonfile"
)

func TestPreviewServeArgs(t *testing.T) {
	if got := strings.Join(previewServeArgs(8443, 8443, true), " "); got != "serve --bg --https=8443 http://127.0.0.1:8443" {
		t.Errorf("on: %q", got)
	}
	if got := strings.Join(previewServeArgs(7801, 8443, true), " "); got != "serve --bg --https=7801 http://127.0.0.1:8443" {
		t.Errorf("a project's address maps to the shown chat's port: %q", got)
	}
	if got := strings.Join(previewServeArgs(8443, 0, false), " "); got != "serve --https=8443 off" {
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

// fakeMise puts a stand-in mise first on PATH: `mise run <name>` runs the
// shorthand task line from ./mise.toml, which is all these tests' tasks are.
func fakeMise(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = run ] || { echo \"fake mise: $*\" >&2; exit 2; }\n" +
		"line=$(sed -n \"s/^$2 = '\\(.*\\)'$/\\1/p\" mise.toml)\n" +
		"[ -n \"$line\" ] || { echo \"no task $2\" >&2; exit 2; }\nexec sh -c \"$line\"\n"
	if err := os.WriteFile(filepath.Join(dir, "mise"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// writeMise gives the folder a mise.toml whose preview task is body.
func writeMise(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tasks]\npreview = '"+body+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// previewApp is an App whose chat runs on this machine, with a worktree whose
// preview task writes its pid and then sleeps, standing in for a server
// that exo must stop.
func previewApp(t *testing.T) (*App, string, string) {
	t.Helper()
	t.Setenv("EXO_TEST_CLI", "1")
	t.Setenv("EXO_HOME", t.TempDir())
	fakeMise(t)
	wt := t.TempDir()
	pidfile := filepath.Join(wt, "pid")
	writeMise(t, wt, "echo $$ > "+pidfile+"; echo $DATA_PORT > "+pidfile+".data; exec sleep 60")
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
	// The project names an extra port, which the chat has reserved.
	if err := os.WriteFile(filepath.Join(a.projects[0].Repo, "exo.json"), []byte(`{"ports": ["DATA_PORT"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	a.chats[id].Ports = map[string]int{"DATA_PORT": data}
	var mu sync.Mutex
	var served []string
	var unserved []int
	previewServe = func(port, target int) error {
		mu.Lock()
		defer mu.Unlock()
		served = append(served, fmt.Sprintf("%d>%d", port, target))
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
	waitFor(t, "the command to start", func() bool { _, err := os.Stat(pidfile + ".data"); return err == nil })
	if raw, _ := os.ReadFile(pidfile + ".data"); strings.TrimSpace(string(raw)) != strconv.Itoa(data) {
		t.Errorf("the task gets the extra port by name: %q", raw)
	}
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
	wantData := fmt.Sprintf("https://home.tail.ts.net:%d/", data)
	if pv.URL != want || pv.Warn != "" || pv.Ports["DATA_PORT"] != wantData {
		t.Errorf("the person gets the tailnet URLs: %+v", pv)
	}
	// The project's address, picked and saved on first use, shows this chat.
	stable := a.projects[0].PreviewPort
	if stable < projectPortFirst {
		t.Fatalf("the project gets an address port: %d", stable)
	}
	var saved []Project
	if err := jsonfile.Read(filepath.Join(exoHome(), "projects.json"), &saved); err != nil || len(saved) != 1 || saved[0].PreviewPort != stable {
		t.Errorf("the address port is saved with the project: %v %v", saved, err)
	}
	wantAddress := fmt.Sprintf("https://home.tail.ts.net:%d/", stable)
	if pv.Address != wantAddress || pv.Shows != id {
		t.Errorf("the chat knows the address shows it: %+v", pv)
	}
	mu.Lock()
	if fmt.Sprint(served) != fmt.Sprintf("[%d>%d %d>%d %d>%d]", c.Port, c.Port, data, data, stable, c.Port) {
		t.Errorf("each port is mapped once and the address points at PORT: %v", served)
	}
	mu.Unlock()
	if got := previewReport(c, pv); !strings.Contains(got, "127.0.0.1:"+strconv.Itoa(c.Port)) || !strings.Contains(got, want) ||
		!strings.Contains(got, fmt.Sprintf("DATA_PORT is %d here and %s", data, wantData)) ||
		!strings.HasSuffix(got, "address "+wantAddress+" shows this chat.") {
		t.Errorf("the agent hears every URL: %q", got)
	}

	// A second chat's preview takes the address; when it stops, the address
	// comes back to the first.
	wt2 := t.TempDir()
	writeMise(t, wt2, "exec sleep 60")
	a.chats["c2"] = &Chat{ID: "c2", Project: "p", Worktree: wt2, Status: StatusIdle}
	t.Cleanup(func() { a.stopPreview("c2") })
	if _, err := a.StartPreview("c2"); err != nil {
		t.Fatal(err)
	}
	c2, _ := a.chat("c2")
	l2, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(c2.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	go func() {
		for {
			conn, err := l2.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.0 200 OK\r\n\r\nhi"))
			conn.Close()
		}
	}()
	waitFor(t, "the address to move", func() bool { return a.previewOf("c2").Shows == "c2" && a.previewOf(id).Shows == "c2" })
	if pv := a.previewOf(id); pv.Address != wantAddress || pv.Shows != "c2" {
		t.Errorf("the first chat hears which chat the address shows: %+v", pv)
	}
	if got := previewReport(c, a.previewOf(id)); !strings.Contains(got, "shows chat c2; the show action points it here") {
		t.Errorf("so does its agent: %q", got)
	}
	if _, err := a.ShowPreview(id); err != nil || a.previewOf("c2").Shows != id {
		t.Errorf("show points the address back: %v %+v", err, a.previewOf("c2"))
	}
	if _, err := a.ShowPreview("c2"); err != nil {
		t.Fatal(err)
	}
	a.stopPreview("c2")
	if pv := a.previewOf(id); pv.Shows != id {
		t.Errorf("the address falls back to the remaining live preview: %+v", pv)
	}
	mu.Lock()
	if slices.Contains(unserved, stable) {
		t.Errorf("the address stays mapped while a preview of the project is up: %v", unserved)
	}
	mu.Unlock()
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
	if got := unserved[len(unserved)-3:]; fmt.Sprint(got) != fmt.Sprint([]int{c.Port, data, stable}) {
		t.Errorf("the mappings and the address are withdrawn with the last preview: %v", unserved)
	}
	mu.Unlock()
	if _, ok := a.shown.Load("p"); ok {
		t.Error("the project shows nothing")
	}
	if _, ok := a.previews.Load(id); ok {
		t.Error("a stopped preview is forgotten")
	}
}

func TestPreviewReportsAFailedCommand(t *testing.T) {
	a, id, _ := previewApp(t)
	wt, _ := a.chat(id)
	writeMise(t, wt.Worktree, "echo no such server >&2; exit 3")
	if _, err := a.StartPreview(id); err != nil {
		t.Fatal(err)
	}
	pv := a.awaitPreview(id)
	if pv.Running || !strings.Contains(pv.Error, "exit status 3") || !strings.Contains(pv.Error, "no such server") {
		t.Errorf("the exit and its output are reported: %+v", pv)
	}
	if got := previewReport(wt, pv); !strings.HasPrefix(got, "Not running. The preview command exited") {
		t.Errorf("report: %q", got)
	}
}

func TestPreviewNeedsATask(t *testing.T) {
	a, id, _ := previewApp(t)
	wt, _ := a.chat(id)
	if err := os.WriteFile(filepath.Join(wt.Worktree, "mise.toml"), []byte("[tasks]\nbuild = 'make'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartPreview(id); err == nil || !strings.Contains(err.Error(), "no preview task") {
		t.Errorf("a mise.toml without a preview task says so: %v", err)
	}
	if err := os.Remove(filepath.Join(wt.Worktree, "mise.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartPreview(id); err == nil || !strings.Contains(err.Error(), "no mise.toml") {
		t.Errorf("a repo without a mise.toml says so: %v", err)
	}
	p := a.projects[0]
	a.chats[id].Sandbox, a.chats[id].Agent = SandboxPodman, "claude"
	if _, err := a.chatPorts(id, p); err == nil || !strings.Contains(err.Error(), "new chat") {
		t.Errorf("an old container can't gain a port: %v", err)
	}
	// A name added to exo.json after the container was made can't be reserved
	// either; on Home's machine it is, on first use.
	if err := os.WriteFile(filepath.Join(p.Repo, "exo.json"), []byte(`{"ports": ["DATA_PORT"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.chats[id].Port = 4000
	if _, err := a.chatPorts(id, p); err == nil || !strings.Contains(err.Error(), "DATA_PORT") {
		t.Errorf("an old container can't gain a named port: %v", err)
	}
	a.chats[id].Sandbox = ""
	c, err := a.chatPorts(id, p)
	if err != nil || c.Ports["DATA_PORT"] == 0 || c.Port != 4000 {
		t.Errorf("on Home the name is reserved on first use: %+v %v", c, err)
	}
	if err := os.WriteFile(filepath.Join(p.Repo, "exo.json"), []byte(`{"ports": ["port"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.chatPorts(id, p); err == nil || !strings.Contains(err.Error(), `"port"`) {
		t.Errorf("a bad name is refused when the preview starts: %v", err)
	}
}

func TestCommandEndsItsGroupWhenStdinCloses(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	fakeMise(t)
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "pid")
	writeMise(t, dir, "echo $$ > "+pidfile+"; exec sleep 60")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "command", "preview")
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

func TestCommandPassesTheExitStatus(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	fakeMise(t)
	dir := t.TempDir()
	writeMise(t, dir, "exit 4")
	cmd := exec.Command(self, "command", "preview")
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
