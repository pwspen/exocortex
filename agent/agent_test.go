package agent

import (
	"encoding/json"
	"os/exec"
	"sync"
	"testing"
)

// fakeHost records what adapters report and runs commands on this machine.
type fakeHost struct {
	mu       sync.Mutex
	settings Settings
	events   []Event
	quotas   []Quota
	// sandbox replaces the default localSandbox.
	sandbox Sandbox
	// allow is the command allowlist.
	allow []string
}

func (h *fakeHost) Event(_ string, e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, e)
}

func (h *fakeHost) Sandbox(string) (Sandbox, error) {
	if h.sandbox != nil {
		return h.sandbox, nil
	}
	return localSandbox{}, nil
}

func (h *fakeHost) Prompt(string, string, bool) (string, error) { return "prompt", nil }

func (h *fakeHost) Guide(string) (string, error) { return "guide", nil }

func (h *fakeHost) Rules(string) (string, error) { return "rules", nil }

func (h *fakeHost) Allowed() ([]string, map[string]bool) { return h.allow, nil }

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

// localSandbox runs commands here. contained marks them for the fake Codex,
// which then behaves as one in a container.
type localSandbox struct {
	contained bool
	codexHome string
	piHome    string
}

func (localSandbox) Start() error { return nil }

func (s localSandbox) Command(dir string, env []string, args ...string) (*exec.Cmd, error) {
	if s.contained {
		env = append(env, "EXO_FAKE_CONTAINED=1")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, append(Env(), env...)
	return cmd, nil
}

func (localSandbox) Exo() (string, error)         { return "exo", nil }
func (localSandbox) ClaudeEnv() ([]string, error) { return nil, nil }
func (localSandbox) ClaudeHome() string           { return "" }
func (s localSandbox) CodexHome() string          { return s.codexHome }
func (s localSandbox) PiHome() (string, string)   { return s.piHome, s.piHome }
func (s localSandbox) Contained() bool            { return s.contained }

func TestWorkflowModeDoesNotChangePermissions(t *testing.T) {
	h := &fakeHost{}
	cl := &Claude{host: h}
	if cl.mode(Chat{Ideating: true}) != cl.mode(Chat{}) {
		t.Fatal("Claude permissions depend on workflow")
	}
	if opencodeAgent(Chat{Ideating: true}) != opencodeAgent(Chat{}) {
		t.Fatal("OpenCode agent depends on workflow")
	}
}
