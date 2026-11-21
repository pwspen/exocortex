package app

// Flat settings sections, described once in fields.Section: the settings page
// draws them and saves through the same descriptors. Sections with their own
// UI, like the roster or the model flows, have their own endpoints instead.

import (
	"errors"
	"maps"
	"strings"

	"exocortex/agent"
	"exocortex/fields"
)

// section is one form, with where its values come from and go.
type section struct {
	fields.Section
	get func(a *App) any
	set func(a *App, values map[string]any) error
}

var sections = map[string]section{
	"approval": {
		Section: fields.Section{Fields: []fields.Field{
			{Key: "run_classifier", Label: "Run approval classifier by default", Kind: fields.Bool,
				Help: "Applies to new chats only. When off, shell commands run without asking. Each chat can override this."},
			{Key: "ask_web", Label: "Ask before web search and fetch by default", Kind: fields.Bool,
				Help: "Applies to new chats only. When off, web searches and fetches run without asking. Each chat can override this."},
		}},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return map[string]bool{"run_classifier": !a.cfg.AutoApproveDefault, "ask_web": a.cfg.AskWebDefault}
		},
		set: func(a *App, v map[string]any) error {
			off, web := !v["run_classifier"].(bool), v["ask_web"].(bool)
			if err := updateConfig(func(c *Config) { c.AutoApproveDefault, c.AskWebDefault = off, web }); err != nil {
				return err
			}
			a.mu.Lock()
			a.cfg.AutoApproveDefault, a.cfg.AskWebDefault = off, web
			a.mu.Unlock()
			return nil
		},
	},
	"limits": {
		Section: fields.Section{
			Help: "How long exo's own work may take before it gives up, and how much it keeps or shows. A check step " +
				"that runs out fails the checks. Proposals and approval requests from turns that never ended are " +
				"dropped after their hours.",
			Fields: []fields.Field{
				{Key: "check_step_minutes", Label: "One check step, minutes", Kind: fields.Number, Min: 1},
				{Key: "clone_minutes", Label: "Cloning a GitHub repo, minutes", Kind: fields.Number, Min: 1},
				{Key: "pending_hours", Label: "Unclaimed proposals and calls, hours", Kind: fields.Number, Min: 1},
				{Key: "usage_top_chats", Label: "Chats on the Usage page", Kind: fields.Number, Min: 1},
				{Key: "host_run_minutes", Label: "One approved command on this machine, minutes", Kind: fields.Number, Min: 1},
			},
		},
		get: func(a *App) any { return a.limits() },
		set: func(a *App, v map[string]any) error {
			var l Limits
			if err := fields.Into(v, &l); err != nil {
				return err
			}
			return a.SetLimits(l)
		},
	},
	"runpod": {
		Section: fields.Section{
			Help: "exo terminates clusters at their rental deadline. The spending cap blocks new launches once estimated spending in the past 24 hours reaches it.",
			Fields: []fields.Field{
				{Key: "max_hours", Label: "Longest rental, hours", Kind: fields.Decimal},
				{Key: "daily_cap", Label: "24-hour spending cap, $", Kind: fields.Decimal},
				{Key: "disk_gb", Label: "Default disk, GB", Kind: fields.Number, Min: 1},
				{Key: "max_disk_gb", Label: "Largest disk, GB", Kind: fields.Number, Min: 1},
				{Key: "ready_minutes", Label: "Boot deadline, minutes", Kind: fields.Number, Min: 1},
				{Key: "image", Label: "Default Docker image", Kind: fields.Text},
			},
		},
		get: func(a *App) any { return a.runpodConfig() },
		set: func(a *App, v map[string]any) error {
			var cfg RunPodConfig
			if err := fields.Into(v, &cfg); err != nil {
				return err
			}
			return a.SetRunPodConfig(cfg)
		},
	},
	"search": {
		Section: fields.Section{
			Help: "How many chats a search returns. Agents get their number unless they ask for more, and nothing " +
				"goes over the maximum, on the Search page or for agents.",
			Fields: []fields.Field{
				{Key: "agent_results", Label: "For agents", Kind: fields.Number, Min: 1},
				{Key: "max_results", Label: "Maximum", Kind: fields.Number, Min: 1},
			},
		},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return a.cfg.Search
		},
		set: func(a *App, v map[string]any) error {
			var s SearchConfig
			if err := fields.Into(v, &s); err != nil {
				return err
			}
			return a.SetSearchConfig(s)
		},
	},
	"chats": {
		Section: fields.Section{
			Help: "A chat closes this long after you read the agent's reply without answering. Its branch stays, " +
				"with any uncommitted work committed to it. 0 keeps chats open until you close them.",
			Fields: []fields.Field{
				{Key: "chat_lifetime_minutes", Label: "Lifetime in minutes", Kind: fields.Number},
			},
		},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return map[string]int{"chat_lifetime_minutes": a.cfg.ChatLifetimeMinutes}
		},
		set: func(a *App, v map[string]any) error { return a.SetLifetime(v["chat_lifetime_minutes"].(int)) },
	},
}

// agentPrefix starts the id of an agent's own section, after which comes its name.
const agentPrefix = "agent-"

// settingsSection finds a section, an agent's included.
func settingsSection(id string) (section, bool) {
	if s, ok := sections[id]; ok {
		return s, true
	}
	name, ok := strings.CutPrefix(id, agentPrefix)
	kind, known := agent.Kinds[name]
	if !ok || !known || len(kind.Fields) == 0 {
		return section{}, false
	}
	return section{
		Section: fields.Section{Fields: kind.Fields},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return maps.Clone(a.cfg.Agents[name])
		},
		set: func(a *App, v map[string]any) error { return a.setAgentValues(name, v) },
	}, true
}

// SettingsView is a section as the page draws it.
type SettingsView struct {
	fields.Section
	Values map[string]any `json:"values"`
}

func (a *App) Settings(id string) (SettingsView, error) {
	s, ok := settingsSection(id)
	if !ok {
		return SettingsView{}, errors.New("no such settings")
	}
	return SettingsView{s.Section, s.Values(s.get(a))}, nil
}

// SaveSettings checks values against the section's fields, then saves them and
// applies them at once.
func (a *App) SaveSettings(id string, values map[string]any) error {
	s, ok := settingsSection(id)
	if !ok {
		return errors.New("no such settings")
	}
	clean, err := s.Check(values)
	if err != nil {
		return err
	}
	return s.set(a, clean)
}

func (a *App) setAgentValues(name string, v map[string]any) error {
	err := updateConfig(func(c *Config) {
		if c.Agents == nil {
			c.Agents = map[string]map[string]any{}
		}
		c.Agents[name] = v
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.cfg.Agents == nil {
		a.cfg.Agents = map[string]map[string]any{}
	}
	a.cfg.Agents[name] = v
	a.mu.Unlock()
	return nil
}
