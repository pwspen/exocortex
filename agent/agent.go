// Package agent holds the adapters that drive coding agents, and the contract
// between them and the rest of exo. The core reaches an adapter only through
// Runner and Kind, and an adapter reaches the core only through Host. See
// README.md.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"exocortex/fields"
)

// Kinds are the agents exo can run, by the name a roster slot uses.
var Kinds = map[string]Kind{
	"codex": {
		QuotaDispatch: true,
		Notice:        "Codex uses native sandbox approvals. The exo command allowlist is not enforced; in-sandbox commands may run without a card. In a container, the container is the only boundary.", Name: "Codex", ModelHint: "model/list", ModelHelp: "Models from your Codex login. Requires CLI 0.167+. Native sandbox approvals; exo command allowlist is not enforced.", New: func(h Host) Runner { return &Codex{host: h} }, CheckModel: func(string) error { return nil }, AgentsFile: true},
	"claude": {
		QuotaDispatch: true,
		Name:          "Claude Code", ModelHint: "haiku",
		ModelHelp: "Aliases follow the newest version. Any model ID Claude Code takes works too.",
		Fields: []fields.Field{{Key: "subagent_model", Label: "Subagent model", Kind: fields.Text, Placeholder: "Default",
			Suggest: claudeModels, CheckText: ValidModel,
			Help: "Every subagent in Claude Code chats uses this, including Explore and Plan. Leave it empty to use each " +
				"subagent's own default. Running agents pick it up when they next start."}},
		New:        func(h Host) Runner { return &Claude{host: h, procs: map[string]*claudeProc{}} },
		CheckModel: func(string) error { return nil },
	},
	"pi": {
		Name: "pi", ModelHint: "provider/model",
		ModelHelp: "Models from pi --list-models: providers you signed in to with pi, and local ones in its models.json.",
		New:       func(h Host) Runner { return &Pi{host: h} },
		CheckModel: func(m string) error {
			if provider, id, _ := strings.Cut(m, "/"); provider == "" || id == "" {
				return fmt.Errorf("pi models are written provider/model, got %q", m)
			}
			return nil
		},
		AgentsFile: true,
	},
}

// Kind is what the core knows about an agent without naming it.
type Kind struct {
	QuotaDispatch bool
	// Name is what the settings page and the usage meter call the agent.
	Name string
	// Notice is an adapter limitation shown for every chat.
	Notice string
	// ModelHint is the placeholder for a roster slot's model, and ModelHelp
	// says where the suggestions come from.
	ModelHint string
	ModelHelp string
	// Fields are the agent's own settings, drawn on the Agents page. Their
	// values reach the adapter in Settings.Values.
	Fields []fields.Field
	New    func(Host) Runner
	// CheckModel rejects a model name the agent can't run. Every name has
	// already passed ValidModel.
	CheckModel func(model string) error
	// AgentsFile means the agent reads AGENTS.md, so worktrees link it.
	AgentsFile bool
}

// New builds every adapter.
func New(h Host) map[string]Runner {
	out := map[string]Runner{}
	for name, k := range Kinds {
		out[name] = k.New(h)
	}
	return out
}

// ErrSubscriptionRequired stops unattended dispatch before a billed turn starts.
var ErrSubscriptionRequired = errors.New("automatic dispatch requires a subscription login")

// Runner is one adapter.
type Runner interface {
	// Text runs an isolated one-off request, without project context or tools.
	Text(ctx context.Context, model, system, prompt string) (string, Turn, error)
	Send(c Chat, msgs []Msg, text string, images []Image) (session string, err error)
	Answer(c Chat, ask string, a Answer) error
	Stop(c Chat) error
	Forget(chatID string)
	Raw(c Chat) (name string, data []byte, err error)
	// Models lists what the settings page suggests for a roster slot.
	Models() ([]string, error)
	// Efforts lists the reasoning efforts a model takes, from lowest, in the
	// folder a chat runs in.
	Efforts(model, directory string) ([]string, error)
	// DefaultEffort returns the effective default, or empty when unknown.
	DefaultEffort(model, directory string) (string, error)
}

// Chat is what an adapter knows of a chat.
type Chat struct {
	SubscriptionOnly bool
	ID               string
	Model            string
	Effort           string
	Session          string
	// CheckPolicy is the effective guidance for this send and any fresh briefing.
	CheckPolicy string
	// Worktree is the chat's, and Dir the project's folder inside it, where the
	// agent works.
	Worktree string
	Dir      string
	// Servers are the MCP servers exo gives this chat besides its own.
	Servers []ManagedServer
	// Logs holds the chat's raw transcripts, for a session the agent has lost.
	Logs string
	// Fork makes the next run a copy of Session, leaving that one alone.
	Fork bool
	// Totals is the last reading of Claude Code's per-model counters.
	Totals map[string]Turn
}

// Host is what the core does for adapters.
type Host interface {
	// Event reports on a chat.
	Event(chat string, e Event)
	// Sandbox is where a chat's commands run.
	Sandbox(chat string) (Sandbox, error)
	// Prompt is the system prompt for a chat, fixed when it first starts so
	// resuming keeps the cached history.
	Prompt(chat Chat, session string, resume bool) (string, error)
	// Allowed is the shell command prefixes the chat runs without asking, exo's
	// own and its project's, and exo's MCP tools by whether they do.
	Allowed(chat string) ([]string, map[string]bool)
	// MCP is exo's MCP server as a chat sees it, and the chat's token. Chat ""
	// is for an agent every chat shares.
	MCP(chat string) (url, token string)
	// ToolInput is what a tool row keeps of a call's input.
	ToolInput(name string, input json.RawMessage) string
	SetQuota(chat string, q Quota)
	// ClaudeHomes are every folder that may hold Claude Code sessions.
	ClaudeHomes() []string
	// Settings are for the named agent.
	Settings(agent string) Settings
}

// Settings are the parts of exo's config adapters read.
type Settings struct {
	// Home is exo's own folder, for state that outlives a restart.
	Home string
	// IdleMinutes is how long an agent process waits for a follow-up.
	IdleMinutes int
	// ClaudeMode is Claude Code's permission mode for every turn.
	ClaudeMode string
	// Values are the agent's own settings, by the keys of its Kind's Fields.
	Values map[string]any
}

// text is a text setting, or "" when it's unset.
func (s Settings) text(key string) string {
	v, _ := s.Values[key].(string)
	return v
}

// Sandbox is where one chat's commands run. Paths inside are the same as on
// this machine.
type Sandbox interface {
	// Start gets the sandbox ready. The first time can take minutes.
	Start() error
	// Command runs args in dir inside. env adds to the sandbox's own.
	Command(dir string, env []string, args ...string) (*exec.Cmd, error)
	// Exo is the exo binary inside, for Claude Code's hooks.
	Exo() (string, error)
	// ClaudeEnv signs Claude Code in, or says why it can't be.
	ClaudeEnv() ([]string, error)
	// ClaudeHome is the folder here holding the chat's Claude Code sessions.
	ClaudeHome() string
	// CodexHome is the folder here holding the chat's private Codex state, or
	// "" when Codex uses the person's own.
	CodexHome() string
	// PiHome is the folder here, and its path inside, holding the chat's
	// private pi state, or both "" when pi uses the person's own.
	PiHome() (here, inside string)
	// Contained is whether commands run apart from this machine.
	Contained() bool
}

// Event is how an adapter reports. Msg replaces the current assistant message.
type Event struct {
	Notice   string
	Kind     string // session | update | phase | ask | ask_done | end
	Session  string
	Msg      *Msg
	Phase    Phase // what the model is producing, for a phase event
	Ask      *Ask
	AskID    string
	Decision string // allow or deny when an approval was answered
	Turns    []Turn
	Totals   map[string]Turn
	Err      string
	Stopped  bool
	// Context is the prompt size at the end of the turn, when the adapter knows it.
	Context int64
}

// Phase is what the model is producing during a turn, as far as the adapter
// can tell. Running tools are on the message already, so a phase covers the
// time around them. Tool names the call a calling phase is writing, if known.
type Phase struct {
	Kind string `json:"kind"`
	Tool string `json:"tool,omitempty"`
}

// Phase kinds. Waiting is a request out with nothing back yet.
const (
	PhaseWaiting  = "waiting"
	PhaseThinking = "thinking"
	PhaseWriting  = "writing"
	PhaseCalling  = "calling"
)

// ModelReview is one review stage's assessment of an approval request.
// Outcome is "allow", or "deferred" or "unavailable" to pass it on.
type ModelReview struct {
	Stage     string   `json:"stage"`
	Safety    *float64 `json:"safety,omitempty"`
	Threshold float64  `json:"threshold"`
	Outcome   string   `json:"outcome"`
	Reason    string   `json:"reason,omitempty"`
	// Summary is the stage's sentence on what the request does and its risks.
	Summary string `json:"summary,omitempty"`
}

// Reviews are the stages a request went through, in order. Only the last
// can allow it: a stage that allows ends the review.
type Reviews []ModelReview

// Approval is the stage that allowed the request, or nil.
func (r Reviews) Approval() *ModelReview {
	if n := len(r); n > 0 && r[n-1].Outcome == "allow" {
		return &r[n-1]
	}
	return nil
}

type Tool struct {
	Arguments   string `json:"-"` // structured payload for the audit ledger
	Cwd         string `json:"-"`
	Description string `json:"description,omitempty"`
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Input       string `json:"input,omitempty"`
	Output      string `json:"output,omitempty"`
	Error       bool   `json:"error,omitempty"`
	// Start and End are when the tool ran, in ms. Either is 0 if unknown.
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`

	ModelReviews Reviews `json:"model_reviews,omitempty"`
}

type Msg struct {
	Role   string   `json:"role"`
	Text   string   `json:"text"`
	Time   int64    `json:"time"`
	Model  string   `json:"model,omitempty"`
	Images []string `json:"images,omitempty"`
	Tools  []Tool   `json:"tools,omitempty"`
	// Auto marks a message exo sent, not the person.
	Auto bool `json:"auto,omitempty"`
	// Why says what an Auto message is for, like "checks" or "calls", so the
	// UI can label it. Messages from before it was recorded have none.
	Why string `json:"why,omitempty"`
	// Context is what was attached from the tray. The agent got it before Text.
	Context []ContextItem `json:"context,omitempty"`
	// Picked is the options the person chose from the agent's proposal. The
	// agent got them before Text.
	Picked []string `json:"picked,omitempty"`
	// Codeword marks a message the send codeword sent, so maybe dictated.
	Codeword bool `json:"codeword,omitempty"`
	// Voice marks a message spoken through exo's voice route, whose reply is read aloud.
	Voice bool `json:"voice,omitempty"`
}

// ContextItem is one attachment. Kind is "map", a symbol map of the project's
// code, or "file", whose Path is relative to the repo root.
type ContextItem struct {
	Kind   string `json:"kind"`
	Path   string `json:"path,omitempty"`
	Label  string `json:"label,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Err    string `json:"err,omitempty"`
}

type Image struct {
	Mime string `json:"mime"`
	Data string `json:"data"`
}

// Ask describes an action awaiting review. CallID correlates a harness
// approval with execution when its protocol supplies a tool use ID.
type Ask struct {
	ID       string          `json:"id"`
	CallID   string          `json:"-"`
	Kind     string          `json:"kind"`
	Tool     string          `json:"tool"`
	Server   string          `json:"server,omitempty"`
	Args     json.RawMessage `json:"args,omitempty"`
	Detail   string          `json:"detail,omitempty"`
	Cwd      string          `json:"cwd,omitempty"`
	Boundary string          `json:"boundary,omitempty"`
	Scope    string          `json:"scope,omitempty"`
	DenyOnly bool            `json:"deny_only,omitempty"`
	// Prefix is what allowing a shell command for the rest of the chat would
	// allow; the core fills it in.
	Prefix string `json:"prefix,omitempty"`

	ModelReviews Reviews `json:"model_reviews,omitempty"`
}

func NewAsk(id, tool string, args json.RawMessage) Ask {
	q := Ask{ID: id, Tool: tool, Args: args, Kind: "tool"}
	switch strings.ToLower(tool) {
	case "bash":
		q.Kind = "shell"
	case "read", "grep", "glob", "find", "ls", "edit", "write", "multiedit", "notebookedit":
		q.Kind = "file"
	case "websearch", "webfetch":
		q.Kind = "web"
	case "permissions":
		q.Kind, q.Scope = "permissions", "turn"
	default:
		if name, ok := strings.CutPrefix(tool, "mcp__"); ok {
			q.Server, _, _ = strings.Cut(name, "__")
			q.Kind = "mcp"
		}
	}
	return q
}

type Answer struct {
	Decision string `json:"decision"` // allow | deny
}

func (a Answer) Valid() bool { return a.Decision == "allow" || a.Decision == "deny" }

// ManagedServer is an MCP server exo gives a chat besides its own: a stdio command,
// resolved for where the chat runs, or an HTTP URL. Agents know its tools as
// mcp__<Name>__<tool>.
type ManagedServer struct {
	Name    string
	Command []string
	URL     string
	// Token sends the chat's exo token with each request, for a server exo
	// relays through its own HTTP.
	Token bool
	// Allowed are the tools that run without asking. The rest go to review.
	Allowed []string
}

// preapprovedTool says whether a call needs no one's approval: exo's own tools
// by their policy, and another server's by what the person allowed for it.
func preapprovedTool(c Chat, tools map[string]bool, server, tool string) bool {
	if server == MCPServer {
		return tools[tool]
	}
	for _, s := range c.Servers {
		if s.Name == server {
			return slices.Contains(s.Allowed, tool)
		}
	}
	return false
}

// Billing says whether a turn's cost is real money.
const (
	BillingAPI          = "api"
	BillingSubscription = "subscription"
)

// Turn is one model's share of one agent turn.
type Turn struct {
	QuotaReading *Quota `json:"-"` // Optional subscription snapshot from a one-off text call.
	// Agent preserves attribution when a chat moves to another adapter.
	Agent       string  `json:"agent,omitempty"`
	Time        int64   `json:"time,omitempty"`
	Model       string  `json:"model,omitempty"`
	Billing     string  `json:"billing,omitempty"`
	Cost        float64 `json:"cost"`
	CostUnknown bool    `json:"cost_unknown,omitempty"`
	Input       int64   `json:"input"`
	Output      int64   `json:"output"`
	CacheRead   int64   `json:"cache_read"`
	CacheWrite  int64   `json:"cache_write"`
}

// Tokens leaves out cache reads, which can outnumber everything else a hundred
// to one while costing a tenth as much.
func (t Turn) Tokens() int64 { return t.Input + t.Output + t.CacheWrite }

// QuotaWindow is how much of a subscription limit is used, from 0 to 1.
type QuotaWindow struct {
	Agent  string  `json:"agent,omitempty"`
	Name   string  `json:"name"`
	Used   float64 `json:"used"`
	Resets int64   `json:"resets"`
}

// Quota is the latest reading. Claude Code reports it with each turn, so it only
// moves while Claude chats run.
type Quota struct {
	ByAgent map[string]Quota `json:"by_agent,omitempty"`
	Status  string           `json:"status"`
	Windows []QuotaWindow    `json:"windows"`
}

// MCPServer is the name agents know exo's MCP server by.
const MCPServer = "exo"

// A model string becomes a command-line value, so it can't start with a dash.
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/~\[\]@+-]*$`)

// ValidModel rejects a model name no agent could be given.
func ValidModel(m string) error {
	if !modelRe.MatchString(m) {
		return fmt.Errorf("%q is not a valid model name", m)
	}
	return nil
}

// Env hides a parent Claude Code session, whose variables would otherwise make
// a child act as its subprocess.
func Env() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDE") {
			out = append(out, kv)
		}
	}
	return out
}

// Summarize renders tool input for an approval card or a transcript row.
func Summarize(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) == nil {
		for _, k := range []string{"command", "file_path", "path", "url", "pattern", "query", "description"} {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return tail(string(input), inputTail)
}

// toolDescription retains a human-readable purpose alongside the executable input.
func toolDescription(input json.RawMessage) string {
	var v struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(input, &v)
	return v.Description
}

// toolText is a tool result's text, given as a string or as content parts.
func toolText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return tail(s, toolTail)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return tail(b.String(), toolTail)
}

// How much of a long output adapters keep, in bytes from the end. The core's
// own limits are in git.go.
const (
	inputTail = 600  // a tool call's input in a chat
	msgTail   = 2000 // one message in a handed-over transcript, or an agent's errors
	toolTail  = 4000 // a tool's output in a chat
)

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		// The cut can land inside a multi-byte character.
		return "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

func nowMs() int64 { return time.Now().UnixMilli() }

func intersectEfforts(a, b []string) []string {
	out := []string{}
	for _, level := range a {
		if slices.Contains(b, level) {
			out = append(out, level)
		}
	}
	return out
}

// TranscriptPreamble is the janky fallback when a backend no longer has a
// session: a new one starts with the log pasted in.
func TranscriptPreamble(msgs []Msg) string {
	var b strings.Builder
	b.WriteString("This continues an earlier conversation whose session is gone. Its log follows.\n\n")
	if len(msgs) > preambleMsgs {
		msgs = msgs[len(msgs)-preambleMsgs:]
	}
	for _, m := range msgs {
		fmt.Fprintf(&b, "%s: %s\n\n", m.Role, tail(m.Text, msgTail))
	}
	b.WriteString("End of log. New message:\n\n")
	return b.String()
}

// preambleMsgs is how many of the last messages a handed-over transcript keeps.
const preambleMsgs = 40
