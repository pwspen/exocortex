package main

// allowlist.json is the default list of shell commands agents may run without
// asking. Settings can replace it, which stores the list in config.json. Each
// harness gets the list in its own syntax when exo starts it, so the user's
// settings files stay untouched and every chat gets the same rules.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed allowlist.json
var allowlistJSON []byte

// defaultAllowlist holds command prefixes. Spell out subcommands where the bare
// command can do something unsafe: "git" would also allow `git push`.
var defaultAllowlist = func() []string {
	var l struct {
		Bash []string `json:"bash"`
	}
	if err := json.Unmarshal(allowlistJSON, &l); err != nil {
		panic("allowlist.json: " + err.Error())
	}
	return l.Bash
}()

// An entry goes into each harness's rule syntax, so it can't carry wildcards,
// parentheses or shell operators.
var allowRe = regexp.MustCompile(`^[A-Za-z0-9./_~][A-Za-z0-9./_~ =@+-]*$`)

// normalizeAllowlist tidies a list as typed: extra spaces and blank lines go,
// and the result is sorted without duplicates. It is never nil, because an
// empty list means ask about everything, not use the defaults.
func normalizeAllowlist(list []string) ([]string, error) {
	out := []string{}
	for _, c := range list {
		c = strings.Join(strings.Fields(c), " ")
		if c == "" {
			continue
		}
		if !allowRe.MatchString(c) {
			return nil, fmt.Errorf("%q is not a plain command prefix", c)
		}
		out = append(out, c)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func claudeAllow(list []string) []string {
	var out []string
	for _, c := range list {
		out = append(out, "Bash("+c+":*)")
	}
	return out
}

// opencodeConfig is inline config for the OpenCode server. OpenCode runs shell
// commands without asking by default, so the "*" rule is what makes the list
// mean anything. The last matching rule wins and json sorts map keys, which
// puts "*" first. exo's MCP tools replace OpenCode's own question tool, and
// tools maps each of them to whether it runs without asking, after a catch-all
// that asks for any tool turned on later.
func opencodeConfig(list []string, listen string, tools map[string]bool) string {
	bash := map[string]string{"*": "ask"}
	for _, c := range list {
		bash[c], bash[c+" *"] = "allow", "allow"
	}
	permission := map[string]any{"bash": bash, "question": "deny", mcpServer + "_*": "ask"}
	for name, ok := range tools {
		permission[mcpServer+"_"+name] = map[bool]string{true: "allow", false: "ask"}[ok]
	}
	b, err := json.Marshal(map[string]any{
		"permission": permission,
		"mcp": map[string]any{"servers": map[string]any{mcpServer: map[string]any{"type": "remote", "url": mcpURL(listen),
			"headers": map[string]string{"Authorization": "Bearer " + mcpToken("")}}}},
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}
