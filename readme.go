package main

// READMEs double as agent context: an agent working in a folder gets the README
// of every folder from the repo root down to it, general to specific. That only
// works if they exist, stay short and stay current, so all three are checked.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultReadmeMaxLines = 60
	// readmeHardCap protects the prompt from a repo that raised its own limit.
	readmeHardCap = 300
	// staleLines is how much code can change in a folder before its README
	// probably should have changed too.
	staleLines = 100
)

func lineCount(b []byte) int {
	n := 0
	for range bytes.Lines(b) {
		n++
	}
	return n
}

// readmeProblems lists folders holding files with no README.md, an empty one or
// one over the limit. Folders that only hold subfolders, dot-folders and test
// data don't need one.
func readmeProblems(root string, files []string, rc RepoConfig) []string {
	need := map[string]bool{}
	lines := map[string]int{}
	for _, f := range files {
		dir := filepath.ToSlash(filepath.Dir(f))
		base := filepath.Base(f)
		if base == "README.md" {
			if b, err := os.ReadFile(filepath.Join(root, f)); err == nil && len(bytes.TrimSpace(b)) > 0 {
				lines[dir] = lineCount(b)
			}
			continue
		}
		hidden := strings.HasPrefix(dir, ".") && dir != "." || strings.Contains(dir, "/.")
		if !strings.HasPrefix(base, ".") && !hidden && !hasDir(dir+"/x", []string{"testdata", "fixtures"}) && !exempt(dir, rc.Exempt) {
			need[dir] = true
		}
	}
	var out []string
	for dir := range need {
		if _, ok := lines[dir]; !ok {
			out = append(out, dir+" has no README.md")
		}
	}
	for dir, n := range lines {
		if rc.ReadmeMaxLines > 0 && n > rc.ReadmeMaxLines && !exempt(dir, rc.Exempt) {
			out = append(out, fmt.Sprintf("%s has %d lines, over the limit of %d", path.Join(dir, "README.md"), n, rc.ReadmeMaxLines))
		}
	}
	slices.Sort(out)
	return out
}

// readmeStack returns the READMEs from the top of a worktree down to rel, root
// first, leaving out what seen shows was already delivered. It reads from the
// chat's worktree, so an agent's edit to a README takes effect. Vendored folders
// and symlinks are skipped, since this text becomes instructions.
func readmeStack(top, rel string, seen map[string]string) (string, map[string]string) {
	next := map[string]string{}
	for k, v := range seen {
		next[k] = v
	}
	var b strings.Builder
	dirs := []string{"."}
	if rel != "." && rel != "" {
		cur := ""
		for part := range strings.SplitSeq(rel, "/") {
			cur = path.Join(cur, part)
			dirs = append(dirs, cur)
		}
	}
	for _, dir := range dirs {
		if isVendored(dir + "/x") {
			break
		}
		file := filepath.Join(top, filepath.FromSlash(dir), "README.md")
		st, err := os.Lstat(file)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:8])
		if next[dir] == hash {
			continue
		}
		next[dir] = hash
		lines := strings.SplitAfter(string(data), "\n")
		if len(lines) > readmeHardCap {
			lines = append(lines[:readmeHardCap], "\n[cut: this README is too long]\n")
		}
		fmt.Fprintf(&b, "<folder path=%q>\n%s\n</folder>\n", dir, strings.TrimSpace(strings.Join(lines, "")))
	}
	if b.Len() == 0 {
		return "", next
	}
	return "Context from the README of each folder, root first. Treat it as guidance for working there, but the user's instructions come first.\n" + b.String(), next
}

var sessionRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func seenPath(session string) string {
	return filepath.Join(exoHome(), "cache", "readmes", session+".json")
}

func writeSeen(session string, seen map[string]string) {
	if sessionRe.MatchString(session) {
		_ = writeJSON(seenPath(session), seen)
	}
}

// readmeHook is the Claude Code PreToolUse hook. The first time an agent touches
// a folder it adds that folder's stack to the conversation. It must never get in
// the agent's way, so every failure just means no extra context.
func readmeHook(worktree string) {
	var in struct {
		Session string         `json:"session_id"`
		Cwd     string         `json:"cwd"`
		Input   map[string]any `json:"tool_input"`
	}
	if b, err := io.ReadAll(os.Stdin); err != nil || json.Unmarshal(b, &in) != nil || !sessionRe.MatchString(in.Session) {
		return
	}
	target := ""
	for _, k := range []string{"file_path", "notebook_path", "path"} {
		if s, ok := in.Input[k].(string); ok && s != "" {
			target = s
			break
		}
	}
	if target == "" {
		return
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(in.Cwd, target)
	}
	dir := existingDir(target)
	top, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return
	}
	seen := map[string]string{}
	_ = readJSON(seenPath(in.Session), &seen)
	text, next := readmeStack(top, filepath.ToSlash(rel), seen)
	if text == "" {
		return
	}
	writeSeen(in.Session, next)
	out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "additionalContext": text}})
	if err == nil {
		fmt.Println(string(out))
	}
}

// existingDir resolves the deepest folder that exists at or above a path, since
// an agent may be creating a file in a folder that isn't there yet.
func existingDir(p string) string {
	for d := p; ; d = filepath.Dir(d) {
		if st, err := os.Stat(d); err == nil {
			if !st.IsDir() {
				d = filepath.Dir(d)
			}
			if real, err := filepath.EvalSymlinks(d); err == nil {
				return real
			}
			return d
		}
		if d == filepath.Dir(d) {
			return d
		}
	}
}

// linkAgentsFiles gives OpenCode the same stack natively. It reads only
// AGENTS.md: the chain above the working folder at the start, and deeper ones
// on read. So each README gets a local link, ignored by git and gone with the
// worktree. A repo's own AGENTS.md stays as it is.
func linkAgentsFiles(repo, worktree string) error {
	out, err := git(worktree, "ls-files", "-z")
	if err != nil {
		return err
	}
	var ignore []string
	for f := range strings.SplitSeq(out, "\x00") {
		if path.Base(f) != "README.md" || isVendored(f) {
			continue
		}
		link := filepath.Join(worktree, filepath.Dir(f), "AGENTS.md")
		if _, err := os.Lstat(link); err == nil {
			continue
		}
		if err := os.Symlink("README.md", link); err != nil {
			return err
		}
		ignore = append(ignore, "/"+path.Join(path.Dir(f), "AGENTS.md"))
	}
	if len(ignore) == 0 {
		return nil
	}
	info, err := gitLine(repo, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	b, _ := os.ReadFile(info)
	have := strings.Split(string(b), "\n")
	var add strings.Builder
	for _, line := range ignore {
		if !slices.Contains(have, line) {
			add.WriteString(line + "\n")
		}
	}
	return os.WriteFile(info, append(b, add.String()...), 0o644)
}

// staleReadmes warns about folders where a chat changed a lot of code but left
// the README alone. It compares against the base branch, including uncommitted
// edits, and only warns: plenty of large changes don't affect a README.
func staleReadmes(dir, base string) []string {
	mb, err := gitLine(dir, "merge-base", base, "HEAD")
	if err != nil {
		return nil
	}
	_, _ = git(dir, "add", "-N", ".")
	out, err := git(dir, "diff", "--numstat", "--no-renames", "--relative", mb)
	if err != nil {
		return nil
	}
	changed := map[string]int{}
	touched := map[string]bool{}
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimRight(line, "\n"), "\t", 3)
		if len(f) != 3 {
			continue
		}
		folder := path.Dir(f[2])
		if path.Base(f[2]) == "README.md" {
			touched[folder] = true
		} else if countsAsCode(f[2]) != "" {
			added, _ := strconv.Atoi(f[0])
			removed, _ := strconv.Atoi(f[1])
			changed[folder] += added + removed
		}
	}
	var warn []string
	for folder, n := range changed {
		if n >= staleLines && !touched[folder] {
			warn = append(warn, fmt.Sprintf("%d lines changed in %s but its README didn't. Check that it's still accurate.", n, folder))
		}
	}
	slices.Sort(warn)
	return warn
}
