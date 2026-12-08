package app

// LOC over a project's history. scc counts each tree, exo keeps only the files
// it treats as code we wrote (see codefiles.go), and counts are cached by tree
// id, which never changes. A commit that didn't touch a project costs nothing,
// and a long history is sampled so it backfills in bounded time.

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

const (
	sccModule  = "github.com/boyter/scc/v3"
	sccVersion = "v3.7.0"
	// locRules is part of the cache key: bump it when the counting rules change.
	// 3 began keeping each tree's file counts beside the cache; 4 stopped
	// counting node's test.js files.
	locRules = 4
	// locMaxPoints bounds the commits a history counts. A plot can't show more.
	locMaxPoints    = 400
	commitChartDays = 30
	// locTimeout bounds counting one tree.
	locTimeout = 2 * time.Minute
	// locRetry is how long a failed backfill waits before a page load tries again.
	locRetry = 5 * time.Minute
)

// sccPath is where exo installs its pinned scc, by version so a bump installs anew.
func sccPath() string { return filepath.Join(toolsDir(), "scc", sccVersion, "scc") }

var sccMu sync.Mutex

// ensureSCC installs the pinned scc with go install on first use, once that
// version is at least a week old, like every other dependency.
func (a *App) ensureSCC() (string, error) {
	sccMu.Lock()
	defer sccMu.Unlock()
	bin := sccPath()
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if err := a.deps.CheckModule(sccModule, sccVersion); err != nil {
		return "", err
	}
	dir := filepath.Dir(bin)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command("go", "install", sccModule+"@"+sccVersion)
	// Outside any module, so only scc's own go.mod picks its dependencies.
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOBIN="+dir, "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("install scc: %w: %s", err, tail(string(out), installTail))
	}
	return bin, nil
}

type LOCPoint struct {
	Commit string `json:"commit"`
	// N is the commit's 1-based position in the project's history, which
	// sampling would otherwise lose.
	N      int            `json:"n"`
	Time   int64          `json:"time"`
	Total  int            `json:"total"`
	ByLang map[string]int `json:"by_lang"`
	// Coverage is the tree's test coverage, when its tests ran. See coverage.go.
	Coverage *FileCoverage `json:"coverage,omitempty"`
	tree     string
}

type locCount struct {
	Total  int            `json:"total"`
	ByLang map[string]int `json:"by_lang"`
}

// locCommit is one commit of a project's history and the project's tree in it.
type locCommit struct {
	sha  string
	n    int
	time int64
	tree string
}

func (c locCommit) point(n locCount) LOCPoint {
	return LOCPoint{Commit: c.sha, N: c.n, Time: c.time, Total: n.Total, ByLang: n.ByLang, tree: c.tree}
}

// locHistory is what is counted of a history so far.
type locHistory struct {
	points   []LOCPoint
	missing  []locCommit
	commits  int
	daily    [commitChartDays]commitDay
	activity []commitDay
	start    int64
	tree     string
}

type commitDay struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

func dailyCommits(commits []locCommit, now time.Time) [commitChartDays]commitDay {
	const day = 24 * time.Hour
	first := now.UTC().Truncate(day).AddDate(0, 0, 1-commitChartDays)
	start, end := first.UnixMilli(), first.AddDate(0, 0, commitChartDays).UnixMilli()
	var days [commitChartDays]commitDay
	for i := range days {
		days[i].Date = first.AddDate(0, 0, i).Format(time.DateOnly)
	}
	for _, c := range commits {
		if c.time >= start && c.time < end {
			days[(c.time-start)/day.Milliseconds()].Count++
		}
	}
	return days
}

// locFailure is a backfill's error, kept so page loads don't retry at once.
type locFailure struct {
	msg string
	at  time.Time
}

type locSnapshot struct {
	Tree  string         `json:"tree"`
	Files map[string]int `json:"files"`
	Error string         `json:"error,omitempty"`
	tried time.Time
}

func (s locSnapshot) needsCount() bool {
	return s.Files == nil && time.Since(s.tried) >= locRetry
}

// LOCIndex caches counts by tree. Counting runs outside the lock. Each counted
// tree's lines by file sit in a file of their own under filesDir, so the code
// map can replay history without holding every tree in memory.
type LOCIndex struct {
	mu       sync.Mutex
	path     string
	filesDir string
	Trees    map[string]locCount `json:"trees"`
	scc      func() (string, error)
	filling  sync.Map // project slug -> true while a backfill runs
	failed   sync.Map // project slug -> locFailure
	current  sync.Map // project slug -> locSnapshot that failed, in memory only
}

func newLOCIndex(path string, scc func() (string, error)) *LOCIndex {
	l := &LOCIndex{path: path, filesDir: strings.TrimSuffix(path, ".json") + "-files", Trees: map[string]locCount{}, scc: scc}
	_ = jsonfile.Read(path, l)
	if l.Trees == nil {
		l.Trees = map[string]locCount{}
	}
	return l
}

func locKey(tree string) string { return fmt.Sprintf("%d:%s:%s", locRules, sccVersion, tree) }

func (l *LOCIndex) filesPath(tree string) string {
	return filepath.Join(l.filesDir, strings.ReplaceAll(locKey(tree), ":", "-")+".json")
}

// files reads a counted tree's lines by file.
func (l *LOCIndex) files(tree string) (map[string]int, error) {
	files := map[string]int{}
	return files, jsonfile.Read(l.filesPath(tree), &files)
}

// sampleCommits keeps at most limit commits: every stride-th from the oldest,
// with a power-of-two stride so the kept set survives history growing, and
// always the newest.
func sampleCommits(cs []locCommit, limit int) []locCommit {
	stride := 1
	for len(cs)/stride > limit {
		stride *= 2
	}
	var out []locCommit
	for i := 0; i < len(cs); i += stride {
		out = append(out, cs[i])
	}
	if last := len(cs) - 1; last > 0 && last%stride != 0 {
		out = append(out, cs[last])
	}
	return out
}

// subtrees finds the project's tree in each revision, or "" where it's absent.
func subtrees(p Project, revs []string) ([]string, error) {
	var in strings.Builder
	for _, r := range revs {
		if p.Path == "." {
			fmt.Fprintf(&in, "%s^{tree}\n", r)
		} else {
			fmt.Fprintf(&in, "%s:%s\n", r, p.Path)
		}
	}
	cmd := exec.Command("git", "cat-file", "--batch-check")
	cmd.Dir, cmd.Stdin = p.Repo, strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	trees := make([]string, len(revs))
	for i := range trees {
		if i < len(lines) {
			if f := strings.Fields(lines[i]); len(f) == 3 && f[1] == "tree" {
				trees[i] = f[0]
			}
		}
	}
	return trees, nil
}

// History reads the project's first-parent commits up to rev and splits the
// sampled ones into counted points and commits still to count.
func (l *LOCIndex) History(p Project, rev string) (locHistory, error) {
	return l.windowHistory(p, rev, nil)
}

func (l *LOCIndex) windowHistory(p Project, rev string, window *chartWindow) (locHistory, error) {
	tip, err := gitLine(p.Repo, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		return locHistory{}, err
	}
	args := []string{"log", "--first-parent", "--reverse", "--format=%H %ct", tip, "--"}
	if p.Path != "." {
		args = append(args, p.Path)
	}
	out, err := git(p.Repo, args...)
	if err != nil {
		return locHistory{}, err
	}
	var all []locCommit
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		sha, ct, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		ts, _ := strconv.ParseInt(ct, 10, 64)
		all = append(all, locCommit{sha: sha, n: len(all) + 1, time: ts * 1000})
	}
	h := locHistory{points: []LOCPoint{}, commits: len(all)}
	var cs []locCommit
	if window == nil {
		h.daily = dailyCommits(all, time.Now())
		cs = sampleCommits(all, locMaxPoints)
	} else {
		cs = window.sample(all, &h)
	}
	revs := make([]string, len(cs), len(cs)+1)
	for i, c := range cs {
		revs[i] = c.sha
	}
	// A subproject's last relevant commit can precede the branch tip.
	if len(revs) == 0 || revs[len(revs)-1] != tip {
		revs = append(revs, tip)
	}
	trees, err := subtrees(p, revs)
	if err != nil {
		return locHistory{}, err
	}
	h.tree = trees[len(trees)-1]
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, c := range cs {
		if c.tree = trees[i]; c.tree == "" {
			if window != nil {
				h.points = append(h.points, c.point(locCount{}))
			}
			continue
		}
		if n, ok := l.Trees[locKey(c.tree)]; ok {
			h.points = append(h.points, c.point(n))
		} else {
			h.missing = append(h.missing, c)
		}
	}
	return h, nil
}

// Count counts one tree with scc unless it's cached, and caches it.
func (l *LOCIndex) Count(repo, tree string) (locCount, error) {
	n, _, err := l.count(repo, tree)
	return n, err
}

// count returns a tree's totals and lines by file, counting it once. A cached
// total whose file counts went missing is counted again.
func (l *LOCIndex) count(repo, tree string) (locCount, map[string]int, error) {
	l.mu.Lock()
	n, ok := l.Trees[locKey(tree)]
	l.mu.Unlock()
	if ok {
		if files, err := l.files(tree); err == nil {
			return n, files, nil
		}
	}
	bin, err := l.scc()
	if err != nil {
		return locCount{}, nil, err
	}
	files := map[string]int{}
	if n, err = countTree(repo, tree, bin, files); err != nil {
		return locCount{}, nil, err
	}
	return n, files, l.remember(tree, n, files)
}

// snapshot is the tree's file counts when counted, or why counting failed.
func (l *LOCIndex) snapshot(p Project, tree string) locSnapshot {
	if tree == "" {
		return locSnapshot{Files: map[string]int{}}
	}
	if files, err := l.files(tree); err == nil {
		return locSnapshot{Tree: tree, Files: files}
	}
	if v, ok := l.current.Load(p.Slug); ok {
		if s := v.(locSnapshot); s.Tree == tree {
			return s
		}
	}
	return locSnapshot{Tree: tree}
}

// countSnapshot counts the base tree ahead of the history so the map shows first.
func (l *LOCIndex) countSnapshot(p Project, tree string) {
	if _, _, err := l.count(p.Repo, tree); err != nil {
		l.current.Store(p.Slug, locSnapshot{Tree: tree, Error: err.Error(), tried: time.Now()})
	}
}

// remember caches a count, such as a tree that only gained loc.svg. The file
// counts land first so a cached total always has them.
func (l *LOCIndex) remember(tree string, n locCount, files map[string]int) error {
	if err := jsonfile.Write(l.filesPath(tree), files); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Trees[locKey(tree)] = n
	return jsonfile.Write(l.path, l)
}

// CodeFrame is one sampled commit's lines by file, as changes from the frame
// before it: a file missing from Files is unchanged and 0 means removed. The
// first frame lists every file.
type CodeFrame struct {
	Commit string         `json:"commit"`
	N      int            `json:"n"`
	Time   int64          `json:"time"`
	Files  map[string]int `json:"files"`
}

// frames replays the counted points of a history as file-count changes and
// says how many points it had to leave out for lacking file counts.
func (l *LOCIndex) frames(points []LOCPoint) (out []CodeFrame, skipped int) {
	out = []CodeFrame{}
	prev := map[string]int{}
	for _, pt := range points {
		if pt.Commit == "" {
			continue // The window's synthetic opening point has no tree.
		}
		files := map[string]int{}
		if pt.tree != "" {
			var err error
			if files, err = l.files(pt.tree); err != nil {
				skipped++
				continue
			}
		}
		delta := map[string]int{}
		for name, n := range files {
			if prev[name] != n {
				delta[name] = n
			}
		}
		for name := range prev {
			if _, ok := files[name]; !ok {
				delta[name] = 0
			}
		}
		out = append(out, CodeFrame{Commit: pt.Commit, N: pt.N, Time: pt.Time, Files: delta})
		prev = files
	}
	return out, skipped
}

// Fill counts the missing commits, oldest first.
func (l *LOCIndex) Fill(repo string, missing []locCommit) error {
	for _, c := range missing {
		if _, err := l.Count(repo, c.tree); err != nil {
			return err
		}
	}
	return nil
}

// countTree writes a tree's code files to a temporary folder and counts them
// with scc, which leaves out comments, blank lines and generated files.
func countTree(repo, tree, bin string, files map[string]int) (locCount, error) {
	dir, err := os.MkdirTemp("", "exo-loc-")
	if err != nil {
		return locCount{}, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), locTimeout)
	defer cancel()
	archive := exec.CommandContext(ctx, "git", "archive", "--format=tar", tree)
	archive.Dir = repo
	var stderr bytes.Buffer
	archive.Stderr = &stderr
	stdout, err := archive.StdoutPipe()
	if err != nil {
		return locCount{}, err
	}
	if err := archive.Start(); err != nil {
		return locCount{}, err
	}
	langs, err := extractCode(tar.NewReader(stdout), dir)
	if err != nil {
		_ = archive.Process.Kill()
		_ = archive.Wait()
		return locCount{}, err
	}
	if err := archive.Wait(); err != nil {
		return locCount{}, fmt.Errorf("git archive: %w: %s", err, tail(stderr.String(), gitTail))
	}
	n := locCount{ByLang: map[string]int{}}
	if len(langs) == 0 {
		return n, nil
	}
	cmd := exec.CommandContext(ctx, bin, "--format", "json", "--by-file", "--no-gen",
		"--generated-markers", "do not edit,@generated", "--no-cocomo", "--no-complexity", ".")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, tail(string(exit.Stderr), cmdTail))
		}
		return locCount{}, fmt.Errorf("scc: %w", err)
	}
	var res []struct {
		Files []struct {
			Location string
			Code     int
		}
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return locCount{}, fmt.Errorf("scc output: %w", err)
	}
	for _, group := range res {
		for _, f := range group.Files {
			name := path.Clean(filepath.ToSlash(f.Location))
			if lang := langs[name]; lang != "" && f.Code > 0 {
				n.ByLang[lang] += f.Code
				n.Total += f.Code
				if files != nil {
					files[name] = f.Code
				}
			}
		}
	}
	return n, nil
}

// extractCode writes the archive's code files under dir and returns each
// one's language by path. Binary files and links are left out.
func extractCode(tr *tar.Reader, dir string) (map[string]string, error) {
	langs := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return langs, nil
		}
		if err != nil {
			return nil, err
		}
		lang := countsAsCode(h.Name)
		if h.Typeflag != tar.TypeReg || lang == "" || !filepath.IsLocal(h.Name) {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		if bytes.IndexByte(b[:min(len(b), sniffBytes)], 0) >= 0 {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return nil, err
		}
		langs[path.Clean(h.Name)] = lang
	}
}

// fillLOC counts a project's missing history in the background, one backfill
// at a time, and tells open pages when it's done. A failure waits locRetry
// before a page load tries again, so a broken install can't loop.
func (a *App) fillLOC(p Project, missing []locCommit, tree string) {
	if f, ok := a.loc.failed.Load(p.Slug); ok && time.Since(f.(locFailure).at) < locRetry {
		missing = nil
	}
	if len(missing) == 0 && !a.loc.snapshot(p, tree).needsCount() {
		return
	}
	if _, busy := a.loc.filling.LoadOrStore(p.Slug, true); busy {
		return
	}
	go func() {
		if a.loc.snapshot(p, tree).needsCount() {
			a.loc.countSnapshot(p, tree)
			if len(missing) > 0 {
				a.hub.send([]byte(`{"projects":true}`))
			}
		}
		if len(missing) > 0 {
			if err := a.loc.Fill(p.Repo, missing); err != nil {
				a.loc.failed.Store(p.Slug, locFailure{err.Error(), time.Now()})
			} else {
				a.loc.failed.Delete(p.Slug)
			}
		}
		a.loc.filling.Delete(p.Slug)
		a.hub.send([]byte(`{"projects":true}`))
	}()
}

// locError is the project's last backfill failure, if any.
func (a *App) locError(p Project) string {
	if f, ok := a.loc.failed.Load(p.Slug); ok {
		return f.(locFailure).msg
	}
	return ""
}
