package agent

import (
	"encoding/json"
	"os/exec"
	"sync"
)

// fakeHost records what adapters report and runs commands on this machine.
type fakeHost struct {
	mu       sync.Mutex
	settings Settings
	events   []Event
	quotas   []Quota
}

func (h *fakeHost) Event(_ string, e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, e)
}

func (h *fakeHost) Sandbox(string) (Sandbox, error) { return localSandbox{}, nil }

func (h *fakeHost) Prompt(string, string, bool) (string, error) { return "prompt", nil }

func (h *fakeHost) Guide(string) (string, error) { return "guide", nil }

func (h *fakeHost) Rules(string) (string, error) { return "rules", nil }

func (h *fakeHost) Allowed() ([]string, map[string]bool) { return nil, nil }

func (h *fakeHost) MCP(string) (string, string) { return "http://127.0.0.1:7777/mcp", "token" }

func (h *fakeHost) ToolInput(_ string, input json.RawMessage) string { return Summarize(input) }

func (h *fakeHost) SetQuota(_ string, q Quota) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.quotas = append(h.quotas, q)
}

func (h *fakeHost) Busy(string, string) bool { return false }

func (h *fakeHost) ClaudeHomes() []string { return nil }

func (h *fakeHost) Settings(string) Settings { return h.settings }

// turns are every turn the ended turns reported.
func (h *fakeHost) turns() []Turn {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Turn
	for _, e := range h.events {
		if e.Kind == "end" {
			out = append(out, e.Turns...)
		}
	}
	return out
}

type localSandbox struct{}

func (localSandbox) Start() error { return nil }

func (localSandbox) Command(dir string, env []string, args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, append(Env(), env...)
	return cmd, nil
}

func (localSandbox) Exo() (string, error)         { return "exo", nil }
func (localSandbox) ClaudeEnv() ([]string, error) { return nil, nil }
func (localSandbox) ClaudeHome() string           { return "" }
