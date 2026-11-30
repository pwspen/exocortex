package app

// Worktrees and merging. All of it shells
// out to git so a repo stays fully usable without exo.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if pin := pinWorktree(dir); pin != nil {
		cmd.Env = append(os.Environ(), pin...)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, tail(errb.String()+out.String(), gitTail))
	}
	return out.String(), nil
}

// gitEnv is git with extra environment, for the hook's own index file.
func gitEnv(dir string, env []string, args ...string) (string, error) {
	out, err := gitEnvRaw(dir, env, args...)
	return strings.TrimSpace(out), err
}

func gitEnvRaw(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, append(append(os.Environ(), pinWorktree(dir)...), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, tail(string(out), cmdTail))
	}
	return string(out), nil
}

// clearGitEnv detaches CLI startup from the caller's repository, including when
// git launched us as a hook. Keep configuration (notably sandbox hooksPath) and
// return the caller's index for explicit staged reads and writes in the hook.
func clearGitEnv() string {
	index := os.Getenv("GIT_INDEX_FILE")
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_PREFIX", "GIT_COMMON_DIR",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE"} {
		_ = os.Unsetenv(k)
	}
	return index
}

var chatWorktreeRe = regexp.MustCompile(`^(.*/\.exo/wt/[0-9]{10}-[0-9a-f]{8})(/|$)`)

// pinWorktree names a chat worktree's git folder outright. Otherwise git finds
// it from the worktree's .git file, or from a .git an agent made in a subfolder,
// and either could point exo's own git at config that runs a command here.
func pinWorktree(dir string) []string {
	m := chatWorktreeRe.FindStringSubmatch(filepath.ToSlash(filepath.Clean(dir)))
	if m == nil {
		return nil
	}
	root := filepath.FromSlash(m[1])
	id := filepath.Base(root)
	common := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(root))), ".git")
	if st, err := os.Stat(common); err != nil || !st.IsDir() {
		return nil
	}
	return []string{"GIT_DIR=" + filepath.Join(common, "worktrees", id), "GIT_WORK_TREE=" + root}
}

func gitLine(dir string, args ...string) (string, error) {
	s, err := git(dir, args...)
	return strings.TrimSpace(s), err
}

// How much of a long output exo keeps, in bytes from the end, by where it ends
// up. The adapters' own are in agent/agent.go.
const (
	replyTail   = 200  // a model's reply quoted in an error
	serviceTail = 300  // an outside service's error, or git's in a short message
	cmdTail     = 400  // a failed command in an error
	installTail = 500  // a failed tool install
	gitTail     = 800  // a failed git command, its errors and output together
	restartTail = 1200 // the restart log on the project page
	msgTail     = 2000 // a browser's errors
	outputTail  = 3000 // a failed check sent back
	checkTail   = 6000 // a failed check step
)

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		// The cut can land inside a multi-byte character.
		return "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

// repoLocks serializes repository operations. In a monorepo every
// project shares one.
var repoLocks sync.Map

func repoLock(repo string) *sync.Mutex {
	m, _ := repoLocks.LoadOrStore(repo, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func repoRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	// --git-common-dir resolves a linked worktree back to the main checkout.
	common, err := gitLine(abs, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("%s is not a git repo", path)
	}
	return filepath.Dir(common), nil
}

// baseBranch finds a repo's default branch. The checked-out branch is only a
// last resort, because it's often a feature branch.
func baseBranch(repo string) string {
	if s, err := gitLine(repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimPrefix(s, "origin/"); branchExists(repo, name) {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if branchExists(repo, name) {
			return name
		}
	}
	if s, err := gitLine(repo, "symbolic-ref", "--short", "HEAD"); err == nil && s != "" {
		return s
	}
	return "main"
}

func branchExists(repo, name string) bool {
	_, err := git(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

func localBranches(repo string) []string {
	out, err := git(repo, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil
	}
	var names []string
	for name := range strings.Lines(out) {
		name = strings.TrimSpace(name)
		if !strings.HasPrefix(name, "exo/") && !strings.HasPrefix(name, "worktree-agent-") {
			names = append(names, name)
		}
	}
	return names
}

// otherHook reports a pre-commit hook exo didn't write. exo leaves it in place,
// which means its checks don't run at commit.
func otherHook(repo string) bool {
	path, err := gitLine(repo, "rev-parse", "--path-format=absolute", "--git-path", "hooks/pre-commit")
	if err != nil {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && !bytes.Contains(b, []byte("Added by exo"))
}

// prepareRepo keeps exo's working files out of the repo's status and diffs
// without editing a tracked file, and adds the pre-commit check.
func prepareRepo(repo string) error {
	info, err := gitLine(repo, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	b, _ := os.ReadFile(info)
	if !bytes.Contains(b, []byte("/.exo/")) {
		if err := os.MkdirAll(filepath.Dir(info), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(info, append(b, []byte("/.exo/\n")...), 0o644); err != nil {
			return err
		}
	}
	// An rr-cache folder turns rerere on without touching the repo's config, so
	// a conflict resolved once stays resolved when the chat rebases again.
	rr, err := gitLine(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(rr, "rr-cache"), 0o755); err != nil {
		return err
	}
	if err := installCommitRefHook(repo); err != nil {
		return err
	}
	if err := installHook(repo, "pre-commit", `check --hook`); err != nil {
		return err
	}
	return installHook(repo, "commit-msg", `check --message "$1"`)
}

// installHook runs exo with args as the named hook. It never replaces someone
// else's hook, only an older one of its own.
func installHook(repo, name, args string) error {
	path, err := repoHookPath(repo, name)
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(path); err == nil && !bytes.Contains(b, []byte("Added by exo")) {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	script := fmt.Sprintf("#!/bin/sh\n# Added by exo. Skip once with: git commit --no-verify\nEXO_HOME=%q exec %q %s\n", exoHome(), self, args)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(script), 0o755)
}

func hasCommits(repo string) bool {
	_, err := git(repo, "rev-parse", "--verify", "HEAD")
	return err == nil
}

// ensureRootCommit gives a repo with no commits an empty one on the branch it
// would be on, since chats branch from a commit. It goes around the index and
// hooks, so staged and untracked files stay as they were.
func ensureRootCommit(repo string) error {
	if hasCommits(repo) {
		return nil
	}
	branch, err := gitLine(repo, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch == "" {
		branch = "main"
	}
	tree, err := gitLine(repo, "mktree")
	if err != nil {
		return err
	}
	var args []string
	if email, _ := gitLine(repo, "config", "user.email"); email == "" {
		args = []string{"-c", "user.name=exo", "-c", "user.email=exo@localhost"}
	}
	sha, err := gitLine(repo, append(args, "commit-tree", tree, "-m", "Start "+filepath.Base(repo))...)
	if err != nil {
		return err
	}
	// The empty old value makes this fail rather than move a branch that exists.
	_, err = git(repo, "update-ref", "refs/heads/"+branch, sha, "")
	return err
}

func createWorktree(p Project, chatID, start string) (branch, dir string, err error) {
	branch = "exo/chat/" + chatID
	dir = filepath.Join(p.Repo, ".exo", "wt", chatID)
	_, err = git(p.Repo, "worktree", "add", "-q", "-b", branch, dir, start)
	return branch, dir, err
}

// reopenWorktree checks a closed chat's branch out again at the path it had,
// so the agent's session, which is keyed by folder, resumes.
func reopenWorktree(p Project, chatID, branch string) (dir string, err error) {
	dir = filepath.Join(p.Repo, ".exo", "wt", chatID)
	_, err = git(p.Repo, "worktree", "add", "-q", dir, branch)
	return dir, err
}

func removeWorktree(repo, dir, branch string) {
	if _, err := git(repo, "worktree", "remove", "--force", dir); err != nil {
		_ = os.RemoveAll(dir)
		_, _ = git(repo, "worktree", "prune")
	}
	_, _ = git(repo, "branch", "-D", branch)
}

func dirty(dir string) bool {
	s, err := git(dir, "status", "--porcelain")
	return err == nil && strings.TrimSpace(s) != ""
}

// snapshot commits whatever the agent left uncommitted, as the project's
// identity. It skips the hook because the merge runs the same checks right after.
func snapshot(dir, msg string, r CommitRules) error {
	if !dirty(dir) {
		return nil
	}
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	_, err := git(dir, append(r.exoConfig(), "commit", "-q", "--no-verify", "-m", msg)...)
	return err
}

var errConflict = errors.New("conflict")

// conflictError is a land that conflicted, with the files git stopped on.
type conflictError struct {
	files []string
	err   error
}

func (e *conflictError) Error() string { return e.err.Error() }
func (e *conflictError) Unwrap() error { return errConflict }

// unmerged lists the files a stopped rebase or merge left in conflict.
func unmerged(dir string) []string {
	out, _ := git(dir, "diff", "--name-only", "--diff-filter=U")
	return strings.Fields(out)
}

// land puts the chat branch on top of the base and returns the commit the base
// fast-forwards to. A branch that already contains the base lands as it is.
// Rebasing keeps the base's history a line, and stops that rerere resolved
// from an earlier fix continue on their own. Any other conflict goes back to
// the agent, except on a branch that merged the base by hand: rebasing replays
// each commit alone and loses what that merge resolved, so it merges instead.
// Rebased commits keep their authors and get the project's committer.
func land(base, dir string, r CommitRules) (string, error) {
	if _, err := git(dir, "merge-base", "--is-ancestor", base, "HEAD"); err == nil {
		return gitLine(dir, "rev-parse", "HEAD")
	}
	committer := r.env("COMMITTER")
	_, err := gitEnv(dir, committer, "-c", "rerere.autoUpdate=true", "rebase", base)
	for i := 0; err != nil && i < 100 && len(unmerged(dir)) == 0 && rebasing(dir); i++ {
		_, err = gitEnv(dir, append(committer, "GIT_EDITOR=true"), "-c", "rerere.autoUpdate=true", "-c", "core.hooksPath=/dev/null", "rebase", "--continue")
	}
	if err == nil {
		return gitLine(dir, "rev-parse", "HEAD")
	}
	files := unmerged(dir)
	_, _ = git(dir, "rebase", "--abort")
	if merges, _ := gitLine(dir, "rev-list", "--merges", "-n", "1", base+"..HEAD"); merges != "" {
		merge := append(r.exoConfig(), "merge", "-q", "--no-edit", "--no-verify", base)
		if _, merr := git(dir, merge...); merr == nil {
			return gitLine(dir, "rev-parse", "HEAD")
		}
		files = unmerged(dir)
		_, _ = git(dir, "merge", "--abort")
	}
	return "", &conflictError{files, fmt.Errorf("%w with %s: %v", errConflict, base, err)}
}

// rebasing reports whether a rebase stopped partway in dir.
func rebasing(dir string) bool {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		if p, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", d); err == nil {
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
	}
	return false
}

// A non-checked-out base needs a compare-and-swap: external Git commands do
// not participate in exo's repository lock.
func advanceFrom(repo, base, sha, expected string) error {
	if cur, _ := gitLine(repo, "symbolic-ref", "--short", "HEAD"); cur == base {
		_, err := git(repo, "merge", "-q", "--ff-only", sha)
		if err != nil {
			return errors.New("the main checkout has local changes in the way: " + tail(err.Error(), serviceTail))
		}
		return nil
	}
	if expected != "" {
		worktrees, err := git(repo, "worktree", "list", "--porcelain")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(worktrees, "\n") {
			if line == "branch refs/heads/"+base {
				return fmt.Errorf("base branch %s is checked out in another worktree", base)
			}
		}
		_, err = git(repo, "update-ref", "refs/heads/"+base, sha, expected)
		return err
	}
	_, err := git(repo, "branch", "-f", base, sha)
	return err
}

// diffAgainstBase shows what a chat would land, including uncommitted edits.
func diffAgainstBase(dir, base string) (string, error) {
	mb, err := gitLine(dir, "merge-base", base, "HEAD")
	if err != nil {
		return "", err
	}
	// Intent-to-add makes new files show up without staging their content.
	_, _ = git(dir, "add", "-N", ".")
	return git(dir, "diff", "--no-color", mb)
}

// Commit is one commit a chat made, for the gutter beside its messages.
type Commit struct {
	Chat     string `json:"chat,omitempty"`
	SHA      string `json:"sha"`
	Title    string `json:"title"`
	Body     string `json:"body,omitempty"`
	Adds     int    `json:"adds"`
	Dels     int    `json:"dels"`
	Time     int64  `json:"time"` // author time in ms, which a rebase keeps
	LandedAt int64  `json:"landed_at,omitempty"`
}

// chatCommits lists the commits on a worktree's branch since it left base,
// oldest first, with the lines each added and removed.
func chatCommits(dir, base string) []Commit {
	mb, err := gitLine(dir, "merge-base", base, "HEAD")
	if err != nil {
		return nil
	}
	out, err := git(dir, "log", "--reverse", "--numstat", "--format=%x00%H%x1f%at%x1f%s", mb+"..HEAD")
	if err != nil {
		return nil
	}
	var commits []Commit
	for _, rec := range strings.Split(out, "\x00")[1:] {
		head, stats, _ := strings.Cut(rec, "\n")
		f := strings.SplitN(head, "\x1f", 3)
		if len(f) < 3 {
			continue
		}
		at, _ := strconv.ParseInt(f[1], 10, 64)
		c := Commit{SHA: f[0], Title: f[2], Time: at * 1000}
		for _, l := range strings.Split(stats, "\n") {
			// Binary files show "-" for both counts, which parse as 0.
			if parts := strings.Fields(l); len(parts) >= 3 {
				n, _ := strconv.Atoi(parts[0])
				d, _ := strconv.Atoi(parts[1])
				c.Adds, c.Dels = c.Adds+n, c.Dels+d
			}
		}
		commits = append(commits, c)
	}
	return commits
}

// projectHistory returns newest commits on the project base, with one extra for pagination.
func projectHistory(p Project, skip int) ([]Commit, error) {
	out, err := git(p.Repo, "log", "--first-parent", "--numstat", "--max-count=31", fmt.Sprintf("--skip=%d", skip), "--format=%x00%H%x1f%at%x1f%s%x1f%b%x1e", p.Base, "--", p.Path)
	if err != nil {
		return nil, err
	}
	commits := []Commit{}
	for _, rec := range strings.Split(out, "\x00")[1:] {
		head, stats, ok := strings.Cut(rec, "\x1e")
		f := strings.SplitN(head, "\x1f", 4)
		if !ok || len(f) != 4 {
			continue
		}
		at, _ := strconv.ParseInt(f[1], 10, 64)
		c := Commit{SHA: f[0], Title: f[2], Body: strings.TrimSpace(f[3]), Time: at * 1000}
		for _, line := range strings.Split(stats, "\n") {
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			a, _ := strconv.Atoi(parts[0])
			d, _ := strconv.Atoi(parts[1])
			c.Adds += a
			c.Dels += d
		}
		commits = append(commits, c)
	}
	return commits, nil
}
