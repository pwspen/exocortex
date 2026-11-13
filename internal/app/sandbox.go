package app

// Sandboxes are where a chat's agent runs, along with what exo runs for it:
// worktree setup, checks and the look preview. Like flows, a sandbox is chosen
// in settings from a catalog, and each entry names the adapter that runs it.
// The host sandbox is no sandbox: the agent runs as you, with your files and
// keys, as exo always did. The container one gives each chat a container that
// sees its worktree and the repo's git objects and nothing else of the machine.
// An OS sandbox, like macOS's sandbox-exec or Linux's bubblewrap, would be a
// third adapter. A chat keeps the sandbox it started in.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"exocortex/agent"
)

const (
	SandboxHost   = "host"
	SandboxPodman = "podman"

	// claudeTokenSecret signs Claude Code in where your own sign-in can't reach.
	claudeTokenSecret = "claude_oauth_token"
)

// SandboxInfo is a catalog entry, for the settings page.
type SandboxInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

var sandboxCatalog = []SandboxInfo{
	{SandboxHost, "On this machine, as you",
		"No isolation. Agents can read anything your account can, including exo's keys, and reach its API."},
	{SandboxPodman, "A Podman container per chat",
		"Each chat runs in its own container with only its worktree and the repo's git objects. " +
			"Your files, keys and exo's API stay out of reach. Claude Code, Codex and pi chats."},
}

// Sandbox is one way to run a chat's commands. Paths inside are the same as on
// this machine, so worktrees, transcripts and error messages need no mapping.
type Sandbox interface {
	// Start gets the chat's sandbox ready. The first time can take minutes.
	Start(c Chat, p Project) error
	// Stop releases running processes but keeps the container and saved sessions.
	// Start resumes it when another operation needs it.
	Stop(chatID string) error
	// Command runs args in dir inside the sandbox. env adds to the sandbox's own.
	Command(c Chat, dir string, env []string, args ...string) (*exec.Cmd, error)
	// Serve runs a long-lived shell command on a port this machine can reach.
	Serve(c Chat, dir, command string, env []string, log io.Writer) (*served, error)
	// Exo is the exo binary inside, for Claude Code's hooks.
	Exo() (string, error)
	// MCP is the URL of exo's MCP server as seen from inside.
	MCP(listen string) string
	// ClaudeEnv signs Claude Code in, or says why it can't be.
	ClaudeEnv() ([]string, error)
	// ClaudeHome is the folder here holding the chat's Claude Code sessions.
	ClaudeHome(c Chat) string
	// CodexHome is the folder here holding the chat's private Codex state, or
	// "" when Codex uses your own.
	CodexHome(c Chat) string
	// PiHome is the folder here, and its path inside, holding the chat's
	// private pi state, or both "" when pi uses your own.
	PiHome(c Chat) (here, inside string)
	// Contained is whether commands run apart from this machine, so checks and
	// setup must run inside too.
	Contained() bool
	// Remove ends the chat's sandbox for good.
	Remove(chatID string)
}

// served is a running Serve command.
type served struct {
	port int
	exit chan struct{}
	stop func()
}

func newSandboxes() map[string]Sandbox {
	return map[string]Sandbox{SandboxHost: hostSandbox{}, SandboxPodman: newOCI("podman")}
}

// sandbox is the chat's. A chat of an unknown agent stays on this machine.
func (a *App) sandbox(c Chat) Sandbox {
	if _, known := agent.Kinds[c.Agent]; !known {
		return hostSandbox{}
	}
	if sb, ok := a.sandboxes[c.Sandbox]; ok {
		return sb
	}
	return hostSandbox{}
}

// newChatSandbox is the setting, for a chat starting now.
func (a *App) newChatSandbox(name string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.newChatSandboxLocked(name)
}

func (a *App) newChatSandboxLocked(name string) string {
	if _, known := agent.Kinds[name]; !known || a.cfg.Sandbox == "" {
		return SandboxHost
	}
	return a.cfg.Sandbox
}

// startSetup gets a chat's sandbox ready and installs dependencies in its
// worktree, in the background. Checks and merges wait for it.
func (a *App) startSetup(id string, p Project, dir string) {
	setup := &worktreeSetup{done: make(chan struct{})}
	a.setups.Store(id, setup)
	go a.runSetup(id, p, dir, setup)
}

func (a *App) runSetup(id string, p Project, dir string, setup *worktreeSetup) {
	defer close(setup.done)
	defer a.useSandbox(id)()
	timing := timeLifecycle(id, "setup")
	defer timing.done()
	c, _ := a.chat(id)
	if c.Ref == "" {
		a.mu.Lock()
		a.chats[id].Ref = newChatRef()
		c = *a.chats[id]
		a.mu.Unlock()
	}
	if _, err := os.Stat(filepath.Join(c.Worktree, ".git")); err == nil {
		if err := writeChatRef(c.Worktree, c.Ref); err != nil {
			setup.err = err.Error()
			return
		}
	}
	sb := a.sandbox(c)
	if err := sb.Start(c, p); err != nil {
		setup.err = err.Error()
		return
	}

	timing.phase("sandbox")
	if !sb.Contained() {
		setup.err = setupWorktree(dir)
		return
	}
	cmd, err := a.exoInside(c, dir, "sandbox-setup", dir)
	if err != nil {
		setup.err = err.Error()
		return
	}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	setup.err = string(out)
	if err != nil {
		setup.err = strings.TrimSpace(fmt.Sprintf("%v\n%s\n%s", err, out, tail(stderr.String(), outputTail)))
	}
}

// waitSetup reuses successful installs but retries a failed setup once per
// validation. Concurrent waiters share a retry instead of replacing each other.
func (a *App) waitSetup(id string) string {
	v, ok := a.setups.Load(id)
	if !ok {
		return ""
	}
	setup := v.(*worktreeSetup)
	<-setup.done
	if setup.err == "" {
		return ""
	}
	c, ok := a.chat(id)
	if !ok || c.Worktree == "" {
		return setup.err
	}
	p, ok := a.project(c.Project)
	if !ok {
		return setup.err
	}
	retry := &worktreeSetup{done: make(chan struct{})}
	if a.setups.CompareAndSwap(id, setup, retry) {
		go a.runSetup(id, p, filepath.Join(c.Worktree, p.Path), retry)
	} else {
		v, ok := a.setups.Load(id)
		if !ok {
			return setup.err
		}
		retry = v.(*worktreeSetup)
	}
	<-retry.done
	return retry.err
}

// exoInside runs exo's own Linux build inside a contained sandbox.
func (a *App) exoInside(c Chat, dir string, args ...string) (*exec.Cmd, error) {
	sb := a.sandbox(c)
	exo, err := sb.Exo()
	if err != nil {
		return nil, err
	}
	return sb.Command(c, dir, nil, append([]string{exo}, args...)...)
}

// chatChecks runs the checks where the chat's agent runs, so a contained
// chat's code never builds or runs on this machine.
func (a *App) chatChecks(c Chat, p Project, dir string, format bool) CheckResult {
	return a.chatCheckSteps(c, p, dir, format, false)
}

func (a *App) chatCheckSteps(c Chat, p Project, dir string, format, formatOnly bool) CheckResult {
	defer a.useSandbox(c.ID)()
	if !a.sandbox(c).Contained() {
		return a.runCheckSteps(p, dir, format, formatOnly)
	}
	fail := func(err error) CheckResult {
		return CheckResult{Time: nowMs(), Steps: []CheckStep{{Step: "sandbox", Output: err.Error()}}}
	}
	if err := a.sandbox(c).Start(c, p); err != nil {
		return fail(err)
	}
	args := []string{"sandbox-check", dir, "--project", p.Slug}
	if head, err := gitLine(dir, "rev-parse", "HEAD"); err == nil {
		args = append(args, "--head", head)
	}
	if formatOnly {
		args = append(args, "--format-only")
	} else if format {
		args = append(args, "--format")
	}
	cmd, err := a.exoInside(c, dir, args...)
	if err != nil {
		return fail(err)
	}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var res CheckResult
	if jerr := json.Unmarshal(out, &res); jerr != nil {
		return fail(fmt.Errorf("checks in the sandbox failed: %v %s", err, tail(stderr.String(), 2000)))
	}
	return res
}

// limitedBuffer keeps the end of what a command wrote, so a chatty one can't
// fill memory.
type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if len(l.b) > 64<<10 {
		l.b = slices.Clone(l.b[len(l.b)-32<<10:])
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string { return string(l.b) }

// sandboxCheckCommand is `exo sandbox-check <dir> [--format]`, run inside a
// sandbox. It prints the result as JSON for the exo outside.
func (a *App) sandboxCheckCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: exo sandbox-check <dir> [--format] [--head <sha>]")
	}
	p := Project{}
	if i := slices.Index(args, "--project"); i >= 0 {
		if i+1 >= len(args) {
			return errors.New("--project needs a project slug")
		}
		var ok bool
		if p, ok = a.project(args[i+1]); !ok {
			return errors.New("no such project")
		}
	}
	if i := slices.Index(args, "--head"); i >= 0 && i+1 < len(args) {
		awaitHead(args[0], args[i+1])
	}
	return json.NewEncoder(os.Stdout).Encode(a.runCheckSteps(p, args[0], slices.Contains(args, "--format") || slices.Contains(args, "--format-only"), slices.Contains(args, "--format-only")))
}

// headWait bounds how long checks in a container wait to see the worktree as
// exo left it.
var headWait = 10 * time.Second

// awaitHead waits until git inside sees the commit exo saw out here. Right
// after exo rebases a worktree, a VM's file sharing can briefly serve the git
// files the rebase replaced, and git calls the worktree "not a git repository".
// After the wait, checks run regardless and report whatever git says.
func awaitHead(dir, want string) {
	deadline := time.Now().Add(headWait)
	for {
		got, err := gitLine(dir, "rev-parse", "HEAD")
		if err == nil && got == want {
			if _, err = git(dir, "ls-files", "-z"); err == nil {
				return
			}
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// hostSandbox runs everything directly, as you.
type hostSandbox struct{}

func (hostSandbox) Start(Chat, Project) error { return nil }

func (hostSandbox) Command(_ Chat, dir string, env []string, args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, append(agent.Env(), env...)
	return cmd, nil
}

func (hostSandbox) Serve(_ Chat, dir, command string, env []string, log io.Writer) (*served, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, log, log
	cmd.Env = append(append(toolEnv(dir), env...), "PORT="+strconv.Itoa(port))
	// Its own process group, so stopping it also stops what the command started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &served{port: port, exit: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(s.exit) }()
	s.stop = func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-s.exit:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-s.exit
		}
	}
	return s, nil
}

func (hostSandbox) Exo() (string, error) { return os.Executable() }

func (hostSandbox) MCP(listen string) string { return mcpURL(listen) }

// ClaudeEnv is empty: Claude Code uses your own sign-in.
func (hostSandbox) ClaudeEnv() ([]string, error) { return nil, nil }

func (hostSandbox) ClaudeHome(Chat) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

func (hostSandbox) CodexHome(Chat) string { return "" }

func (hostSandbox) PiHome(Chat) (string, string) { return "", "" }

func (hostSandbox) Contained() bool { return false }

func (hostSandbox) Stop(string) error { return nil }
func (hostSandbox) Remove(string)     {}

// claudeHomes are every folder that may hold Claude Code sessions: yours, and
// each contained chat's.
func claudeHomes() []string {
	homes := []string{hostSandbox{}.ClaudeHome(Chat{})}
	m, _ := filepath.Glob(filepath.Join(sandboxDir(), "*", "claude"))
	return append(homes, m...)
}

func sandboxDir() string { return filepath.Join(exoHome(), "sandbox") }

// SandboxView is the settings page's.
type SandboxView struct {
	Use     string        `json:"use"`
	Catalog []SandboxInfo `json:"catalog"`
	// Status says whether the chosen sandbox can run a chat now, and if not why.
	Status   string `json:"status"`
	Ready    bool   `json:"ready"`
	TokenSet bool   `json:"token_set"`
	// Tools are what contained chats may ask to run on this machine.
	Tools []ToolView `json:"tools"`
}

func (a *App) SandboxView() SandboxView {
	a.mu.RLock()
	use := cmp.Or(a.cfg.Sandbox, SandboxHost)
	a.mu.RUnlock()
	v := SandboxView{Use: use, Catalog: sandboxCatalog, TokenSet: readSecrets()[claudeTokenSecret] != "", Ready: true,
		Tools: a.ToolViews("host")}
	if o, ok := a.sandboxes[use].(*ociSandbox); ok {
		v.Ready, v.Status = o.status()
		if v.Ready && !v.TokenSet {
			v.Ready, v.Status = false, "Add a Claude Code token below. Containers can't use your own sign-in. Codex chats sign in through your codex login here."
		}
	}
	return v
}

// SetSandbox picks where new Claude Code, Codex and pi chats run. Choosing a container
// builds its image in the background, which takes a few minutes once.
func (a *App) SetSandbox(id string) error {
	if !slices.ContainsFunc(sandboxCatalog, func(s SandboxInfo) bool { return s.ID == id }) {
		return fmt.Errorf("no sandbox %q", id)
	}
	var saved string
	if err := updateConfig(func(c *Config) { c.Sandbox, saved = id, id }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Sandbox = saved
	a.mu.Unlock()
	if o, ok := a.sandboxes[id].(*ociSandbox); ok {
		go func() {
			if err := o.ensureImage(); err != nil {
				fmt.Fprintln(os.Stderr, "exo: sandbox image:", err)
			}
		}()
	}
	return nil
}

// SetClaudeToken saves or, given "", removes the token from `claude setup-token`.
func SetClaudeToken(tok string) error { return saveSecret(claudeTokenSecret, tok) }

// sweepSandboxes removes containers whose chat has ended, such as after exo
// stopped mid-merge.
func (a *App) sweepSandboxes() {
	a.mu.RLock()
	open := map[string]bool{}
	for id, c := range a.chats {
		if c.open() {
			open[id] = true
		}
	}
	a.mu.RUnlock()
	for _, sb := range a.sandboxes {
		if o, ok := sb.(*ociSandbox); ok {
			o.sweep(open)
		}
	}
}
