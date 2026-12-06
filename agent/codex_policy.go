package agent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Codex app-server uses native sandbox approvals. Its current session hook
// support does not reliably execute the per-command bridge; do not imply that
// native sandbox approvals enforce exo's command-prefix allowlist.
func (cx *Codex) processConfig(p *codexProc, run procRun) ([]string, []string, func(), error) {
	cmd, err := run.Command(p.chat.Dir, nil, "codex", "--version")
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, nil, err
	}
	var major, minor int
	if _, err = fmt.Sscanf(strings.TrimSpace(string(out)), "codex-cli %d.%d", &major, &minor); err != nil || major == 0 && minor < 167 {
		return nil, nil, nil, fmt.Errorf("unsupported Codex version %q: install Codex CLI 0.167 or newer", strings.TrimSpace(string(out)))
	}
	url, token := cx.host.MCP(p.id)
	_, allowed := cx.host.Allowed(p.id)
	var tools []string
	for _, name := range slices.Sorted(maps.Keys(allowed)) {
		mode := "prompt"
		if allowed[name] {
			mode = "approve"
		}
		tools = append(tools, fmt.Sprintf("%q={approval_mode=%q}", name, mode))
	}
	// This only permits reaching exo's gateway. Held actions still need the
	// person's approval there. Never change personal configuration or trust
	// another MCP server as a side effect.
	args := []string{"app-server", "-c", "features.multi_agent=false", "-c", "web_search=\"disabled\"", "-c", fmt.Sprintf("mcp_servers.exo={url=%q,bearer_token_env_var=\"EXO_CODEX_MCP_TOKEN\",tools={%s}}", url, strings.Join(tools, ","))}
	for _, s := range p.chat.Servers {
		where := fmt.Sprintf("url=%q", s.URL)
		if s.Token {
			where += ",bearer_token_env_var=\"EXO_CODEX_MCP_TOKEN\""
		}
		if len(s.Command) > 0 {
			var argv []string
			for _, arg := range s.Command[1:] {
				argv = append(argv, fmt.Sprintf("%q", arg))
			}
			where = fmt.Sprintf("command=%q,args=[%s]", s.Command[0], strings.Join(argv, ","))
		}
		var rules []string
		for _, tool := range s.Allowed {
			rules = append(rules, fmt.Sprintf("%q={approval_mode=\"approve\"}", tool))
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s={%s,startup_timeout_sec=180,default_tools_approval_mode=\"prompt\",tools={%s}}", s.Name, where, strings.Join(rules, ",")))
	}
	return args, []string{"EXO_CODEX_MCP_TOKEN=" + token}, func() {}, nil
}

func (q codexApproval) response(allow bool) any {
	if q.method == "item/permissions/requestApproval" {
		var permissions any = map[string]any{}
		if allow {
			permissions = q.permissions
		}
		return map[string]any{"permissions": permissions, "scope": "turn"}
	}
	if q.method == "item/tool/requestUserInput" {
		answer := "Cancel"
		if allow {
			answer = "Allow"
		}
		return map[string]any{"answers": map[string]any{q.question: map[string]any{"answers": []string{answer}}}}
	}
	if q.method == "mcpServer/elicitation/request" {
		if allow {
			return map[string]any{"action": "accept", "content": map[string]any{}}
		}
		return map[string]any{"action": "decline"}
	}
	decision := q.deny
	if decision == "" {
		decision = "decline"
	}
	if allow {
		decision = "accept"
	}
	return map[string]string{"decision": decision}
}

// requestMCP bridges only Codex's MCP tool confirmations, not arbitrary forms,
// authentication challenges or model questions. Those need their own UI.
func (p *codexProc) requestMCP(m codexRPC) bool {
	var v struct {
		ThreadID, TurnID, ServerName, Mode, Message, ItemID string
		Meta                                                struct {
			Kind          string          `json:"codex_approval_kind"`
			Tool          string          `json:"tool_name"`
			Args          json.RawMessage `json:"tool_params"`
			RequiresInput bool            `json:"codex_requires_user_input"`
		} `json:"_meta"`
		Schema struct {
			Type       string
			Properties map[string]json.RawMessage
			Required   []string
		} `json:"requestedSchema"`
		Questions []struct {
			ID, Question      string
			IsSecret, IsOther bool
			Options           []struct{ Label string }
		}
	}
	if json.Unmarshal(m.Params, &v) != nil || !p.active || v.ThreadID == "" || v.ThreadID != p.session || v.TurnID != "" && v.TurnID != p.turn {
		return false
	}
	q := codexApproval{id: m.ID, method: m.Method}
	tool, detail := "MCP", v.Message
	if m.Method == "mcpServer/elicitation/request" {
		if v.Mode != "form" || v.Meta.Kind != "mcp_tool_call" || v.Meta.Tool == "" || v.ServerName == "" || v.Meta.RequiresInput || v.Schema.Type != "object" || len(v.Schema.Properties) != 0 || len(v.Schema.Required) != 0 {
			return false
		}
		tool = "mcp__" + v.ServerName + "__" + v.Meta.Tool

	} else {
		if len(v.Questions) != 1 {
			return false
		}
		question := v.Questions[0]
		if !strings.HasPrefix(question.ID, "mcp_tool_call_approval_") || question.IsSecret || question.IsOther {
			return false
		}
		labels := map[string]bool{}
		for _, o := range question.Options {
			labels[o.Label] = true
		}
		if !labels["Allow"] || !labels["Cancel"] {
			return false
		}
		q.question, detail = question.ID, question.Question
		// This protocol has no structured server/tool/arguments identity. Do
		// not infer permission or remember approval from question text.
	}
	id := p.askID(m.ID)
	ask := NewAsk(id, tool, v.Meta.Args)
	ask.Kind, ask.Server, ask.CallID, ask.Cwd, ask.Detail = "mcp", v.ServerName, v.ItemID, p.chat.Dir, strings.TrimSpace(detail)
	_, allowed := p.owner.host.Allowed(p.id)
	if m.Method == "mcpServer/elicitation/request" && preapprovedTool(p.chat, allowed, v.ServerName, v.Meta.Tool) {
		if err := p.write(map[string]any{"id": m.ID, "result": q.response(true)}); err == nil {
			p.owner.host.Event(p.id, Event{Kind: "ask", Ask: &ask, Decision: "allow"})
		}
		return true
	}
	p.pending[id] = q
	p.owner.host.Event(p.id, Event{Kind: "ask", Ask: &ask})
	return true
}

// codexPolicy is a turn's sandbox. On this machine, Codex's own sandbox keeps
// all host turns confined to the worktree. Its Linux
// sandbox can't run inside exo's containers (bubblewrap can't mount there),
// so a contained chat's container is its only boundary, ideating or not.
// Approvals beyond it stay Codex's own.
func codexPolicy(c Chat, contained bool) map[string]any {
	switch {
	case contained:
		return map[string]any{"type": "externalSandbox", "networkAccess": "enabled"}
	}
	return map[string]any{"type": "workspaceWrite", "writableRoots": []string{c.Worktree}, "networkAccess": false, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true}
}
