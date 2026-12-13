package app

// exo's MCP server is also a gateway to outside services. exo holds their
// credentials in ~/.exo/secrets.json and makes the calls itself, so an agent
// never sees a key, and each tool has a policy for how a call runs:
//
//   - allow: it runs without asking.
//   - prompt: the harness asks, the same as for any other tool.
//   - approve: exo holds the call and the agent ends its turn. exo's review
//     stages may approve it (see review.go); otherwise the person approves or
//     declines it on a card in exo, which the harness's own auto-approval
//     can't reach. The outcome arrives as the next message.
//   - hidden: agents aren't offered the tool.
//
import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"exocortex/agent"
	"exocortex/internal/history"
	"exocortex/internal/jsonfile"
)

const (
	PolicyAllow   = "allow"
	PolicyPrompt  = "prompt"
	PolicyApprove = "approve"
	PolicyHidden  = "hidden"
)

var policies = []string{PolicyAllow, PolicyPrompt, PolicyApprove, PolicyHidden}

// gatewayTool is one tool an integration offers. Run gets the chat the call
// came from.
type gatewayTool struct {
	Name        string
	Description string
	Schema      map[string]any
	Policy      string
	// Policies limits what settings may choose. Without it, any policy.
	Policies []string
	ReadOnly bool
	// Hold checks a call before it is held and describes it for the card.
	// Without one the card shows the raw arguments. Args it returns replace
	// the agent's, so Run gets them once the call is approved.
	Hold func(a *App, chat string, args json.RawMessage) (Call, error)
	Run  func(a *App, chat string, args json.RawMessage) (string, error)
}

// integration is a service exo calls for agents. One with a secret is on once
// the secret is saved, and Chats can limit which chats are offered it.
type integration struct {
	Name   string
	Title  string
	Secret string
	Chats  func(a *App, chat string) bool
	Tools  []gatewayTool
}

var integrations = []integration{
	{Name: "runpod", Title: "SkyPilot", Tools: []gatewayTool{skyGPUsTool}},
	{Name: "runpod", Title: "SkyPilot", Secret: runpodSecret, Tools: skyTools},
	{Name: "host", Title: "Home's machine", Chats: (*App).contained, Tools: hostTools},
	{Name: "preview", Title: "Preview server", Tools: previewTools},
	{Name: "services", Title: "Project services", Tools: serviceTools},
	{Name: "guide", Title: "Project guide", Chats: (*App).isGuide, Tools: guideTools},
}

func (in integration) on(secrets map[string]string) bool {
	return in.Secret == "" || secrets[in.Secret] != ""
}

// Call is a gateway tool call held for the person. Decision is "allow" or
// "deny" once they choose, and the agent hears back when all are chosen.
// Running marks approved calls until the agent has been told how they went.
type Call struct {
	Ask
	Title    string `json:"title"`
	Decision string `json:"decision,omitempty"`
	Running  bool   `json:"running,omitempty"`
}

const callHeld = "Held for approval in exo. End your turn now without writing anything more; " +
	"whether it was approved, and the result, arrives as your next message."

func secretsPath() string { return filepath.Join(exoHome(), "secrets.json") }

func readSecrets() map[string]string {
	m := map[string]string{}
	_ = jsonfile.Read(secretsPath(), &m)
	return m
}

var secretsMu sync.Mutex

// saveSecret sets or, given "", removes one secret. The file is private, and
// replaced whole so a crash never leaves half of it.
func saveSecret(name, value string) error {
	secretsMu.Lock()
	defer secretsMu.Unlock()
	m := readSecrets()
	if value == "" {
		delete(m, name)
	} else {
		m[name] = value
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(exoHome(), 0o700); err != nil {
		return err
	}
	tmp := secretsPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, secretsPath())
}

// gatewayTools is every tool of the integrations that are on, for any chat.
func (a *App) gatewayTools() []gatewayTool {
	return a.toolsWhere(func(integration) bool { return true })
}

// chatTools is the tools offered to one chat.
func (a *App) chatTools(chat string) []gatewayTool {
	return a.toolsWhere(func(in integration) bool { return in.Chats == nil || in.Chats(a, chat) })
}

func (a *App) toolsWhere(offered func(integration) bool) []gatewayTool {
	secrets := readSecrets()
	var out []gatewayTool
	for _, in := range integrations {
		if in.on(secrets) && offered(in) {
			out = append(out, in.Tools...)
		}
	}
	return out
}

func (t gatewayTool) allows(policy string) bool {
	return slices.Contains(policies, policy) && (t.Policies == nil || slices.Contains(t.Policies, policy))
}

func (a *App) policy(t gatewayTool) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if p := a.cfg.ToolPolicies[t.Name]; p != "" && t.allows(p) {
		return p
	}
	return t.Policy
}

func (a *App) gatewayList(chat string) []map[string]any {
	out := []map[string]any{}
	for _, t := range a.chatTools(chat) {
		policy := a.policy(t)
		if policy == PolicyHidden {
			continue
		}
		desc := t.Description
		if policy == PolicyApprove {
			desc += " exo holds the call for approval, so end your turn after making it."
		}
		out = append(out, map[string]any{"name": t.Name, "description": desc, "inputSchema": t.Schema,
			"annotations": map[string]any{"readOnlyHint": t.ReadOnly}})
	}
	return out
}

// harnessAllowed is exo's tools that the harness runs without asking. A held
// call only records the call, so it needs no harness approval either.
func (a *App) harnessAllowed() map[string]bool {
	out := map[string]bool{toolPropose: true, toolAsk: true, toolQueue: true, toolSearch: true, toolReadChat: true}
	for _, t := range a.gatewayTools() {
		if p := a.policy(t); p != PolicyHidden {
			out[t.Name] = p != PolicyPrompt
		}
	}
	return out
}

func (a *App) callGateway(chat, name string, args json.RawMessage) (result string, err error) {
	q := agent.NewAsk(pendingID(), name, args)
	q.Kind, q.Server, q.Boundary = "gateway", mcpServer, "host"
	tools := a.chatTools(chat)
	i := slices.IndexFunc(tools, func(t gatewayTool) bool { return t.Name == name })
	policy := PolicyHidden
	if i >= 0 {
		policy = a.policy(tools[i])
	}
	if policy == PolicyHidden {
		a.recordTool(chat, q, "policy")
		a.decideTool(chat, q, "deny", "policy")
		return "", fmt.Errorf("unknown tool %q", name)
	}
	t := tools[i]
	if policy == PolicyApprove {
		call := Call{Title: t.Name}
		if t.Hold != nil {
			call, err = t.Hold(a, chat, args)
			if err != nil {
				a.recordTool(chat, q, "policy")
				a.finishTool(chat, q.ID, "", err.Error())
				return "", err
			}
		}
		q.Cwd = call.Cwd
		q.Detail = call.Detail
		// Hold can pin what the card shows, such as a version, for Run to check.
		if call.Args != nil {
			q.Args = call.Args
		}
		if q.Detail == "" {
			q.Detail = "```json\n" + string(args) + "\n```"
		}
		if name == toolHostRun {
			q.Kind = "host_command"
		}
		call.Ask = q
		a.recordTool(chat, q, "review")
		reviewed := a.reviewed(q)
		a.mu.Lock()
		c, ok := a.chats[chat]
		if !ok || !c.open() {
			a.mu.Unlock()
			a.decideTool(chat, q, "expired", "lifecycle")
			return "", errors.New("the chat has ended")
		}
		if reviewed {
			c.reviewingCalls = append(slices.Clone(c.reviewingCalls), call)
			go a.finishCallReview(chat, *c, call)
		} else {
			c.deliverCall(call)
		}
		a.mu.Unlock()
		return fmt.Sprintf("%s (exo call %s)", callHeld, call.ID), nil
	}
	a.recordTool(chat, q, "policy")
	a.decideTool(chat, q, "allow", "policy")
	result, err = t.Run(a, chat, args)
	a.finishTool(chat, q.ID, result, errorText(err))
	return result, err
}

// Decide records the person's choice on a held call. Once every call the turn
// held is decided, the approved ones run and the agent hears how each went.
func (a *App) Decide(id, callID string, approve bool) error {
	lock := repoLock("chat:" + id)
	lock.Lock()
	defer lock.Unlock()
	a.mu.Lock()
	c, ok := a.chats[id]
	if !ok || !c.open() {
		a.mu.Unlock()
		return errors.New("no such chat")
	}
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		a.mu.Unlock()
		return errors.New("the agent is still working")
	}
	i := slices.IndexFunc(c.Calls, func(x Call) bool { return x.ID == callID })
	if i < 0 {
		a.mu.Unlock()
		return errors.New("that call isn't waiting any more")
	}
	if c.Calls[i].Decision != "" {
		a.mu.Unlock()
		return errors.New("that call is already decided")
	}
	c.Calls = slices.Clone(c.Calls)
	c.Calls[i].Decision = map[bool]string{true: "allow", false: "deny"}[approve]
	decided := c.Calls[i]
	ready := c.readyCalls()
	a.mu.Unlock()
	a.decideTool(id, decided.Ask, decided.Decision, "human")
	a.publish(id)
	if ready != nil {
		// Approved calls can take minutes, like a build on this machine, so
		// they run after the person's click returns.
		go a.finishCalls(id, ready)
	}
	return nil
}

// finishCalls runs the approved calls in order and tells the agent how each went.
func (a *App) finishCalls(id string, calls []Call) {
	var b strings.Builder
	for _, call := range calls {
		if call.Decision != "allow" {
			fmt.Fprintf(&b, "The person declined %s.\n\n", call.Title)
			continue
		}
		who := "The person"
		if call.ModelReviews.Approval() != nil {
			who = "exo's review"
		}
		out := ""
		err := a.logCall(call.ID, func(db *history.Store) error { return db.StartCall(call.ID, nowMs()) })
		if err == nil {
			out, err = a.runCall(id, call)
		}
		failure := ""
		if err != nil {
			failure = err.Error()
			fmt.Fprintf(&b, "%s approved %s, but it failed: %v\n\n", who, call.Title, err)
		} else {
			fmt.Fprintf(&b, "%s approved %s.\n\n%s\n\n", who, call.Title, out)
		}
		a.finishTool(id, call.ID, out, failure)
	}
	a.mu.Lock()
	if c, ok := a.chats[id]; ok {
		c.Calls = slices.Clone(c.Calls)
		for j := range c.Calls {
			c.Calls[j].Running = false
		}
	}
	a.mu.Unlock()
	if _, err := a.send(id, Reply{Text: strings.TrimSpace(b.String())}, whyCalls); err != nil {
		log.Printf("report calls to %s: %v", id, err)
		a.publish(id)
	}
}

func (a *App) runCall(id string, call Call) (string, error) {
	for _, t := range a.chatTools(id) {
		if t.Name == call.Tool && a.policy(t) != PolicyHidden {
			return t.Run(a, id, call.Args)
		}
	}
	return "", errors.New("its integration has been turned off")
}

// unansweredCalls tells the agent which held calls the person replied past.
func unansweredCalls(calls []Call) string {
	var titles []string
	for _, c := range calls {
		if c.Decision == "" {
			titles = append(titles, c.Title)
		}
	}
	if len(titles) == 0 {
		return ""
	}
	return "The person replied without approving what you held for them, so none of it ran: " + strings.Join(titles, "; ") + ".\n\n"
}

// ToolView is a gateway tool as settings shows it.
type ToolView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     string `json:"default"`
	Policy      string `json:"policy"`
	// Policies is what settings may choose from.
	Policies []string `json:"policies"`
	On       bool     `json:"on"`
}

// ToolViews is one integration's tools, by its name.
func (a *App) ToolViews(name string) []ToolView {
	secrets := readSecrets()
	out := []ToolView{}
	for _, in := range integrations {
		if in.Name != name {
			continue
		}
		for _, t := range in.Tools {
			desc, _, _ := strings.Cut(t.Description, ". ")
			choices := t.Policies
			if choices == nil {
				choices = policies
			}
			out = append(out, ToolView{t.Name, strings.TrimSuffix(desc, ".") + ".", t.Policy, a.policy(t), choices, in.on(secrets)})
		}
	}
	return out
}

// SetToolPolicy saves one tool's policy, or its default given "". Chats started
// from now on get it; a running Claude chat keeps the harness rules it began with.
func (a *App) SetToolPolicy(name, policy string) error {
	var tool *gatewayTool
	for _, in := range integrations {
		for i, t := range in.Tools {
			if t.Name == name {
				tool = &in.Tools[i]
			}
		}
	}
	if tool == nil {
		return fmt.Errorf("unknown tool %q", name)
	}
	if !tool.allows(policy) && policy != "" {
		return fmt.Errorf("%s can't use the %q policy", name, policy)
	}
	if policy == tool.Policy {
		policy = ""
	}
	set := func(c *Config) {
		if policy == "" {
			delete(c.ToolPolicies, name)
			return
		}
		if c.ToolPolicies == nil {
			c.ToolPolicies = map[string]string{}
		}
		c.ToolPolicies[name] = policy
	}
	if err := updateConfig(set); err != nil {
		return err
	}
	a.mu.Lock()
	set(&a.cfg)
	a.mu.Unlock()
	return nil
}

// object is a tool's input schema. Claude Code rejects every tool of a server
// whose list has a null required, so a tool with no required argument omits it.
func object(required []string, props map[string]any) map[string]any {
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}
