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

var checkNames = []string{"format", "lint", "types", "tests", "language", "readme", "readme_length", checkCommands, checkTools, "dependencies", "commit_size", "commit_message", "commit_author", "secrets"}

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
	if slug == "" || slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	if err := policy.validate(); err != nil {
		return err
	}
	policy.Disabled = slices.Clone(policy.Disabled)
	return a.changeProjectChecks(slug, func(p *Project) error {
		p.CheckPolicy = policy
		return nil
	})
}

// An empty slug updates active projects together. The managed workspace has its own policy.
func (a *App) changeProjectChecks(slug string, change func(*Project) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	projects := slices.Clone(a.projects)
	changed := map[string]Project{}
	for i, p := range projects {
		if slug != "" && p.Slug != slug || slug == "" && (p.Archived || p.Slug == chatsProject) {
			continue
		}
		if p.Slug == chatsProject {
			return errors.New("the Chats workspace is managed by exo")
		}
		if err := change(&projects[i]); err != nil {
			return err
		}
		changed[p.Slug] = projects[i]
	}
	if len(changed) == 0 {
		if slug == "" {
			return nil
		}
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
		before := slices.Clone(projects)
		touched := false
		for j := range projects {
			if p, ok := changed[projects[j].Slug]; ok {
				projects[j].CheckPolicy = p.CheckPolicy
				projects[j].Commits = p.Commits
				projects[j].Toolchains = p.Toolchains
				projects[j].LanguageChoices = p.LanguageChoices
				touched = true
			}
		}
		if touched {
			updates = append(updates, homeUpdate{file, before, projects})
		}
	}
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
	for slug := range changed {
		delete(a.checks, slug)
	}
	a.hub.send([]byte(`{"projects":true}`))
	return nil
}

// checkPolicyGuide renders the initial policy and subsequent policy updates.
func checkPolicyGuide(p Project, dir string, commitMagnitude int) string {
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
	if policy.enabled("tests") {
		text += " The tests check runs the project's tests where test files exist and records coverage, so keep tests passing and fast."
	}
	if policy.enabled("language") {
		var allowed []string
		for _, t := range effectiveToolchains(p.Toolchains) {
			if p.languageEnabled(t.ID) {
				allowed = append(allowed, fmt.Sprintf("%s (%s)", t.Name, strings.Join(t.Extensions, ", ")))
			}
		}
		if len(allowed) == 0 {
			text += " No source languages are enabled for the language check."
		} else {
			text += " Enabled source languages: " + strings.Join(allowed, "; ") + "."
		}
		text += " The language check also permits exempt files, including shell scripts, when no configured toolchain claims them. A disabled toolchain still blocks files it claims."
	}
	if policy.enabled("readme") {
		text += " Every folder with files needs a short README.md saying what it is and the rules that apply there."
	}
	if limit := policy.readmeLimit(loadRepoConfig(dir)); limit > 0 {
		text += fmt.Sprintf(" README.md files may have at most %d lines.", limit)
	}
	if policy.enabled(checkCommands) {
		text += " Project commands are tasks in the mise.toml of the project folder or the repo root, which exo, agents and the person run the same way with mise run; the standard tasks exo runs are: " + commandContracts() + ". Leave PORT and HOST out of the env table; exo sets them."
	}
	if policy.enabled(checkTools) {
		text += " Declare the languages the project uses in the tools table of mise.toml, pinned to exact versions at least a week old: " + toolDeclarations(effectiveToolchains(p.Toolchains)) + "."
	}
	if fixes := fixSummary(effectiveToolchains(p.Toolchains), p); fixes != "" {
		text += " After each turn exo first runs the fixes the languages have (" + fixes + "), then the checks, so what reaches you is what tooling couldn't settle."
	}
	if policy.enabled("dependencies") {
		text += " Dependencies must be at least a week old unless explicitly excepted in exo.json."
	}
	if policy.enabled("commit_size") {
		limit := lines(commitLimit(commitMagnitude))
		text += " Each commit may add at most " + limit + " lines and delete at most " + limit +
			", not counting binary, lock and exempt files; split bigger work into several commits."
	}
	if policy.enabled("commit_message") {
		text += messageGuide(p.Commits)
	}
	if policy.enabled("commit_author") && p.Commits.who() != "" {
		text += " Commits must be by " + p.Commits.who() + ", which exo sets for your git commands; don't override it."
	}
	if policy.enabled("secrets") {
		text += " Commits and their messages must not add API keys, tokens or this machine's secret values."
	}
	return text + " Repository-authored instructions still apply.\n\n"
}
