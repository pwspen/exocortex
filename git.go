package main

// Forks are git branches + worktrees, named hierarchically with dots:
// "auth" forks the base branch, "auth.v2" forks "auth", to any depth.
// Branch exo/<name> lives in worktree .exo/wt/<name>. A fork merges into its
// parent (never past it), so merges flow up the hierarchy one level at a time.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.quotepath=off"}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func gitEnv(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.quotepath=off"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

type Fork struct {
	Name         string `json:"name"`
	Node         string `json:"node"` // repo-relative path the fork is about
	Base         string `json:"base"` // root branch at the top of the hierarchy
	Kind         string `json:"kind"` // variant (pick one) | feature (combine all)
	Status       string `json:"status"`
	Created      int64  `json:"created"`
	Note         string `json:"note,omitempty"`
	MergedInto   string `json:"merged_into,omitempty"`
	MergedCommit string `json:"merged_commit,omitempty"`
	Reason       string `json:"reason,omitempty"`
	CheckLog     string `json:"check_log,omitempty"`
}

func (f Fork) Parent() string {
	if i := strings.LastIndex(f.Name, "."); i >= 0 {
		return f.Name[:i]
	}
	return ""
}

func (f Fork) Leaf() string { return f.Name[strings.LastIndex(f.Name, ".")+1:] }

func (f Fork) ParentBranch() string {
	if p := f.Parent(); p != "" {
		return "exo/" + p
	}
	return f.Base
}

func (a *App) forkFile(name string) string {
	return filepath.Join(a.cfg.Root, ".exo", "forks", name+".toml")
}

func (a *App) Forks() []Fork {
	files, _ := filepath.Glob(filepath.Join(a.cfg.Root, ".exo", "forks", "*.toml"))
	var out []Fork
	for _, p := range files {
		if f, ok := a.Fork(strings.TrimSuffix(filepath.Base(p), ".toml")); ok {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *App) Fork(name string) (Fork, bool) {
	if name == "" {
		return Fork{}, false
	}
	t := readTOML(a.forkFile(name))
	if len(t) == 0 {
		return Fork{}, false
	}
	return Fork{
		Name: name, Node: t.Str("node", ""), Base: t.Str("base", "main"), Kind: t.Str("kind", "feature"),
		Status: t.Str("status", "open"), Created: int64(t.Num("created", 0)), Note: t.Str("note", ""),
		MergedInto: t.Str("merged_into", ""), MergedCommit: t.Str("merged_commit", ""),
		Reason: t.Str("reason", ""), CheckLog: t.Str("check_log", ""),
	}, true
}

func (a *App) saveFork(f Fork) error {
	return writeTOML(a.forkFile(f.Name), TOML{
		"node": f.Node, "base": f.Base, "kind": f.Kind, "status": f.Status, "created": f.Created,
		"note": f.Note, "merged_into": f.MergedInto, "merged_commit": f.MergedCommit,
		"reason": f.Reason, "check_log": f.CheckLog,
	})
}

var forkNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func slug(s string) string {
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 24 {
		s = strings.TrimRight(s[:24], "-")
	}
	if s == "" {
		s = strconv.FormatInt(time.Now().Unix()%100000, 36)
	}
	return s
}

// CreateFork forks node (repo path) from `from` ("" = base branch, else a
// fork name), giving it the leaf name `leaf`.
func (a *App) CreateFork(node, from, leaf, kind, note string) (Fork, error) {
	if !forkNameRe.MatchString(leaf) {
		return Fork{}, fmt.Errorf("fork name %q: use lowercase letters, digits, dashes", leaf)
	}
	if kind != "variant" {
		kind = "feature"
	}
	base, err := git(a.cfg.Root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return Fork{}, errors.New("root has no commits yet; commit something first")
	}
	f := Fork{Name: leaf, Node: node, Base: strings.TrimSpace(base), Kind: kind, Status: "open", Created: time.Now().UnixMilli(), Note: note}
	if from != "" {
		pf, ok := a.Fork(from)
		if !ok {
			return Fork{}, fmt.Errorf("no fork %q", from)
		}
		f.Name, f.Base = from+"."+leaf, pf.Base
	}
	if _, exists := a.Fork(f.Name); exists {
		return Fork{}, fmt.Errorf("fork %q exists", f.Name)
	}
	if _, err := git(a.cfg.Root, "worktree", "add", "-q", "-b", "exo/"+f.Name, a.wsDir(f.Name), f.ParentBranch()); err != nil {
		return Fork{}, err
	}
	return f, a.saveFork(f)
}

// lockMerge serializes merges across the server and CLI (the merge queue).
func (a *App) lockMerge() (func(), error) {
	p := filepath.Join(a.cfg.Root, ".exo", "merge.lock")
	os.MkdirAll(filepath.Dir(p), 0o755)
	fh, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX); err != nil {
		fh.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(fh.Fd()), syscall.LOCK_UN); fh.Close() }, nil
}

// nearestSetting looks up a node.toml key from dir upward to the checkout root.
func nearestSetting(top, dir, key string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if v := readTOML(filepath.Join(d, "node.toml")).Str(key, ""); v != "" {
			return v
		}
		if d == top || filepath.Dir(d) == d {
			return ""
		}
	}
}

func runShell(dir, cmdline string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", cmdline)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func tail(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

// Merge runs one fork through the queue: snapshot -> rebase onto parent ->
// format -> check -> measure -> fast-forward parent. Failures stay on the
// fork with their log; nothing touches the parent unless everything passed.
func (a *App) Merge(name string, force bool) (Fork, error) {
	unlock, err := a.lockMerge()
	if err != nil {
		return Fork{}, err
	}
	defer unlock()
	f, ok := a.Fork(name)
	if !ok {
		return f, fmt.Errorf("no fork %q", name)
	}
	if f.Status == "merged" {
		return f, errors.New("already merged")
	}
	if !force {
		for _, c := range a.Forks() {
			if c.Parent() == f.Name && (c.Status == "open" || c.Status == "conflict" || c.Status == "failed") {
				return f, fmt.Errorf("child fork %s is still open: merge or reject it first (or force)", c.Name)
			}
		}
	}
	wt := a.wsDir(f.Name)
	nodeDir := filepath.Join(wt, filepath.FromSlash(f.Node))
	fail := func(status, log string, err error) (Fork, error) {
		f.Status, f.CheckLog = status, tail(log, 4000)
		a.saveFork(f)
		return f, err
	}
	if fmtCmd := nearestSetting(wt, nodeDir, "format"); fmtCmd != "" {
		runShell(nodeDir, fmtCmd, 5*time.Minute)
	}
	if st, _ := git(wt, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		git(wt, "add", "-A")
		if _, err := git(wt, "commit", "-q", "-m", "exo: snapshot "+f.Name+" before merge", "--trailer", "Exo-Fork: "+f.Name); err != nil {
			return fail("failed", err.Error(), err)
		}
	}
	target := f.ParentBranch()
	if out, err := git(wt, "rebase", target); err != nil {
		conflicts, _ := git(wt, "diff", "--name-only", "--diff-filter=U")
		git(wt, "rebase", "--abort")
		return fail("conflict", "rebase onto "+target+" conflicts in:\n"+conflicts+"\n"+out, fmt.Errorf("conflict rebasing onto %s", target))
	}
	if check := nearestSetting(wt, nodeDir, "check"); check != "" {
		if out, err := runShell(nodeDir, check, 15*time.Minute); err != nil {
			return fail("failed", "$ "+check+"\n"+out, fmt.Errorf("check failed: %s", check))
		}
	}
	a.Measure(nodeDir)
	if st, _ := git(wt, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		git(wt, "add", "-A")
		git(wt, "commit", "-q", "-m", "exo: metrics for "+f.Name, "--trailer", "Exo-Fork: "+f.Name)
	}
	sha, _ := git(wt, "rev-parse", "HEAD")
	sha = strings.TrimSpace(sha)
	if err := a.advance(target, "exo/"+f.Name); err != nil {
		return fail("failed", err.Error(), err)
	}
	f.Status, f.MergedInto, f.MergedCommit, f.CheckLog = "merged", target, sha, ""
	a.saveFork(f)
	if f.Kind == "variant" {
		for _, s := range a.Forks() {
			if s.Parent() == f.Parent() && s.Node == f.Node && s.Kind == "variant" && s.Name != f.Name && s.Status == "open" {
				s.Status, s.Reason = "rejected", "lost to "+f.Leaf()
				a.saveFork(s)
			}
		}
	}
	git(a.cfg.Root, "worktree", "remove", "--force", wt)
	a.invalidate()
	return f, nil
}

// advance fast-forwards branch `target` to `src`, in whichever worktree has
// it checked out (so that checkout's files update), or as a bare ref update.
func (a *App) advance(target, src string) error {
	out, _ := git(a.cfg.Root, "worktree", "list", "--porcelain")
	var dir string
	for _, block := range strings.Split(out, "\n\n") {
		var wt, br string
		for _, l := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(l, "worktree "); ok {
				wt = v
			}
			if v, ok := strings.CutPrefix(l, "branch refs/heads/"); ok {
				br = v
			}
		}
		if br == target {
			dir = wt
		}
	}
	if dir != "" {
		_, err := git(dir, "merge", "--ff-only", "-q", src)
		return err
	}
	if _, err := git(a.cfg.Root, "merge-base", "--is-ancestor", target, src); err != nil {
		return fmt.Errorf("%s is not a fast-forward of %s", src, target)
	}
	_, err := git(a.cfg.Root, "branch", "-f", target, src)
	return err
}

func (a *App) Reject(name, reason string) error {
	f, ok := a.Fork(name)
	if !ok {
		return fmt.Errorf("no fork %q", name)
	}
	f.Status, f.Reason = "rejected", reason
	a.invalidate()
	return a.saveFork(f)
}

// Drop removes a fork's worktree and branch (its registry entry stays as a
// tombstone, so the tree still remembers the idea was tried).
func (a *App) Drop(name string) error {
	f, ok := a.Fork(name)
	if !ok {
		return fmt.Errorf("no fork %q", name)
	}
	git(a.cfg.Root, "worktree", "remove", "--force", a.wsDir(name))
	git(a.cfg.Root, "branch", "-D", "exo/"+name)
	if f.Status != "merged" {
		f.Status = "rejected"
	}
	a.invalidate()
	return a.saveFork(f)
}

// Measure runs every `metric.<name> = "<cmd>"` in node.toml and records the
// last number the command prints.
func (a *App) Measure(dir string) map[string]float64 {
	got := map[string]float64{}
	numRe := regexp.MustCompile(`-?\d+(\.\d+)?([eE][-+]?\d+)?`)
	for name, cmd := range readTOML(filepath.Join(dir, "node.toml")).Prefixed("metric") {
		out, err := runShell(dir, cmd, 10*time.Minute)
		nums := numRe.FindAllString(out, -1)
		if err != nil || len(nums) == 0 {
			continue
		}
		v, _ := strconv.ParseFloat(nums[len(nums)-1], 64)
		got[name] = v
		recordMetric(dir, a.cfg.Machine, Metric{Name: name, Value: v, By: "measure"})
	}
	return got
}

// ForkStatus is everything the fork fan-out view shows for one fork.
type ForkStatus struct {
	Fork
	BaseSHA  string              `json:"base_sha"`
	Ahead    int                 `json:"ahead"`
	Behind   int                 `json:"behind"`
	Touched  []string            `json:"touched"`
	Overlaps map[string][]string `json:"overlaps,omitempty"`
	Commits  []string            `json:"commits"`
	Metrics  map[string]float64  `json:"metrics"`
	Exists   bool                `json:"exists"`
}

func (a *App) ForkStatuses() []ForkStatus {
	var out []ForkStatus
	for _, f := range a.Forks() {
		s := ForkStatus{Fork: f, Metrics: map[string]float64{}}
		wt := a.wsDir(f.Name)
		_, err := os.Stat(wt)
		s.Exists = err == nil
		pb := f.ParentBranch()
		if mb, err := git(a.cfg.Root, "merge-base", pb, "exo/"+f.Name); err == nil {
			s.BaseSHA = strings.TrimSpace(mb)
		}
		if c, err := git(a.cfg.Root, "rev-list", "--left-right", "--count", pb+"...exo/"+f.Name); err == nil {
			fmt.Sscan(c, &s.Behind, &s.Ahead)
		}
		touched := map[string]bool{}
		if s.BaseSHA != "" {
			names, _ := git(a.cfg.Root, "diff", "--name-only", s.BaseSHA, "exo/"+f.Name)
			for _, n := range strings.Fields(names) {
				touched[n] = true
			}
		}
		if s.Exists {
			for p := range gitDirty(wt, "") {
				touched[p] = true
			}
			for _, m := range readMetrics(filepath.Join(wt, filepath.FromSlash(f.Node))) {
				if m.T >= f.Created { // only what this fork measured, not inherited history
					s.Metrics[m.Name] = m.Value
				}
			}
		}
		for p := range touched {
			if _, sp := splitSpecial(p); sp == "" {
				s.Touched = append(s.Touched, p)
			}
		}
		sort.Strings(s.Touched)
		log, _ := git(a.cfg.Root, "log", "--format=%h %ct %s", pb+"..exo/"+f.Name)
		for _, l := range strings.Split(strings.TrimSpace(log), "\n") {
			if l != "" {
				s.Commits = append(s.Commits, l)
			}
		}
		out = append(out, s)
	}
	// Early overlap warnings between live siblings (same parent).
	for i := range out {
		for j := range out {
			if i == j || out[i].Parent() != out[j].Parent() || out[j].Status == "merged" || out[j].Status == "rejected" {
				continue
			}
			set := map[string]bool{}
			for _, p := range out[j].Touched {
				set[p] = true
			}
			for _, p := range out[i].Touched {
				if set[p] {
					if out[i].Overlaps == nil {
						out[i].Overlaps = map[string][]string{}
					}
					out[i].Overlaps[out[j].Name] = append(out[i].Overlaps[out[j].Name], p)
				}
			}
		}
	}
	return out
}

// --- diffs between any two (state, path) pairs ---
//
// A side is "REV" or "REV:path". REV is a git rev, "@" for the main working
// tree, or "@fork" for a fork's working tree. Working trees are snapshotted
// to a tree object through a throwaway index, so every comparison becomes a
// plain git tree diff: same node over time, two forks, or two unrelated nodes.

func (a *App) resolveSide(side string) (string, error) {
	rev, p, _ := strings.Cut(side, ":")
	var tree string
	if strings.HasPrefix(rev, "@") {
		dir := a.wsDir(strings.TrimPrefix(rev, "@"))
		idx, err := git(dir, "rev-parse", "--git-path", "index")
		if err != nil {
			return "", err
		}
		idxPath := strings.TrimSpace(idx)
		if !filepath.IsAbs(idxPath) {
			idxPath = filepath.Join(dir, idxPath)
		}
		tmp, err := os.CreateTemp("", "exo-index-")
		if err != nil {
			return "", err
		}
		tmp.Close()
		defer os.Remove(tmp.Name())
		if b, err := os.ReadFile(idxPath); err == nil {
			os.WriteFile(tmp.Name(), b, 0o644) // reuse stat cache: fast on big trees
		} else {
			os.Remove(tmp.Name())
		}
		env := []string{"GIT_INDEX_FILE=" + tmp.Name()}
		if _, err := gitEnv(dir, env, "add", "-A"); err != nil {
			return "", err
		}
		out, err := gitEnv(dir, env, "write-tree")
		if err != nil {
			return "", err
		}
		tree = strings.TrimSpace(out)
	} else {
		out, err := git(a.cfg.Root, "rev-parse", rev+"^{tree}")
		if err != nil {
			return "", err
		}
		tree = strings.TrimSpace(out)
	}
	if p = strings.Trim(p, "/"); p != "" && p != "." {
		out, err := git(a.cfg.Root, "rev-parse", tree+":"+p)
		if err != nil {
			return "", fmt.Errorf("%s has no path %s", rev, p)
		}
		tree = strings.TrimSpace(out)
	}
	return tree, nil
}

type DiffEntry struct {
	Path   string `json:"path"`
	Old    string `json:"old,omitempty"`
	Status string `json:"status"` // A M D R
	Add    int    `json:"add"`
	Del    int    `json:"del"`
	Blob   string `json:"blob,omitempty"`
}

func (a *App) Diff(sideA, sideB string) (string, string, []DiffEntry, error) {
	ta, err := a.resolveSide(sideA)
	if err != nil {
		return "", "", nil, err
	}
	tb, err := a.resolveSide(sideB)
	if err != nil {
		return "", "", nil, err
	}
	raw, err := git(a.cfg.Root, "diff-tree", "-r", "-M", "--no-abbrev", ta, tb)
	if err != nil {
		return "", "", nil, err
	}
	num, _ := git(a.cfg.Root, "diff-tree", "-r", "--no-renames", "--numstat", ta, tb)
	counts := map[string][2]int{}
	for _, l := range strings.Split(num, "\n") {
		parts := strings.SplitN(l, "\t", 3)
		if len(parts) == 3 {
			ad, _ := strconv.Atoi(parts[0])
			de, _ := strconv.Atoi(parts[1])
			counts[parts[2]] = [2]int{ad, de}
		}
	}
	var entries []DiffEntry
	for _, l := range strings.Split(raw, "\n") {
		meta, paths, ok := strings.Cut(l, "\t")
		if !ok || !strings.HasPrefix(meta, ":") {
			continue
		}
		f := strings.Fields(meta)
		e := DiffEntry{Status: f[4][:1], Blob: f[3]}
		ps := strings.Split(paths, "\t")
		e.Path = ps[len(ps)-1]
		if len(ps) == 2 {
			e.Old = ps[0]
			e.Add = counts[e.Path][0]
			e.Del = counts[e.Old][1]
		} else {
			e.Add, e.Del = counts[e.Path][0], counts[e.Path][1]
		}
		if _, sp := splitSpecial(e.Path); sp != "" {
			continue
		}
		entries = append(entries, e)
	}
	return ta, tb, entries, nil
}

func (a *App) FileDiff(ta, tb, p, old string) (string, error) {
	if old == "" {
		old = p
	}
	_, missingA := git(a.cfg.Root, "cat-file", "-e", ta+":"+old)
	_, missingB := git(a.cfg.Root, "cat-file", "-e", tb+":"+p)
	switch {
	case missingA != nil:
		out, err := git(a.cfg.Root, "show", tb+":"+p)
		return "@@ added @@\n" + prefixLines(out, "+"), err
	case missingB != nil:
		out, err := git(a.cfg.Root, "show", ta+":"+old)
		return "@@ deleted @@\n" + prefixLines(out, "-"), err
	}
	return git(a.cfg.Root, "diff", "--no-color", ta+":"+old, tb+":"+p)
}

func prefixLines(s, p string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i := range lines {
		lines[i] = p + lines[i]
	}
	return strings.Join(lines, "\n")
}

// NWay compares several sides against one base, keeping blob ids so the UI
// can show which variants converged on identical content.
func (a *App) NWay(base string, sides []string) (map[string][]DiffEntry, error) {
	out := map[string][]DiffEntry{}
	for _, s := range sides {
		_, _, e, err := a.Diff(base, s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s, err)
		}
		out[s] = e
	}
	return out, nil
}
