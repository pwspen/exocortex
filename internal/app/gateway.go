package app

// exo's MCP server is also a gateway to outside services. exo holds their
// credentials in ~/.exo/secrets.json and makes the calls itself, so an agent
// never sees a key, and each tool has a policy for how a call runs:
//
//   - allow: it runs without asking.
//   - prompt: the harness asks, the same as for any other tool.
//   - approve: exo holds the call and the agent ends its turn. The person
//     approves or declines it on a card in exo, which the harness's own
//     auto-approval can't reach, and the outcome arrives as the next message.
//   - hidden: agents aren't offered the tool.
//
// A held call is found in the turn's tool output the same way as a proposal
// (see mcp.go), which is how it reaches the right chat in either harness.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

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
	// Without one the card shows the raw arguments.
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
	{Name: "host", Title: "This machine", Chats: (*App).contained, Tools: hostTools},
}

func (in integration) on(secrets map[string]string) bool {
	return in.Secret == "" || secrets[in.Secret] != ""
}

// Call is a gateway tool call held for the person. Decision is "approve" or
// "decline" once they choose, and the agent hears back when all are chosen.
// Running marks approved calls until the agent has been told how they went.
type Call struct {
	ID       string          `json:"id"`
	Tool     string          `json:"tool"`
	Title    string          `json:"title"`
	Detail   string          `json:"detail,omitempty"`
	Args     json.RawMessage `json:"args"`
	Decision string          `json:"decision,omitempty"`
	Running  bool            `json:"running,omitempty"`
}

var callRef = regexp.MustCompile(`\(exo call ([0-9a-f]{12})\)`)

const callHeld = "Held for the person to approve in exo. End your turn now without writing anything more; " +
	"whether they approved it, and the result, arrives as your next message."

func secretsPath() string { return filepath.Join(exoHome(), "secrets.json") }

func readSecrets() map[string]string {
	m := map[string]string{}
	_ = jsonfile.Read(secretsPath(), &m)
	return m
}

// saveSecret sets or, given "", removes one secret. The file is private, and
// replaced whole so a crash never leaves half of it.
func saveSecret(name, value string) error {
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
			desc += " exo holds the call for the person to approve, so end your turn after making it."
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

func (a *App) callGateway(chat, name string, args json.RawMessage) (string, error) {
	tools := a.chatTools(chat)
	i := slices.IndexFunc(tools, func(t gatewayTool) bool { return t.Name == name })
	if i < 0 {
		return "", fmt.Errorf("unknown tool %q", name)
	}
	t := tools[i]
	switch a.policy(t) {
	case PolicyHidden:
		return "", fmt.Errorf("unknown tool %q", name)
	case PolicyApprove:
		call := Call{Title: t.Name, Detail: "```json\n" + string(args) + "\n```"}
		if t.Hold != nil {
			var err error
			if call, err = t.Hold(a, chat, args); err != nil {
				return "", err
			}
		}
		call.ID, call.Tool, call.Args = pendingID(), t.Name, args
		a.held.put(call.ID, call, a.pendingKeep())
		clean := a.chatRedactor(chat)
		row := history.Call{ID: call.ID, Chat: chat, Tool: t.Name, Title: clean(call.Title), Args: clean(string(args)), Held: nowMs()}
		a.logCall(call.ID, func(db *history.Store) error { return db.HoldCall(row) })
		return fmt.Sprintf("%s (exo call %s)", callHeld, call.ID), nil
	}
	return t.Run(a, chat, args)
}

// Decide records the person's choice on a held call. Once every call the turn
// held is decided, the approved ones run and the agent hears how each went.
func (a *App) Decide(id, callID string, approve bool) error {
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
	c.Calls[i].Decision = map[bool]string{true: "approve", false: "decline"}[approve]
	done := !slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Decision == "" })
	if done {
		for j := range c.Calls {
			c.Calls[j].Running = c.Calls[j].Decision == "approve"
		}
	}
	calls := slices.Clone(c.Calls)
	a.mu.Unlock()
	a.logCall(callID, func(db *history.Store) error { return db.DecideCall(callID, calls[i].Decision, nowMs()) })
	a.publish(id)
	if done {
		// Approved calls can take minutes, like a build on this machine, so
		// they run after the person's click returns.
		go a.finishCalls(id, calls)
	}
	return nil
}

// finishCalls runs the approved calls in order and tells the agent how each went.
func (a *App) finishCalls(id string, calls []Call) {
	clean := a.chatRedactor(id)
	var b strings.Builder
	for _, call := range calls {
		if call.Decision != "approve" {
			fmt.Fprintf(&b, "The person declined %s.\n\n", call.Title)
			continue
		}
		out, err := a.runCall(id, call)
		failure := ""
		if err != nil {
			failure = err.Error()
			fmt.Fprintf(&b, "The person approved %s, but it failed: %v\n\n", call.Title, err)
		} else {
			fmt.Fprintf(&b, "The person approved %s.\n\n%s\n\n", call.Title, out)
		}
		a.logCall(call.ID, func(db *history.Store) error { return db.FinishCall(call.ID, nowMs(), clean(out), clean(failure)) })
	}
	a.mu.Lock()
	if c, ok := a.chats[id]; ok {
		for j := range c.Calls {
			c.Calls[j].Running = false
		}
	}
	a.mu.Unlock()
	if _, err := a.send(id, Reply{Text: strings.TrimSpace(b.String())}, true); err != nil {
		log.Printf("report calls to %s: %v", id, err)
		a.publish(id)
	}
}

func (a *App) runCall(id string, call Call) (string, error) {
	switch call.Tool {
	case "runpod_rent":
		return "", errors.New("request the rental again with sky_launch so the approval shows the SkyPilot configuration")
	case "runpod_stop":
		call.Tool = "sky_down"
	case "runpod_gpus":
		call.Tool = "sky_gpus"
	case "runpod_pods":
		call.Tool = "sky_status"
	}
	for _, t := range a.chatTools(id) {
		if t.Name == call.Tool {
			return t.Run(a, id, call.Args)
		}
	}
	return "", errors.New("its integration has been turned off")
}

// logCall updates a held call's row in the history log. A failure is only
// logged, so the log never stops a call the person decided.
func (a *App) logCall(id string, write func(*history.Store) error) {
	db, err := a.historyDB()
	if err == nil {
		err = write(db)
	}
	if err != nil {
		log.Printf("log call %s: %v", id, err)
	}
}

// chatRedactor cleans what the history log keeps about a chat's calls.
func (a *App) chatRedactor(id string) func(string) string {
	c, _ := a.chat(id)
	p, _ := a.project(c.Project)
	return a.redactor(p, c.Worktree).Clean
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

func migrateSkyPolicies(policies map[string]string) {
	for old, current := range map[string]string{
		"runpod_gpus": "sky_gpus", "runpod_rent": "sky_launch", "runpod_pods": "sky_status", "runpod_stop": "sky_down",
	} {
		if p := policies[old]; p != "" && policies[current] == "" && (current != "sky_launch" || skyTools[0].allows(p)) {
			policies[current] = p
		}
		delete(policies, old)
	}
}

func object(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "required": required, "properties": props}
}
