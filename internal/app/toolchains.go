package app

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"exocortex/internal/deps"
)

// A Toolchain is a language exo can check: the type every language must
// implement. Its checks are required, its fixes optional (see requiredPhases
// and fixPhases), and Tools names what declares it in a project's mise.toml.
type Toolchain struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Extensions []string            `json:"extensions"`
	Commands   map[string][]string `json:"commands"`
	// Tools are the mise tool names that provide this language, for the
	// tools check; see commands.go.
	Tools []string `json:"tools,omitempty"`
}

const (
	formatCheck   = "format_check"
	formatWrite   = "format_write"
	lintFix       = "lint_fix"
	typesFallback = "types_fallback"
)

// requiredPhases are the checks a toolchain must provide; fixPhases are what
// exo runs before them after a turn, when the toolchain has them, so the
// agent only sees what tooling couldn't settle. A fix's exit status says
// nothing reliable (ruff and biome exit nonzero when anything remains), so
// lint fixes run unrecorded and the check that follows reports.
var (
	requiredPhases = []string{formatCheck, "lint", "types", "tests"}
	fixPhases      = []string{formatWrite, lintFix}
)

var builtinToolchains = []Toolchain{
	{"go", "Go", []string{".go"}, map[string][]string{
		formatCheck: {"gofmt", "-l", "."}, formatWrite: {"gofmt", "-w", "."},
		"lint": {"go", "vet", "./..."}, "types": {"go", "build", "-o", "${null}", "./..."},
		"tests": {"go", "test", "-coverpkg=./...", "-coverprofile=${coverage}", "./..."},
	}, []string{"go"}},
	{"python", "Python", []string{".py", ".pyi"}, map[string][]string{
		formatCheck: {"uvx", "--exclude-newer", "${cutoff}", "ruff", "format", "--check", "."},
		formatWrite: {"uvx", "--exclude-newer", "${cutoff}", "ruff", "format", "."},
		"lint":      {"uvx", "--exclude-newer", "${cutoff}", "ruff", "check", "."},
		lintFix:     {"uvx", "--exclude-newer", "${cutoff}", "ruff", "check", "--fix", "."},
		"types":     {"uvx", "--exclude-newer", "${cutoff}", "pyright", "."},
		"tests": {"uv", "run", "--exclude-newer", "${cutoff}", "--with", "pytest", "--with", "pytest-cov",
			"pytest", "-q", "--cov=.", "--cov-report=lcov:${coverage}"},
	}, []string{"python", "uv"}},
	{"typescript", "JavaScript / TypeScript", []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}, map[string][]string{
		formatCheck: {"biome", "format", "${files}"}, formatWrite: {"biome", "format", "--write", "${files}"},
		"lint": {"biome", "lint", "${files}"}, lintFix: {"biome", "lint", "--write", "${files}"},
		"types": {"tsc", "--noEmit", "-p", "."},
		typesFallback: {"tsc", "--noEmit", "--strict", "--allowJs", "--checkJs", "--skipLibCheck",
			"--target", "esnext", "--module", "esnext", "--moduleResolution", "bundler", "${files}"},
		"tests": {"node", "--test", "--experimental-test-coverage", "--test-reporter=spec", "--test-reporter-destination=stdout",
			"--test-reporter=lcov", "--test-reporter-destination=${coverage}"},
	}, []string{"node", "bun"}},
	{"rust", "Rust", []string{".rs"}, map[string][]string{
		formatCheck: {"cargo", "fmt", "--check"}, formatWrite: {"cargo", "fmt"},
		"lint":  {"cargo", "clippy", "--", "-D", "warnings"},
		lintFix: {"cargo", "clippy", "--fix", "--allow-dirty", "--allow-staged"},
		"types": {"cargo", "check"},
		"tests": {"cargo", "test", "-q"},
	}, []string{"rust"}},
}

// toolchainForTool is the language a mise tool name declares, if any.
func toolchainForTool(catalog []Toolchain, tool string) *Toolchain {
	for i := range catalog {
		if slices.Contains(catalog[i].Tools, tool) {
			return &catalog[i]
		}
	}
	return nil
}

// requireChecks refuses a catalog whose language lacks a required check, so a
// saved catalog always implements the whole type; fixes may be left out.
func requireChecks(catalog []Toolchain) error {
	for _, chain := range catalog {
		for _, phase := range requiredPhases {
			if len(chain.Commands[phase]) == 0 {
				return fmt.Errorf("%s needs a %s command: every language must provide format check, lint, types and tests; fixes are optional", chain.Name, phase)
			}
		}
	}
	return nil
}

// coveragePath is where a tests step writes coverage, in place of ${coverage}.
// A step that writes nothing there simply records no coverage.
func coveragePath() string { return filepath.Join(os.TempDir(), "exo-coverage-"+newID()+".out") }

// A nil catalog is an existing project's built-ins. An empty catalog is an explicit choice.
func effectiveToolchains(catalog []Toolchain) []Toolchain {
	if catalog == nil {
		return builtinToolchains
	}
	return catalog
}

var toolchainID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
var toolchainExtension = regexp.MustCompile(`^\.[a-z0-9_+-]+$`)
var toolExecutable = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.+-]*$`)

func validateToolchains(catalog []Toolchain) error {
	ids, extensions := map[string]bool{}, map[string]bool{}
	for _, chain := range catalog {
		if !toolchainID.MatchString(chain.ID) || ids[chain.ID] || strings.TrimSpace(chain.Name) == "" {
			return fmt.Errorf("language %q needs a name and a unique lowercase ID", chain.ID)
		}
		ids[chain.ID] = true
		if len(chain.Extensions) == 0 {
			return fmt.Errorf("%s needs at least one file extension", chain.Name)
		}
		for _, ext := range chain.Extensions {
			if !toolchainExtension.MatchString(ext) || extensions[ext] {
				return fmt.Errorf("%s has an invalid or duplicate extension %q", chain.Name, ext)
			}
			extensions[ext] = true
		}
		for _, tool := range chain.Tools {
			if !toolExecutable.MatchString(tool) {
				return fmt.Errorf("%s has an invalid tool name %q", chain.Name, tool)
			}
		}
		for phase, args := range chain.Commands {
			switch phase {
			case formatCheck, formatWrite, lintFix, "lint", "types", "tests":
			case typesFallback:
				if chain.ID == "typescript" {
					break
				}
				fallthrough
			default:
				return fmt.Errorf("%s has an unknown check %q", chain.Name, phase)
			}
			if len(args) != 0 && !toolExecutable.MatchString(args[0]) {
				return fmt.Errorf("%s %s needs an executable name as its first argument", chain.Name, phase)
			}
			if slices.ContainsFunc(args, func(arg string) bool { return strings.ContainsRune(arg, 0) }) {
				return fmt.Errorf("%s %s contains an invalid argument", chain.Name, phase)
			}
		}
	}
	return nil
}

func toolchainSources(catalog []Toolchain, files []string) map[string][]string {
	byLang := map[string][]string{}
	for _, f := range files {
		if t := toolchainFor(catalog, f); t != nil {
			byLang[t.ID] = append(byLang[t.ID], f)
		}
	}
	return byLang
}

func toolchainFor(catalog []Toolchain, file string) *Toolchain {
	ext := strings.ToLower(filepath.Ext(file))
	for i := range catalog {
		if slices.Contains(catalog[i].Extensions, ext) {
			return &catalog[i]
		}
	}
	return nil
}

// plan is the commands for t's sources. With fix on, formatting writes
// instead of checking, and a lint fix runs unrecorded before the lint check.
func (t Toolchain) plan(root string, files, sources []string, fix bool) []command {
	var steps []command
	add := func(step, phase, dir string, sources []string) {
		template := t.Commands[phase]
		if len(template) == 0 {
			return
		}
		// Tests run only where test files are, so pytest's "no tests" exit
		// and the build they'd need don't fail a language that has none.
		if step == "tests" && !slices.ContainsFunc(sources, isTest) {
			return
		}
		c := command{step: step, dir: filepath.Join(root, dir), quiet: phase == lintFix}
		for _, arg := range template {
			switch arg {
			case "${files}":
				for _, file := range sources {
					if strings.HasPrefix(file, "-") {
						file = "./" + file
					}
					c.args = append(c.args, file)
				}
			case "${cutoff}":
				c.args = append(c.args, time.Now().AddDate(0, 0, -deps.MinAgeDays).UTC().Format(time.RFC3339))
			case "${null}":
				c.args = append(c.args, os.DevNull)
			default:
				if strings.Contains(arg, "${coverage}") {
					if c.coverage == "" {
						c.coverage = coveragePath()
					}
					arg = strings.ReplaceAll(arg, "${coverage}", c.coverage)
				}
				c.args = append(c.args, arg)
			}
		}
		steps = append(steps, c)
	}
	formatPhase := formatCheck
	if fix && len(t.Commands[formatWrite]) > 0 {
		formatPhase = formatWrite
	}
	formatAndLint := func(dir string, sources []string) {
		add("format", formatPhase, dir, sources)
		if fix {
			add("lint", lintFix, dir, sources)
		}
		add("lint", "lint", dir, sources)
	}
	switch t.ID {
	case "typescript":
		groups := biomeGroups(files, sources)
		for _, dir := range slices.Sorted(maps.Keys(groups)) {
			formatAndLint(dir, groups[dir])
		}
		configs := markerDirs(files, "tsconfig.json")
		if len(configs) == 0 {
			phase := "types"
			if _, ok := t.Commands[typesFallback]; ok {
				phase = typesFallback
			}
			add("types", phase, ".", sources)
		}
		for _, dir := range configs {
			add("types", "types", dir, filesWithin(dir, sources))
		}
		// node finds tests below the package it runs in.
		packages := markerDirs(files, "package.json")
		if len(packages) == 0 {
			packages = []string{"."}
		}
		for _, dir := range packages {
			add("tests", "tests", dir, ownFiles(dir, packages, filesWithin(dir, sources)))
		}
	case "go", "rust":
		marker := "go.mod"
		if t.ID == "rust" {
			marker = "Cargo.toml"
		}
		modules := markerDirs(files, marker)
		for _, dir := range modules {
			relative := filesWithin(dir, sources)
			formatAndLint(dir, relative)
			add("types", "types", dir, relative)
			add("tests", "tests", dir, ownFiles(dir, modules, relative))
		}
	default:
		formatAndLint(".", sources)
		add("types", "types", ".", sources)
		add("tests", "tests", ".", sources)
	}
	return steps
}

// ownFiles leaves out the files of a module nested under dir, which runs its
// own tests; relative is dir's files relative to it.
func ownFiles(dir string, modules, relative []string) []string {
	var out []string
	for _, f := range relative {
		nested := slices.ContainsFunc(modules, func(m string) bool {
			rel, err := filepath.Rel(dir, m)
			return err == nil && rel != "." && !strings.HasPrefix(rel, "..") && strings.HasPrefix(f, rel+"/")
		})
		if !nested {
			out = append(out, f)
		}
	}
	return out
}

func filesWithin(dir string, files []string) []string {
	if dir == "." {
		return files
	}
	var relative []string
	for _, f := range files {
		if f, ok := strings.CutPrefix(f, dir+"/"); ok {
			relative = append(relative, f)
		}
	}
	return relative
}

// biomeGroups splits files by their nearest biome.json. Biome treats its working
// directory as the project root and refuses a nested config, so each group has
// to run from the folder that holds its config.
func biomeGroups(files, sources []string) map[string][]string {
	configs := markerDirs(files, "biome.json")
	groups := map[string][]string{}
	for _, f := range sources {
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

func (p Project) languageEnabled(id string) bool {
	if enabled, ok := p.LanguageChoices[id]; ok {
		return enabled
	}
	return slices.ContainsFunc(builtinToolchains, func(t Toolchain) bool { return t.ID == id })
}

func (a *App) toolchainDefaults() []Toolchain {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return effectiveToolchains(a.cfg.Toolchains)
}

func (a *App) saveToolchainDefaults(catalog []Toolchain) error {
	if catalog == nil {
		return errors.New("send a list of toolchains")
	}
	if err := validateToolchains(catalog); err != nil {
		return err
	}
	if err := requireChecks(catalog); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := updateConfig(func(c *Config) { c.Toolchains = catalog }); err != nil {
		return err
	}
	a.cfg.Toolchains = catalog
	clear(a.reports)
	return nil
}

func (a *App) applyToolchainDefaults(slug string) error {
	return a.changeProjectChecks(slug, func(p *Project) error {
		p.Toolchains = effectiveToolchains(a.cfg.Toolchains)
		return nil
	})
}

func (a *App) setProjectLanguage(slug, id string, enabled bool) error {
	return a.changeProjectChecks(slug, func(p *Project) error {
		if !slices.ContainsFunc(effectiveToolchains(p.Toolchains), func(t Toolchain) bool { return t.ID == id }) {
			return fmt.Errorf("no such language %q in this project", id)
		}
		p.LanguageChoices = maps.Clone(p.LanguageChoices)
		if p.LanguageChoices == nil {
			p.LanguageChoices = map[string]bool{}
		}
		p.LanguageChoices[id] = enabled
		return nil
	})
}
