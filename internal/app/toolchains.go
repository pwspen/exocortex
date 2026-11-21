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

type Toolchain struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Extensions []string            `json:"extensions"`
	Commands   map[string][]string `json:"commands"`
}

const (
	formatCheck   = "format_check"
	formatWrite   = "format_write"
	typesFallback = "types_fallback"
)

var builtinToolchains = []Toolchain{
	{"go", "Go", []string{".go"}, map[string][]string{
		formatCheck: {"gofmt", "-l", "."}, formatWrite: {"gofmt", "-w", "."},
		"lint": {"go", "vet", "./..."}, "types": {"go", "build", "-o", "${null}", "./..."},
	}},
	{"python", "Python", []string{".py", ".pyi"}, map[string][]string{
		formatCheck: {"uvx", "--exclude-newer", "${cutoff}", "ruff", "format", "--check", "."},
		formatWrite: {"uvx", "--exclude-newer", "${cutoff}", "ruff", "format", "."},
		"lint":      {"uvx", "--exclude-newer", "${cutoff}", "ruff", "check", "."},
		"types":     {"uvx", "--exclude-newer", "${cutoff}", "pyright", "."},
	}},
	{"typescript", "JavaScript / TypeScript", []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}, map[string][]string{
		formatCheck: {"biome", "format", "${files}"}, formatWrite: {"biome", "format", "--write", "${files}"},
		"lint": {"biome", "lint", "${files}"}, "types": {"tsc", "--noEmit", "-p", "."},
		typesFallback: {"tsc", "--noEmit", "--strict", "--allowJs", "--checkJs", "--skipLibCheck",
			"--target", "esnext", "--module", "esnext", "--moduleResolution", "bundler", "${files}"},
	}},
	{"rust", "Rust", []string{".rs"}, map[string][]string{
		formatCheck: {"cargo", "fmt", "--check"}, formatWrite: {"cargo", "fmt"},
		"lint": {"cargo", "clippy", "--", "-D", "warnings"}, "types": {"cargo", "check"},
	}},
}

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
		for phase, args := range chain.Commands {
			switch phase {
			case formatCheck, formatWrite, "lint", "types":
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

func (t Toolchain) plan(root string, files, sources []string, format bool) []command {
	var steps []command
	add := func(step, phase, dir string, sources []string) {
		template := t.Commands[phase]
		if len(template) == 0 {
			return
		}
		args := make([]string, 0, len(template))
		for _, arg := range template {
			switch arg {
			case "${files}":
				for _, file := range sources {
					if strings.HasPrefix(file, "-") {
						file = "./" + file
					}
					args = append(args, file)
				}
			case "${cutoff}":
				args = append(args, time.Now().AddDate(0, 0, -deps.MinAgeDays).UTC().Format(time.RFC3339))
			case "${null}":
				args = append(args, os.DevNull)
			default:
				args = append(args, arg)
			}
		}
		steps = append(steps, command{step, filepath.Join(root, dir), args})
	}
	formatPhase := formatCheck
	if format && len(t.Commands[formatWrite]) > 0 {
		formatPhase = formatWrite
	}
	formatAndLint := func(dir string, sources []string) {
		add("format", formatPhase, dir, sources)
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
	case "go", "rust":
		marker := "go.mod"
		if t.ID == "rust" {
			marker = "Cargo.toml"
		}
		for _, dir := range markerDirs(files, marker) {
			relative := filesWithin(dir, sources)
			formatAndLint(dir, relative)
			add("types", "types", dir, relative)
		}
	default:
		formatAndLint(".", sources)
		add("types", "types", ".", sources)
	}
	return steps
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
