package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"exocortex/internal/jsonfile"
)

// CheckPolicy lives in exo's project settings, outside chat worktrees. An absent
// key stays enabled, including when a future version adds another check.
type CheckPolicy struct {
	Disabled       []string `json:"disabled,omitempty"`
	ReadmeMaxLines int      `json:"readme_max_lines,omitempty"`
}

var checkNames = []string{"format", "lint", "types", "language", "readme", "readme_length", "dependencies"}

// Serialize container-home creation with policy updates in this server.
var projectHomesMu sync.Mutex

func (p CheckPolicy) enabled(name string) bool { return !slices.Contains(p.Disabled, name) }

func (p CheckPolicy) validate() error {
	for _, name := range p.Disabled {
		if !slices.Contains(checkNames, name) {
			return fmt.Errorf("unknown check %q", name)
		}
	}
	if p.ReadmeMaxLines < 0 || p.ReadmeMaxLines > 10000 {
		return errors.New("README line limit must be between 1 and 10000, or 0 to use exo.json")
	}
	return nil
}

func (p CheckPolicy) readmeLimit(rc RepoConfig) int {
	if !p.enabled("readme_length") {
		return 0
	}
	if p.ReadmeMaxLines > 0 {
		return p.ReadmeMaxLines
	}
	return rc.ReadmeMaxLines
}

func (a *App) SetCheckPolicy(slug string, policy CheckPolicy) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	if err := policy.validate(); err != nil {
		return err
	}
	policy.Disabled = slices.Clone(policy.Disabled)
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 {
		return errors.New("no such project")
	}
	projectHomesMu.Lock()
	defer projectHomesMu.Unlock()
	// Refresh existing container homes too: their pre-commit hooks load these
	// settings in a separate exo process, even when the container stays running.
	copies, err := filepath.Glob(filepath.Join(sandboxDir(), "*", "projects.json"))
	if err != nil {
		return err
	}
	type homeUpdate struct {
		file          string
		before, after []Project
	}
	var updates []homeUpdate
	for _, file := range copies {
		var projects []Project
		if err := jsonfile.Read(file, &projects); err != nil {
			return err
		}
		for j := range projects {
			if projects[j].Slug == slug {
				before := slices.Clone(projects)
				projects[j].CheckPolicy = policy
				updates = append(updates, homeUpdate{file, before, projects})
				break
			}
		}
	}
	projects := slices.Clone(a.projects)
	projects[i].CheckPolicy = policy
	rollback := func(cause error, written int) error {
		for _, update := range updates[:written] {
			cause = errors.Join(cause, jsonfile.Write(update.file, update.before))
		}
		return cause
	}
	for j, update := range updates {
		if err := jsonfile.Write(update.file, update.after); err != nil {
			return rollback(err, j)
		}
	}
	if err := saveProjects(projects); err != nil {
		return rollback(err, len(updates))
	}
	a.projects = projects
	delete(a.checks, slug) // Results from the old policy no longer describe it.
	a.hub.send([]byte(`{"projects":true}`))
	return nil
}

// Sent with every turn so a resumed agent's cached briefing cannot override a
// policy changed since that chat started. Repository-authored rules still apply.
func checkPolicyGuide(p Project, dir string) string {
	policy := p.CheckPolicy
	var enabled, disabled []string
	for _, name := range checkNames {
		if policy.enabled(name) {
			enabled = append(enabled, name)
		} else {
			disabled = append(disabled, name)
		}
	}
	text := "Current exo check policy (supersedes earlier exo check guidance): enabled: " + strings.Join(enabled, ", ") + "."
	if len(disabled) > 0 {
		text += " Skipped: " + strings.Join(disabled, ", ") + "."
	}
	text += " Enabled checks run after turns, on commits and before merges."
	if policy.enabled("readme") {
		text += " Every folder with files needs a short README.md saying what it is and the rules that apply there."
	}
	if limit := policy.readmeLimit(loadRepoConfig(dir)); limit > 0 {
		text += fmt.Sprintf(" README.md files may have at most %d lines.", limit)
	}
	if policy.enabled("dependencies") {
		text += " Dependencies must be at least a week old unless explicitly excepted in exo.json."
	}
	return text + " Repository-authored instructions still apply.\n\n"
}
