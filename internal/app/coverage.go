package app

// Test coverage by file, read from what a toolchain's tests step wrote and
// kept by tree like line counts, so the code map and the history chart can
// show it for any commit whose tests ran.

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"exocortex/internal/jsonfile"
)

// FileCoverage counts the units a test run saw in a file: statements for Go,
// lines for lcov.
type FileCoverage struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

func (c *FileCoverage) add(o FileCoverage) { c.Covered, c.Total = c.Covered+o.Covered, c.Total+o.Total }

// coverageIndex caches a tree's totals in memory and on disk, with each
// tree's files in a file of their own, like LOCIndex.
type coverageIndex struct {
	mu       sync.Mutex
	path     string
	filesDir string
	Trees    map[string]FileCoverage `json:"trees"`
}

func newCoverageIndex(path string) *coverageIndex {
	c := &coverageIndex{path: path, filesDir: strings.TrimSuffix(path, ".json") + "-files", Trees: map[string]FileCoverage{}}
	_ = jsonfile.Read(path, c)
	if c.Trees == nil {
		c.Trees = map[string]FileCoverage{}
	}
	return c
}

func (c *coverageIndex) filesPath(tree string) string { return filepath.Join(c.filesDir, tree+".json") }

// files is a tree's coverage by file, if its tests ran.
func (c *coverageIndex) files(tree string) (map[string]FileCoverage, bool) {
	files := map[string]FileCoverage{}
	if tree == "" || jsonfile.Read(c.filesPath(tree), &files) != nil {
		return nil, false
	}
	return files, true
}

func (c *coverageIndex) total(tree string) (FileCoverage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.Trees[tree]
	return t, ok
}

// remember keeps a tree's coverage. The files land first so a total always has them.
func (c *coverageIndex) remember(tree string, files map[string]FileCoverage) error {
	if err := jsonfile.Write(c.filesPath(tree), files); err != nil {
		return err
	}
	var total FileCoverage
	for _, f := range files {
		total.add(f)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Trees[tree] = total
	return jsonfile.Write(c.path, c)
}

// mergeCoverage adds one step's files, under the folder the step ran in, to
// a run's. Only code we wrote counts, so a test file's own lines don't.
func mergeCoverage(into map[string]FileCoverage, rel string, files map[string]FileCoverage) {
	for name, f := range files {
		if rel != "." {
			name = rel + "/" + name
		}
		if countsAsCode(name) != "" {
			c := into[name]
			c.add(f)
			into[name] = c
		}
	}
}

// readCoverage parses what a tests step wrote: Go's profile when the step
// ran in a Go module, lcov otherwise, with paths relative to the step's folder.
func readCoverage(lang, dir, path string) (map[string]FileCoverage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if lang == "go" {
		return goCoverage(bufio.NewScanner(f), goModule(dir)), nil
	}
	return lcovCoverage(bufio.NewScanner(f), dir), nil
}

func goModule(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

// goCoverage reads a profile. With -coverpkg a block appears once per test
// package that imported it, so blocks are joined by position and count as
// covered once any run reached them.
func goCoverage(s *bufio.Scanner, module string) map[string]FileCoverage {
	type block struct{ file, pos string }
	statements, hit := map[block]int{}, map[block]bool{}
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "mode:") {
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		fields := strings.Fields(rest)
		if !ok || len(fields) != 3 {
			continue
		}
		if module != "" {
			if rel, ok := strings.CutPrefix(name, module+"/"); ok {
				name = rel
			}
		}
		b := block{name, fields[0]}
		statements[b], _ = strconv.Atoi(fields[1])
		if n, _ := strconv.Atoi(fields[2]); n > 0 {
			hit[b] = true
		}
	}
	out := map[string]FileCoverage{}
	for b, n := range statements {
		c := out[b.file]
		c.Total += n
		if hit[b] {
			c.Covered += n
		}
		out[b.file] = c
	}
	return out
}

// lcovCoverage reads the DA lines of each SF record, which pytest-cov, node
// and cargo llvm-cov write, absolute or relative to the run's folder.
func lcovCoverage(s *bufio.Scanner, dir string) map[string]FileCoverage {
	out := map[string]FileCoverage{}
	var file string
	var c FileCoverage
	flush := func() {
		if file != "" && c.Total > 0 {
			prev := out[file]
			prev.add(c)
			out[file] = prev
		}
		file, c = "", FileCoverage{}
	}
	for s.Scan() {
		line := s.Text()
		switch {
		case strings.HasPrefix(line, "SF:"):
			flush()
			file = filepath.ToSlash(filepath.Clean(strings.TrimPrefix(line, "SF:")))
			if filepath.IsAbs(file) {
				if rel, err := filepath.Rel(dir, file); err == nil && !strings.HasPrefix(rel, "..") {
					file = filepath.ToSlash(rel)
				}
			}
		case strings.HasPrefix(line, "DA:"):
			if _, n, ok := strings.Cut(strings.TrimPrefix(line, "DA:"), ","); ok {
				c.Total++
				if hits, _ := strconv.Atoi(strings.Split(n, ",")[0]); hits > 0 {
					c.Covered++
				}
			}
		case line == "end_of_record":
			flush()
		}
	}
	flush()
	return out
}

// checkedTree is the project tree a check run looked at: the staged index in
// a hook, else HEAD's when nothing is uncommitted. Empty when a run can't be
// pinned to a tree.
func checkedTree(p Project, dir string, index *string) string {
	var tree string
	var err error
	if index != nil {
		tree, err = gitEnv(dir, indexEnv(*index), "write-tree")
	} else if dirty(dir) {
		return ""
	} else {
		tree, err = gitLine(dir, "rev-parse", "HEAD^{tree}")
	}
	if err == nil && p.Path != "." {
		tree, err = gitLine(dir, "rev-parse", tree+":"+p.Path)
	}
	if err != nil {
		return ""
	}
	return tree
}

// keepCoverage stores a run's coverage against the tree it tested and drops
// it from the result, which chats and events keep.
func (a *App) keepCoverage(p Project, dir string, index *string, res *CheckResult) {
	files := res.Coverage
	res.Coverage = nil
	if len(files) == 0 || a.coverage == nil {
		return
	}
	if tree := checkedTree(p, dir, index); tree != "" {
		_ = a.coverage.remember(tree, files)
	}
}

// CoverageSnapshot is what the code map colours: the base tree's coverage, or
// the newest sampled commit's that has any, named so the map can say so.
type CoverageSnapshot struct {
	Commit string                  `json:"commit,omitempty"`
	Total  FileCoverage            `json:"total"`
	Files  map[string]FileCoverage `json:"files"`
}

func (c *coverageIndex) snapshot(tree string, points []LOCPoint) *CoverageSnapshot {
	if files, ok := c.files(tree); ok {
		t, _ := c.total(tree)
		return &CoverageSnapshot{Total: t, Files: files}
	}
	for i := len(points) - 1; i >= 0; i-- {
		if files, ok := c.files(points[i].tree); ok {
			t, _ := c.total(points[i].tree)
			return &CoverageSnapshot{Commit: points[i].Commit, Total: t, Files: files}
		}
	}
	return nil
}

// decorate adds each counted point's coverage, for the history chart.
func (c *coverageIndex) decorate(points []LOCPoint) {
	for i := range points {
		if t, ok := c.total(points[i].tree); ok && t.Total > 0 {
			points[i].Coverage = &t
		}
	}
}
