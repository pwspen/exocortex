package app

// LOC per commit, computed from git rather than stored in the repo. A blob's
// count can't change, so each commit only costs its new files, history
// backfills when a repo is added, and changing the rules needs no migration.

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"exocortex/internal/jsonfile"
)

// locRules is part of the cache key: bump it when the counting rules change.
const locRules = 1

// codeExts names what counts as code we wrote, including languages exo doesn't
// run checks for. Prose and config never count.
var codeExts = map[string]string{
	".go": "Go", ".py": "Python", ".pyi": "Python", ".ts": "TypeScript", ".tsx": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".rs": "Rust",
	".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".hpp": "C++", ".java": "Java", ".kt": "Kotlin", ".swift": "Swift",
	".rb": "Ruby", ".sh": "Shell", ".bash": "Shell", ".zsh": "Shell", ".sql": "SQL", ".css": "CSS", ".scss": "CSS", ".html": "HTML",
}

var (
	vendoredDirs = []string{"node_modules", "vendor", "third_party", "third-party", "dist", "build", "target", "out",
		"__pycache__", ".venv", "venv", ".next", ".nuxt", "coverage", "bower_components", "site-packages", "Pods"}
	generatedFile = regexp.MustCompile(`(\.min\.(js|css)$|\.pb\.go$|_pb2(_grpc)?\.pyi?$|\.generated\.|\.gen\.(go|ts)$|_generated\.go$|\.d\.ts$)`)
	testDirs      = []string{"test", "tests", "__tests__", "__test__", "spec", "specs", "testdata", "fixtures", "e2e"}
	testFile      = regexp.MustCompile(`(_test\.(go|py|rs|c|cc|cpp)$|\.(test|spec)\.[cm]?[jt]sx?$|(^|/)test_[^/]*\.py$|(^|/)conftest\.py$|Tests?\.(java|kt|swift)$)`)
)

func hasDir(path string, dirs []string) bool {
	parts := strings.Split(path, "/")
	for _, p := range parts[:len(parts)-1] {
		for _, d := range dirs {
			if strings.EqualFold(p, d) {
				return true
			}
		}
	}
	return false
}

func isVendored(path string) bool {
	return hasDir(path, vendoredDirs) || generatedFile.MatchString(path)
}

func isTest(path string) bool { return hasDir(path, testDirs) || testFile.MatchString(path) }

// countsAsCode returns the language a tracked path counts under, or "".
// generatedHead is how much of a file's start is searched for a generated marker.
const generatedHead = 1024

func countsAsCode(path string) string {
	if isVendored(path) || isTest(path) {
		return ""
	}
	return codeExts[strings.ToLower(filepath.Ext(path))]
}

// countLines counts non-blank lines, or -1 for binary or generated content.
func countLines(b []byte) int {
	head := b[:min(len(b), generatedHead)]
	if bytes.IndexByte(b[:min(len(b), sniffBytes)], 0) >= 0 || bytes.Contains(head, []byte("@generated")) ||
		bytes.Contains(head, []byte("DO NOT EDIT")) {
		return -1
	}
	n := 0
	for line := range bytes.Lines(b) {
		if len(bytes.TrimSpace(line)) > 0 {
			n++
		}
	}
	return n
}

type LOCPoint struct {
	Commit string         `json:"commit"`
	Time   int64          `json:"time"`
	Total  int            `json:"total"`
	ByLang map[string]int `json:"by_lang"`
}

type LOCIndex struct {
	mu      sync.Mutex
	path    string
	Blobs   map[string]int      `json:"blobs"`
	Commits map[string]LOCPoint `json:"commits"`
	dirty   bool
}

func newLOCIndex(path string) *LOCIndex {
	l := &LOCIndex{path: path, Blobs: map[string]int{}, Commits: map[string]LOCPoint{}}
	_ = jsonfile.Read(path, l)
	return l
}

func (l *LOCIndex) save() {
	if l.dirty {
		if jsonfile.Write(l.path, l) == nil {
			l.dirty = false
		}
	}
}

type treeEntry struct{ blob, path string }

func lsTree(repo, commit, path string) ([]treeEntry, error) {
	args := []string{"ls-tree", "-r", "-z", "--full-tree", commit}
	if path != "." {
		args = append(args, "--", path+"/")
	}
	out, err := git(repo, args...)
	if err != nil {
		return nil, err
	}
	var entries []treeEntry
	for line := range strings.SplitSeq(out, "\x00") {
		meta, name, ok := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if ok && len(fields) == 3 && fields[1] == "blob" {
			entries = append(entries, treeEntry{fields[2], name})
		}
	}
	return entries, nil
}

// fill counts every blob the cache hasn't seen, over one long-lived git process.
func (l *LOCIndex) fill(repo string, blobs []string) error {
	if len(blobs) == 0 {
		return nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = repo
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		defer stdin.Close()
		for _, b := range blobs {
			fmt.Fprintln(stdin, b)
		}
	}()
	r := bufio.NewReader(stdout)
	for range blobs {
		header, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		f := strings.Fields(header)
		if len(f) != 3 {
			continue
		}
		size, err := strconv.Atoi(f[2])
		if err != nil {
			return err
		}
		data := make([]byte, size+1)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		l.Blobs[f[0]] = countLines(data[:size])
		l.dirty = true
	}
	return cmd.Wait()
}

// attrVendored finds paths the repo itself marks through .gitattributes.
func attrVendored(repo string, paths []string) map[string]bool {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out
	}
	cmd := exec.Command("git", "check-attr", "-z", "--stdin", "linguist-vendored", "linguist-generated")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	b, err := cmd.Output()
	if err != nil {
		return out
	}
	f := strings.Split(string(b), "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		if f[i+2] == "set" || f[i+2] == "true" {
			out[f[i]] = true
		}
	}
	return out
}

// Series returns one point per first-parent commit on the project's base.
func (l *LOCIndex) Series(p Project) ([]LOCPoint, error) { return l.SeriesAt(p, p.Base) }

// SeriesAt is Series for any revision, such as a chat branch about to land.
func (l *LOCIndex) SeriesAt(p Project, rev string) ([]LOCPoint, error) {
	log, err := git(p.Repo, "log", "--first-parent", "--reverse", "--format=%H %ct", rev, "--")
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.save()
	points := []LOCPoint{}
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		sha, ct, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		ts, _ := strconv.ParseInt(ct, 10, 64)
		pt, err := l.point(p, sha, ts*1000)
		if err != nil {
			return nil, err
		}
		points = append(points, pt)
	}
	return points, nil
}

// Pending counts a tree that isn't a commit yet, for the pre-commit hook.
func (l *LOCIndex) Pending(p Project, tree string, when int64) (LOCPoint, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.save()
	return l.point(p, tree, when)
}

// point counts one commit or tree. The caller holds the lock.
func (l *LOCIndex) point(p Project, rev string, when int64) (LOCPoint, error) {
	key := fmt.Sprintf("%d:%s:%s:%s", locRules, p.Repo, p.Path, rev)
	if pt, ok := l.Commits[key]; ok {
		pt.Time = when
		return pt, nil
	}
	entries, err := lsTree(p.Repo, rev, p.Path)
	if err != nil {
		return LOCPoint{}, err
	}
	var paths, missing []string
	langs := map[string]string{}
	for _, e := range entries {
		if lang := countsAsCode(e.path); lang != "" {
			langs[e.path] = lang
			paths = append(paths, e.path)
			if _, ok := l.Blobs[e.blob]; !ok {
				missing = append(missing, e.blob)
			}
		}
	}
	if err := l.fill(p.Repo, missing); err != nil {
		return LOCPoint{}, err
	}
	skip := attrVendored(p.Repo, paths)
	pt := LOCPoint{Commit: rev, Time: when, ByLang: map[string]int{}}
	for _, e := range entries {
		if lang := langs[e.path]; lang != "" && !skip[e.path] {
			if n := l.Blobs[e.blob]; n > 0 {
				pt.ByLang[lang] += n
				pt.Total += n
			}
		}
	}
	l.Commits[key] = pt
	l.dirty = true
	return pt, nil
}
