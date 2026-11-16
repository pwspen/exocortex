package app

// The import report: what a repo looks like to exo, before exo changes anything
// in it. A project only gets its Git hooks once you add it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
)

// githubListTimeout is the longest listing your GitHub repos may take.
const githubListTimeout = 20 * time.Second

type ImportReport struct {
	Path         string         `json:"path"`
	Repo         string         `json:"repo"`
	Name         string         `json:"name"`
	Cloned       bool           `json:"cloned"`
	Added        bool           `json:"added"`
	Base         string         `json:"base"`
	Branches     []string       `json:"branches"`
	Languages    map[string]int `json:"languages"`
	Monorepo     bool           `json:"monorepo"`
	Folders      []string       `json:"folders"`
	MissingTools []string       `json:"missing_tools"`
	OtherHook    bool           `json:"other_hook"`
	NotInstalled bool           `json:"not_installed"`
	Checks       CheckResult    `json:"checks"`
}

var (
	githubURLRe   = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:)([\w.-]+/[\w.-]+?)(?:\.git)?/?$`)
	githubNameRe  = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*/[A-Za-z0-9][\w.-]*$`)
	newNameRe     = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*$`)
	manifests     = []string{"go.mod", "package.json", "pyproject.toml", "Cargo.toml"}
	languageTools = map[string][]string{
		"Go": {"go", "gofmt"}, "Python": {"uvx"}, "TypeScript": {"node", "npm"}, "Rust": {"cargo"},
	}
)

// githubRepo reads owner/name from a GitHub URL or shorthand. Anything starting
// like a path is a path.
func githubRepo(source string) (string, bool) {
	if m := githubURLRe.FindStringSubmatch(source); m != nil && githubNameRe.MatchString(m[1]) {
		return m[1], true
	}
	if !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, "~") && !strings.HasPrefix(source, ".") && githubNameRe.MatchString(source) {
		return source, true
	}
	return "", false
}

// newRepoDir is where cloned and new repos go: the first scan folder.
func (a *App) newRepoDir() (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if len(a.cfg.ScanDirs) == 0 {
		return "", errors.New("set scan_dirs in config.json so exo knows where to put new repos")
	}
	return a.cfg.ScanDirs[0], nil
}

func (a *App) clone(name string) (string, error) {
	parent, err := a.newRepoDir()
	if err != nil {
		return "", err
	}
	dest := filepath.Join(parent, filepath.Base(name))
	if _, err := os.Stat(dest); err == nil {
		// A second inspect of the same repo shouldn't fail or clone twice.
		if origin, _ := gitLine(dest, "remote", "get-url", "origin"); strings.Contains(origin, name) {
			return dest, nil
		}
		return "", fmt.Errorf("%s already exists and isn't a clone of %s", dest, name)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(a.limits().CloneMinutes)*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "repo", "clone", name, dest)
	cmd.Env = agent.Env()
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("clone %s: %w: %s", name, err, tail(string(out), cmdTail))
	}
	return dest, nil
}

// CreateProject starts an empty repo with one commit and adds it. There's
// nothing to fail yet, so checks are enforced from the start. With github it
// also becomes a private GitHub repo of yours, with sync on.
func (a *App) CreateProject(name string, github bool) ([]Project, error) {
	name = strings.TrimSpace(name)
	if !newNameRe.MatchString(name) {
		return nil, errors.New("use letters, digits, dots, dashes and underscores, starting with a letter or digit")
	}
	parent, err := a.newRepoDir()
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(parent, name)
	if _, err := os.Stat(dest); err == nil {
		return nil, fmt.Errorf("%s already exists; add it instead", dest)
	}
	if github {
		login, err := githubLogin()
		if err != nil {
			return nil, err
		}
		if _, err := gh("repo", "view", login+"/"+name, "--json", "name"); err == nil {
			return nil, fmt.Errorf("github.com/%s/%s already exists; import it instead", login, name)
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	readme := fmt.Sprintf("# %s\n\nA new project. Say here what it is and the rules that apply.\n", name)
	if err := os.WriteFile(filepath.Join(dest, "README.md"), []byte(readme), 0o644); err == nil {
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "README.md"}, {"commit", "-qm", "Start " + name}} {
			if _, err = git(dest, args...); err != nil {
				break
			}
		}
	}
	if err == nil && github {
		err = a.createGithubRepo(dest, name)
	}
	if err != nil {
		// Leave nothing behind, so a retry with the same name works.
		_ = os.RemoveAll(dest)
		return nil, err
	}
	ps, err := a.AddProject(dest, AddOptions{})
	if err != nil || !github || len(ps) == 0 {
		return ps, err
	}
	if err := a.markSync(dest, true); err != nil {
		return ps, err
	}
	for i := range ps {
		ps[i].Sync = true
	}
	a.syncs.Store(syncKey(ps[0]), SyncState{Synced: nowMs()})
	return ps, nil
}

func (a *App) createGithubRepo(dir, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(a.limits().CloneMinutes)*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "repo", "create", name, "--private", "--source", dir, "--remote", "origin", "--push")
	cmd.Dir, cmd.Env = dir, agent.Env()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create the GitHub repo: %w: %s", err, tail(string(out), cmdTail))
	}
	return nil
}

// Inspect reports on a local repo or GitHub repo. Checks run without formatting,
// so tracked files stay as they are.
func (a *App) Inspect(source string) (*ImportReport, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, errors.New("enter a path or a GitHub repo")
	}
	r := &ImportReport{Languages: map[string]int{}, MissingTools: []string{}, Folders: []string{}}
	if name, ok := githubRepo(source); ok {
		dest, err := a.clone(name)
		if err != nil {
			return nil, err
		}
		source, r.Cloned = dest, true
	}
	repo, abs, err := resolveRepo(source)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(repo, abs)
	if err != nil {
		return nil, err
	}
	r.Path, r.Repo, r.Name = abs, repo, filepath.Base(abs)
	r.Base, r.Branches = baseBranch(repo), localBranches(repo)
	r.OtherHook = otherHook(repo)
	a.mu.RLock()
	r.Added = slices.ContainsFunc(a.projects, func(p Project) bool { return p.Repo == repo && p.Path == rel })
	a.mu.RUnlock()
	files, err := listFiles(abs)
	if err != nil {
		return nil, err
	}
	env := toolEnv(abs)
	for _, f := range files {
		lang := langFor(f)
		if lang == "" {
			continue
		}
		r.Languages[lang]++
	}
	// Without its dependencies a repo's type check fails for the wrong reason.
	if r.Languages["TypeScript"] > 0 {
		for _, dir := range markerDirs(files, "package.json") {
			if _, err := os.Stat(filepath.Join(abs, dir, "node_modules")); err != nil {
				r.NotInstalled = true
			}
		}
	}
	for lang := range r.Languages {
		for _, tool := range languageTools[lang] {
			if _, ok := lookPath(tool, env); !ok && !slices.Contains(r.MissingTools, tool) {
				r.MissingTools = append(r.MissingTools, tool)
			}
		}
	}
	slices.Sort(r.MissingTools)
	r.Folders = projectFolders(abs)
	r.Monorepo = looksLikeMonorepo(abs, r.Folders)
	r.Checks = a.runChecks(Project{Repo: repo, Path: rel, Base: r.Base}, abs, false)
	a.mu.Lock()
	a.reports[abs] = &r.Checks
	a.mu.Unlock()
	return r, nil
}

// looksLikeMonorepo means at least two folders are projects in their own right.
func looksLikeMonorepo(abs string, folders []string) bool {
	n := 0
	for _, dir := range folders {
		for _, m := range manifests {
			if _, err := os.Stat(filepath.Join(abs, dir, m)); err == nil {
				n++
				break
			}
		}
	}
	return n >= 2
}

type GithubRepo struct {
	Name    string `json:"nameWithOwner"`
	Private bool   `json:"isPrivate"`
}

func githubRepos() ([]GithubRepo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), githubListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "repo", "list", "--limit", "200", "--json", "nameWithOwner,isPrivate")
	cmd.Env = agent.Env()
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New("couldn't list GitHub repos; is gh installed and signed in?")
	}
	repos := []GithubRepo{}
	return repos, json.Unmarshal(out, &repos)
}
