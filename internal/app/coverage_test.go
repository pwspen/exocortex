package app

import (
	"bufio"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGoCoverageJoinsBlocksAcrossPackages(t *testing.T) {
	profile := `mode: set
exocortex/internal/app/a.go:10.2,12.3 2 1
exocortex/internal/app/a.go:10.2,12.3 2 0
exocortex/internal/app/a.go:14.2,15.3 3 0
exocortex/cmd/main.go:1.1,2.2 4 0
`
	got := goCoverage(bufio.NewScanner(strings.NewReader(profile)), "exocortex")
	want := map[string]FileCoverage{"internal/app/a.go": {Covered: 2, Total: 5}, "cmd/main.go": {Total: 4}}
	if len(got) != 2 || got["internal/app/a.go"] != want["internal/app/a.go"] || got["cmd/main.go"] != want["cmd/main.go"] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLcovCoverageReadsRecordsAndRelativisesPaths(t *testing.T) {
	dir := t.TempDir()
	lcov := "TN:\nSF:" + filepath.Join(dir, "src", "a.ts") + "\nDA:1,1\nDA:2,0\nDA:3,5\nend_of_record\n" +
		"SF:lib/b.py\nDA:1,0\nend_of_record\nSF:/elsewhere/c.ts\nDA:1,1\nend_of_record\nSF:empty.ts\nend_of_record\n"
	got := lcovCoverage(bufio.NewScanner(strings.NewReader(lcov)), dir)
	if got["src/a.ts"] != (FileCoverage{Covered: 2, Total: 3}) || got["lib/b.py"] != (FileCoverage{Total: 1}) {
		t.Fatalf("got %+v", got)
	}
	if _, ok := got["/elsewhere/c.ts"]; !ok || len(got) != 3 {
		t.Fatalf("a file outside the run's folder keeps its path and an empty record is dropped: %+v", got)
	}
}

func TestMergeCoverageKeepsCodeWeWroteUnderItsFolder(t *testing.T) {
	into := map[string]FileCoverage{"web/app.ts": {Covered: 1, Total: 2}}
	mergeCoverage(into, "web", map[string]FileCoverage{"app.ts": {Covered: 1, Total: 1}, "test.mjs": {Covered: 9, Total: 9}, "node_modules/x.js": {Total: 1}})
	mergeCoverage(into, ".", map[string]FileCoverage{"main.go": {Covered: 3, Total: 4}, "a_test.go": {Total: 1}, "README.md": {Total: 1}})
	if len(into) != 2 || into["web/app.ts"] != (FileCoverage{Covered: 2, Total: 3}) || into["main.go"] != (FileCoverage{Covered: 3, Total: 4}) {
		t.Fatalf("got %+v", into)
	}
}

// The tests step runs only where test files are, in each module, and gets
// its own coverage file.
func TestPlanRunsTestsWhereTestFilesAre(t *testing.T) {
	goChain := builtinToolchains[0]
	files := []string{"go.mod", "main.go", "lib/go.mod", "lib/lib.go", "lib/lib_test.go"}
	sources := []string{"main.go", "lib/lib.go", "lib/lib_test.go"}
	var tests []command
	for _, c := range goChain.plan("/repo", files, sources, false) {
		if c.step == "tests" {
			tests = append(tests, c)
		}
	}
	if len(tests) != 1 || tests[0].dir != "/repo/lib" || tests[0].coverage == "" || !slices.Contains(tests[0].args, "-coverprofile="+tests[0].coverage) {
		t.Fatalf("got %+v", tests)
	}
	for _, chain := range builtinToolchains {
		if _, ok := chain.Commands["tests"]; !ok {
			t.Fatalf("%s has no tests command", chain.Name)
		}
	}
	if err := validateToolchains(builtinToolchains); err != nil {
		t.Fatal(err)
	}
}

// A passing tests step's coverage is kept by the tree it tested, dropped
// from the result, and served with the project page.
func TestCoverageIsKeptByTreeAndServed(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	fakeSCC(t)
	root := locRepo(t)
	writeFiles(t, root, map[string]string{
		"go.mod":       "module fixture\n",
		"main.go":      "package main\n\nfunc main() {}\n",
		"main_test.go": "package main\n",
		"profile.txt":  "mode: set\nfixture/main.go:3.1,3.15 2 1\nfixture/main.go:4.1,4.2 2 0\n",
	})
	commitAll(t, root, "init")
	catalog := []Toolchain{{ID: "go", Name: "Go", Extensions: []string{".go"},
		Commands: map[string][]string{"tests": {"cp", "profile.txt", "${coverage}"}}}}
	p := Project{Slug: "p", Name: "P", Repo: root, Path: ".", Base: "main", Toolchains: catalog, LanguageChoices: map[string]bool{"go": true}}
	p.CheckPolicy.Disabled = slices.DeleteFunc(slices.Clone(checkNames), func(s string) bool { return s == "tests" })
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, checks: map[string]*CheckResult{}, hub: &Hub{}}
	a.loc = newLOCIndex(filepath.Join(t.TempDir(), "loc.json"), func() (string, error) { return sccPath(), nil })
	a.coverage = newCoverageIndex(filepath.Join(t.TempDir(), "coverage.json"))
	res := a.runCheckSteps(p, root, false, false)
	if !res.OK || res.Coverage != nil {
		t.Fatalf("coverage must leave the result once kept: %+v", res)
	}
	tree, _ := gitLine(root, "rev-parse", "HEAD^{tree}")
	files, ok := a.coverage.files(tree)
	if !ok || files["main.go"] != (FileCoverage{Covered: 2, Total: 4}) {
		t.Fatalf("kept %+v %v", files, ok)
	}
	// Uncommitted changes can't be pinned to a tree, so nothing is kept.
	write(t, root, "main.go", "package main\n\nfunc main() { _ = 1 }\n")
	if res := a.runCheckSteps(p, root, false, false); !res.OK || len(a.coverage.Trees) != 1 {
		t.Fatalf("a dirty tree kept coverage: %+v %+v", res, a.coverage.Trees)
	}
	if _, err := git(root, "checkout", "--", "main.go"); err != nil {
		t.Fatal(err)
	}
	a.loc.countSnapshot(p, tree)
	token, err := apiToken()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/projects/p", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, req)
	var page struct {
		LOC      []LOCPoint        `json:"loc"`
		Coverage *CoverageSnapshot `json:"coverage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s %v", rec.Code, rec.Body.String(), err)
	}
	if page.Coverage == nil || page.Coverage.Commit != "" || page.Coverage.Total != (FileCoverage{Covered: 2, Total: 4}) || page.Coverage.Files["main.go"].Total != 4 {
		t.Fatalf("page coverage %+v", page.Coverage)
	}
	if len(page.LOC) != 1 || page.LOC[0].Coverage == nil || page.LOC[0].Coverage.Covered != 2 {
		t.Fatalf("points carry coverage: %+v", page.LOC)
	}
	// A newer commit whose tests haven't run shows the last measured one, named.
	write(t, root, "other.go", "package main\n")
	commitAll(t, root, "more")
	head, _ := gitLine(root, "rev-parse", "HEAD~1")
	h, err := a.loc.History(p, "main")
	if err != nil {
		t.Fatal(err)
	}
	if s := a.coverage.snapshot(h.tree, h.points); s == nil || s.Commit != head {
		t.Fatalf("fallback snapshot %+v, want commit %s", s, head)
	}
	if _, err := os.Stat(a.coverage.filesPath(tree)); err != nil {
		t.Fatal(err)
	}
}
