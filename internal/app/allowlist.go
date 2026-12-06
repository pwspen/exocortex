package app

import (
	_ "embed"
	"encoding/json"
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

// projectAllowlist is the default list plus the project's own prefixes, from
// "allow" in the exo.json of its main checkout. Reading it there, not in the
// chat's worktree, means a prefix takes effect once the change lands, where
// the person sees it, and not when an agent edits the file.
func projectAllowlist(p Project) []string {
	out := slices.Clone(defaultAllowlist)
	for _, prefix := range loadRepoConfig(p.Dir()).Allow {
		if t := strings.TrimSpace(prefix); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
