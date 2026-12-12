package app

// The tools check types a project's mise.toml tools table against the
// toolchain catalog: every language the tree uses must be declared by a tool
// the catalog knows, pinned to an exact version at least a week old. It is
// advisory, like the commands check, and in fix mode it writes the entries it
// can infer, the way autoformat writes files. See docs/commands.md.

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// toolTags is where each tool's releases are tagged, and how, so the age rule
// can read a version's date. Tools not listed are checked for pinning only.
var toolTags = map[string]struct{ repo, prefix string }{
	"go":     {"golang/go", "go"},
	"node":   {"nodejs/node", "v"},
	"python": {"python/cpython", "v"},
	"uv":     {"astral-sh/uv", ""},
	"rust":   {"rust-lang/rust", ""},
	"bun":    {"oven-sh/bun", "bun-v"},
}

// exactVersion is a full release number, the only form the age rule can date.
var exactVersion = regexp.MustCompile(`^\d+\.\d+\.\d+([.-][0-9A-Za-z.]+)?$`)

// versionCommands print a tool's installed version, for the fix that writes
// the entries a project is missing.
var versionCommands = map[string][]string{
	"go":     {"go", "env", "GOVERSION"},
	"node":   {"node", "--version"},
	"python": {"python3", "--version"},
	"uv":     {"uv", "--version"},
	"rust":   {"rustc", "--version"},
}

// installedVersion is the exact version of a tool on this machine, or "".
func installedVersion(tool string) string {
	args, ok := versionCommands[tool]
	if !ok {
		return ""
	}
	out, err := exec.Command(args[0], args[1:]...).Output()
	if err != nil {
		return ""
	}
	return versionIn(string(out))
}

var versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+`)

func versionIn(s string) string { return versionNumber.FindString(s) }

// toolDeclarations lists which tools declare each language, for the policy text.
func toolDeclarations(catalog []Toolchain) string {
	var parts []string
	for _, t := range catalog {
		if len(t.Tools) > 0 {
			parts = append(parts, t.Name+" by "+strings.Join(t.Tools, " or "))
		}
	}
	return strings.Join(parts, "; ")
}

// fixSummary names the fixes the project's enabled languages have, for the
// policy text, so agents know what runs before the checks they see.
func fixSummary(catalog []Toolchain, p Project) string {
	var parts []string
	for _, t := range catalog {
		if !p.languageEnabled(t.ID) {
			continue
		}
		var have []string
		if len(t.Commands[formatWrite]) > 0 {
			have = append(have, "autoformat")
		}
		if len(t.Commands[lintFix]) > 0 {
			have = append(have, "lint fix")
		}
		if len(have) > 0 {
			parts = append(parts, t.Name+": "+strings.Join(have, " and "))
		}
	}
	return strings.Join(parts, "; ")
}

// toolsStep is the advisory check. byLang is the tree's sources by language.
// With fix on, it appends the undeclared languages' tools at the versions
// installed here to the project's first mise config, when it has one.
func (a *App) toolsStep(p Project, dir string, byLang map[string][]string, fix bool) CheckStep {
	root := projectRoot(dir, p)
	set := projectCommands(dir, root)
	catalog := effectiveToolchains(p.Toolchains)
	var lines, wrote []string
	declared := func(t Toolchain) bool {
		return slices.ContainsFunc(set.Tools, func(d toolDecl) bool { return slices.Contains(t.Tools, d.Name) })
	}
	var missing []string
	for _, t := range catalog {
		if len(byLang[t.ID]) == 0 || !p.languageEnabled(t.ID) || len(t.Tools) == 0 || declared(t) {
			continue
		}
		tool, version := t.Tools[0], installedVersion(t.Tools[0])
		if fix && len(set.Files) > 0 && version != "" {
			wrote = append(wrote, fmt.Sprintf("%s = %q", tool, version))
			continue
		}
		if version == "" {
			version = "<version>"
		}
		missing = append(missing, fmt.Sprintf("%s = %q", tool, version))
	}
	if len(wrote) > 0 {
		if err := appendTools(set.Files[0], wrote); err != nil {
			lines = append(lines, "Couldn't write the tools table: "+err.Error())
		} else {
			lines = append(lines, "Added to "+set.Files[0]+":\n[tools]\n"+strings.Join(wrote, "\n"))
		}
	}
	if len(missing) > 0 {
		where := "a mise.toml in the project folder"
		if len(set.Files) > 0 {
			where = set.Files[0]
		}
		lines = append(lines, "Declare the languages the tree uses in "+where+", pinned to the exact versions you build with:\n[tools]\n"+strings.Join(missing, "\n"))
	}
	for _, d := range set.Tools {
		t := toolchainForTool(catalog, d.Name)
		if t == nil {
			lines = append(lines, fmt.Sprintf("%s isn't a language exo knows; add it to the catalog under Settings → Languages & Toolchains if it should be checked.", d.Name))
			continue
		}
		if !exactVersion.MatchString(d.Version) {
			lines = append(lines, fmt.Sprintf("%s = %q isn't an exact version; pin the release you build with, so the age rule can read it.", d.Name, d.Version))
			continue
		}
		if tag, ok := toolTags[d.Name]; ok && a.deps != nil {
			if err := a.deps.CheckTag(strings.Split(tag.repo, "/")[0], strings.Split(tag.repo, "/")[1], tag.prefix+d.Version); err != nil {
				lines = append(lines, fmt.Sprintf("%s %s: %v", d.Name, d.Version, err))
			}
		}
	}
	out := ""
	if len(lines) > 0 {
		out = "Advisory.\n" + strings.Join(lines, "\n")
	}
	return CheckStep{Step: checkTools, OK: true, Output: out}
}

// appendTools adds entries to a config's tools table, as a new table at the
// end, which TOML allows only when the file has none yet; otherwise the
// entries go under the existing header.
func appendTools(path string, entries []string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(b)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	block := strings.Join(entries, "\n") + "\n"
	if i := strings.Index(text, "\n[tools]\n"); i >= 0 {
		at := i + len("\n[tools]\n")
		text = text[:at] + block + text[at:]
	} else if strings.HasPrefix(text, "[tools]\n") {
		text = "[tools]\n" + block + text[len("[tools]\n"):]
	} else {
		text += "\n[tools]\n" + block
	}
	return os.WriteFile(path, []byte(text), 0o644)
}
