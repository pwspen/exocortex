package main

// exo serves its own tools for offering options, the same to every harness, so
// Claude Code and OpenCode ask in one way and the person answers in one place.
// A call doesn't wait for the person: it checks the input, keeps the options
// under a short id and tells the agent to end its turn. The reply carries the
// id, and exo finds it in the turn's tool output when the turn ends. That works
// however the harness wraps the call: OpenCode runs MCP tools from inside its
// own execute tool, so the transcript never has the input itself. The person's
// picks arrive as the next message, along with anything they write.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	mcpServer   = "exo"
	maxOptions  = 5
	toolPropose = "propose"
	toolAsk     = "ask"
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
		"name": toolPropose,
		"description": "Offer the person 1-5 plans to implement and end your turn. Picking one or more switches the chat to implementing. " +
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
			list: map[string]any{"type": "array", "minItems": 1, "maxItems": maxOptions, "items": map[string]any{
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
	if len(p.Options) == 0 || len(p.Options) > maxOptions {
		return Proposal{}, fmt.Errorf("give 1-%d options, not %d", maxOptions, len(p.Options))
	}
	for i, o := range p.Options {
		if strings.TrimSpace(o.Label) == "" {
			return Proposal{}, fmt.Errorf("option %d has no title", i+1)
		}
		p.Options[i].Value = fmt.Sprint(i)
	}
	return p, nil
}

// exoTool returns the bare name of one of exo's tools as a harness names it:
// mcp__exo__propose in Claude Code, exo_propose in OpenCode.
func exoTool(name string) (string, bool) {
	for _, prefix := range []string{"mcp__" + mcpServer + "__", mcpServer + "_"} {
		if bare, ok := strings.CutPrefix(name, prefix); ok && (bare == toolPropose || bare == toolAsk) {
			return bare, true
		}
	}
	return "", false
}

// proposals holds what calls offered until their turn ends and claims them.
// One a stopped turn never claims is dropped after a day.
type proposals struct {
	mu sync.Mutex
	m  map[string]proposed
}

type proposed struct {
	p  Proposal
	at time.Time
}

func (ps *proposals) add(p Proposal) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.m == nil {
		ps.m = map[string]proposed{}
	}
	for k, v := range ps.m {
		if time.Since(v.at) > 24*time.Hour {
			delete(ps.m, k)
		}
	}
	ps.m[id] = proposed{p, time.Now()}
	return id
}

func (ps *proposals) take(id string) (Proposal, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	v, ok := ps.m[id]
	delete(ps.m, id)
	return v.p, ok
}

var proposalRef = regexp.MustCompile(`\(exo proposal ([0-9a-f]{12})\)`)

// toolInput is the input a tool row keeps. exo's own tools keep all of it,
// since the proposal is read back from it.
func toolInput(name string, input json.RawMessage) string {
	if _, ok := exoTool(name); ok {
		return string(input)
	}
	return summarize(input)
}

// turnProposal is the last proposal a finished turn's tools made, if any.
func (ps *proposals) turnProposal(m Msg) *Proposal {
	var found *Proposal
	for _, t := range m.Tools {
		for _, ref := range proposalRef.FindAllStringSubmatch(t.Output, -1) {
			if p, ok := ps.take(ref[1]); ok {
				found = &p
			}
		}
	}
	return found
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

func mcpURL(listen string) string { return "http://" + listen + "/mcp" }

// serveMCP is a minimal streamable-HTTP MCP server. Every reply is a single
// JSON response, which the spec allows in place of a stream.
func serveMCP(call func(method string, params json.RawMessage) (any, map[string]any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "MCP takes POST", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "bad JSON-RPC request", http.StatusBadRequest)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result, rpcErr := call(req.Method, req.Params)
		out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != nil {
			out["error"] = rpcErr
		} else {
			out["result"] = result
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

func (ps *proposals) call(method string, params json.RawMessage) (any, map[string]any) {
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
		return map[string]any{"tools": append(slices.Clip(mcpTools), lookTool)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(params, &p)
		prop, err := parseProposal(p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}, nil
		}
		text := fmt.Sprintf("%s (exo proposal %s)", mcpDone, ps.add(prop))
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false}, nil
	}
	return nil, map[string]any{"code": -32601, "message": "method not found: " + method}
}
