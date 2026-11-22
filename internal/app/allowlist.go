package app

import (
	_ "embed"
	"encoding/json"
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
