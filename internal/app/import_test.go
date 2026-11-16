package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	}
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", msg}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	}
}

func TestGithubRepo(t *testing.T) {
	cases := map[string]string{
		"pwspen/exocortex":                        "pwspen/exocortex",
		"https://github.com/pwspen/exocortex":     "pwspen/exocortex",
		"https://github.com/pwspen/exocortex.git": "pwspen/exocortex",
		"git@github.com:pwspen/exocortex.git":     "pwspen/exocortex",
		"/Users/me/repo":                          "",
		"~/projects/repo":                         "",
		"./a/b":                                   "",
		"--upload-pack=x/y":                       "",
		"https://evil.example/a/b":                "",
		"a/b/c":                                   "",
	}
	for in, want := range cases {
		got, ok := githubRepo(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
}

// A branch named like a folder made git refuse the revision. Seen on a real repo.
func TestSeriesWithBranchNamedLikeFolder(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitInit(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, "feature"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "feature", "a.py"), []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir, "init")
	if out, err := exec.Command("git", "-C", dir, "branch", "feature").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	l := newLOCIndex(filepath.Join(t.TempDir(), "loc.json"))
	pts, err := l.Series(Project{Repo: dir, Path: ".", Base: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0].Total != 1 {
		t.Errorf("%+v", pts)
	}
}

func TestBaseBranchPrefersDefaultOverCheckout(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir, "init")
	if out, err := exec.Command("git", "-C", dir, "switch", "-qc", "feature").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if got := baseBranch(dir); got != "main" {
		t.Errorf("got %q", got)
	}
	if got := localBranches(dir); !reflect.DeepEqual(got, []string{"feature", "main"}) {
		t.Errorf("%v", got)
	}
}

func TestLooksLikeMonorepo(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"api/go.mod", "web/package.json", "docs/index.md"} {
		path := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !looksLikeMonorepo(dir, []string{"api", "web", "docs"}) {
		t.Error("two manifests should count")
	}
	if looksLikeMonorepo(dir, []string{"api", "docs"}) {
		t.Error("one manifest shouldn't count")
	}
}

func TestCreateProject(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@t")
	}
	if _, err := (&App{}).CreateProject("foo", false); err == nil {
		t.Fatal("created without a scan folder")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: Config{ScanDirs: []string{parent}}, reports: map[string]*CheckResult{}, checks: map[string]*CheckResult{}}
	ps, err := a.CreateProject("foo", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].Repo != filepath.Join(parent, "foo") || ps[0].Path != "." {
		t.Fatalf("got %+v", ps)
	}
	if n, _ := gitLine(ps[0].Repo, "rev-list", "--count", "HEAD"); n != "1" {
		t.Errorf("commits: %q", n)
	}
	if _, err := os.Stat(filepath.Join(ps[0].Repo, "README.md")); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"foo", "../x", ".hidden", "", "a/b"} {
		if _, err := a.CreateProject(name, false); err == nil {
			t.Errorf("%q: no error", name)
		}
	}
}
