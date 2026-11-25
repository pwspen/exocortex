package app

// Flat settings sections, described once in fields.Section: the settings page
// draws them and saves through the same descriptors. Sections with their own
// UI, like the roster or the model flows, have their own endpoints instead.

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"exocortex/agent"
	"exocortex/fields"
)

// section is one form, with where its values come from and go.
type section struct {
	fields.Section
	get func(a *App) any
	set func(a *App, values map[string]any) error
	// suggest offers values that depend on the app, by field key.
	suggest func(a *App) map[string][]string
}

var sections = map[string]section{
	"prompts": {
		Section: promptsSection,
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return clonePrompts(a.cfg.Prompts)
		},
		set: (*App).setPrompts,
	},
	"limits": {
		Section: fields.Section{
			Help: "How long exo's own work may take before it gives up, and how much it keeps or shows. A check step " +
				"that runs out fails the checks. Proposals and approval requests from turns that never ended are " +
				"dropped after their hours. The largest commit is in powers of ten: 3 " +
				"allows 1,000 added and 1,000 deleted lines, and commit bars draw one block per power. Running " +
				"tiles draw a block per power of ten of tokens, seconds worked and lines committed, between the powers set here.",
			Fields: []fields.Field{
				{Key: "check_step_minutes", Label: "One check step, minutes", Kind: fields.Number, Min: 1},
				{Key: "clone_minutes", Label: "Cloning a GitHub repo, minutes", Kind: fields.Number, Min: 1},
				{Key: "pending_hours", Label: "Unclaimed proposals and calls, hours", Kind: fields.Number, Min: 1},
				{Key: "usage_top_chats", Label: "Chats on the Usage page", Kind: fields.Number, Min: 1},
				{Key: "host_run_minutes", Label: "One approved command on this machine, minutes", Kind: fields.Number, Min: 1},
				{Key: "commit_magnitude", Label: "Largest commit, powers of ten", Kind: fields.Number, Min: 1, Max: maxCommitMagnitude},
				{Key: "token_blocks_from", Label: "Tile token blocks from, power of ten", Kind: fields.Number, Min: 1},
				{Key: "token_blocks_to", Label: "Tile token blocks to, power of ten", Kind: fields.Number, Min: 2},
				{Key: "time_blocks_from", Label: "Tile working time blocks from, power of ten seconds", Kind: fields.Number, Min: 1},
				{Key: "time_blocks_to", Label: "Tile working time blocks to, power of ten seconds", Kind: fields.Number, Min: 2},
				{Key: "line_blocks_from", Label: "Tile commit line blocks from, power of ten", Kind: fields.Number, Min: 0},
				{Key: "line_blocks_to", Label: "Tile commit line blocks to, power of ten", Kind: fields.Number, Min: 1},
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
	"approval": {
		Section: fields.Section{
			Help: "Before any request from an agent reaches you, such as a command, file edit, tool call or held " +
				"call, the decision model sees it, its folder and whether it runs on this machine or in a container. " +
				"It approves the request when its probability that it is routine and safe reaches this threshold. " +
				"Otherwise, or if the model fails, the request waits for you. The model never denies. 0 turns it off.",
			Fields: []fields.Field{
				{Key: "threshold", Label: "Approve at this probability or above", Kind: fields.Decimal, Max: 1},
			},
		},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return a.cfg.Approval
		},
		set: func(a *App, v map[string]any) error {
			var cfg ApprovalConfig
			if err := fields.Into(v, &cfg); err != nil {
				return err
			}
			return a.SetApproval(cfg)
		},
	},
	"remote": {
		Section: fields.Section{
			Help: "Reach exo from your phone. exo itself only listens on this machine; a proxy here serves it over " +
				"HTTPS on your tailnet, and this is that hostname. With Tailscale installed, tailscale serve --bg 7777 " +
				"prints it. Requests for this name pass the host check that refuses every other; everything else, " +
				"the sign-in and its token included, stays the same. HTTPS matters: browsers only allow the microphone " +
				"and dictation on a secure page. Leave it blank to turn remote access off.",
			Fields: []fields.Field{
				{Key: "public_host", Label: "Public host", Kind: fields.Text, Placeholder: "mac.tail1234.ts.net", CheckText: checkPublicHost},
			},
		},
		get: func(a *App) any { return map[string]any{"public_host": a.publicHost()} },
		set: func(a *App, v map[string]any) error { return a.SetPublicHost(v["public_host"].(string)) },
	},
	"second_opinion": {
		Section: fields.Section{
			Help: "A model from your roster reviews each request the decision model didn't approve, seeing the same " +
				"request and what the decision model concluded. It approves when its own probability reaches its " +
				"threshold. Otherwise, or if it fails, the request waits for you. It never denies.",
			Fields: []fields.Field{
				{Key: "on", Label: "Ask for a second opinion", Kind: fields.Bool},
				{Key: "model", Label: "Roster model", Kind: fields.Text},
				{Key: "threshold", Label: "Approve at this probability or above", Kind: fields.Decimal, Max: 1},
			},
		},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return a.cfg.SecondOpinion
		},
		set: func(a *App, v map[string]any) error {
			var cfg SecondOpinionConfig
			if err := fields.Into(v, &cfg); err != nil {
				return err
			}
			return a.SetSecondOpinion(cfg)
		},
		suggest: func(a *App) map[string][]string {
			a.mu.RLock()
			defer a.mu.RUnlock()
			var names []string
			for _, s := range a.cfg.Roster {
				names = append(names, s.Name)
			}
			return map[string][]string{"model": names}
		},
	},
	"chats": {
		Section: fields.Section{
			Help: "A chat closes this long after you read the agent's reply without answering. Its branch stays, " +
				"with any uncommitted work committed to it. 0 keeps chats open until you close them. " +
				"Continue on another agent moves a chat whose agent runs out of quota to another roster agent that has some, " +
				"once per message you send. Warning: the new agent starts a fresh session with the conversation pasted in, " +
				"so it writes a new prompt cache and uses much more context and money than resuming. It loses the old " +
				"session's tool output and may re-read files. pi reports no quota, so chats on pi never move.",
			Fields: []fields.Field{
				{Key: "chat_lifetime_minutes", Label: "Lifetime in minutes", Kind: fields.Number},
				{Key: "continue_on_quota", Label: "Continue on another agent when out of quota", Kind: fields.Bool},
			},
		},
		get: func(a *App) any {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return map[string]any{"chat_lifetime_minutes": a.cfg.ChatLifetimeMinutes, "continue_on_quota": a.cfg.ContinueOnQuota}
		},
		set: func(a *App, v map[string]any) error {
			if err := a.SetLifetime(v["chat_lifetime_minutes"].(int)); err != nil {
				return err
			}
			return a.SetContinueOnQuota(v["continue_on_quota"].(bool))
		},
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
	if s.suggest != nil {
		offers := s.suggest(a)
		s.Fields = slices.Clone(s.Fields)
		for i, f := range s.Fields {
			if v, ok := offers[f.Key]; ok {
				s.Fields[i].Suggest = v
			}
		}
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
