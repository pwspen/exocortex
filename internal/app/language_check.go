package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// defaultExempt lists what isn't a programming language in the sense of this
// rule, or has no toolchain worth requiring yet. Repos extend it in exo.json.
var defaultExempt = []string{
	"*.md", "*.mdx", "*.txt", "*.rst", "*.json", "*.jsonc", "*.yaml", "*.yml", "*.toml", "*.lock", "*.ini", "*.cfg", "*.conf",
	"*.csv", "*.tsv", "*.xml", "*.html", "*.css", "*.scss", "*.svg", "*.sql", "*.sh", "*.bash", "*.zsh", "*.env*", "*.example",
	"*.tmpl", "*.ipynb", "go.mod", "go.sum", "Dockerfile*", "Containerfile*", "Makefile", "justfile", "Justfile", ".justfile", "LICENSE*", "NOTICE*", "CODEOWNERS",
	".gitignore", ".gitattributes", ".gitkeep", ".dockerignore", ".npmrc", ".nvmrc", ".python-version", ".editorconfig", ".prettierignore",
}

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

// The comparison starts at the branch point for chat worktrees. The commit hook
// instead checks the exact staged paths, including those in a temporary index.
func (p Project) languageChanges(dir string, index *string) ([]string, error) {
	diff := []string{"diff", "--relative", "--no-renames", "--diff-filter=ACMTUXB", "--name-only", "-z"}
	if index != nil {
		out, err := gitEnvRaw(dir, indexEnv(*index), append(diff, "--cached", "--", ".")...)
		return nulPaths(out), err
	}

	base := "HEAD"
	hasHead := hasCommits(dir)
	if p.Base != "" && hasHead {
		var err error
		base, err = gitLine(dir, "merge-base", "HEAD", "refs/heads/"+p.Base)
		if err != nil {
			return nil, err
		}
	}
	var tracked string
	var err error
	if hasHead {
		tracked, err = git(dir, append(diff, base, "--", ".")...)
	} else {
		tracked, err = git(dir, "ls-files", "--cached", "-z", "--", ".")
	}
	if err != nil {
		return nil, err
	}
	untracked, err := git(dir, "ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	paths := nulPaths(tracked + untracked)
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func nulPaths(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

func (p Project) languageProblems(dir string, exemptions []string, index *string) string {
	paths, err := p.languageChanges(dir, index)
	if err != nil {
		return fmt.Sprintf("Could not check changed files: %v", err)
	}
	catalog := effectiveToolchains(p.Toolchains)
	patterns := append(slices.Clone(defaultExempt), exemptions...)
	var unsupported []string
	for _, file := range paths {
		if index == nil {
			if _, err := os.Lstat(filepath.Join(dir, file)); os.IsNotExist(err) {
				continue
			}
		}
		if t := toolchainFor(catalog, file); t != nil {
			if !p.languageEnabled(t.ID) {
				unsupported = append(unsupported, fmt.Sprintf("%s (%s is disabled)", file, t.Name))
			}
			continue
		}
		if !exempt(file, patterns) && !sourceIsBinary(dir, file, index) {
			unsupported = append(unsupported, file)
		}
	}
	if len(unsupported) == 0 {
		return ""
	}
	return "These changed files have no enabled language. Review Languages & Toolchains on the project page:\n" +
		strings.Join(unsupported[:min(len(unsupported), listedFiles)], "\n")
}

func sourceIsBinary(dir, file string, index *string) bool {
	if index == nil {
		path := filepath.Join(dir, file)
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return false
		}
		return looksBinary(path)
	}
	cmd := exec.Command("git", "cat-file", "blob", ":./"+file)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), pinWorktree(dir)...), indexEnv(*index)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(out, sniffBytes))
	out.Close()
	waitErr := cmd.Wait()
	return err == nil && (waitErr == nil || len(data) == sniffBytes) && bytes.IndexByte(data, 0) >= 0
}
