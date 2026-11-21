package app

// The core's side of the agent contract: the types it shares with the
// adapters in agent/, and the Host they call back into. Nothing here names an
// agent. See agent/README.md.

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"exocortex/agent"
)

type (
	Runner      = agent.Runner
	Event       = agent.Event
	Msg         = agent.Msg
	Tool        = agent.Tool
	Image       = agent.Image
	Ask         = agent.Ask
	Answer      = agent.Answer
	ContextItem = agent.ContextItem
	Turn        = agent.Turn
	Quota       = agent.Quota
	QuotaWindow = agent.QuotaWindow
)

const (
	BillingAPI          = agent.BillingAPI
	BillingSubscription = agent.BillingSubscription
	mcpServer           = agent.MCPServer
)

// agentChat is what an adapter gets to know of a chat.
func (a *App) agentChat(c Chat) agent.Chat {
	out := agent.Chat{ID: c.ID, Model: c.Model, Effort: c.Effort, Session: c.Session, Worktree: c.Worktree,
		Dir: c.Worktree, Fork: c.Fork, Totals: c.Totals}
	if p, ok := a.project(c.Project); ok {
		out.Dir = filepath.Join(c.Worktree, p.Path)
		out.Logs = filepath.Join(chatAssetsDir(c.ID), "raw")
	}
	if c.Worktree != "" {
		sb := a.sandbox(c)
		if self, err := sb.Exo(); err == nil {
			home := exoHome()
			if sb.Contained() {
				home = containerHome
			}
			url, _ := (host{a}).MCP(c.ID)
			out.Browser = []string{self, "playwright-mcp", home, c.ID, out.Dir, url}
		}
	}
	return out
}

// host is the App as adapters see it.
type host struct{ a *App }

func (h host) Event(chat string, e Event) { h.a.event(chat, e) }

func (h host) chat(id string) (Chat, Project, error) {
	c, ok := h.a.chat(id)
	if !ok {
		return c, Project{}, errors.New("no such chat")
	}
	p, ok := h.a.project(c.Project)
	if !ok {
		return c, p, errors.New("no such project")
	}
	return c, p, nil
}

func (h host) Sandbox(id string) (agent.Sandbox, error) {
	c, p, err := h.chat(id)
	if err != nil {
		return nil, err
	}
	return boundSandbox{h.a.sandbox(c), c, p}, nil
}

// Prompt is fixed when a chat first starts and reused on every resume.
// Rebuilding it would pick up edited READMEs, and any change to the system
// prompt throws away the cached history. Later README edits reach the agent
// through the hook instead, as new messages.
func (h host) Prompt(id, session string, resume bool) (string, error) {
	file := filepath.Join(exoHome(), "cache", "prompts", id+".txt")
	if b, err := os.ReadFile(file); err == nil && resume {
		const oldBrowserGuide = "To check a page, use exo's look tool, which serves your worktree as a throwaway preview and returns a screenshot with console errors. Never open or ask for the person's browser."
		return strings.Replace(string(b), oldBrowserGuide, browserGuide, 1), nil
	}
	c, p, err := h.chat(id)
	if err != nil {
		return "", err
	}
	stack, seen := readmeStack(c.Worktree, filepath.ToSlash(p.Path), nil)
	writeSeen(session, seen)
	prompt := agentGuide(p) + "\n\n" + stack
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err == nil {
		_ = os.WriteFile(file, []byte(prompt), 0o600)
	}
	return prompt, nil
}

func (h host) Allowed() ([]string, map[string]bool) { return h.a.allowed(), h.a.harnessAllowed() }

func (h host) MCP(id string) (string, string) {
	h.a.mu.RLock()
	listen := h.a.cfg.Listen
	h.a.mu.RUnlock()
	url := mcpURL(listen)
	if c, ok := h.a.chat(id); ok {
		url = h.a.sandbox(c).MCP(listen)
	}
	return url, mcpToken(id)
}

func (h host) ToolInput(name string, input json.RawMessage) string { return toolInput(name, input) }

func (h host) SetQuota(id string, q Quota) { h.a.setQuota(id, q) }

func (h host) ClaudeHomes() []string { return claudeHomes() }

func (h host) Settings(name string) agent.Settings {
	h.a.mu.RLock()
	defer h.a.mu.RUnlock()
	return agent.Settings{Home: exoHome(), IdleMinutes: h.a.cfg.IdleMinutes, ClaudeMode: h.a.cfg.ClaudeMode,
		Values: maps.Clone(h.a.cfg.Agents[name])}
}

// boundSandbox is a chat's sandbox with the chat filled in.
type boundSandbox struct {
	sb Sandbox
	c  Chat
	p  Project
}

func (b boundSandbox) Start() error { return b.sb.Start(b.c, b.p) }

func (b boundSandbox) Command(dir string, env []string, args ...string) (*exec.Cmd, error) {
	return b.sb.Command(b.c, dir, env, args...)
}

func (b boundSandbox) Exo() (string, error)         { return b.sb.Exo() }
func (b boundSandbox) ClaudeEnv() ([]string, error) { return b.sb.ClaudeEnv() }
func (b boundSandbox) ClaudeHome() string           { return b.sb.ClaudeHome(b.c) }
func (b boundSandbox) CodexHome() string            { return b.sb.CodexHome(b.c) }
func (b boundSandbox) PiHome() (string, string)     { return b.sb.PiHome(b.c) }
func (b boundSandbox) Contained() bool              { return b.sb.Contained() }

// Rules refreshes tracked folder guidance before each turn, including edits
// since the stable briefing. Native AGENTS links also deliver deeper folders.
func (h host) Rules(id string) (string, error) {
	c, _, err := h.chat(id)
	if err != nil {
		return "", err
	}
	files, err := git(c.Worktree, "ls-files", "-z", "--", "**/README.md", "README.md")
	if err != nil {
		return "", err
	}
	seen := map[string]string{}
	var out strings.Builder
	for _, f := range strings.Split(files, "\x00") {
		if f == "" || isVendored(f) {
			continue
		}
		text, next := readmeStack(c.Worktree, filepath.ToSlash(filepath.Dir(f)), seen)
		seen = next
		out.WriteString(text)
	}
	return out.String(), nil
}
