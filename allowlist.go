package main

// allowlist.json is the one list of shell commands agents may run without
// asking. Each harness gets it in its own syntax when exo starts it, so the
// user's settings files stay untouched and every chat gets the same rules.

import (
	_ "embed"
	"encoding/json"
)

//go:embed allowlist.json
var allowlistJSON []byte

// allowlist holds command prefixes. Spell out subcommands where the bare
// command can do something unsafe: "git" would also allow `git push`.
var allowlist = func() (l struct {
	Bash []string `json:"bash"`
}) {
	if err := json.Unmarshal(allowlistJSON, &l); err != nil {
		panic("allowlist.json: " + err.Error())
	}
	return l
}()

func claudeAllow() []string {
	var out []string
	for _, c := range allowlist.Bash {
		out = append(out, "Bash("+c+":*)")
	}
	return out
}

// opencodeConfig is inline config for the OpenCode server. OpenCode runs shell
// commands without asking by default, so the "*" rule is what makes the list
// mean anything. The last matching rule wins and json sorts map keys, which
// puts "*" first.
func opencodeConfig() string {
	bash := map[string]string{"*": "ask"}
	for _, c := range allowlist.Bash {
		bash[c], bash[c+" *"] = "allow", "allow"
	}
	b, err := json.Marshal(map[string]any{"permission": map[string]any{"bash": bash}})
	if err != nil {
		panic(err)
	}
	return string(b)
}
