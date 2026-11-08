package main

// Config lives in ~/.exo (or $EXO_HOME). It is per-machine: the project list,
// the model roster, the command allowlist and the OpenCode connection.
// Everything about a chat lives in its repo, on the logs branch.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"exocortex/agent"
)

// Slot is one roster position. Agent picks the adapter, which decides the
// login: "claude" uses the unmodified Claude Code binary and its own sign-in,
// "opencode" uses whatever `opencode auth login` holds.
const (
	// maxSlotName is the longest roster slot name.
	maxSlotName = 24
	// A roster has minSlots to maxSlots models.
	minSlots, maxSlots = 2, 5
	// maxSlug is the longest project slug.
	maxSlug = 50
)

type Slot struct {
	Name  string `json:"name"`
	Agent string `json:"agent"`
	Model string `json:"model"`
}

// Budget is the scale of the bar at the top of the app: Limit dollars over the
// last Period, one of hour, day, week or month.
type Budget struct {
	Limit  float64 `json:"limit"`
	Period string  `json:"period"`
}

type Config struct {
	ParallelAgents     float64  `json:"parallel_agents"`
	AutoApproveDefault bool     `json:"auto_approve_default,omitempty"`
	Listen             string   `json:"listen"`
	Roster             []Slot   `json:"roster"`
	ScanDirs           []string `json:"scan_dirs"`
	OpenCodePort       int      `json:"opencode_port"`
	ClaudeMode         string   `json:"claude_permission_mode"`
	IdleMinutes        int      `json:"idle_minutes"`
	// AutoFixRounds is how many times exo sends failed checks back to an agent
	// before asking a person. 0 turns it off.
	AutoFixRounds int `json:"auto_fix_rounds"`
	// ChatLifetimeMinutes closes a chat this long after the person read its last
	// reply without answering. 0 turns it off.
	ChatLifetimeMinutes int `json:"chat_lifetime_minutes"`
	// SubagentModel is only read from older configs, which readConfig moves
	// into Agents.
	SubagentModel string `json:"subagent_model,omitempty"`
	// Agents are each agent's own settings, by agent and its Kind's field keys.
	Agents map[string]map[string]any `json:"agents,omitempty"`
	Budget Budget                    `json:"budget"`
	// Allowlist replaces allowlist.json once someone edits it. Unset, the list
	// follows the defaults as they change; empty means ask about everything.
	Allowlist []string `json:"allowlist,omitzero"`
	// ToolPolicies overrides the policy of gateway tools by name. See gateway.go.
	ToolPolicies map[string]string `json:"tool_policies,omitempty"`
	RunPod       RunPodConfig      `json:"runpod"`
	// Sandbox is where new Claude Code and Codex chats run. See sandbox.go.
	Sandbox string `json:"sandbox,omitempty"`
	// Flows picks the provider for dictation, decisions and small tasks. See flows.go.
	Flows  map[string]FlowConfig `json:"flows,omitempty"`
	Search SearchConfig          `json:"search"`
	Limits Limits                `json:"limits"`
}

// Limits are how long exo's own work may take and how much it keeps or shows.
// Each must be at least 1.
type Limits struct {
	// CheckStepMinutes is how long one check, like a linter run, may take.
	CheckStepMinutes int `json:"check_step_minutes"`
	// LookSeconds is how long one call to the look tool may take, and
	// LookSteps how many steps it takes at most.
	LookSeconds int `json:"look_seconds"`
	LookSteps   int `json:"look_steps"`
	// CloneMinutes is how long cloning a GitHub repo to import it may take.
	CloneMinutes int `json:"clone_minutes"`
	// PendingHours is how long proposals and held calls whose turn never
	// ended are kept.
	PendingHours int `json:"pending_hours"`
	// UsageTopChats is how many chats the usage page lists.
	UsageTopChats int `json:"usage_top_chats"`
}

// SearchConfig is how many chats a search returns. See search.go.
type SearchConfig struct {
	// AgentResults is what exo's search tool returns when the agent gives no limit.
	AgentResults int `json:"agent_results"`
	// MaxResults caps every search, the page's and the agent's.
	MaxResults int `json:"max_results"`
}

// RunPodConfig limits what agents can rent. Its API key is in secrets.json.
type RunPodConfig struct {
	// MaxHours is the longest a rental may run before exo terminates the pod.
	MaxHours float64 `json:"max_hours"`
	// DailyCap is the most a day's RunPod spending may reach, counting the most
	// each new rental could cost.
	DailyCap float64 `json:"daily_cap"`
	Image    string  `json:"image"`
	// DiskGB is a pod's disk when the agent doesn't ask for a size, and
	// MaxDiskGB the most it may ask for.
	DiskGB    int `json:"disk_gb"`
	MaxDiskGB int `json:"max_disk_gb"`
	// ReadyMinutes is how long ssh waits for a pod to boot.
	ReadyMinutes int `json:"ready_minutes"`
}

func (c Config) allowed() []string {
	if c.Allowlist != nil {
		return c.Allowlist
	}
	return defaultAllowlist
}

// Project is a repo plus a path, so one repo per project and folders of a
// monorepo are the same thing. Path is "." for a whole repo.
type Project struct {
	Archived bool   `json:"archived,omitempty"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Repo     string `json:"repo"`
	Path     string `json:"path"`
	Base     string `json:"base"`
	// Grace means checks show failures but don't block commits or merges yet, so
	// importing a repo doesn't stop work in it. It ends at the first full pass.
	Grace bool `json:"grace,omitempty"`
	// AutoRestart restarts what each merge changed. Only exo's own repo offers it.
	AutoRestart bool `json:"auto_restart,omitempty"`
}

func (p Project) Dir() string { return filepath.Join(p.Repo, p.Path) }

// RepoConfig is the optional exo.json at a project's root.
type RepoConfig struct {
	Exempt    []string   `json:"exempt"`
	AllowDeps []AllowDep `json:"allow_deps"`
	Site      string     `json:"site"`
	// Preview is a shell command that serves the worktree on $PORT for the look
	// tool. It gets a throwaway EXO_HOME. See look.go.
	Preview string `json:"preview"`
	// ReadmeMaxLines overrides the limit for repos with a long public README.
	ReadmeMaxLines int `json:"readme_max_lines"`
}

// AllowDep is a named exception to the one-week dependency rule, for cases
// like an urgent security fix. The reason is required so it stays visible.
type AllowDep struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

func exoHome() string {
	if h := os.Getenv("EXO_HOME"); h != "" {
		return h
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".exo")
}

func defaultConfig() Config {
	home, _ := os.UserHomeDir()
	return Config{
		ParallelAgents: 1,
		Listen:         "127.0.0.1:7777",
		Roster: []Slot{
			{"fast", "claude", "haiku"},
			{"strong", "claude", "sonnet"},
			{"best", "claude", "opus"},
		},
		ScanDirs:            []string{filepath.Join(home, "projects")},
		OpenCodePort:        4097,
		ClaudeMode:          "acceptEdits",
		IdleMinutes:         15,
		AutoFixRounds:       2,
		ChatLifetimeMinutes: 60,
		Budget:              Budget{20, "day"},
		Search:              SearchConfig{AgentResults: 5, MaxResults: 30},
		Limits: Limits{CheckStepMinutes: 5, LookSeconds: 120, LookSteps: 20, CloneMinutes: 10, PendingHours: 24,
			UsageTopChats: 10},
		RunPod: RunPodConfig{MaxHours: 4, DailyCap: 20, Image: "runpod/pytorch:2.4.0-py3.11-cuda12.4.1-devel-ubuntu22.04",
			DiskGB: 40, MaxDiskGB: 2000, ReadyMinutes: 15},
	}
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeJSON replaces the file atomically so a crash never leaves half of it.
// Only the person's own account can read it.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// loadConfig reads config.json. EXO_LISTEN overrides the address without
// saving it, so a preview of exo can serve on the port look gave it.
func loadConfig() (Config, error) {
	c, err := readConfig()
	if l := os.Getenv("EXO_LISTEN"); l != "" {
		c.Listen = l
	}
	return c, err
}

func readConfig() (Config, error) {
	c := defaultConfig()
	path := filepath.Join(exoHome(), "config.json")
	err := readJSON(path, &c)
	if errors.Is(err, os.ErrNotExist) {
		return c, writeJSON(path, c)
	}
	if err != nil {
		return c, err
	}
	if err := validateRoster(c.Roster); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.SubagentModel != "" {
		if c.Agents == nil {
			c.Agents = map[string]map[string]any{}
		}
		if c.Agents["claude"] == nil {
			c.Agents["claude"] = map[string]any{"subagent_model": c.SubagentModel}
		}
		c.SubagentModel = ""
	}
	if _, err := normalizeAllowlist(c.Allowlist); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func validateRoster(roster []Slot) error {
	if n := len(roster); n < minSlots || n > maxSlots {
		return fmt.Errorf("roster needs %d to %d models, found %d", minSlots, maxSlots, n)
	}
	seen := map[string]bool{}
	for _, s := range roster {
		name := strings.ToLower(strings.TrimSpace(s.Name))
		if name == "auto" {
			return fmt.Errorf("Auto is reserved for automatic agent selection")
		}
		if name == "" || len(name) > maxSlotName {
			return fmt.Errorf("each slot needs a name of up to %d characters", maxSlotName)
		}
		if seen[name] {
			return fmt.Errorf("two slots are named %q", s.Name)
		}
		seen[name] = true
		kind, ok := agent.Kinds[s.Agent]
		if !ok {
			return fmt.Errorf("unknown agent %q in roster", s.Agent)
		}
		if err := agent.ValidModel(s.Model); err != nil {
			return err
		}
		if err := kind.CheckModel(s.Model); err != nil {
			return err
		}
	}
	return nil
}

// updateConfig changes the file from disk, not from memory, so a hand edit to
// any other setting since startup survives.
func updateConfig(change func(*Config)) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	change(&c)
	return writeJSON(filepath.Join(exoHome(), "config.json"), c)
}

func saveModels(roster []Slot) error {
	if err := validateRoster(roster); err != nil {
		return err
	}
	return updateConfig(func(c *Config) { c.Roster = roster })
}

func saveBudget(b Budget) error {
	if b.Limit <= 0 {
		return errors.New("the budget needs to be more than $0")
	}
	if periods[b.Period] == 0 {
		return fmt.Errorf("unknown period %q", b.Period)
	}
	return updateConfig(func(c *Config) { c.Budget = b })
}

func saveLifetime(minutes int) error {
	if minutes < 0 {
		return errors.New("the lifetime can't be negative")
	}
	return updateConfig(func(c *Config) { c.ChatLifetimeMinutes = minutes })
}

func saveSearch(s SearchConfig) error {
	if s.AgentResults < 1 || s.MaxResults < 1 {
		return errors.New("searches need to return at least 1 chat")
	}
	if s.AgentResults > s.MaxResults {
		return errors.New("agents can't get more chats than the maximum")
	}
	return updateConfig(func(c *Config) { c.Search = s })
}

// limits is the current Limits, with the defaults for any left at 0. Callers
// must not hold a.mu.
func (a *App) limits() Limits {
	a.mu.RLock()
	l := a.cfg.Limits
	a.mu.RUnlock()
	d := defaultConfig().Limits
	return Limits{
		CheckStepMinutes: cmp.Or(l.CheckStepMinutes, d.CheckStepMinutes),
		LookSeconds:      cmp.Or(l.LookSeconds, d.LookSeconds),
		LookSteps:        cmp.Or(l.LookSteps, d.LookSteps),
		CloneMinutes:     cmp.Or(l.CloneMinutes, d.CloneMinutes),
		PendingHours:     cmp.Or(l.PendingHours, d.PendingHours),
		UsageTopChats:    cmp.Or(l.UsageTopChats, d.UsageTopChats),
	}
}

// SetLimits saves the limits and applies them at once.
func (a *App) SetLimits(l Limits) error {
	if err := saveLimits(l); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Limits = l
	a.mu.Unlock()
	return nil
}

func saveLimits(l Limits) error {
	for _, v := range []int{l.CheckStepMinutes, l.LookSeconds, l.LookSteps, l.CloneMinutes, l.PendingHours, l.UsageTopChats} {
		if v < 1 {
			return errors.New("every limit needs to be at least 1")
		}
	}
	return updateConfig(func(c *Config) { c.Limits = l })
}

func loadProjects() ([]Project, error) {
	var ps []Project
	err := readJSON(filepath.Join(exoHome(), "projects.json"), &ps)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return ps, err
}

func saveProjects(ps []Project) error {
	return writeJSON(filepath.Join(exoHome(), "projects.json"), ps)
}

func loadRepoConfig(dir string) RepoConfig {
	c := RepoConfig{Site: "site", ReadmeMaxLines: defaultReadmeMaxLines}
	if err := readJSON(filepath.Join(dir, "exo.json"), &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "exo:", err)
	}
	return c
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// slugify gives a name usable as a path segment and a DNS label, since hosted
// pages are served at <slug>.localhost.
func slugify(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > maxSlug {
		s = strings.Trim(s[:50], "-")
	}
	if s == "" {
		return "project"
	}
	return s
}
