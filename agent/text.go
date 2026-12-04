package agent

// One-off text calls share process isolation, but each adapter owns its wire format.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// textCommand keeps repository context and personal plugins out of short tasks.
// Stderr is private: plugins and login helpers may print credentials there.
// A failed process still returns its stdout, where a CLI may report why.
func textCommand(ctx context.Context, binary, prompt string, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "exo-text-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := textProcess(ctx, binary, args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(prompt)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return out, fmt.Errorf("%s text request: %w (check the CLI login and selected model)", binary, err)
	}
	return out, nil
}

// Killing the process group also stops native children of Node CLI launchers.
func textProcess(ctx context.Context, binary string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = Env()
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}
