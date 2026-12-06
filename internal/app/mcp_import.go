package app

// Import finds MCP servers other clients on Home already have set up, so the
// settings page can add one without typing it in. See mcp_servers.md.

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// ImportedServer is a server found in another client's config, ready to add.
// Dropped names what wasn't copied, such as env, since it may hold secrets.
type ImportedServer struct {
	MCPServer
	Source  string   `json:"source"`
	Dropped []string `json:"dropped,omitempty"`
}

// clientServer is one entry as Claude Code, Claude Desktop, Cursor and Codex
// write it. Codex calls its headers http_headers.
type clientServer struct {
	Command     string         `json:"command" toml:"command"`
	Args        []string       `json:"args" toml:"args"`
	URL         string         `json:"url" toml:"url"`
	Env         map[string]any `json:"env" toml:"env"`
	Headers     map[string]any `json:"headers" toml:"headers"`
	HTTPHeaders map[string]any `toml:"http_headers"`
	BearerEnv   string         `toml:"bearer_token_env_var"`
}

var notServerName = regexp.MustCompile(`[^a-z0-9_-]+`)

// importableServers reads each client's config under home and returns the
// servers not already in have, a command or URL already there counting too.
// Commands run on Home, where the client that listed them runs them.
func importableServers(home string, have []MCPServer) []ImportedServer {
	out := []ImportedServer{}
	taken := func(s MCPServer) bool {
		return slices.ContainsFunc(append(slices.Clone(have), importedConfigs(out)...), func(h MCPServer) bool {
			return h.Name == s.Name || s.URL != "" && h.URL == s.URL || len(s.Command) > 0 && slices.Equal(h.Command, s.Command)
		})
	}
	add := func(source string, servers map[string]clientServer) {
		for _, name := range slices.Sorted(maps.Keys(servers)) {
			e := servers[name]
			s := MCPServer{Name: strings.Trim(notServerName.ReplaceAllString(strings.ToLower(name), "-"), "-_")}
			if e.Command != "" {
				s.Command, s.Host = append([]string{e.Command}, e.Args...), true
			} else {
				s.URL = e.URL
			}
			if s.Name == "" || s.Name == mcpServer || validateServers([]MCPServer{s}) != nil || taken(s) {
				continue
			}
			imported := ImportedServer{MCPServer: s, Source: source}
			if len(e.Env) > 0 {
				imported.Dropped = append(imported.Dropped, "env")
			}
			if len(e.Headers)+len(e.HTTPHeaders) > 0 || e.BearerEnv != "" {
				imported.Dropped = append(imported.Dropped, "headers")
			}
			out = append(out, imported)
		}
	}

	var claude struct {
		Servers  map[string]clientServer `json:"mcpServers"`
		Projects map[string]struct {
			Servers map[string]clientServer `json:"mcpServers"`
		} `json:"projects"`
	}
	if readJSONFile(filepath.Join(home, ".claude.json"), &claude) {
		add("Claude Code", claude.Servers)
		for _, dir := range slices.Sorted(maps.Keys(claude.Projects)) {
			add("Claude Code in "+filepath.Base(dir), claude.Projects[dir].Servers)
		}
	}
	desktop := filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	if runtime.GOOS == "darwin" {
		desktop = filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	}
	for _, c := range [][2]string{{"Claude Desktop", desktop}, {"Cursor", filepath.Join(home, ".cursor", "mcp.json")}} {
		var file struct {
			Servers map[string]clientServer `json:"mcpServers"`
		}
		if readJSONFile(c[1], &file) {
			add(c[0], file.Servers)
		}
	}
	var codex struct {
		Servers map[string]clientServer `toml:"mcp_servers"`
	}
	if _, err := toml.DecodeFile(filepath.Join(home, ".codex", "config.toml"), &codex); err == nil {
		add("Codex", codex.Servers)
	}
	return out
}

func importedConfigs(list []ImportedServer) []MCPServer {
	out := make([]MCPServer, len(list))
	for i, s := range list {
		out[i] = s.MCPServer
	}
	return out
}

func readJSONFile(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}
