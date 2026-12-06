package app

// The project's commit identity is written where git reads it on every
// command: the chat worktree's own config. Environment variables only reach
// processes started after a setting changed; the worktree config reaches the
// next git command, including rebases, amends and hooks.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// identityFile in the worktree's git admin directory tells the commit hook,
// which runs without the app, who the project's commits must be by.
const identityFile = "exo-commit-identity"

// requiredIdentity reads the rule the hook enforces; none when no file.
func requiredIdentity(dir string) (CommitRules, error) {
	path, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", identityFile)
	if err != nil {
		return CommitRules{}, err
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return CommitRules{}, nil
	}
	if err != nil {
		return CommitRules{}, err
	}
	name, email, _ := strings.Cut(strings.TrimSuffix(string(b), "\n"), "\n")
	return CommitRules{AuthorName: name, AuthorEmail: email}, nil
}

// parseIdent splits git var output, "Name <email> time zone".
func parseIdent(ident string) (name, email string) {
	name, rest, ok := strings.Cut(ident, " <")
	if !ok {
		return strings.TrimSpace(ident), ""
	}
	email, _, _ = strings.Cut(rest, ">")
	return name, email
}

// refuseMismatch is the hook's check: the commit git is about to make must be
// by the project's identity. Refusing here, before the commit exists, turns a
// check failure after the turn into an immediate one with the fix attached.
func refuseMismatch(dir string) error {
	r, err := requiredIdentity(dir)
	if err != nil || (r.AuthorName == "" && r.AuthorEmail == "") {
		return err
	}
	var wrong []string
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		ident, err := gitLine(dir, "var", "GIT_"+role+"_IDENT")
		if err != nil {
			return err
		}
		name, email := parseIdent(ident)
		if r.AuthorName != "" && name != r.AuthorName || r.AuthorEmail != "" && !strings.EqualFold(email, r.AuthorEmail) {
			wrong = append(wrong, strings.ToLower(role)+" "+name+" <"+email+">")
		}
	}
	if len(wrong) == 0 {
		return nil
	}
	return fmt.Errorf("exo: this project's commits must be by %s, but this one would have %s. "+
		"The worktree is configured for it, so unset GIT_AUTHOR_* and GIT_COMMITTER_* in your shell, or prefix the command: %sgit commit …",
		r.who(), strings.Join(wrong, " and "), r.identityPrefix())
}

// writeIdentity sets user.name and user.email in dir's per-worktree config,
// or unsets them when the project has no rule, so git's own configuration
// applies again. The main checkout is never touched.
func writeIdentity(dir string, r CommitRules) error {
	// Per-worktree config needs the extension on in the common config. Git
	// turns it on itself from 2.46 when --worktree is used; older versions
	// refuse, so set it first. Every write below is skipped when the value is
	// already there: git replaces the config file to write it, and Podman's VM
	// can't mount a file for several seconds after it was replaced (statfs: no
	// such file or directory), which failed the container that starts next.
	if on, _ := gitLine(dir, "config", "--type=bool", "extensions.worktreeConfig"); on != "true" {
		if _, err := git(dir, "config", "extensions.worktreeConfig", "true"); err != nil {
			return err
		}
	}
	path, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", identityFile)
	if err != nil {
		return err
	}
	if r.AuthorName == "" && r.AuthorEmail == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if err := os.WriteFile(path, []byte(r.AuthorName+"\n"+r.AuthorEmail+"\n"), 0o600); err != nil {
		return err
	}
	for key, value := range map[string]string{"user.name": r.AuthorName, "user.email": r.AuthorEmail} {
		var err error
		if now, _ := gitLine(dir, "config", "--worktree", "--get", key); now == value {
			continue
		}
		if value == "" {
			_, err = git(dir, "config", "--worktree", "--unset-all", key)
			if err != nil && strings.Contains(err.Error(), "exit status 5") {
				err = nil // nothing was set
			}
		} else {
			_, err = git(dir, "config", "--worktree", key, value)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pushIdentity rewrites the identity in every open chat worktree of a project
// after its commit rules change, so no chat needs restarting.
func (a *App) pushIdentity(slug string) {
	p, ok := a.project(slug)
	if !ok {
		return
	}
	a.mu.RLock()
	var dirs []string
	for _, c := range a.chats {
		if c.Project == slug && c.open() && c.Worktree != "" {
			dirs = append(dirs, c.Worktree)
		}
	}
	a.mu.RUnlock()
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			_ = writeIdentity(dir, p.Commits)
		}
	}
}

// identityPrefix is the environment that makes one git command use the
// project's identity, for a fix the person or agent runs from a shell whose
// variables predate the rule.
func (r CommitRules) identityPrefix() string {
	var parts []string
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		if r.AuthorName != "" {
			parts = append(parts, "GIT_"+role+"_NAME="+shellQuote(r.AuthorName))
		}
		if r.AuthorEmail != "" {
			parts = append(parts, "GIT_"+role+"_EMAIL="+shellQuote(r.AuthorEmail))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " ") + " "
}

func shellQuote(s string) string {
	if strings.ContainsAny(s, " \t'\"$`\\") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}
