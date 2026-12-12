package app

// Runs project checks on the host or in the chat container.

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/internal/deps"
)

type CheckStep struct {
	Lang    string `json:"lang"`
	Step    string `json:"step"`
	OK      bool   `json:"ok"`
	Output  string `json:"output,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

type CheckResult struct {
	OK       bool        `json:"ok"`
	Time     int64       `json:"time"`
	Steps    []CheckStep `json:"steps"`
	Warnings []string    `json:"warnings,omitempty"`
	// Coverage is what passing tests steps measured, by project-relative file.
	// It travels out of a sandbox with the result and is kept by tree, not
	// with the chat. See coverage.go.
	Coverage map[string]FileCoverage `json:"coverage,omitempty"`
	// Tree is the committed tree and check settings the first TreeSteps steps
	// passed on, so a merge onto that same tree reuses them. See check_reuse.go.
	Tree      string `json:"tree,omitempty"`
	TreeSteps int    `json:"tree_steps,omitempty"`
}

type command struct {
	step string
	dir  string
	args []string
	// coverage is the file a tests step writes its coverage to, if it does.
	coverage string
	// quiet runs the command for its effect, a fix, and records no step.
	quiet bool
}

func markerDirs(files []string, name string) []string {
	var out []string
	for _, f := range files {
		if filepath.Base(f) == name {
			out = append(out, filepath.Dir(f))
		}
	}
	return out
}

func exempt(path string, patterns []string) bool {
	base := filepath.Base(path)
	for _, pat := range patterns {
		if strings.HasSuffix(pat, "/") && strings.HasPrefix(path+"/", pat) {
			return true
		}
		if ok, _ := filepath.Match(pat, base); ok {
			return true
		}
		if ok, _ := filepath.Match(pat, path); ok {
			return true
		}
	}
	return false
}

// listedFiles is how many files a failed check names before it stops listing.
const listedFiles = 20

func listFiles(dir string) ([]string, error) {
	out, err := git(dir, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for f := range strings.SplitSeq(out, "\x00") {
		if f != "" && !isVendored(f) {
			if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
				files = append(files, f)
			}
		}
	}
	return files, nil
}

func toolsDir() string { return filepath.Join(exoHome(), "tools") }

var sharedToolsMu sync.Mutex

// ensureTools installs the shared JS toolchain, under the same age rule as
// everything else. A repo's own node_modules/.bin still takes priority.
func ensureTools(name string) error {
	sharedToolsMu.Lock()
	defer sharedToolsMu.Unlock()
	dir := toolsDir()
	if _, err := os.Stat(filepath.Join(dir, "node_modules", ".bin", name)); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".npmrc"), []byte(fmt.Sprintf("min-release-age=%d\nsave-exact=true\nignore-scripts=true\n", deps.MinAgeDays)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"private":true}`+"\n"), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("npm", "install", "-D", "@biomejs/biome", "typescript")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install JS tools: %w: %s", err, tail(string(out), installTail))
	}
	return nil
}

// toolEnv is the environment a step runs in: the repo's own Node binaries
// first, then the project's mise tools (see project_tools.go), then the
// shared JS tools, then PATH.
func toolEnv(root string, projectTools []string, stepDir ...string) []string {
	toolPaths := append([]string{filepath.Join(root, "node_modules", ".bin")}, projectTools...)
	toolPaths = append(toolPaths, filepath.Join(toolsDir(), "node_modules", ".bin"))
	if len(stepDir) > 0 && stepDir[0] != root {
		toolPaths = append([]string{filepath.Join(stepDir[0], "node_modules", ".bin")}, toolPaths...)
	}
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") {
			kv = "PATH=" + strings.Join(toolPaths, ":") + ":" + kv[len("PATH="):]
		}
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// lookPath searches the tool PATH. exec.LookPath would only see exo's own.
func lookPath(name string, env []string) (string, bool) {
	for _, kv := range env {
		if dirs, ok := strings.CutPrefix(kv, "PATH="); ok {
			for dir := range strings.SplitSeq(dirs, ":") {
				p := filepath.Join(dir, name)
				if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
					return p, true
				}
			}
		}
	}
	return "", false
}

func runStep(root string, c command, timeout time.Duration, projectTools []string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	env := toolEnv(root, projectTools, c.dir)
	name := c.args[0]
	path, ok := lookPath(name, env)
	if !ok {
		return false, name + " is not installed"
	}
	cmd := exec.CommandContext(ctx, path, c.args[1:]...)
	cmd.Dir, cmd.Env = c.dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, tail(err.Error()+"\n"+string(out), checkTail)
	}
	if c.step == "format" && name == "gofmt" && slices.Contains(c.args[1:], "-l") && len(bytes.TrimSpace(out)) > 0 {
		return false, "Not gofmt-formatted:\n" + string(out)
	}
	return true, ""
}

// runChecks is the same list everywhere: after each turn, in the pre-commit
// hook and before a merge. Failures show as attention, never a silent pass.
func (a *App) runChecks(p Project, dir string, format bool) CheckResult {
	return a.runCheckSteps(p, dir, format, false)
}

// formatOnly prepares a merge without repeating lint, types and policy checks.
// The complete read-only pipeline still validates the final rebased tree.
// This runs on this machine, so it keeps the run's coverage here.
func (a *App) runCheckSteps(p Project, dir string, format, formatOnly bool) CheckResult {
	res := a.runProjectChecks(p, dir, format, formatOnly, nil)
	a.keepCoverage(p, dir, nil, &res)
	return res
}

func (a *App) runProjectChecks(p Project, dir string, format, formatOnly bool, index *string) CheckResult {
	// A turn may have started before the person changed this project's policy.
	if current, ok := a.project(p.Slug); ok {
		p = current
	}
	policy := p.CheckPolicy
	catalog := effectiveToolchains(p.Toolchains)
	res := CheckResult{OK: true, Time: nowMs()}
	timeout := time.Duration(a.limits().CheckStepMinutes) * time.Minute
	add := func(s CheckStep) {
		res.Steps = append(res.Steps, s)
		res.OK = res.OK && s.OK
	}
	for _, name := range checkNames {
		if !policy.enabled(name) && (!formatOnly || name == "format") {
			add(CheckStep{Step: name, OK: true, Skipped: true})
		}
	}
	files, err := listFiles(dir)
	if err != nil {
		add(CheckStep{Step: "files", Output: err.Error()})
		return res
	}
	rc := loadRepoConfig(dir)
	if !formatOnly && policy.enabled("language") {
		if output := p.languageProblems(dir, rc.Exempt, index); output != "" {
			add(CheckStep{Step: "language", Output: output})
		}
	}
	if !formatOnly && index != nil && policy.enabled("commit_size") {
		add(stagedSize(dir, *index, rc.Exempt, commitLimit(a.limits().CommitMagnitude)))
	}
	if !formatOnly && index != nil && policy.enabled("secrets") {
		add(stagedSecrets(dir, *index, projectPrefix(p), rc.Exempt))
	}
	byLang := toolchainSources(catalog, files)
	projectTools, warn := a.installProjectTools(dir, projectRoot(dir, p), catalog, timeout)
	if warn != "" {
		res.Warnings = append(res.Warnings, warn)
	}
	if !formatOnly {
		for _, name := range []string{"readme", "readme_length"} {
			if !policy.enabled(name) {
				continue
			}
			config := rc
			config.ReadmeMaxLines = 0
			if name == "readme_length" {
				config.ReadmeMaxLines = policy.readmeLimit(rc)
			}
			problems := readmePolicyProblems(dir, files, config, name == "readme")
			output := ""
			if len(problems) > 0 {
				output = "Add \"folder/\" to \"exempt\" in exo.json to skip a folder:\n" + strings.Join(problems[:min(len(problems), listedFiles)], "\n")
			}
			add(CheckStep{Step: name, OK: len(problems) == 0, Output: output})
		}
		if policy.enabled(checkCommands) {
			add(commandsStep(dir, projectRoot(dir, p)))
		}
		if policy.enabled(checkTools) {
			add(a.toolsStep(p, dir, byLang, format))
		}
	}
	for _, t := range catalog {
		sources := byLang[t.ID]
		if len(sources) == 0 || !p.languageEnabled(t.ID) || formatOnly && len(t.Commands[formatWrite]) == 0 {
			continue
		}
		for _, c := range t.plan(dir, files, sources, format) {
			if !policy.enabled(c.step) || formatOnly && c.step != "format" {
				continue
			}
			if t.ID == "typescript" && (c.args[0] == "biome" || c.args[0] == "tsc") {
				if _, ok := lookPath(c.args[0], toolEnv(dir, projectTools, c.dir)); !ok {
					if err := ensureTools(c.args[0]); err != nil {
						add(CheckStep{Lang: t.Name, Step: c.step, Output: err.Error()})
						continue
					}
				}
			}
			started := time.Now()
			ok, out := runStep(dir, c, timeout, projectTools)
			if c.quiet {
				log.Printf("timing operation=checks language=%s phase=%s-fix elapsed=%s", t.Name, c.step, time.Since(started).Round(time.Millisecond))
				continue
			}
			rel, err := filepath.Rel(dir, c.dir)
			if err == nil && rel != "." {
				out = strings.TrimSpace(rel + "\n" + out)
			}
			if c.coverage != "" {
				if files, cerr := readCoverage(t.ID, c.dir, c.coverage); ok && cerr == nil && err == nil {
					if res.Coverage == nil {
						res.Coverage = map[string]FileCoverage{}
					}
					mergeCoverage(res.Coverage, rel, files)
				}
				_ = os.Remove(c.coverage)
			}
			log.Printf("timing operation=checks language=%s phase=%s elapsed=%s", t.Name, c.step, time.Since(started).Round(time.Millisecond))
			add(CheckStep{Lang: t.Name, Step: c.step, OK: ok, Output: out})
		}
	}
	if formatOnly {
		return res
	}
	if policy.enabled("dependencies") {
		if v := a.deps.Check(dir, files, rc.AllowDeps); v != "" {
			add(CheckStep{Step: "dependencies", Output: v})
		} else if len(files) > 0 {
			add(CheckStep{Step: "dependencies", OK: true})
		}
	}
	return res
}

// setupWorktree installs dependencies from lockfiles, which a new worktree
// doesn't have, with the project's own npm and uv when its tools table pins
// them. Install scripts stay off. It returns what went wrong, for the checks
// to report, because a failed install looks like a broken type check.
func (a *App) setupWorktree(dir string) string {
	files, err := listFiles(dir)
	if err != nil {
		return err.Error()
	}
	var failed []string
	projectTools, warn := a.installProjectTools(dir, dir, builtinToolchains, 10*time.Minute)
	if warn != "" {
		failed = append(failed, warn)
	}
	env := toolEnv(dir, projectTools)
	run := func(d string, args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir, cmd.Env = filepath.Join(dir, d), env
		if out, err := cmd.CombinedOutput(); err != nil {
			failed = append(failed, fmt.Sprintf("%s in %s: %v\n%s", strings.Join(args, " "), d, err, tail(string(out), 800)))
		}
	}
	for _, d := range markerDirs(files, "package-lock.json") {
		run(d, "npm", "ci", "--ignore-scripts")
	}
	for _, d := range markerDirs(files, "uv.lock") {
		run(d, "uv", "sync", "--frozen")
	}
	return strings.Join(failed, "\n")
}
