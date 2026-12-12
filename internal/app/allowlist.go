package app

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

//go:embed allowlist.json
var allowlistJSON []byte

// defaultAllowlist holds command prefixes. Spell out subcommands where the bare
// command can do something unsafe: "git" would also allow `git push`.
// containerAllowlist adds what is routine only where the agent's scratch
// files and installs can't touch this machine: moving around, making
// folders and installing or running Python.
var defaultAllowlist, containerAllowlist = func() ([]string, []string) {
	var l struct {
		Bash      []string `json:"bash"`
		Container []string `json:"container"`
	}
	if err := json.Unmarshal(allowlistJSON, &l); err != nil {
		panic("allowlist.json: " + err.Error())
	}
	return l.Bash, l.Container
}()

// subcommandTools are the programs whose first argument says what they do, so a
// prefix for them keeps it: "git push" rather than "git".
var subcommandTools = map[string]bool{"git": true, "gh": true, "go": true, "npm": true, "npx": true, "pnpm": true, "yarn": true,
	"cargo": true, "uv": true, "uvx": true, "pip": true, "make": true, "docker": true, "podman": true, "kubectl": true, "exo": true}

// commandPrefix is what allowing a command for the rest of a chat would allow:
// its program, with the subcommand for programs that have them. A line that
// runs several commands, or anything through substitution, has no prefix.
func commandPrefix(line string) string {
	if !plainCommand(line) || strings.ContainsAny(line, "&|;") {
		return ""
	}
	words := strings.Fields(line)
	if len(words) == 0 || strings.HasPrefix(words[0], "-") {
		return ""
	}
	if subcommandTools[words[0]] && len(words) > 1 && !strings.HasPrefix(words[1], "-") {
		return words[0] + " " + words[1]
	}
	return words[0]
}

// allowedCommand says whether every command in a shell line starts with one
// of the prefixes, with the same care pi's policy takes: substitution,
// redirection and subshells are never allowed this way.
func allowedCommand(line string, prefixes []string) bool {
	if !plainCommand(line) {
		return false
	}
	line = strings.ReplaceAll(line, "2>&1", "")
	for _, sep := range []string{"&&", "||", ";", "|"} {
		line = strings.ReplaceAll(line, sep, "\x00")
	}
	if strings.Contains(line, "&") {
		return false
	}
	for _, part := range strings.Split(line, "\x00") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		if !slices.ContainsFunc(prefixes, func(p string) bool { return part == p || strings.HasPrefix(part, p+" ") }) {
			return false
		}
	}
	return true
}

// plainCommand is a line with nothing that runs code another way.
func plainCommand(line string) bool {
	line = strings.ReplaceAll(line, "2>&1", "")
	return strings.TrimSpace(line) != "" && !strings.ContainsAny(line, "`$<>()\n\\")
}

// chatAllows answers a shell ask from the prefixes the person allowed for
// this chat. The rule is the person's own decision, so no review stage runs.
func (a *App) chatAllows(c Chat, q Ask) bool {
	if q.Kind != "shell" || len(c.Allowed) == 0 {
		return false
	}
	var args struct{ Command string }
	_ = json.Unmarshal(q.Args, &args)
	return args.Command != "" && allowedCommand(args.Command, c.Allowed)
}

// AllowForChat allows a waiting shell ask and remembers its prefix for the
// rest of the chat, so the same kind of command isn't reviewed again.
func (a *App) AllowForChat(id, call string) error {
	a.mu.Lock()
	c, ok := a.chats[id]
	var q *Ask
	if ok {
		if i := slices.IndexFunc(c.Asks, func(q Ask) bool { return q.ID == call }); i >= 0 {
			q = &c.Asks[i]
		}
	}
	if q == nil || q.Prefix == "" {
		a.mu.Unlock()
		return errors.New("that request can't be allowed for the chat")
	}
	if !slices.Contains(c.Allowed, q.Prefix) {
		c.Allowed = append(slices.Clone(c.Allowed), q.Prefix)
	}
	a.mu.Unlock()
	a.publish(id)
	go a.persist(id, "allow for chat")
	return a.Answer(id, call, Answer{Decision: "allow"})
}

// projectAllowlist is the default list plus the project's own prefixes, from
// "allow" in the exo.json of its main checkout. Reading it there, not in the
// chat's worktree, means a prefix takes effect once the change lands, where
// the person sees it, and not when an agent edits the file.
// A contained chat also gets the container prefixes.
func projectAllowlist(p Project, contained bool) []string {
	out := slices.Clone(defaultAllowlist)
	if contained {
		out = append(out, containerAllowlist...)
	}
	for _, prefix := range loadRepoConfig(p.Dir()).Allow {
		if t := strings.TrimSpace(prefix); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
