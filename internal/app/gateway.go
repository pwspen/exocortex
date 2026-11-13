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
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"exocortex/internal/jsonfile"
)

const (
	PolicyAllow   = "allow"
	PolicyPrompt  = "prompt"
	PolicyApprove = "approve"
	PolicyHidden  = "hidden"
)

var policies = []string{PolicyAllow, PolicyPrompt, PolicyApprove, PolicyHidden}

// gatewayTool is one tool an integration offers. Run gets the chat a held
// call came from, or "" when the call ran at once.
type gatewayTool struct {
	Name        string
	Description string
	Schema      map[string]any
	Policy      string
	ReadOnly    bool
	// Hold checks a call before it is held and describes it for the card.
	// Without one the card shows the raw arguments.
	Hold func(a *App, args json.RawMessage) (Call, error)
	Run  func(a *App, chat string, args json.RawMessage) (string, error)
}

// integration is an outside service. It is on once its secret is saved.
type integration struct {
	Name   string
	Title  string
	Secret string
	Tools  []gatewayTool
}

var integrations = []integration{
	{Name: "runpod", Title: "RunPod", Secret: runpodSecret, Tools: runpodTools},
}

// Call is a gateway tool call held for the person. Decision is "approve" or
// "decline" once they choose, and the agent hears back when all are chosen.
type Call struct {
	ID       string          `json:"id"`
	Tool     string          `json:"tool"`
	Title    string          `json:"title"`
	Detail   string          `json:"detail,omitempty"`
	Args     json.RawMessage `json:"args"`
	Decision string          `json:"decision,omitempty"`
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

// gatewayTools is every tool of the integrations that are on.
func (a *App) gatewayTools() []gatewayTool {
	secrets := readSecrets()
	var out []gatewayTool
	for _, in := range integrations {
		if secrets[in.Secret] != "" {
			out = append(out, in.Tools...)
		}
	}
	return out
}

func (a *App) policy(t gatewayTool) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if p := a.cfg.ToolPolicies[t.Name]; p != "" {
		return p
	}
	return t.Policy
}

func (a *App) gatewayList() []map[string]any {
	out := []map[string]any{}
	for _, t := range a.gatewayTools() {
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
	out := map[string]bool{toolPropose: true, toolAsk: true, toolSearch: true, toolReadChat: true}
	for _, t := range a.gatewayTools() {
		if p := a.policy(t); p != PolicyHidden {
			out[t.Name] = p != PolicyPrompt
		}
	}
	return out
}

func (a *App) callGateway(chat, name string, args json.RawMessage) (string, error) {
	tools := a.gatewayTools()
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
			if call, err = t.Hold(a, args); err != nil {
				return "", err
			}
		}
		call.ID, call.Tool, call.Args = pendingID(), t.Name, args
		a.held.put(call.ID, call, a.pendingKeep())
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
	c.Calls[i].Decision = map[bool]string{true: "approve", false: "decline"}[approve]
	done := !slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Decision == "" })
	calls := slices.Clone(c.Calls)
	a.mu.Unlock()
	a.publish(id)
	if !done {
		return nil
	}
	var b strings.Builder
	for _, call := range calls {
		if call.Decision != "approve" {
			fmt.Fprintf(&b, "The person declined %s.\n\n", call.Title)
			continue
		}
		out, err := a.runCall(id, call)
		if err != nil {
			fmt.Fprintf(&b, "The person approved %s, but it failed: %v\n\n", call.Title, err)
		} else {
			fmt.Fprintf(&b, "The person approved %s.\n\n%s\n\n", call.Title, out)
		}
	}
	_, err := a.send(id, Reply{Text: strings.TrimSpace(b.String())}, true)
	return err
}

func (a *App) runCall(id string, call Call) (string, error) {
	for _, t := range a.gatewayTools() {
		if t.Name == call.Tool {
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
	Integration string `json:"integration"`
	Description string `json:"description"`
	Default     string `json:"default"`
	Policy      string `json:"policy"`
	On          bool   `json:"on"`
}

func (a *App) ToolViews() []ToolView {
	secrets := readSecrets()
	out := []ToolView{}
	for _, in := range integrations {
		for _, t := range in.Tools {
			desc, _, _ := strings.Cut(t.Description, ". ")
			out = append(out, ToolView{t.Name, in.Title, strings.TrimSuffix(desc, ".") + ".", t.Policy, a.policy(t), secrets[in.Secret] != ""})
		}
	}
	return out
}

// SetToolPolicy saves one tool's policy, or its default given "". Chats started
// from now on get it; a running Claude chat keeps the harness rules it began with.
func (a *App) SetToolPolicy(name, policy string) error {
	known := false
	for _, in := range integrations {
		for _, t := range in.Tools {
			if t.Name == name {
				known = true
				if policy == t.Policy {
					policy = ""
				}
			}
		}
	}
	if !known {
		return fmt.Errorf("unknown tool %q", name)
	}
	if policy != "" && !slices.Contains(policies, policy) {
		return fmt.Errorf("unknown policy %q", policy)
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
