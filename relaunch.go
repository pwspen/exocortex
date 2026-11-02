package main

// The Relaunch button, which only appears on exo's own repo while exo is running
// as a login service. It rebuilds and restarts the app that's serving the click,
// so setup-service.sh runs in its own session: launchd stopping exo must not take
// the script with it. If the build fails, the running exo is never touched.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

const relaunchScript = "setup-service.sh"

type relaunchState struct {
	mu      sync.Mutex
	running bool
	failed  bool
}

// RelaunchInfo tells the person what they're about to build.
type RelaunchInfo struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Dirty  bool   `json:"dirty"`
}

// serviceLabel is the launchd job running this process, if any.
func serviceLabel() string {
	if label := os.Getenv("XPC_SERVICE_NAME"); label != "" && label != "0" {
		return label
	}
	return ""
}

func isExoRepo(p Project) bool {
	if p.Path != "." {
		return false
	}
	if st, err := os.Stat(filepath.Join(p.Repo, relaunchScript)); err != nil || st.Mode()&0o111 == 0 {
		return false
	}
	mod, err := os.ReadFile(filepath.Join(p.Repo, "go.mod"))
	return err == nil && bytes.HasPrefix(mod, []byte("module exocortex\n"))
}

func relaunchInfo(p Project) *RelaunchInfo {
	if serviceLabel() == "" || !isExoRepo(p) {
		return nil
	}
	branch, _ := gitLine(p.Repo, "symbolic-ref", "--short", "HEAD")
	commit, _ := gitLine(p.Repo, "rev-parse", "--short", "HEAD")
	return &RelaunchInfo{branch, commit, dirty(p.Repo)}
}

func relaunchLog() string { return filepath.Join(exoHome(), "relaunch.log") }

func (a *App) Relaunch(slug string) error {
	p, ok := a.project(slug)
	if !ok || !isExoRepo(p) {
		return errors.New("only exo's own repo can be relaunched")
	}
	label := serviceLabel()
	if label == "" {
		return errors.New("exo isn't running as a service; run ./setup-service.sh once first")
	}
	a.relaunch.mu.Lock()
	defer a.relaunch.mu.Unlock()
	if a.relaunch.running {
		return errors.New("a relaunch is already running")
	}
	out, err := os.Create(relaunchLog())
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(p.Repo, relaunchScript))
	cmd.Dir, cmd.Stdout, cmd.Stderr = p.Repo, out, out
	cmd.Env = append(os.Environ(), "EXO_SERVICE_LABEL="+label, "EXO_HOME="+exoHome())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = out.Close()
		return fmt.Errorf("start %s: %w", relaunchScript, err)
	}
	a.relaunch.running, a.relaunch.failed = true, false
	go func() {
		// On success this process is stopped before the script finishes, so this
		// only reports a script that failed while exo stayed up.
		err := cmd.Wait()
		_ = out.Close()
		a.relaunch.mu.Lock()
		a.relaunch.running, a.relaunch.failed = false, err != nil
		a.relaunch.mu.Unlock()
	}()
	return nil
}

func (a *App) relaunchStatus() map[string]any {
	a.relaunch.mu.Lock()
	defer a.relaunch.mu.Unlock()
	b, _ := os.ReadFile(relaunchLog())
	return map[string]any{"running": a.relaunch.running, "failed": a.relaunch.failed, "log": tail(strings.TrimSpace(string(b)), 1200)}
}
