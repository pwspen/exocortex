package app

// exo serves its own tools for offering options, the same to every harness, so
// agents ask in one way and the person answers in one place.
// A call doesn't wait for the person: it checks the input, keeps the options
// under a short id and tells the agent to end its turn. The reply carries the
// id, and exo finds it in the turn's tool output when the turn ends. That works
// however the harness wraps the call. The person's
// picks arrive as the next message, along with anything they write.
//
// The same server is the gateway to outside services: see gateway.go.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/agent"
)

const (
	maxOptions  = 5
	toolPropose = "propose"
	toolAsk     = "ask"
	toolQueue   = "queue"
)

// Proposal is the options a turn ended on, waiting for the person to pick.
// Plan means picking starts implementing.
type Proposal struct {
	Plan     bool     `json:"plan,omitempty"`
	Question string   `json:"question,omitempty"`
	Multi    bool     `json:"multi,omitempty"`
	Options  []Option `json:"options"`
}

var mcpTools = []map[string]any{
	{
		"name":        toolQueue,
		"description": "Propose future work when a prerequisite displaces the original goal or the person clearly defers it. Give a title and a self-contained abstract: intended outcome, why, decisions and any blocker. Saves a pending human approval request linked to this chat immediately. This never approves work or starts a chat. Unlike ask/propose, continue your turn within its already approved scope.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"title", "abstract"}, "properties": map[string]any{
			"title":    map[string]any{"type": "string", "maxLength": 300},
			"abstract": map[string]any{"type": "string", "maxLength": 30000},
		}},
	},
	{
		"name": toolPropose,
		"description": "Offer the person 1-3 plans, ordered from a focused fix to broader structural improvements, to implement and end your turn. Picking one or more switches the chat to implementing. " +
			"Their pick, and any note, arrives as your next message.",
		"inputSchema": optionSchema("plans", "title"),
		"annotations": map[string]any{"readOnlyHint": true},
	},
	{
		"name": toolAsk,
		"description": "Ask the person a clarifying question with 1-5 options and end your turn. It doesn't change the mode. " +
			"Their pick, and any note, arrives as your next message.",
		"inputSchema": optionSchema("options", "label"),
		"annotations": map[string]any{"readOnlyHint": true},
	},
}

func optionSchema(list, name string) map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{list},
		"properties": map[string]any{
			"question": map[string]any{"type": "string", "description": "What the person is choosing."},
			"multi":    map[string]any{"type": "boolean", "description": "Let the person pick more than one."},
			list: map[string]any{"type": "array", "minItems": 1, "maxItems": map[bool]int{true: 3, false: maxOptions}[list == "plans"], "items": map[string]any{
				"type": "object", "required": []string{name, "detail"},
				"properties": map[string]any{
					name:     map[string]any{"type": "string", "description": "A few words."},
					"detail": map[string]any{"type": "string", "description": "Markdown. About three paragraphs for a single option, a couple of sentences each for five."},
				},
			}},
		},
	}
}

// parseProposal reads a call to one of exo's tools, by its bare name.
func parseProposal(tool string, input []byte) (Proposal, error) {
	var in struct {
		Question string `json:"question"`
		Multi    bool   `json:"multi"`
		Plans    []struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"plans"`
		Options []struct {
			Label  string `json:"label"`
			Detail string `json:"detail"`
		} `json:"options"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return Proposal{}, fmt.Errorf("invalid arguments: %w", err)
	}
	p := Proposal{Plan: tool == toolPropose, Question: in.Question, Multi: in.Multi}
	switch tool {
	case toolPropose:
		for _, o := range in.Plans {
			p.Options = append(p.Options, Option{Label: o.Title, Description: o.Detail})
		}
	case toolAsk:
		for _, o := range in.Options {
			p.Options = append(p.Options, Option{Label: o.Label, Description: o.Detail})
		}
	default:
		return Proposal{}, fmt.Errorf("unknown tool %q", tool)
	}
	limit := maxOptions
	if p.Plan {
		limit = 3
	}
	if len(p.Options) == 0 || len(p.Options) > limit {
		return Proposal{}, fmt.Errorf("give 1-%d options, not %d", limit, len(p.Options))
	}
	for i, o := range p.Options {
		if strings.TrimSpace(o.Label) == "" {
			return Proposal{}, fmt.Errorf("option %d has no title", i+1)
		}
		if p.Plan && strings.TrimSpace(o.Description) == "" {
			return Proposal{}, fmt.Errorf("plan %d needs a self-contained abstract in detail", i+1)
		}
		p.Options[i].Value = fmt.Sprint(i)
	}
	return p, nil
}

// exoTool returns the bare name of one of exo's tools as a harness names it:
// mcp__exo__propose in Claude Code and pi.
func exoTool(name string) (string, bool) {
	for _, prefix := range []string{"mcp__" + mcpServer + "__", mcpServer + "_"} {
		if bare, ok := strings.CutPrefix(name, prefix); ok && (bare == toolPropose || bare == toolAsk) {
			return bare, true
		}
	}
	return "", false
}

// pending holds what calls offered or held until their turn ends and claims
// them. One a stopped turn never claims is dropped once it's older than the
// keep its next caller passes, which is Limits.PendingHours.
type pending[T any] struct {
	mu sync.Mutex
	m  map[string]pendingItem[T]
}

type pendingItem[T any] struct {
	v  T
	at time.Time
}

func pendingID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (ps *pending[T]) add(v T, keep time.Duration) string {
	id := pendingID()
	ps.put(id, v, keep)
	return id
}

func (ps *pending[T]) put(id string, v T, keep time.Duration) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.m == nil {
		ps.m = map[string]pendingItem[T]{}
	}
	for k, old := range ps.m {
		if time.Since(old.at) > keep {
			delete(ps.m, k)
		}
	}
	ps.m[id] = pendingItem[T]{v, time.Now()}
}

func (ps *pending[T]) take(id string) (T, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	v, ok := ps.m[id]
	delete(ps.m, id)
	return v.v, ok
}

// claim takes everything a finished turn's tools refer to, in order.
func (ps *pending[T]) claim(m Msg, ref *regexp.Regexp) []T {
	var found []T
	for _, t := range m.Tools {
		for _, r := range ref.FindAllStringSubmatch(t.Output, -1) {
			if v, ok := ps.take(r[1]); ok {
				found = append(found, v)
			}
		}
	}
	return found
}

var proposalRef = regexp.MustCompile(`\(exo proposal ([0-9a-f]{12})\)`)

// toolInput is the input a tool row keeps. exo's own tools keep all of it,
// since the proposal is read back from it.
func toolInput(name string, input json.RawMessage) string {
	if _, ok := exoTool(name); ok {
		return string(input)
	}
	return agent.Summarize(input)
}

// turnProposal is the last proposal a finished turn's tools made, if any.
func turnProposal(ps *pending[Proposal], m Msg) *Proposal {
	found := ps.claim(m, proposalRef)
	if len(found) == 0 {
		return nil
	}
	return &found[len(found)-1]
}

// pickedText is what the agent receives for the person's picks, before their own text.
func pickedText(p Proposal, picks []int) string {
	var b strings.Builder
	for _, i := range picks {
		if i >= 0 && i < len(p.Options) {
			o := p.Options[i]
			fmt.Fprintf(&b, "Picked: %s\n%s\n\n", o.Label, o.Description)
		}
	}
	if b.Len() == 0 {
		return "The person didn't pick any of the options.\n\n"
	}
	return b.String()
}

const mcpDone = "Shown to the person. End your turn now without writing anything more; their choice, and any note, arrives as your next message."

func (a *App) pendingKeep() time.Duration {
	return time.Duration(a.limits().PendingHours) * time.Hour
}

func mcpURL(listen string) string { return "http://" + listen + "/mcp" }

// serveMCP is a minimal streamable-HTTP MCP server. Every reply is a single
// JSON response, which the spec allows in place of a stream.
func (a *App) serveMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "MCP takes POST", http.StatusMethodNotAllowed)
		return
	}
	chat, ok := mcpChat(r)
	if !ok {
		http.Error(w, "exo's MCP server needs the token exo gave this agent", http.StatusUnauthorized)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMCPBody)).Decode(&req); err != nil {
		http.Error(w, "bad JSON-RPC request", http.StatusBadRequest)
		return
	}
	if req.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rpcErr := a.mcpCall(chat, req.Method, req.Params)
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if rpcErr != nil {
		out["error"] = rpcErr
	} else {
		out["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// mcpCall answers one request from an agent.
func (a *App) mcpCall(chat, method string, params json.RawMessage) (result any, rpcErr map[string]any) {
	switch method {
	case "initialize":
		var p struct {
			Version string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Version == "" {
			p.Version = "2025-06-18"
		}
		return map[string]any{"protocolVersion": p.Version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": mcpServer, "version": "1"}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools := slices.Clone(mcpTools)
		if c, ok := a.chat(chat); ok && c.Role == roleGuide {
			tools = slices.DeleteFunc(tools, func(tool map[string]any) bool { return tool["name"] == toolPropose })
			for i, tool := range tools {
				if tool["name"] == toolQueue {
					tools[i] = maps.Clone(tool)
					tools[i]["description"] = "File a commit-sized project task for human approval. Give a title and a self-contained abstract with the intended outcome, motivation and acceptance criteria."
				}
			}
		}
		return map[string]any{"tools": append(append(tools, searchTool, readChatTool), a.gatewayList(chat)...)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Name == toolPropose {
			if c, ok := a.chat(chat); ok && c.Role == roleGuide {
				return toolResult("", fmt.Errorf("use queue to file tasks for a separate worker")), nil
			}
		}
		switch p.Name {
		case toolReadChat, toolSearch, toolQueue, toolPropose, toolAsk:
			q := agent.NewAsk(pendingID(), p.Name, p.Arguments)
			q.Kind, q.Server, q.Boundary = "gateway", mcpServer, "host"
			a.recordTool(chat, q, "policy")
			a.decideTool(chat, q, "allow", "policy")
			defer func() {
				if body, ok := result.(map[string]any); ok {
					out, _ := json.Marshal(body["content"])
					failure := ""
					if body["isError"] == true {
						failure = string(out)
					}
					a.finishTool(chat, q.ID, string(out), failure)
				}
			}()
		}
		switch p.Name {
		case toolReadChat:
			return toolResult(a.readChatCall(chat, p.Arguments)), nil
		case toolSearch:
			return toolResult(a.searchCall(chat, p.Arguments)), nil
		case toolQueue:
			var in struct {
				Title    string `json:"title"`
				Abstract string `json:"abstract"`
			}
			if err := json.Unmarshal(p.Arguments, &in); err != nil {
				return toolResult("", err), nil
			}
			w, err := a.proposeWork(chat, in.Title, in.Abstract)
			return toolResult("Work request "+w.ID+" saved for human approval. Continue only within your already approved scope.", err), nil
		case toolPropose, toolAsk:
		default:
			return toolResult(a.callGateway(chat, p.Name, p.Arguments)), nil
		}
		prop, err := parseProposal(p.Name, p.Arguments)
		if err != nil {
			return toolResult("", err), nil
		}
		return toolResult(fmt.Sprintf("%s (exo proposal %s)", mcpDone, a.proposed.add(prop, a.pendingKeep())), nil), nil
	}
	return nil, map[string]any{"code": -32601, "message": "method not found: " + method}
}

func toolResult(text string, err error) map[string]any {
	if err != nil {
		text = err.Error()
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": err != nil}
}
