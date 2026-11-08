package agent

import (
	"fmt"
	"strings"
)

// Codex app-server uses native sandbox approvals. Its current session hook
// support does not reliably execute the per-command bridge; do not imply that
// native sandbox approvals enforce exo's command-prefix allowlist.
func (cx *Codex) processConfig(p *codexProc, run codexRun) ([]string, []string, func(), error) {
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
	args := []string{"app-server", "-c", "features.multi_agent=false", "-c", "web_search=\"disabled\"", "-c", fmt.Sprintf("mcp_servers.exo={url=%q,bearer_token_env_var=\"EXO_CODEX_MCP_TOKEN\"}", url)}
	return args, []string{"EXO_CODEX_MCP_TOKEN=" + token}, func() {}, nil
}

// codexPolicy is a turn's sandbox. On this machine, Codex's own sandbox keeps
// ideating turns read-only and implementing ones to the worktree. Its Linux
// sandbox can't run inside exo's containers (bubblewrap can't mount there),
// so a contained chat's container is its only boundary, ideating or not.
// Approvals beyond it stay Codex's own.
func codexPolicy(c Chat, contained bool) map[string]any {
	switch {
	case contained:
		return map[string]any{"type": "externalSandbox", "networkAccess": "enabled"}
	case c.Ideating:
		return map[string]any{"type": "readOnly", "networkAccess": false}
	}
	return map[string]any{"type": "workspaceWrite", "writableRoots": []string{c.Worktree}, "networkAccess": false, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true}
}
