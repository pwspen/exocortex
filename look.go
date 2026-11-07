package main

// look lets an agent see the page it changed without the person's browser.
// exo runs the repo's preview command in the chat's worktree, with its own
// port and a throwaway EXO_HOME, and points a headless Chromium at it. Both run
// from exo's process, outside the agent's sandbox, which is what made Chrome
// crash when agents launched it themselves. The screenshot goes back to the
// agent and is saved with the chat's images, so the person sees it too.

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed look.mjs
var lookScript []byte

const (
	toolLook = "look"
	// previewIdle is how long a preview no look has used keeps running.
	previewIdle = 15 * time.Minute
	// previewBoot covers a cold build, like make on exo itself.
	previewBoot = 4 * time.Minute
	// previewProbe is how long one request to a starting preview may take, and
	// previewPoll the wait between them.
	previewProbe = 2 * time.Second
	previewPoll  = 300 * time.Millisecond
	// The browser's viewport when look isn't given one, and the largest it takes.
	lookWidth, lookHeight       = 1280, 800
	maxLookWidth, maxLookHeight = 3840, 2400
)

// lookTool is the tool's definition, taking at most steps steps.
func lookTool(steps int) map[string]any {
	return map[string]any{
		"name": toolLook,
		"description": "See a page: exo builds and serves your worktree with the repo's preview command, loads the path in headless Chromium, " +
			"runs the steps and returns a screenshot, console errors and failed requests. The preview restarts by itself when your files change. " +
			"Use this instead of the person's browser.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"dir"},
			"properties": map[string]any{
				"dir":       map[string]any{"type": "string", "description": "Your working directory, as an absolute path."},
				"path":      map[string]any{"type": "string", "description": "Path on the preview, like /#/settings. Defaults to /."},
				"url":       map[string]any{"type": "string", "description": "A loopback URL you started yourself, used instead of the preview."},
				"width":     map[string]any{"type": "integer", "description": fmt.Sprintf("Viewport width. Defaults to %d.", lookWidth)},
				"height":    map[string]any{"type": "integer", "description": fmt.Sprintf("Viewport height. Defaults to %d.", lookHeight)},
				"full_page": map[string]any{"type": "boolean", "description": "Capture the whole page, not just the viewport."},
				"steps": map[string]any{"type": "array", "maxItems": steps, "items": map[string]any{
					"type": "object", "required": []string{"action"},
					"properties": map[string]any{
						"action":   map[string]any{"type": "string", "enum": []string{"click", "fill", "press", "hover", "wait", "read"}, "description": "read returns the element's text."},
						"selector": map[string]any{"type": "string", "description": "A Playwright selector, like button:has-text(\"Save\")."},
						"text":     map[string]any{"type": "string", "description": "What fill types, or the key press sends."},
						"ms":       map[string]any{"type": "integer", "description": "For wait without a selector."},
					},
				}},
			},
		},
		"annotations": map[string]any{"readOnlyHint": true},
	}
}

type lookInput struct {
	Dir      string            `json:"dir"`
	Path     string            `json:"path"`
	URL      string            `json:"url"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	FullPage bool              `json:"full_page"`
	Steps    []json.RawMessage `json:"steps"`
}

type lookResult struct {
	PNG     string   `json:"png"`
	Title   string   `json:"title"`
	URL     string   `json:"url"`
	Console []string `json:"console"`
	Failed  []string `json:"failed"`
	Read    []string `json:"read"`
	Error   string   `json:"error"`
}

var screenshotRef = regexp.MustCompile(`\(exo screenshot ([0-9a-f]{16}\.png)\)`)

func mcpError(err error) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
}

func (a *App) look(args json.RawMessage) map[string]any {
	var in lookInput
	if err := json.Unmarshal(args, &in); err != nil {
		return mcpError(fmt.Errorf("invalid arguments: %w", err))
	}
	c, p, ok := a.chatAt(in.Dir)
	if !ok {
		return mcpError(errors.New("dir isn't an open chat's worktree; pass your working directory"))
	}
	target, err := a.lookTarget(c, p, in)
	if err != nil {
		return mcpError(err)
	}
	res, err := runLook(target, in, a.limits())
	if err != nil {
		return mcpError(err)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n%s\n", res.URL, res.Title)
	if res.Error != "" {
		fmt.Fprintf(&text, "\nStopped: %s\n", res.Error)
	}
	for _, s := range []struct {
		name  string
		lines []string
	}{{"Read", res.Read}, {"Console", res.Console}, {"Failed requests", res.Failed}} {
		if len(s.lines) > 0 {
			fmt.Fprintf(&text, "\n%s:\n%s\n", s.name, tail(strings.Join(s.lines, "\n"), outputTail))
		}
	}
	content := []any{}
	if res.PNG != "" {
		if name, err := saveImage(chatLogDir(p, c.ID), Image{Mime: "image/png", Data: res.PNG}); err == nil {
			fmt.Fprintf(&text, "\n(exo screenshot %s)", name)
		}
		content = append(content, map[string]any{"type": "image", "data": res.PNG, "mimeType": "image/png"})
	}
	content = append(content, map[string]any{"type": "text", "text": text.String()})
	return map[string]any{"content": content, "isError": res.PNG == ""}
}

// chatAt finds the open chat whose worktree holds dir.
func (a *App) chatAt(dir string) (Chat, Project, bool) {
	if !filepath.IsAbs(dir) {
		return Chat{}, Project{}, false
	}
	dir = filepath.Clean(dir)
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, c := range a.chats {
		if c.open() && c.Worktree != "" && (dir == c.Worktree || strings.HasPrefix(dir, c.Worktree+string(filepath.Separator))) {
			for _, p := range a.projects {
				if p.Slug == c.Project {
					return *c, p, true
				}
			}
		}
	}
	return Chat{}, Project{}, false
}

// lookTarget is the URL to load. An agent's own URL must be loopback and not
// exo itself, so steps can't click through the person's real chats.
func (a *App) lookTarget(c Chat, p Project, in lookInput) (string, error) {
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", errors.New("url must be http or https")
		}
		host := u.Hostname()
		if ip := net.ParseIP(host); host != "localhost" && !strings.HasSuffix(host, ".localhost") && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("url must be on this machine")
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
		}
		_, exoPort, _ := net.SplitHostPort(a.cfg.Listen)
		if port == exoPort || port == strconv.Itoa(a.cfg.OpenCodePort) {
			return "", errors.New("that's exo's own server; look at the preview instead")
		}
		return in.URL, nil
	}
	port, err := a.previews.ensure(c, p)
	if err != nil {
		return "", err
	}
	path := in.Path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil
}

// preview is one chat's running preview command.
type preview struct {
	port  int
	cmd   *exec.Cmd
	home  string
	state string // worktreeState when it started
	used  time.Time
	exit  chan struct{}
}

type previews struct {
	mu sync.Mutex
	m  map[string]*preview
}

// ensure returns the port of the chat's preview, starting it or restarting it
// if the worktree changed since it started.
func (ps *previews) ensure(c Chat, p Project) (int, error) {
	dir := filepath.Join(c.Worktree, p.Path)
	command := loadRepoConfig(dir).Preview
	if command == "" {
		return 0, errors.New(`this repo has no preview command. Add one to exo.json, like {"preview": "npm run dev -- --port $PORT"}, or pass a url you started`)
	}
	state := worktreeState(c.Worktree)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if v := ps.m[c.ID]; v != nil {
		select {
		case <-v.exit:
		default:
			if v.state == state {
				v.used = time.Now()
				return v.port, nil
			}
		}
		v.stop()
		delete(ps.m, c.ID)
	}
	v, err := startPreview(dir, command, state)
	if err != nil {
		return 0, err
	}
	if ps.m == nil {
		ps.m = map[string]*preview{}
	}
	ps.m[c.ID] = v
	return v.port, nil
}

func startPreview(dir, command, state string) (*preview, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	home, err := os.MkdirTemp("", "exo-preview-")
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(home, "preview.log")
	logf, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, logf, logf
	cmd.Env = append(toolEnv(dir), "PORT="+strconv.Itoa(port), "EXO_HOME="+filepath.Join(home, "exo"))
	// Its own process group, so stopping it also stops what the command started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(home)
		return nil, err
	}
	v := &preview{port: port, cmd: cmd, home: home, state: state, used: time.Now(), exit: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(v.exit) }()
	client := http.Client{Timeout: previewProbe}
	for deadline := time.Now().Add(previewBoot); time.Now().Before(deadline); {
		select {
		case <-v.exit:
			out, _ := os.ReadFile(logPath)
			_ = os.RemoveAll(home)
			return nil, fmt.Errorf("the preview command exited before serving:\n%s", tail(string(out), outputTail))
		case <-time.After(previewPoll):
		}
		if resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", port)); err == nil {
			_ = resp.Body.Close()
			return v, nil
		}
	}
	out, _ := os.ReadFile(logPath)
	v.stop()
	return nil, fmt.Errorf("the preview didn't answer on $PORT within %s:\n%s", previewBoot, tail(string(out), outputTail))
}

func (v *preview) stop() {
	_ = syscall.Kill(-v.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-v.exit:
	case <-time.After(stopGrace):
		_ = syscall.Kill(-v.cmd.Process.Pid, syscall.SIGKILL)
		<-v.exit
	}
	_ = os.RemoveAll(v.home)
}

// stop ends a chat's preview, when the chat ends.
func (ps *previews) stop(id string) {
	ps.mu.Lock()
	v := ps.m[id]
	delete(ps.m, id)
	ps.mu.Unlock()
	if v != nil {
		v.stop()
	}
}

// stopIdle ends previews no look has used for a while.
func (ps *previews) stopIdle(now time.Time) {
	ps.mu.Lock()
	var idle []*preview
	for id, v := range ps.m {
		if now.Sub(v.used) > previewIdle {
			idle = append(idle, v)
			delete(ps.m, id)
		}
	}
	ps.mu.Unlock()
	for _, v := range idle {
		v.stop()
	}
}

var browserMu sync.Mutex

func browsersDir() string { return filepath.Join(toolsDir(), "browsers") }

// ensureBrowser installs playwright-core with the JS tools, under the same age
// rule, and the headless Chromium that version pins.
func ensureBrowser() error {
	browserMu.Lock()
	defer browserMu.Unlock()
	if err := ensureTools(); err != nil {
		return err
	}
	dir := toolsDir()
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "playwright-core")); err != nil {
		cmd := exec.Command("npm", "install", "-D", "playwright-core")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("install playwright-core: %w: %s", err, tail(string(out), installTail))
		}
	}
	if shells, _ := filepath.Glob(filepath.Join(browsersDir(), "chromium_headless_shell-*")); len(shells) == 0 {
		cmd := exec.Command("node", filepath.Join(dir, "node_modules", "playwright-core", "cli.js"), "install", "--only-shell", "chromium")
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "PLAYWRIGHT_BROWSERS_PATH="+browsersDir())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("install headless Chromium: %w: %s", err, tail(string(out), installTail))
		}
	}
	script := filepath.Join(dir, "look.mjs")
	if b, err := os.ReadFile(script); err != nil || string(b) != string(lookScript) {
		return os.WriteFile(script, lookScript, 0o644)
	}
	return nil
}

// runLook drives the browser through look.mjs, which sits beside its
// node_modules so the import resolves.
func runLook(target string, in lookInput, lim Limits) (lookResult, error) {
	if len(in.Steps) > lim.LookSteps {
		return lookResult{}, fmt.Errorf("give at most %d steps", lim.LookSteps)
	}
	if err := ensureBrowser(); err != nil {
		return lookResult{}, err
	}
	if in.Width <= 0 {
		in.Width = lookWidth
	}
	if in.Height <= 0 {
		in.Height = lookHeight
	}
	job, _ := json.Marshal(map[string]any{"url": target, "width": min(in.Width, maxLookWidth), "height": min(in.Height, maxLookHeight),
		"fullPage": in.FullPage, "steps": in.Steps})
	cmd := exec.Command("node", filepath.Join(toolsDir(), "look.mjs"))
	cmd.Dir, cmd.Env = toolsDir(), append(os.Environ(), "PLAYWRIGHT_BROWSERS_PATH="+browsersDir())
	cmd.Stdin = strings.NewReader(string(job))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	timer := time.AfterFunc(time.Duration(lim.LookSeconds)*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, err := cmd.Output()
	var res lookResult
	if jerr := json.Unmarshal(out, &res); jerr != nil {
		if err == nil {
			err = jerr
		}
		return res, fmt.Errorf("the browser failed: %w: %s", err, tail(stderr.String(), msgTail))
	}
	if _, err := base64.StdEncoding.DecodeString(res.PNG); err != nil {
		res.PNG = ""
	}
	return res, nil
}
