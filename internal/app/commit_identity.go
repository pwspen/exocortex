package app

// The project's commit identity is written where git reads it on every
// command: the chat worktree's own config. Environment variables only reach
// processes started after a setting changed; the worktree config reaches the
// next git command, including rebases, amends and hooks.

import (
	"os"
	"path/filepath"
	"strings"
)

// writeIdentity sets user.name and user.email in dir's per-worktree config,
// or unsets them when the project has no rule, so git's own configuration
// applies again. The main checkout is never touched.
func writeIdentity(dir string, r CommitRules) error {
	// Per-worktree config needs the extension on in the common config. Git
	// turns it on itself from 2.46 when --worktree is used; older versions
	// refuse, so set it first.
	if _, err := git(dir, "config", "extensions.worktreeConfig", "true"); err != nil {
		return err
	}
	for key, value := range map[string]string{"user.name": r.AuthorName, "user.email": r.AuthorEmail} {
		var err error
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
