package app

// host_run lets an agent in a container ask to run a shell command on this
// machine, for what the container can't do. Every call is held for the
// person. Its policy is approve or hidden. See host_run.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	toolHostRun = "host_run"
	// hostRunTail is how much of a command's output the agent gets back.
	hostRunTail = 20 << 10
)

var hostTools = []gatewayTool{{
	Name: toolHostRun,
	Description: "Run a shell script on Home, the machine exo runs on, outside your container, once the person approves it in exo. " +
		"Use it only for what your container can't do: that machine's own tools and SDKs (such as swiftc, xcodebuild or " +
		"codesign on a Mac), its hardware, keychain, launchd or system permission prompts, " +
		"checking how something behaves on the real machine, or looking at what your container can't see, such as the " +
		"project's main checkout or other folders there (git status, git diff, ls, cat). Don't use it for builds, tests " +
		"or anything else that works in your container. Each call stops your turn until the person decides, so put all the work in one " +
		"script and write it out in full instead of running a script or Makefile from the worktree, so they can see " +
		"everything they approve. It runs with the person's login shell in this chat's project folder, at the same path as in " +
		"your container, and the result is the exit code and the last 20 KB of output.",
	Schema: object([]string{"command", "why"}, map[string]any{
		"command": map[string]any{"type": "string", "description": "The shell script, written out in full."},
		"why":     map[string]any{"type": "string", "description": "One sentence for the person on why this can't run in your container."},
		"timeout_minutes": map[string]any{"type": "integer", "minimum": 1,
			"description": "How long it may run before exo stops it. Defaults to the person's limit, and can't exceed it."},
	}),
	Policy: PolicyApprove, Policies: []string{PolicyApprove, PolicyHidden},
	Hold: holdHostRun, Run: runHostRun,
}}

type hostRunArgs struct {
	Command string `json:"command"`
	Why     string `json:"why"`
	Minutes int    `json:"timeout_minutes"`
}

// contained is whether a chat's commands run apart from this machine. Only
// those chats are offered host_run; the others already run here.
func (a *App) contained(chat string) bool {
	c, ok := a.chat(chat)
	return ok && a.sandbox(c).Contained()
}

func parseHostRun(args json.RawMessage) (hostRunArgs, error) {
	var in hostRunArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return in, err
	}
	if strings.TrimSpace(in.Command) == "" {
		return in, errors.New("command is empty")
	}
	if strings.TrimSpace(in.Why) == "" {
		return in, errors.New("say why this can't run in your container")
	}
	return in, nil
}

// hostRunDir is where a chat's command runs: its project folder in its worktree.
func (a *App) hostRunDir(chat string) (dir, worktree string, err error) {
	c, ok := a.chat(chat)
	if !ok || c.Worktree == "" {
		return "", "", errors.New("no such chat")
	}
	dir = c.Worktree
	if p, ok := a.project(c.Project); ok {
		dir = filepath.Join(c.Worktree, p.Path)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", "", fmt.Errorf("the chat's folder %s is missing", dir)
	}
	return dir, c.Worktree, nil
}

func holdHostRun(a *App, chat string, args json.RawMessage) (Call, error) {
	in, err := parseHostRun(args)
	if err != nil {
		return Call{}, err
	}
	dir, worktree, err := a.hostRunDir(chat)
	if err != nil {
		return Call{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "> %s\n\nIn `%s`:\n\n", strings.ReplaceAll(strings.TrimSpace(in.Why), "\n", "\n> "), dir)
	fence := strings.Repeat("`", max(3, longestRun(in.Command, '`')+1))
	fmt.Fprintf(&b, "%ssh\n%s\n%s", fence, strings.TrimRight(in.Command, "\n"), fence)
	if used := worktreeCode(in.Command, dir, worktree); len(used) > 0 {
		fmt.Fprintf(&b, "\n\n**Runs code from the worktree, which the agent can edit:** `%s`. You're approving whatever that holds when it runs.",
			strings.Join(used, "`, `"))
	}
	return Call{Title: "running a command on " + hostName() + ", Home's machine", Ask: Ask{Detail: b.String(), Cwd: dir, Boundary: "host"}}, nil
}

func runHostRun(a *App, chat string, args json.RawMessage) (string, error) {
	in, err := parseHostRun(args)
	if err != nil {
		return "", err
	}
	dir, _, err := a.hostRunDir(chat)
	if err != nil {
		return "", err
	}
	limit := a.limits().HostRunMinutes
	if in.Minutes > 0 {
		limit = min(limit, in.Minutes)
	}
	return hostRun(dir, in.Command, time.Duration(limit)*time.Minute)
}

// hostRun runs command with the person's login shell and reports how it went.
// A command that fails still returns its output; only one that can't start is
// an error.
func hostRun(dir, command string, limit time.Duration) (string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lc", command)
	out := &tailWriter{max: hostRunTail}
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.Env = dir, out, out, toolEnv(dir, nil)
	// Its own process group, so a timeout also stops what the command started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	err := cmd.Run()
	took := time.Since(start).Round(100 * time.Millisecond)
	var status string
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		status = fmt.Sprintf("Stopped after %s, its time limit.", limit)
	case errors.As(err, &exit):
		status = fmt.Sprintf("Exit code %d after %s.", exit.ExitCode(), took)
	case err != nil && cmd.ProcessState == nil:
		return "", err
	default:
		status = fmt.Sprintf("Exit code 0 after %s.", took)
	}
	text := out.String()
	if text == "" {
		return status + " No output.", nil
	}
	label := "Output:"
	if out.cut {
		label = fmt.Sprintf("The last %d KB of output:", hostRunTail>>10)
	}
	fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
	return fmt.Sprintf("%s %s\n\n%s\n%s\n%s", status, label, fence, strings.TrimRight(text, "\n"), fence), nil
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	max int
	buf []byte
	cut bool
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf, t.cut = append(t.buf[:0], t.buf[over:]...), true
	}
	return len(p), nil
}

func (t *tailWriter) String() string { return strings.ToValidUTF8(string(t.buf), "") }

func longestRun(s string, r rune) int {
	best, n := 0, 0
	for _, c := range s {
		if c == r {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}

// runners are commands that run code the project defines, like a Makefile.
var runners = []string{"make", "just", "npm", "npx", "pnpm", "yarn", "bun", "cargo", "go", "swift", "xcodebuild",
	"gradle", "mvn", "pytest", "uv"}

// worktreeCode is the worktree files and project runners a command names. The
// agent can change those, so the card warns that their contents aren't shown.
func worktreeCode(command, dir, worktree string) []string {
	words := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(" \t\n;|&()<>`'\"=", r) })
	var used []string
	for _, w := range words {
		path := w
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		in := strings.HasPrefix(filepath.Clean(path), filepath.Clean(worktree)+string(filepath.Separator))
		fi, err := os.Stat(path)
		if (slices.Contains(runners, w) || (in && err == nil && !fi.IsDir())) && !slices.Contains(used, w) {
			used = append(used, w)
		}
	}
	return used
}
