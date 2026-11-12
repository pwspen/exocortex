package app

// The language registry. A language is supported only if it has a formatter, a
// linter and a type checker, and exo picks them so repos don't drift. Anything
// else must be on the exempt list or the check fails.

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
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
}

type command struct {
	step string
	dir  string
	args []string
}

// Language ties file extensions to the commands that check them. format is
// true when the formatter may rewrite files.
type Language struct {
	Name  string
	Exts  []string
	Steps func(root string, files []string, format bool) []command
}

var languages []Language

func init() {
	languages = []Language{
		{"Go", []string{".go"}, goSteps},
		{"Python", []string{".py", ".pyi"}, pythonSteps},
		{"TypeScript", []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}, tsSteps},
		{"Rust", []string{".rs"}, rustSteps},
	}
}

// markerDirs returns each directory holding a file with the given name.
func markerDirs(files []string, name string) []string {
	var out []string
	for _, f := range files {
		if filepath.Base(f) == name {
			out = append(out, filepath.Dir(f))
		}
	}
	return out
}

func goSteps(root string, files []string, format bool) []command {
	var out []command
	for _, d := range markerDirs(files, "go.mod") {
		dir := filepath.Join(root, d)
		if format {
			out = append(out, command{"format", dir, []string{"gofmt", "-w", "."}})
		} else {
			out = append(out, command{"format", dir, []string{"exo-gofmt-check"}})
		}
		out = append(out, command{"lint", dir, []string{"go", "vet", "./..."}}, command{"types", dir, []string{"go", "build", "-o", os.DevNull, "./..."}})
	}
	return out
}

func pythonSteps(root string, _ []string, format bool) []command {
	// uvx would otherwise fetch the newest release, past the one-week rule.
	cutoff := time.Now().AddDate(0, 0, -deps.MinAgeDays).UTC().Format(time.RFC3339)
	uvx := func(args ...string) []string { return append([]string{"uvx", "--exclude-newer", cutoff}, args...) }
	fmtArgs := uvx("ruff", "format", "--check", ".")
	if format {
		fmtArgs = uvx("ruff", "format", ".")
	}
	return []command{{"format", root, fmtArgs}, {"lint", root, uvx("ruff", "check", ".")}, {"types", root, uvx("pyright", ".")}}
}

// biomeGroups splits files by their nearest biome.json. Biome treats its working
// directory as the project root and refuses a nested config, so each group has
// to run from the folder that holds its config.
func biomeGroups(files []string) map[string][]string {
	configs := markerDirs(files, "biome.json")
	groups := map[string][]string{}
	for _, f := range files {
		if langFor(f) != "TypeScript" {
			continue
		}
		root := "."
		for d := filepath.Dir(f); ; d = filepath.Dir(d) {
			if slices.Contains(configs, d) {
				root = d
				break
			}
			if d == "." {
				break
			}
		}
		rel, err := filepath.Rel(root, f)
		if err == nil {
			groups[root] = append(groups[root], rel)
		}
	}
	return groups
}

func tsSteps(root string, files []string, format bool) []command {
	var out []command
	var tsFiles []string
	groups := biomeGroups(files)
	for _, d := range slices.Sorted(maps.Keys(groups)) {
		tsFiles = append(tsFiles, groups[d]...)
		dir := filepath.Join(root, d)
		formatArgs := []string{"biome", "format"}
		if format {
			formatArgs = append(formatArgs, "--write")
		}
		out = append(out, command{"format", dir, append(formatArgs, groups[d]...)},
			command{"lint", dir, append([]string{"biome", "lint"}, groups[d]...)})
	}
	configs := markerDirs(files, "tsconfig.json")
	for _, d := range configs {
		out = append(out, command{"types", filepath.Join(root, d), []string{"tsc", "--noEmit", "-p", "."}})
	}
	if len(configs) == 0 {
		out = append(out, command{"types", root, append([]string{"tsc", "--noEmit", "--strict", "--allowJs", "--checkJs", "--skipLibCheck",
			"--target", "esnext", "--module", "esnext", "--moduleResolution", "bundler"}, tsFiles...)})
	}
	return out
}

func rustSteps(root string, files []string, format bool) []command {
	var out []command
	for _, d := range markerDirs(files, "Cargo.toml") {
		dir := filepath.Join(root, d)
		fmtArgs := []string{"cargo", "fmt", "--check"}
		if format {
			fmtArgs = []string{"cargo", "fmt"}
		}
		out = append(out, command{"format", dir, fmtArgs}, command{"lint", dir, []string{"cargo", "clippy", "--", "-D", "warnings"}}, command{"types", dir, []string{"cargo", "check"}})
	}
	return out
}

// defaultExempt lists what isn't a programming language in the sense of this
// rule, or has no toolchain worth requiring yet. Repos extend it in exo.json.
var defaultExempt = []string{
	"*.md", "*.mdx", "*.txt", "*.rst", "*.json", "*.jsonc", "*.yaml", "*.yml", "*.toml", "*.lock", "*.ini", "*.cfg", "*.conf",
	"*.csv", "*.tsv", "*.xml", "*.html", "*.css", "*.scss", "*.svg", "*.sql", "*.sh", "*.bash", "*.zsh", "*.env*", "*.example",
	"*.tmpl", "*.ipynb", "go.mod", "go.sum", "Dockerfile*", "Containerfile*", "Makefile", "Justfile", "LICENSE*", "NOTICE*", "CODEOWNERS",
	".gitignore", ".gitattributes", ".gitkeep", ".dockerignore", ".npmrc", ".nvmrc", ".python-version", ".editorconfig", ".prettierignore",
}

func langFor(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	for _, l := range languages {
		if slices.Contains(l.Exts, ext) {
			return l.Name
		}
	}
	return ""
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

// sniffBytes is how much of a file exo reads to tell whether it's binary: a
// zero byte in it means binary.
const sniffBytes = 8000

func looksBinary(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	buf := make([]byte, sniffBytes)
	n, _ := f.Read(buf)
	return bytes.IndexByte(buf[:n], 0) >= 0
}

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

// ensureTools installs the shared JS toolchain, under the same age rule as
// everything else. A repo's own node_modules/.bin still takes priority.
func ensureTools() error {
	dir := toolsDir()
	if _, err := os.Stat(filepath.Join(dir, "node_modules", ".bin", "biome")); err == nil {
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

func toolEnv(root string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") {
			kv = "PATH=" + filepath.Join(root, "node_modules", ".bin") + ":" + filepath.Join(toolsDir(), "node_modules", ".bin") + ":" + kv[len("PATH="):]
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

func runStep(root string, c command, timeout time.Duration) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	env := toolEnv(root)
	name := c.args[0]
	if name == "exo-gofmt-check" {
		name = "gofmt"
	}
	path, ok := lookPath(name, env)
	if !ok {
		return false, name + " is not installed"
	}
	if c.args[0] == "exo-gofmt-check" {
		cmd := exec.CommandContext(ctx, path, "-l", ".")
		cmd.Dir, cmd.Env = c.dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return false, tail(string(out), checkTail)
		}
		if len(bytes.TrimSpace(out)) > 0 {
			return false, "Not gofmt-formatted:\n" + string(out)
		}
		return true, ""
	}
	cmd := exec.CommandContext(ctx, path, c.args[1:]...)
	cmd.Dir, cmd.Env = c.dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, tail(string(out), checkTail)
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
func (a *App) runCheckSteps(p Project, dir string, format, formatOnly bool) CheckResult {
	// A turn may have started before the person changed this project's policy.
	if current, ok := a.project(p.Slug); ok {
		p.CheckPolicy = current.CheckPolicy
	}
	return a.runPolicyChecks(p.CheckPolicy, dir, format, formatOnly)
}

func (a *App) runPolicyChecks(policy CheckPolicy, dir string, format, formatOnly bool) CheckResult {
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
	patterns := append(slices.Clone(defaultExempt), rc.Exempt...)
	byLang := map[string][]string{}
	var unsupported []string
	for _, f := range files {
		if l := langFor(f); l != "" {
			byLang[l] = append(byLang[l], f)
		} else if !exempt(f, patterns) && !looksBinary(filepath.Join(dir, f)) {
			unsupported = append(unsupported, f)
		}
	}
	if !formatOnly && policy.enabled("language") && len(unsupported) > 0 {
		add(CheckStep{Step: "language", Output: "No toolchain for these files. Add them to \"exempt\" in exo.json if that's intended:\n" + strings.Join(unsupported[:min(len(unsupported), listedFiles)], "\n")})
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
	}
	for _, l := range languages {
		fs := byLang[l.Name]
		if len(fs) == 0 {
			continue
		}
		if !policy.enabled("format") && (formatOnly || !policy.enabled("lint") && !policy.enabled("types")) {
			continue
		}
		if l.Name == "TypeScript" {
			if err := ensureTools(); err != nil {
				add(CheckStep{Lang: l.Name, Step: "tools", Output: err.Error()})
				continue
			}
		}
		for _, c := range l.Steps(dir, files, format) {
			if !policy.enabled(c.step) || formatOnly && c.step != "format" {
				continue
			}
			started := time.Now()
			ok, out := runStep(dir, c, timeout)
			if rel, err := filepath.Rel(dir, c.dir); err == nil && rel != "." {
				out = strings.TrimSpace(rel + "\n" + out)
			}
			log.Printf("timing operation=checks language=%s phase=%s elapsed=%s", l.Name, c.step, time.Since(started).Round(time.Millisecond))
			add(CheckStep{Lang: l.Name, Step: c.step, OK: ok, Output: out})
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
// doesn't have. Install scripts stay off. It returns what went wrong, for the
// checks to report, because a failed install looks like a broken type check.
func setupWorktree(dir string) string {
	files, err := listFiles(dir)
	if err != nil {
		return err.Error()
	}
	var failed []string
	run := func(d string, args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir, cmd.Env = filepath.Join(dir, d), agent.Env()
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
