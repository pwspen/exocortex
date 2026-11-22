package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const localDecisionProfile = "kev" // Existing config key for the Local profile.

type decisionPreset struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	model string
}

var decisionPresets = []decisionPreset{
	{ID: "flash", Label: "Decider Flash 4B (MLX 4-bit)", model: "pplx-decider-flash-v1.2-q4"},
	{ID: "kev", Label: "Kev 4B (MLX BF16)", model: "kev-latest"},
}

func findDecisionPreset(id string) (decisionPreset, error) {
	for _, preset := range decisionPresets {
		if preset.ID == id {
			return preset, nil
		}
	}
	return decisionPreset{}, fmt.Errorf("unknown local decision preset %q", id)
}

var managedDecisionSupported = sync.OnceValue(func() bool {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return false
	}
	version, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	if err != nil {
		return false
	}
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	n, err := strconv.Atoi(major)
	return err == nil && n >= 14
})

type localDecisionStatus struct {
	Supported bool             `json:"supported"`
	Presets   []decisionPreset `json:"presets"`
	Busy      bool             `json:"busy"`
	Preset    string           `json:"preset,omitempty"`
	Message   string           `json:"message,omitempty"`
	Error     string           `json:"error,omitempty"`
}

type managedDecisions struct {
	mu        sync.Mutex // Serializes installers and custom profile saves.
	status    localDecisionStatus
	processMu sync.Mutex // Serializes changes to the running process.
	process   *decisionProcess
}

type decisionProcess struct {
	id, url, key string
	parent       io.Closer
	done         <-chan struct{}
}

func (m *managedDecisions) view() localDecisionStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	status.Presets = decisionPresets
	status.Supported = managedDecisionSupported()
	return status
}

func (a *App) installLocalDecision(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preset string `json:"preset"`
	}
	if err := readBody(r, &body); err != nil {
		reply(w, nil, err)
		return
	}
	preset, err := findDecisionPreset(body.Preset)
	if err == nil && !managedDecisionSupported() {
		err = errors.New("managed decision models require Apple Silicon and macOS 14 or newer")
	}
	if err == nil {
		err = a.startLocalDecisionInstall(preset, provisionDecision, launchDecision)
	}
	reply(w, a.localDecisions.view(), err)
}

type decisionProvisioner func(context.Context, decisionPreset, func(string)) error
type decisionLauncher func(context.Context, decisionPreset) (*decisionProcess, error)

func (a *App) startLocalDecisionInstall(preset decisionPreset, provision decisionProvisioner, launch decisionLauncher) error {
	m := &a.localDecisions
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.Busy {
		return errors.New("a local decision model is already installing")
	}
	m.status = localDecisionStatus{Preset: preset.ID, Busy: true, Message: "Preparing installer"}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
		defer cancel()
		progress := func(message string) {
			m.mu.Lock()
			m.status.Message = message
			m.mu.Unlock()
		}
		err := provision(ctx, preset, progress)
		if err == nil {
			progress("Starting and testing the model")
			err = a.saveManagedDecision(ctx, preset, launch)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.status.Busy = false
		m.status.Message = "Installed and verified"
		if err != nil {
			m.status.Message = ""
			m.status.Error = err.Error()
		}
	}()
	return nil
}

func (a *App) saveManagedDecision(ctx context.Context, preset decisionPreset, launch decisionLauncher) error {
	m := &a.localDecisions
	m.processMu.Lock()
	defer m.processMu.Unlock()
	process, err := m.ensure(ctx, preset, launch)
	if err != nil {
		return err
	}
	err = a.changeFlow(FlowDecide, func(fc *FlowConfig) {
		if fc.Providers == nil {
			fc.Providers = map[string]ProviderOverride{}
		}
		fc.Providers[localDecisionProfile] = ProviderOverride{Managed: preset.ID, Model: preset.model}
	})
	if err != nil {
		m.process = nil
		return errors.Join(err, process.parent.Close())
	}
	return nil
}

func (a *App) managedDecisionEndpoint(ctx context.Context, id string) (string, string, error) {
	preset, err := findDecisionPreset(id)
	if err != nil {
		return "", "", err
	}
	if !managedDecisionSupported() {
		return "", "", errors.New("managed decision models require Apple Silicon and macOS 14 or newer")
	}
	m := &a.localDecisions
	m.processMu.Lock()
	defer m.processMu.Unlock()
	a.mu.RLock()
	active := a.cfg.Flows[FlowDecide].Providers[localDecisionProfile].Managed
	a.mu.RUnlock()
	if active != id {
		return "", "", errors.New("the local decision profile changed")
	}
	process, err := m.ensure(ctx, preset, launchDecision)
	if err != nil {
		return "", "", err
	}
	return process.url, process.key, nil
}

// ensure holds processMu and starts a fresh service after a crash or exo restart.
func (m *managedDecisions) ensure(ctx context.Context, preset decisionPreset, launch decisionLauncher) (*decisionProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p := m.process; p != nil {
		select {
		case <-p.done:
		default:
			if p.id == preset.ID {
				return p, nil
			}
			_ = p.parent.Close()
			select {
			case <-p.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	m.process = nil
	p, err := launch(ctx, preset)
	if err == nil {
		m.process = p
	}
	return p, err
}

func (m *managedDecisions) stop() {
	m.processMu.Lock()
	defer m.processMu.Unlock()
	if p := m.process; p != nil {
		_ = p.parent.Close()
		m.process = nil
	}
}

func launchDecision(ctx context.Context, preset decisionPreset) (*decisionProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, flowTimeout)
	defer cancel()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()

	root := decisionInstallDir(preset)
	key := rand.Text()
	args := []string{"server", "-m", filepath.Join(root, preset.model)}
	module := "mlx_decision"
	python := filepath.Join(root, "venv", "bin", "python")
	if preset.ID == "kev" {
		module = "kev.serve"
		args = []string{"--run", kevCheckpoint}
		python = filepath.Join(root, "source", ".venv", "bin", "python")
	}
	args = append(args, "--host", "127.0.0.1", "--port", port)
	// The child's stdin is a lifetime pipe. An exo exit, including a crash or
	// launchd restart, closes it and releases the old model's memory.
	cmd := exec.Command(python, append([]string{"-c", decisionServicePython, module}, args...)...)
	cmd.Dir = root
	cmd.Env = append(decisionEnv(root), "HF_HUB_OFFLINE=1", "KEV_BACKEND=mlx", "KEV_API_KEY="+key, "MLX_DECISION_API_KEY="+key)
	parent, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	logPath := filepath.Join(root, "server.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = parent.Close()
		return nil, err
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		_ = parent.Close()
		return nil, fmt.Errorf("start %s: %w (try installing it again)", preset.Label, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	p := &decisionProcess{id: preset.ID, url: "http://127.0.0.1:" + port, key: key, parent: parent, done: done}
	if err := probeDecision(ctx, p, preset.model); err != nil {
		_ = parent.Close()
		return nil, fmt.Errorf("%s: %w (see %s)", preset.Label, err, logPath)
	}
	return p, nil
}

const decisionServicePython = `
import os
import runpy
import sys
import threading

def watch_parent():
    sys.stdin.buffer.read()
    os._exit(0)

threading.Thread(target=watch_parent, daemon=True).start()
module = sys.argv.pop(1)
if module == "mlx_decision":
    from mlx_decision.cli import entry
    entry()
else:
    runpy.run_module(module, run_name="__main__")
`

func probeDecision(ctx context.Context, p *decisionProcess, model string) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		v, _, err := jevDecide(ctx, Provider{URL: p.url, Model: model}, p.key, Decision{
			Context: "A red apple", Question: "What color is the apple?", Options: []string{"red", "blue"},
		})
		if err == nil {
			if v.Review != "" || v.Choice != "red" || v.Model != model {
				return fmt.Errorf("test decision did not verify model %q (reported %q, choice %q, %s)", model, v.Model, v.Choice, v.Review)
			}
			return nil
		}
		var connection *url.Error
		if !errors.As(err, &connection) {
			return err
		}
		select {
		case <-p.done:
			return errors.New("model server exited during startup")
		case <-ctx.Done():
			return fmt.Errorf("model server did not answer: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}
