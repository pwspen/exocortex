package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"exocortex/internal/jsonfile"
)

// maxCommitMagnitude caps the setting at a million lines a side.
const maxCommitMagnitude = 6

// generatedFiles change by the thousand without anyone writing them, so they
// don't count toward a commit's size. Binary files and exempt paths don't either.
var generatedFiles = []string{"*.lock", "package-lock.json", "pnpm-lock.yaml", "go.sum", "*.min.js", "*.min.css", "*.map"}

// commitLimit is the most lines one commit may add, and separately delete.
func commitLimit(magnitude int) int {
	n := 1
	for range magnitude {
		n *= 10
	}
	return n
}

// lines writes a count with thousands separators, like 10,000.
func lines(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// numstatSize sums git's --numstat lines, leaving out what commitSizeExempt does.
func numstatSize(out string, exemptions []string) (adds, dels int) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 3)
		// Binary files show "-" for both counts.
		if len(f) < 3 || f[0] == "-" || commitSizeExempt(f[2], exemptions) {
			continue
		}
		a, _ := strconv.Atoi(f[0])
		d, _ := strconv.Atoi(f[1])
		adds, dels = adds+a, dels+d
	}
	return adds, dels
}

func commitSizeExempt(path string, exemptions []string) bool {
	return exempt(path, generatedFiles) || exempt(path, exemptions)
}

func sizeProblem(what string, adds, dels, limit int) string {
	var over []string
	if adds > limit {
		over = append(over, "adds "+lines(adds))
	}
	if dels > limit {
		over = append(over, "deletes "+lines(dels))
	}
	if len(over) == 0 {
		return ""
	}
	return fmt.Sprintf("%s %s lines, over the limit of %s a side.", what, strings.Join(over, " and "), lines(limit))
}

// stagedSize checks what the commit hook is about to commit.
func stagedSize(dir, index string, exemptions []string, limit int) CheckStep {
	out, err := gitEnvRaw(dir, indexEnv(index), "diff", "--cached", "--relative", "--no-renames", "--numstat", "--", ".")
	if err != nil {
		return CheckStep{Step: "commit_size", Output: err.Error()}
	}
	adds, dels := numstatSize(out, exemptions)
	if problem := sizeProblem("This commit", adds, dels, limit); problem != "" {
		return CheckStep{Step: "commit_size", Output: problem + " Commit the work in smaller parts."}
	}
	return CheckStep{Step: "commit_size", OK: true}
}

// branchSize checks each commit since the branch left base, which catches
// commits that skipped the hook and the one a merge makes of leftover edits.
func branchSize(dir, base string, exemptions []string, limit int) CheckStep {
	mb, err := gitLine(dir, "merge-base", base, "HEAD")
	if err != nil {
		return CheckStep{Step: "commit_size", Output: err.Error()}
	}
	out, err := git(dir, "log", "--relative", "--no-renames", "--numstat", "--format=%x00%h%x1f%s", mb+"..HEAD", "--", ".")
	if err != nil {
		return CheckStep{Step: "commit_size", Output: err.Error()}
	}
	var problems []string
	for _, rec := range strings.Split(out, "\x00")[1:] {
		head, stats, _ := strings.Cut(rec, "\n")
		sha, title, _ := strings.Cut(head, "\x1f")
		adds, dels := numstatSize(stats, exemptions)
		if problem := sizeProblem(fmt.Sprintf("Commit %s %q", sha, title), adds, dels, limit); problem != "" {
			problems = append(problems, problem)
		}
	}
	if len(problems) == 0 {
		return CheckStep{Step: "commit_size", OK: true}
	}
	return CheckStep{Step: "commit_size", Output: strings.Join(problems[:min(len(problems), listedFiles)], "\n") +
		"\nSplit these into smaller commits, for example by resetting to before one and committing it again in parts."}
}

// addCommitSize checks a chat's commits here rather than in its container:
// it only reads git, so nothing from the chat runs.
func (a *App) addCommitSize(res *CheckResult, p Project, worktree string) {
	if current, ok := a.project(p.Slug); ok {
		p = current
	}
	if !p.CheckPolicy.enabled("commit_size") {
		return
	}
	dir := filepath.Join(worktree, p.Path)
	step := branchSize(dir, p.Base, loadRepoConfig(dir).Exempt, commitLimit(a.limits().CommitMagnitude))
	res.Steps = append(res.Steps, step)
	res.OK = res.OK && step.OK
}

// Container homes have no config.json of their own, so the commit hook there
// gets the limits written beside the projects it checks.
func writeHomeLimits(home string, l Limits) error {
	file := filepath.Join(home, "config.json")
	cfg := map[string]any{}
	if err := jsonfile.Read(file, &cfg); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg["limits"] = l
	return jsonfile.Write(file, cfg)
}

func refreshHomeLimits(l Limits) error {
	projectHomesMu.Lock()
	defer projectHomesMu.Unlock()
	homes, err := filepath.Glob(filepath.Join(sandboxDir(), "*", "projects.json"))
	if err != nil {
		return err
	}
	for _, file := range homes {
		if err := writeHomeLimits(filepath.Dir(file), l); err != nil {
			return err
		}
	}
	return nil
}
