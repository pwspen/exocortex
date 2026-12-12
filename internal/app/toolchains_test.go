package app

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestToolchainDefaultsApplyExplicitly(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	disabled := CheckPolicy{Disabled: []string{"lint"}}
	a := &App{
		projects: []Project{
			{Slug: "one", CheckPolicy: disabled},
			{Slug: "two"},
			{Slug: "archived", Archived: true},
			{Slug: chatsProject},
		},
		hub: &Hub{},
	}
	home := filepath.Join(sandboxDir(), "existing-chat", "projects.json")
	if err := jsonfile.Write(home, a.projects[:2]); err != nil {
		t.Fatal(err)
	}
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	token, err := apiToken()
	require(err)
	handler := a.routes()
	request := func(method, path string, body any) {
		t.Helper()
		payload, err := json.Marshal(body)
		require(err)
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, res.Body.String())
		}
	}
	request("PUT", "/api/projects/one/toolchains/go", map[string]bool{"enabled": false})
	goChain := builtinToolchains[0]
	// A saved language must implement every check; fixes may be left out.
	custom := Toolchain{ID: "zig", Name: "Zig", Extensions: []string{".zig"}, Commands: map[string][]string{
		formatCheck: {"zig", "fmt", "--check", "."}, "lint": {"zig", "build", "lint"}, "types": {"zig", "build"}, "tests": {"zig", "build", "test"}}}
	catalog := []Toolchain{goChain, custom}
	request("PUT", "/api/toolchains", catalog)
	if a.projects[0].Toolchains != nil || a.projects[1].Toolchains != nil {
		t.Fatal("saving defaults changed existing projects")
	}
	request("POST", "/api/projects/one/toolchains/apply", nil)
	if p := a.projects[0]; !reflect.DeepEqual(p.Toolchains, catalog) || p.languageEnabled("go") || p.languageEnabled("zig") {
		t.Fatalf("first project lost an existing choice or gained a new one: %+v", p)
	}
	if a.projects[1].Toolchains != nil {
		t.Fatal("updated a project that was not selected")
	}
	require(a.setProjectLanguage("one", "zig", true))
	require(a.saveToolchainDefaults([]Toolchain{goChain}))
	request("POST", "/api/toolchains/apply", nil)
	require(a.saveToolchainDefaults(catalog))
	require(a.applyToolchainDefaults(""))
	saved, err := loadProjects()
	require(err)
	var container []Project
	require(jsonfile.Read(home, &container))
	for _, ps := range [][]Project{saved, a.projects, container} {
		if !reflect.DeepEqual(ps[0].Toolchains, catalog) || !reflect.DeepEqual(ps[1].Toolchains, catalog) {
			t.Fatal("bulk apply did not persist both active projects")
		}
		if !reflect.DeepEqual(ps[0].CheckPolicy, disabled) || ps[0].languageEnabled("go") || !ps[0].languageEnabled("zig") ||
			!ps[1].languageEnabled("go") || ps[1].languageEnabled("zig") {
			t.Fatal("apply reset a project preference")
		}
	}
	if a.projects[2].Toolchains != nil || a.projects[3].Toolchains != nil {
		t.Fatal("bulk apply updated an archived or managed project")
	}
	require(a.saveToolchainDefaults([]Toolchain{}))
	require(a.applyToolchainDefaults("one"))
	saved, err = loadProjects()
	require(err)
	cfg, err := loadConfig()
	require(err)
	if len(effectiveToolchains(saved[0].Toolchains)) != 0 || len(effectiveToolchains(cfg.Toolchains)) != 0 {
		t.Fatal("an explicitly empty catalog restored built-ins")
	}
}

func TestLanguagePolicyChecksChangedFilesAndExactCommitIndex(t *testing.T) {
	isolatedGitHooks(t)
	root := t.TempDir()
	gitInit(t, root)
	sub := filepath.Join(root, "sub")
	write(t, root, "legacy.zig", "legacy\n")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, "old.go", "package legacy\n")
	commitAll(t, root, "base")
	p := Project{Base: "main", LanguageChoices: map[string]bool{"go": false}}
	expect := func(dir string, index *string, accept bool, want ...string) {
		t.Helper()
		got := p.languageProblems(dir, nil, index)
		if (got == "") != accept {
			t.Fatalf("language check = %q, expected pass = %v", got, accept)
		}
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Fatalf("language check = %q, want %q", got, part)
			}
		}
	}
	expect(root, nil, true)
	write(t, sub, "old.go", "package modified\n")
	write(t, root, "legacy.zig", "modified legacy\n")
	expect(root, nil, false, "sub/old.go (Go is disabled)", "legacy.zig")
	expect(sub, nil, false, "old.go (Go is disabled)")
	index := filepath.Join(t.TempDir(), "index")
	for _, args := range [][]string{{"read-tree", "HEAD"}, {"add", "legacy.zig"}} {
		if _, err := gitEnv(root, indexEnv(index), args...); err != nil {
			t.Fatal(err)
		}
	}
	// The hook must read the staged text, even if the working file looks binary.
	write(t, root, "legacy.zig", "\x00")
	expect(root, &index, false, "legacy.zig")
	expect(sub, &index, true)
	if _, err := git(root, "switch", "-c", "chat"); err != nil {
		t.Fatal(err)
	}
	write(t, root, "legacy.zig", "legacy\n")
	commitAll(t, root, "chat edits disabled Go")
	expect(root, nil, false, "sub/old.go")
}

func TestCustomToolchainRunsOnlyWhenEnabled(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	root := t.TempDir()
	gitInit(t, root)
	write(t, root, "new.zig", "fixture\n")
	p := Project{Toolchains: []Toolchain{{ID: "zig", Name: "Zig", Extensions: []string{".zig"},
		Commands: map[string][]string{"lint": {"sh", "-c", `test -f "$1"`, "fixture", "${files}"}}}}}
	p.CheckPolicy.Disabled = slices.DeleteFunc(slices.Clone(checkNames), func(check string) bool {
		return check == "language" || check == "lint"
	})
	a := &App{}
	off := a.runChecks(p, root, false)
	if off.OK || slices.ContainsFunc(off.Steps, func(step CheckStep) bool { return step.Lang == "Zig" }) {
		t.Fatalf("disabled toolchain: %+v", off)
	}
	p.LanguageChoices = map[string]bool{"zig": true}
	on := a.runChecks(p, root, false)
	if !on.OK || !slices.ContainsFunc(on.Steps, func(step CheckStep) bool { return step.Lang == "Zig" && step.Step == "lint" }) {
		t.Fatalf("enabled toolchain: %+v", on)
	}
}

func TestFixesRunBeforeChecks(t *testing.T) {
	tc := Toolchain{ID: "x", Name: "X", Extensions: []string{".x"}, Commands: map[string][]string{
		formatCheck: {"fmt", "--check"}, formatWrite: {"fmt", "--write"},
		"lint": {"lint"}, lintFix: {"lint", "--fix"}, "types": {"types"}, "tests": {"tests"},
	}}
	kinds := func(steps []command) string {
		var out []string
		for _, c := range steps {
			s := c.step + ":" + strings.Join(c.args, " ")
			if c.quiet {
				s += " (quiet)"
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	check := kinds(tc.plan("/r", []string{"a.x"}, []string{"a.x"}, false))
	if check != "format:fmt --check, lint:lint, types:types" {
		t.Errorf("checks only: %s", check)
	}
	fix := kinds(tc.plan("/r", []string{"a.x"}, []string{"a.x"}, true))
	if fix != "format:fmt --write, lint:lint --fix (quiet), lint:lint, types:types" {
		t.Errorf("fix mode writes, fixes lint quietly, then checks: %s", fix)
	}
	delete(tc.Commands, lintFix)
	if got := kinds(tc.plan("/r", []string{"a.x"}, []string{"a.x"}, true)); got != "format:fmt --write, lint:lint, types:types" {
		t.Errorf("a language without a lint fix just checks: %s", got)
	}
}

func TestSavedToolchainsMustProvideEveryCheck(t *testing.T) {
	chain := Toolchain{ID: "zig", Name: "Zig", Extensions: []string{".zig"}, Commands: map[string][]string{
		formatCheck: {"zig", "fmt", "--check", "."}, "lint": {"zig", "build", "lint"}, "types": {"zig", "build"},
	}}
	if err := requireChecks([]Toolchain{chain}); err == nil || !strings.Contains(err.Error(), "needs a tests command") {
		t.Errorf("a missing check is refused by name: %v", err)
	}
	chain.Commands["tests"] = []string{"zig", "build", "test"}
	if err := requireChecks([]Toolchain{chain}); err != nil {
		t.Errorf("checks without fixes are a complete language: %v", err)
	}
	if err := requireChecks(builtinToolchains); err != nil {
		t.Errorf("the built-ins implement the type: %v", err)
	}
	chain.Tools = []string{"zig", "bad name"}
	if err := validateToolchains([]Toolchain{chain}); err == nil || !strings.Contains(err.Error(), "tool name") {
		t.Errorf("tool names are checked: %v", err)
	}
	if toolchainForTool(builtinToolchains, "uv").ID != "python" || toolchainForTool(builtinToolchains, "jq") != nil {
		t.Error("tools map to the language they declare")
	}
}

func TestPolicyGuideNamesToolsAndFixes(t *testing.T) {
	text := checkPolicyGuide(Project{Slug: "p"}, t.TempDir(), 3)
	for _, want := range []string{"tools table of mise.toml", "Go by go", "Python by python or uv", "Python: autoformat and lint fix", "Go: autoformat;"} {
		if !strings.Contains(text, want) {
			t.Errorf("policy text lacks %q:\n%s", want, text)
		}
	}
}
