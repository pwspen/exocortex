package app

// The secrets check: commits must not add a recognisable key or one of this
// machine's secret values. The hook checks staged lines; after turns and
// before merges exo checks every commit since the base and its message. See
// web/src/projects/checks.md.

import (
	"fmt"
	"strings"

	"exocortex/internal/redact"
)

// secretFinder knows exo's service secrets and secret environment values.
// It leaves out the repo's .env files, whose examples are meant to be committed.
func secretFinder() *redact.Redactor { return redact.New(readSecrets()) }

// branchRange is the commits a chat would land: those since the branch left
// base, minus any already on GitHub's base, which aren't the chat's to fix.
func branchRange(dir, base string) (mb string, revs []string, err error) {
	if mb, err = gitLine(dir, "merge-base", base, "HEAD"); err != nil {
		return "", nil, err
	}
	revs = []string{mb + "..HEAD"}
	if _, err := gitLine(dir, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+base); err == nil {
		revs = append(revs, "^refs/remotes/origin/"+base)
	}
	return mb, revs, nil
}

// patchSecrets names what a zero-context patch's added lines leak, by file.
// Paths are the repo's; exemptions are the project's, under prefix.
func patchSecrets(patch, prefix string, f *redact.Redactor, exemptions []string) []string {
	var out []string
	file, header := "", false
	var added strings.Builder
	flush := func() {
		rel, inside := strings.CutPrefix(file, prefix)
		if file != "" && !(inside && exempt(rel, exemptions)) {
			for _, what := range f.Find(added.String()) {
				out = append(out, what+" in "+file)
			}
		}
		added.Reset()
	}
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			file, header = "", true
		case header && strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "@@"):
			header = false
		case !header && strings.HasPrefix(line, "+"):
			added.WriteString(line[1:] + "\n")
		}
	}
	flush()
	return out
}

func projectPrefix(p Project) string {
	if p.Path == "." || p.Path == "" {
		return ""
	}
	return p.Path + "/"
}

const secretsFix = "\nRemove them and rewrite the commits that added them: a later commit deleting a key still publishes it. " +
	"If one is a test fixture, add its path to \"exempt\" in exo.json."

// stagedSecrets checks what the commit hook is about to commit.
func stagedSecrets(dir, index, prefix string, exemptions []string) CheckStep {
	out, err := gitEnvRaw(dir, indexEnv(index), "diff", "--cached", "-U0", "--no-color", "--no-renames", "--no-ext-diff")
	if err != nil {
		return CheckStep{Step: "secrets", Output: err.Error()}
	}
	if found := patchSecrets(out, prefix, secretFinder(), exemptions); len(found) > 0 {
		return CheckStep{Step: "secrets", Output: "This commit adds " + strings.Join(found[:min(len(found), listedFiles)], ", ") + "." + secretsFix}
	}
	return CheckStep{Step: "secrets", OK: true}
}

// branchSecrets checks each commit a chat would land, and its message.
func branchSecrets(dir, base, prefix string, exemptions []string) CheckStep {
	_, revs, err := branchRange(dir, base)
	if err != nil {
		return CheckStep{Step: "secrets", Output: err.Error()}
	}
	out, err := git(dir, append([]string{"log", "-p", "-U0", "--no-color", "--no-renames", "--no-ext-diff", "--format=%x00%h%x1f%B%x1e"}, revs...)...)
	if err != nil {
		return CheckStep{Step: "secrets", Output: err.Error()}
	}
	f := secretFinder()
	var problems []string
	for _, rec := range strings.Split(out, "\x00")[1:] {
		head, patch, _ := strings.Cut(rec, "\x1e")
		sha, msg, _ := strings.Cut(head, "\x1f")
		found := patchSecrets(patch, prefix, f, exemptions)
		for _, what := range f.Find(msg) {
			found = append(found, what+" in its message")
		}
		if len(found) > 0 {
			title, _ := splitMessage(msg)
			problems = append(problems, fmt.Sprintf("Commit %s %q adds %s.", sha, title, strings.Join(found, ", ")))
		}
	}
	if len(problems) == 0 {
		return CheckStep{Step: "secrets", OK: true}
	}
	return CheckStep{Step: "secrets", Output: strings.Join(problems[:min(len(problems), listedFiles)], "\n") + secretsFix}
}
