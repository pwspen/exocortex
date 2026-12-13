package app

// A project's preview server is its web interface: the preview task in its
// mise.toml (see commands.go), which exo runs in the chat's sandbox on the
// chat's own port and publishes for the person on the tailnet. The agent's
// headless browser and the person's devices see the same server. See
// docs/preview.md.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"exocortex/internal/jsonfile"
)

const (
	toolPreview = "preview"
	// previewProbeEvery is how often exo asks the port whether anything
	// answers yet, and how long each attempt may take.
	previewProbeEvery = 300 * time.Millisecond
	// previewStopWait is how long a stop waits for the command to end on its
	// own before killing the client process.
	previewStopWait = 10 * time.Second
	// previewToolWait bounds how long the agent's tool waits for a start.
	previewToolWait = 2 * time.Minute
	// previewOutputTail is how much of the command's output a failure reports.
	previewOutputTail = 2000
)

// Preview is the state of a chat's preview server, shown in the chat header.
type Preview struct {
	// URL is where the person opens it: on the tailnet through Tailscale
	// Serve, else Home's loopback.
	URL string `json:"url,omitempty"`
	// Running is whether the preview command is running, and Up whether
	// something answers on the port yet.
	Running bool `json:"running"`
	Up      bool `json:"up"`
	// Error is why it stopped or failed to start. Warn is why the URL reaches
	// only Home's machine.
	Error string `json:"error,omitempty"`
	Warn  string `json:"warn,omitempty"`
	Since int64  `json:"since,omitempty"`
	// Ports are the URLs of the extra ports the project names, by variable.
	Ports map[string]string `json:"ports,omitempty"`
	// Address is the project's fixed tailnet URL and Shows the chat whose
	// preview it shows now. See preview_address.go.
	Address string `json:"address,omitempty"`
	Shows   string `json:"shows,omitempty"`
}

// previewRun is one running preview command.
type previewRun struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.Closer
	out   *limitedBuffer
	// chat holds the ports: PORT, which is probed, and the named extras.
	chat Chat
	// done closes when the command has ended; up when the port first answers.
	done, up chan struct{}
	// stopped is set by the stop that ended it, so the exit isn't an error.
	stopped atomic.Bool
	// served are the ports mapped on the tailnet.
	served []int
}

// previewEvent tells open pages a preview came up, so a device that wants
// tabs can open one. See events.md.
type previewEvent struct {
	Chat    string `json:"chat"`
	Project string `json:"project"`
	URL     string `json:"url"`
}

// previewServe and previewUnserve map a port on the tailnet; tests swap them.
var previewServe, previewUnserve = servePreview, unservePreview

// freePort asks the kernel for an unused loopback port.
func freePort() (int, error) {
	ports, err := freePorts(1)
	if err != nil {
		return 0, err
	}
	return ports[0], nil
}

// previewServeArgs is the tailscale command that exposes a loopback port on
// the tailnet as HTTPS port port, or withdraws that port. Each preview is a
// separate origin from exo and from the others, so a page served by an agent
// never shares exo's cookie. A chat's port maps to itself; a project's address
// maps to the shown chat's port.
func previewServeArgs(port, target int, on bool) []string {
	https := fmt.Sprintf("--https=%d", port)
	if !on {
		return []string{"serve", https, "off"}
	}
	return []string{"serve", "--bg", https, fmt.Sprintf("http://127.0.0.1:%d", target)}
}

// previewURL is what the person opens. With a public host and Serve it is the
// tailnet URL; otherwise Home's loopback, and why that is all there is.
func previewURL(publicHost string, port int, serveErr error) (url, warn string) {
	switch {
	case publicHost == "":
		warn = "Reachable only on Home's machine: no public host is set under Settings → Remote access."
	case serveErr != nil:
		warn = "Reachable only on Home's machine: " + serveErr.Error()
	default:
		return fmt.Sprintf("https://%s:%d/", publicHost, port), ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d/", port), warn
}

func previewPortsPath() string { return filepath.Join(exoHome(), "preview-ports.json") }

var previewPortsMu sync.Mutex

// rememberPreviewPort records which ports exo has mapped, so a restart can
// withdraw mappings whose servers died with the last exo.
func rememberPreviewPort(port int, on bool) error {
	previewPortsMu.Lock()
	defer previewPortsMu.Unlock()
	var ports []int
	_ = jsonfile.Read(previewPortsPath(), &ports)
	i := slices.Index(ports, port)
	if on && i < 0 {
		ports = append(ports, port)
	} else if !on && i >= 0 {
		ports = slices.Delete(ports, i, i+1)
	}
	return jsonfile.Write(previewPortsPath(), ports)
}

func servePreview(port, target int) error {
	out, err := tailscaleCmd(previewServeArgs(port, target, true)...).CombinedOutput()
	if err != nil {
		return serveFailure(strconv.Itoa(port), out, os.Getenv("USER"))
	}
	return rememberPreviewPort(port, true)
}

func unservePreview(port int) {
	if out, err := tailscaleCmd(previewServeArgs(port, 0, false)...).CombinedOutput(); err != nil {
		log.Printf("tailscale serve --https=%d off: %s", port, strings.TrimSpace(string(out)))
	}
	_ = rememberPreviewPort(port, false)
}

// clearPreviewServes withdraws the mappings of previews that died with the
// last exo, before ensureServe reads what is served.
func clearPreviewServes() {
	var ports []int
	if err := jsonfile.Read(previewPortsPath(), &ports); err != nil {
		return
	}
	for _, p := range ports {
		previewUnserve(p)
	}
}

// previewDir is the folder the chat's preview task runs in, once the
// worktree's mise config defines one. See commands.go.
func (a *App) previewDir(c Chat, p Project) (string, error) {
	dir := filepath.Join(c.Worktree, p.Path)
	set := projectCommands(dir, projectRoot(dir, p))
	if len(set.Files) == 0 {
		return "", errors.New("the project has no mise.toml; add one with a preview task that serves on $HOST:$PORT (see docs/commands.md)")
	}
	if !set.has(commandPreview) {
		return "", fmt.Errorf("%s has no preview task; add one that serves on $HOST:$PORT (see docs/commands.md)", set.Files[0])
	}
	return dir, nil
}

// setPreview changes the chat's preview state and tells open pages.
func (a *App) setPreview(id string, f func(*Preview)) {
	a.mu.Lock()
	c, ok := a.chats[id]
	if ok {
		pv := Preview{}
		if c.Preview != nil {
			pv = *c.Preview
		}
		f(&pv)
		c.Preview = &pv
	}
	a.mu.Unlock()
	if ok {
		a.publish(id)
	}
}

func (a *App) previewOf(id string) Preview {
	c, ok := a.chat(id)
	if !ok || c.Preview == nil {
		return Preview{}
	}
	return *c.Preview
}

// StartPreview runs the chat's preview command, ending a running one first,
// and returns at once; the state follows through chat events.
func (a *App) StartPreview(id string) (Preview, error) {
	c, ok := a.chat(id)
	if !ok || !c.open() {
		return Preview{}, errors.New("the chat has ended")
	}
	p, ok := a.project(c.Project)
	if !ok {
		return Preview{}, errors.New("no such project")
	}
	dir, err := a.previewDir(c, p)
	if err != nil {
		return Preview{}, err
	}
	c, err = a.chatPorts(id, p)
	if err != nil {
		return Preview{}, err
	}
	a.stopPreview(id)
	run := &previewRun{out: &limitedBuffer{}, chat: c, done: make(chan struct{}), up: make(chan struct{})}
	a.previews.Store(id, run)
	a.setPreview(id, func(pv *Preview) { *pv = Preview{Running: true, Since: nowMs()} })
	go a.runPreview(id, c, p, dir, run)
	return a.previewOf(id), nil
}

// runPreview starts the command once the worktree is set up, waits for the
// port to answer, exposes it, and records how the command ended.
func (a *App) runPreview(id string, c Chat, p Project, dir string, run *previewRun) {
	defer close(run.done)
	release := a.useSandbox(id)
	fail := func(msg string) {
		release()
		a.previews.CompareAndDelete(id, run)
		a.setPreview(id, func(pv *Preview) { pv.Running, pv.Up, pv.Error = false, false, msg })
	}
	if err := a.waitSetup(id); err != "" {
		fail("Setting up the worktree failed: " + tail(err, previewOutputTail))
		return
	}
	if run.stopped.Load() {
		fail("Stopped.")
		return
	}
	sb := a.sandbox(c)
	if err := sb.Start(c, p); err != nil {
		fail(err.Error())
		return
	}
	// A container's published port reaches its own address, not its
	// loopback, so inside one the server must listen on every interface.
	host := "127.0.0.1"
	if sb.Contained() {
		host = "0.0.0.0"
	}
	env := append([]string{fmt.Sprintf("PORT=%d", c.Port), "HOST=" + host}, c.portEnv()...)
	cmd, err := a.startCommand(c, dir, env, commandPreview)
	if err != nil {
		fail(err.Error())
		return
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fail(err.Error())
		return
	}
	cmd.Stdout, cmd.Stderr = run.out, run.out
	run.mu.Lock()
	if err := cmd.Start(); err != nil {
		run.mu.Unlock()
		fail(err.Error())
		return
	}
	run.cmd, run.stdin = cmd, stdin
	stopped := run.stopped.Load()
	run.mu.Unlock()
	release()
	if stopped {
		_ = stdin.Close()
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	tick := time.NewTicker(previewProbeEvery)
	defer tick.Stop()
	for up := false; !up; {
		select {
		case err := <-exited:
			a.previewExited(id, run, err)
			return
		case <-tick.C:
			up = probePreview(c.Port)
		}
	}
	url, warn, extra := a.exposePreview(run)
	// A preview that reached the tailnet takes the project's address.
	var address, shows string
	if len(run.served) > 0 {
		var err error
		if address, err = a.showPreview(id, c); err != nil {
			log.Printf("preview %s: %v", id, err)
		} else {
			shows = id
		}
	}
	a.setPreview(id, func(pv *Preview) {
		pv.Up, pv.URL, pv.Warn, pv.Ports, pv.Address, pv.Shows = true, url, warn, extra, address, shows
	})
	close(run.up)
	if b, err := json.Marshal(map[string]any{"preview": previewEvent{Chat: id, Project: c.Project, URL: url}}); err == nil {
		a.hub.send(b)
	}
	a.previewExited(id, run, <-exited)
}

// probePreview asks the port for a page and reports whether anything
// answered. A published container port accepts the connection itself, so a
// bare dial can't tell whether the server inside listens yet.
func probePreview(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), previewProbeEvery)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "GET / HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n"); err != nil {
		return false
	}
	n, _ := conn.Read(make([]byte, 1))
	return n > 0
}

// exposePreview maps the chat's ports on the tailnet when exo has a public
// host: the page's URL, why it may reach only Home, and the extras by name.
func (a *App) exposePreview(run *previewRun) (url, warn string, extra map[string]string) {
	host := a.publicHost()
	var err error
	if host != "" {
		for _, port := range run.chat.ports() {
			if err = previewServe(port, port); err != nil {
				break
			}
			run.served = append(run.served, port)
		}
	}
	url, warn = previewURL(host, run.chat.Port, err)
	for _, name := range run.chat.portNames() {
		if extra == nil {
			extra = map[string]string{}
		}
		extra[name], _ = previewURL(host, run.chat.Ports[name], err)
	}
	return url, warn, extra
}

// previewExited records how the command ended and withdraws its mappings.
func (a *App) previewExited(id string, run *previewRun, err error) {
	for _, port := range run.served {
		previewUnserve(port)
	}
	a.unshowPreview(id, run.chat)
	u := a.sandboxUse(id)
	u.mu.Lock()
	idled := u.stopped
	u.mu.Unlock()
	msg := "Stopped."
	switch {
	case run.stopped.Load():
	case idled:
		msg = "Stopped with the idle sandbox. Start it again to look."
	default:
		msg = "The preview command exited"
		if err != nil {
			msg += ": " + err.Error()
		}
		if out := strings.TrimSpace(tail(run.out.String(), previewOutputTail)); out != "" {
			msg += "\n" + out
		}
	}
	a.previews.CompareAndDelete(id, run)
	a.setPreview(id, func(pv *Preview) { *pv = Preview{Error: msg, Since: pv.Since} })
}

// stopPreview ends the chat's preview command, if any, and waits for it.
// Closing the supervisor's stdin is what reaches a process in a container;
// killing the podman exec client would leave it running.
func (a *App) stopPreview(id string) {
	v, ok := a.previews.Load(id)
	if !ok {
		return
	}
	run := v.(*previewRun)
	run.stopped.Store(true)
	run.mu.Lock()
	if run.stdin != nil {
		_ = run.stdin.Close()
	}
	run.mu.Unlock()
	select {
	case <-run.done:
		return
	case <-time.After(previewStopWait):
	}
	run.mu.Lock()
	if run.cmd != nil && run.cmd.Process != nil {
		_ = run.cmd.Process.Kill()
	}
	run.mu.Unlock()
	select {
	case <-run.done:
	case <-time.After(previewStopWait):
		log.Printf("preview %s: the command didn't stop", id)
	}
}

// awaitPreview waits until the preview answers, ends or the tool's patience
// runs out, and returns its state then.
func (a *App) awaitPreview(id string) Preview {
	if v, ok := a.previews.Load(id); ok {
		run := v.(*previewRun)
		select {
		case <-run.up:
		case <-run.done:
		case <-time.After(previewToolWait):
		}
	}
	return a.previewOf(id)
}

var previewTools = []gatewayTool{{
	Name: toolPreview,
	Description: "Start, restart, stop or report the project's preview server: the preview task in its mise.toml, which exo " +
		"runs in this chat's sandbox on the chat's own port and publishes for the person. It must listen on $HOST:$PORT; " +
		"extra ports the project names in exo.json under \"ports\" are set by those variables and published the same way. " +
		"The result gives the URL for your Playwright browser and the URL the person opens on any of their devices, " +
		"and the project's fixed address, which shows the preview that last came up; \"show\" points it at this chat's. " +
		"Restart it after a change the server can't reload itself, and tell the person when a page is worth their look.",
	Schema: object([]string{"action"}, map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{"start", "restart", "stop", "status", "show"}},
	}),
	Policy: PolicyAllow, Policies: []string{PolicyAllow, PolicyHidden},
	Run: runPreviewTool,
}}

func runPreviewTool(a *App, chat string, args json.RawMessage) (string, error) {
	var in struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	c, ok := a.chat(chat)
	if !ok {
		return "", errors.New("no such chat")
	}
	switch in.Action {
	case "stop":
		a.stopPreview(chat)
		return "Stopped.", nil
	case "status":
		return previewReport(c, a.previewOf(chat)), nil
	case "show":
		pv, err := a.ShowPreview(chat)
		if err != nil {
			return "", err
		}
		return previewReport(c, pv), nil
	case "start", "restart":
		if _, err := a.StartPreview(chat); err != nil {
			return "", err
		}
		c, _ = a.chat(chat)
		return previewReport(c, a.awaitPreview(chat)), nil
	}
	return "", fmt.Errorf("unknown action %q", in.Action)
}

// previewReport is what the agent hears about the preview.
func previewReport(c Chat, pv Preview) string {
	switch {
	case pv.Up:
		s := fmt.Sprintf("Up. Your browser reaches it at http://127.0.0.1:%d/. The person opens %s", c.Port, pv.URL)
		if pv.Warn != "" {
			s += " (" + strings.TrimSuffix(pv.Warn, ".") + ")"
		}
		s += "."
		for _, name := range c.portNames() {
			s += fmt.Sprintf(" %s is %d here and %s for the person.", name, c.Ports[name], pv.Ports[name])
		}
		switch {
		case pv.Address == "":
		case pv.Shows == c.ID:
			s += fmt.Sprintf(" The project's address %s shows this chat.", pv.Address)
		default:
			s += fmt.Sprintf(" The project's address %s shows chat %s; the show action points it here.", pv.Address, pv.Shows)
		}
		return s
	case pv.Running:
		return fmt.Sprintf("Starting: nothing answers on port %d yet. Check that the command listens on $HOST:$PORT.", c.Port)
	case pv.Error != "":
		return "Not running. " + pv.Error
	}
	return "Not running."
}
