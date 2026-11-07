package agent

import (
	"fmt"
	"os/exec"
	"strings"
)

// Codex app-server uses native sandbox approvals. Its current session hook
// support does not reliably execute the per-command bridge; do not imply that
// native sandbox approvals enforce exo's command-prefix allowlist.
func (cx *Codex) processConfig(p *codexProc) ([]string, []string, func(), error) {
	out, err := exec.Command("codex", "--version").Output()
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
