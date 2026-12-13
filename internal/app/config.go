package app

// Config lives in ~/.exo (or $EXO_HOME). It is per-machine: the project list,
// the model roster.
// Chat history lives in private SQLite storage below the same home.

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"exocortex/agent"
	"exocortex/internal/deps"
	"exocortex/internal/jsonfile"
)

// Slot is one roster position. Agent picks the adapter, which decides the
// login: "claude" uses the unmodified Claude Code binary and its own sign-in,
// "pi" uses its own provider logins and custom model configuration.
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
	// Icon and Color tell slots apart at a glance; no two slots share an icon,
	// but related slots may share a color.
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
}

// slotIcons are the shapes a slot can wear. Each filled shape has an outline
// twin, so related models can share a shape and differ by fill.
var slotIcons = []string{
	"circle", "triangle", "square", "x", "slash", "diamond", "hexagon", "star", "plus",
	"circle-outline", "triangle-outline", "square-outline", "diamond-outline", "hexagon-outline", "star-outline",
}

// slotColors name the palette's --lang-1 to --lang-8 tokens, in that order.
var slotColors = []string{"teal", "violet", "gold", "green", "orange", "pink", "brown", "slate"}

// iconColors are the colors shapes wore before colors could be chosen.
var iconColors = map[string]string{
	"circle": "teal", "triangle": "gold", "square": "violet", "x": "orange", "slash": "green",
	"diamond": "orange", "star": "green",
}

// fillIcons gives slots without an icon or color the first one no other slot
// uses, so saved rosters need no migration. A missing color prefers the one
// the slot's shape used to wear.
func fillIcons(roster []Slot) {
	unused := func(options []string, worn func(Slot) string) string {
		for _, o := range options {
			if !slices.ContainsFunc(roster, func(s Slot) bool { return worn(s) == o }) {
				return o
			}
		}
		return ""
	}
	icon := func(s Slot) string { return s.Icon }
	color := func(s Slot) string { return s.Color }
	for i := range roster {
		if roster[i].Icon == "" {
			roster[i].Icon = unused(slotIcons, icon)
		}
	}
	for i := range roster {
		if roster[i].Color == "" {
			roster[i].Color = unused(append([]string{iconColors[roster[i].Icon]}, slotColors...), color)
		}
	}
}

// Budget is the scale of the bar at the top of the app: Limit dollars over the
// last Period, one of hour, day, week or month.
type Budget struct {
	Limit  float64 `json:"limit"`
	Period string  `json:"period"`
}

type Config struct {
	Listen string `json:"listen"`
	// PublicHost is the HTTPS hostname a proxy on this machine serves exo at,
	// for a phone on the same tailnet. See remote.go.
	PublicHost string     `json:"public_host,omitempty"`
	Roster     []Slot     `json:"roster"`
	ModelRoles ModelRoles `json:"model_roles,omitzero"`
	// Prompts replace the role prompts' defaults, by key. See prompts.go.
	Prompts    map[string]string `json:"prompts,omitempty"`
	ScanDirs   []string          `json:"scan_dirs"`
	ClaudeMode string            `json:"claude_permission_mode"`
	// IdleMinutes releases idle agent processes and their containers without closing chats.
	IdleMinutes int `json:"idle_minutes"`
	// AutoFixRounds is how many times exo sends failed checks back to an agent
	// before asking a person. 0 turns it off.
	AutoFixRounds int `json:"auto_fix_rounds"`
	// ChatLifetimeMinutes closes a chat this long after the person read its last
	// reply without answering. 0 turns it off.
	ChatLifetimeMinutes int `json:"chat_lifetime_minutes"`
	// ContinueOnQuota moves a chat whose agent ran out of quota to another
	// roster agent that has some. See quotaFallback.
	ContinueOnQuota bool `json:"continue_on_quota,omitempty"`
	// Agents are each agent's own settings, by agent and its Kind's field keys.
	Agents map[string]map[string]any `json:"agents,omitempty"`
	Budget Budget                    `json:"budget"`
	// ToolPolicies overrides the policy of gateway tools by name. See gateway.go.
	ToolPolicies map[string]string `json:"tool_policies,omitempty"`
	RunPod       RunPodConfig      `json:"runpod"`
	// Sandbox is where new Claude Code, Codex and pi chats run. See sandbox.go.
	Sandbox string `json:"sandbox,omitempty"`
	// Flows picks the provider for decisions and small tasks. See flows.go.
	Flows  map[string]FlowConfig `json:"flows,omitempty"`
	Search SearchConfig          `json:"search"`
	Limits Limits                `json:"limits"`
	// Approval lets the decision model approve requests for the person. See review.go.
	Approval ApprovalConfig `json:"approval"`
	// SecondOpinion reviews what the decision model didn't approve.
	SecondOpinion SecondOpinionConfig `json:"second_opinion"`
	// Toolchains is the catalog copied to projects on registration or explicit apply.
	Toolchains []Toolchain `json:"toolchains,omitzero"`
	// MCPServers are the servers chats get besides exo's own. See mcp_servers.go.
	MCPServers []MCPServer `json:"mcp_servers,omitzero"`
}

// Limits are how long exo's own work may take and how much it keeps or shows.
// Each must be at least 1.
type Limits struct {
	// CheckStepMinutes is how long one check, like a linter run, may take.
	CheckStepMinutes int `json:"check_step_minutes"`
	// CloneMinutes is how long cloning a GitHub repo to import it may take.
	CloneMinutes int `json:"clone_minutes"`
	// PendingHours is how long proposals and held calls whose turn never
	// ended are kept.
	PendingHours int `json:"pending_hours"`
	// UsageTopChats is how many chats the usage page lists.
	UsageTopChats int `json:"usage_top_chats"`
	// HostRunMinutes is the longest an approved host_run command may take.
	HostRunMinutes int `json:"host_run_minutes"`
	// CommitMagnitude is how many powers of ten one commit may add or delete:
	// 3 allows 1,000 lines a side. Commit size bars draw one block per power.
	CommitMagnitude int `json:"commit_magnitude"`
	// TokenBlocksFrom and TokenBlocksTo are the powers of ten a running tile's
	// token blocks span: 3 to 9 is 1K to 1B, one block per power.
	TokenBlocksFrom int `json:"token_blocks_from"`
	TokenBlocksTo   int `json:"token_blocks_to"`
	// LineBlocksFrom and LineBlocksTo span the lines its commits changed, added
	// and deleted together: 0 to 4 is 1 to 10,000 lines. From alone may be 0.
	LineBlocksFrom int `json:"line_blocks_from"`
	LineBlocksTo   int `json:"line_blocks_to"`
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
	// DailyCap blocks new SkyPilot launches when estimated rolling 24-hour spend reaches it.
	DailyCap float64 `json:"daily_cap"`
	Image    string  `json:"image"`
	// DiskGB is a pod's disk when the agent doesn't ask for a size, and
	// MaxDiskGB the most it may ask for.
	DiskGB    int `json:"disk_gb"`
	MaxDiskGB int `json:"max_disk_gb"`
	// ReadyMinutes is how long ssh waits for a pod to boot.
	ReadyMinutes int `json:"ready_minutes"`
}

// Project is a repo plus a path. Path is "." for a whole repo.
type Project struct {
	QueueTarget *int           `json:"queue_target,omitempty"`
	DailyShare  map[string]int `json:"daily_share,omitempty"`
	CheckPolicy CheckPolicy    `json:"check_policy"`
	// Commits are the message and identity rules. See commit_rules.go.
	Commits  CommitRules `json:"commits,omitzero"`
	Archived bool        `json:"archived,omitempty"`
	Slug     string      `json:"slug"`
	Name     string      `json:"name"`
	Repo     string      `json:"repo"`
	Path     string      `json:"path"`
	Base     string      `json:"base"`
	// AutoRestart restarts what each merge changed. Only exo's own repo offers it.
	AutoRestart bool `json:"auto_restart,omitempty"`
	// Runner is where this project's new chats run; "" follows the Sandbox setting.
	Runner string `json:"runner,omitempty"`
	// ContainerMounts lists folders on this machine, one per line, that
	// container chats see read-only at their own paths. See container_mounts.go.
	ContainerMounts string `json:"container_mounts,omitempty"`
	// MergeTurns lands every turn that ends clean with new commits, as if the
	// person clicked Merge. Otherwise work lands when its chat closes. See autoMerge.
	MergeTurns bool `json:"merge_turns,omitempty"`
	// AutoClose closes a chat once a merged turn landed everything. See closeMerged.
	AutoClose bool `json:"auto_close,omitempty"`
	// Sync pulls the base from GitHub and pushes merges. See sync.go.
	Sync bool `json:"sync,omitempty"`
	// Toolchains is the adopted catalog. Choices are local to the project.
	Toolchains      []Toolchain     `json:"toolchains,omitzero"`
	LanguageChoices map[string]bool `json:"language_choices,omitempty"`
	// Prompts override the global role prompts for this project. See prompts.go.
	Prompts map[string]string `json:"prompts,omitempty"`
	// Goal is a private goal for a repo whose README can't carry one. See goal.go.
	Goal string `json:"goal,omitempty"`
	// PreviewPort is the project's fixed tailnet port, picked on first use,
	// which shows one chat's preview at a time. See preview_address.go.
	PreviewPort int `json:"preview_port,omitempty"`
	// ServicePorts are each service's fixed ports by variable, picked from the
	// same range on first start. See services.go.
	ServicePorts map[string]map[string]int `json:"service_ports,omitempty"`
}

func (p Project) queueTarget() int {
	if p.QueueTarget == nil {
		return 1
	}
	return *p.QueueTarget
}

func (p Project) Dir() string { return filepath.Join(p.Repo, p.Path) }

// RepoConfig is the optional exo.json at a project's root.
type RepoConfig struct {
	Exempt    []string        `json:"exempt"`
	AllowDeps []deps.AllowDep `json:"allow_deps"`
	Site      string          `json:"site"`
	// ReadmeMaxLines overrides the limit for repos with a long public README.
	ReadmeMaxLines int `json:"readme_max_lines"`
	// Allow adds command prefixes agents run without asking, on top of exo's
	// own. Read from the main checkout; see allowlist.go.
	Allow []string `json:"allow"`
	// Container is a Containerfile, relative to the project root, that layers
	// the project's own tools on exo's image. See podman_image.go.
	Container string `json:"container"`
	// Ports names the extra port variables the preview task reads beside
	// PORT, reserved per chat and published with it. See preview_ports.go.
	Ports []string `json:"ports"`
	// Services are the project's long-lived tasks, run on Home from the
	// merged checkout on fixed ports. See services.go.
	Services []ServiceSpec `json:"services"`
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
		Listen: "127.0.0.1:7777",
		Roster: []Slot{
			{Name: "fast", Agent: "claude", Model: "haiku", Icon: "circle", Color: "teal"},
			{Name: "strong", Agent: "claude", Model: "sonnet", Icon: "triangle", Color: "gold"},
			{Name: "best", Agent: "claude", Model: "opus", Icon: "square", Color: "violet"},
		},
		ScanDirs:            []string{filepath.Join(home, "projects")},
		ClaudeMode:          "acceptEdits",
		IdleMinutes:         15,
		AutoFixRounds:       2,
		ChatLifetimeMinutes: 60,
		Budget:              Budget{20, "day"},
		Search:              SearchConfig{AgentResults: 5, MaxResults: 30},
		Limits: Limits{CheckStepMinutes: 5, CloneMinutes: 10, PendingHours: 24,
			UsageTopChats: 10, HostRunMinutes: 10, CommitMagnitude: 3,
			TokenBlocksFrom: 3, TokenBlocksTo: 9, LineBlocksTo: 4},
		Approval:      ApprovalConfig{Threshold: 0.95},
		SecondOpinion: SecondOpinionConfig{Threshold: 0.95},
		RunPod: RunPodConfig{MaxHours: 4, DailyCap: 20, Image: "runpod/pytorch:2.4.0-py3.11-cuda12.4.1-devel-ubuntu22.04",
			DiskGB: 40, MaxDiskGB: 2000, ReadyMinutes: 15},
	}
}

// loadConfig reads config.json. EXO_LISTEN overrides the address without
// saving it, so a preview of exo can serve on a separate port.
func loadConfig() (Config, error) {
	c, err := readConfig()
	if l := os.Getenv("EXO_LISTEN"); l != "" {
		c.Listen = l
	}
	return c, err
}

func readConfig() (Config, error) { return readConfigAt(exoHome()) }

func readConfigAt(home string) (Config, error) {
	c := defaultConfig()
	path := filepath.Join(home, "config.json")
	err := jsonfile.Read(path, &c)
	if errors.Is(err, os.ErrNotExist) {
		return c, jsonfile.Write(path, c)
	}
	if err != nil {
		return c, err
	}
	fillIcons(c.Roster)
	if err := validateRoster(c.Roster); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.ModelRoles.validate(c.Roster); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := validateToolchains(c.Toolchains); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := validateServers(c.MCPServers); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func validateRoster(roster []Slot) error {
	if n := len(roster); n < minSlots || n > maxSlots {
		return fmt.Errorf("roster needs %d to %d models, found %d", minSlots, maxSlots, n)
	}
	seen, worn := map[string]bool{}, map[string]bool{}
	for _, s := range roster {
		if !slices.Contains(slotIcons, s.Icon) {
			return fmt.Errorf("slot %q needs one of the icons %s", s.Name, strings.Join(slotIcons, ", "))
		}
		if !slices.Contains(slotColors, s.Color) {
			return fmt.Errorf("slot %q needs one of the colors %s", s.Name, strings.Join(slotColors, ", "))
		}
		if worn[s.Icon] {
			return fmt.Errorf("two slots use the %s icon", s.Icon)
		}
		worn[s.Icon] = true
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
	return jsonfile.Write(filepath.Join(exoHome(), "config.json"), c)
}

func saveModels(roster []Slot, roles *ModelRoles) error {
	fillIcons(roster)
	if err := validateRoster(roster); err != nil {
		return err
	}
	c, err := loadConfig()
	if err != nil {
		return err
	}
	for _, id := range []string{FlowText, FlowDecide, FlowVoice} {
		ref := c.Flows[id].Use
		if name, ok := strings.CutPrefix(ref, rosterPrefix); ok {
			if !slices.ContainsFunc(roster, func(s Slot) bool { return s.Name == name }) {
				return fmt.Errorf("%s uses roster entry %q; reassign the flow before removing or renaming it", id, name)
			}
		}
	}
	if so := c.SecondOpinion; so.On && !slices.ContainsFunc(roster, func(s Slot) bool { return s.Name == so.Model }) {
		return fmt.Errorf("the second opinion uses roster entry %q; change it in Settings → Decisions first", so.Model)
	}
	if roles != nil {
		c.ModelRoles = *roles
	}
	if err := c.ModelRoles.validate(roster); err != nil {
		return err
	}
	c.Roster = roster
	return jsonfile.Write(filepath.Join(exoHome(), "config.json"), c)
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

func saveContinueOnQuota(on bool) error {
	return updateConfig(func(c *Config) { c.ContinueOnQuota = on })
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
		CloneMinutes:     cmp.Or(l.CloneMinutes, d.CloneMinutes),
		PendingHours:     cmp.Or(l.PendingHours, d.PendingHours),
		UsageTopChats:    cmp.Or(l.UsageTopChats, d.UsageTopChats),
		HostRunMinutes:   cmp.Or(l.HostRunMinutes, d.HostRunMinutes),
		CommitMagnitude:  cmp.Or(l.CommitMagnitude, d.CommitMagnitude),
		TokenBlocksFrom:  cmp.Or(l.TokenBlocksFrom, d.TokenBlocksFrom),
		TokenBlocksTo:    cmp.Or(l.TokenBlocksTo, d.TokenBlocksTo),
		LineBlocksFrom:   l.LineBlocksFrom,
		LineBlocksTo:     cmp.Or(l.LineBlocksTo, d.LineBlocksTo),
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
	for _, v := range []int{l.CheckStepMinutes, l.CloneMinutes, l.PendingHours, l.UsageTopChats, l.HostRunMinutes, l.CommitMagnitude,
		l.TokenBlocksFrom, l.TokenBlocksTo, l.LineBlocksTo} {
		if v < 1 {
			return errors.New("every limit needs to be at least 1")
		}
	}
	if l.CommitMagnitude > maxCommitMagnitude {
		return fmt.Errorf("the commit size limit can be at most %d powers of ten", maxCommitMagnitude)
	}
	if err := checkBlocks("token", l.TokenBlocksFrom, l.TokenBlocksTo); err != nil {
		return err
	}
	if l.LineBlocksFrom < 0 {
		return errors.New("the line blocks can start at 1 line, power 0, at the lowest")
	}
	if err := checkBlocks("line", l.LineBlocksFrom, l.LineBlocksTo); err != nil {
		return err
	}
	if err := updateConfig(func(c *Config) { c.Limits = l }); err != nil {
		return err
	}
	return refreshHomeLimits(l)
}

// maxBlocks caps a tile's block row at a dozen powers of ten, so blocks stay wide enough to read.
const maxBlocks = 12

func checkBlocks(name string, from, to int) error {
	if to <= from || to-from > maxBlocks {
		return fmt.Errorf("the %s blocks need to end 1 to %d powers of ten after they start", name, maxBlocks)
	}
	return nil
}

func loadProjects() ([]Project, error) {
	var ps []Project
	err := jsonfile.Read(filepath.Join(exoHome(), "projects.json"), &ps)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return ps, err
}

func saveProjects(ps []Project) error {
	real := make([]Project, 0, len(ps))
	for _, p := range ps {
		if p.Slug != chatsProject {
			real = append(real, p)
		}
	}
	return jsonfile.Write(filepath.Join(exoHome(), "projects.json"), real)
}

func loadRepoConfig(dir string) RepoConfig {
	c := RepoConfig{Site: "site", ReadmeMaxLines: defaultReadmeMaxLines}
	if err := jsonfile.Read(filepath.Join(dir, "exo.json"), &c); err != nil && !errors.Is(err, os.ErrNotExist) {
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
