package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"exocortex/internal/deps"
	"exocortex/internal/jsonfile"
)

func TestReadMise(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mise.toml")
	text := `[tools]
node = "24"

[env]
PORT = "9999"
DATABASE_URL = "x"

[tasks]
lint = "biome check"

[tasks.preview]
description = "Serve it"
run = ["make", "./serve"]

[tasks."test:unit"]
run = "go test ./..."
`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readMise(path)
	if err != nil || strings.Join(cfg.Names, " ") != "lint preview test:unit" || strings.Join(cfg.Env, " ") != "PORT" {
		t.Errorf("tasks and exo's env keys: %+v %v", cfg, err)
	}
	if len(cfg.Tools) != 1 || cfg.Tools[0] != (toolDecl{"node", "24", path}) {
		t.Errorf("tools with their versions: %+v", cfg.Tools)
	}
	if err := os.WriteFile(path, []byte("[tasks\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readMise(path); err == nil {
		t.Error("a broken config is an error, not an empty one")
	}
}

func TestProjectCommandsMergeFolderAndRoot(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	if err := os.MkdirAll(filepath.Join(dir, "mise-tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if set := projectCommands(dir, root); len(set.Files) != 0 || len(set.Names) != 0 {
		t.Fatalf("nothing yet: %+v", set)
	}
	if err := os.WriteFile(filepath.Join(root, ".mise.toml"), []byte("[tasks]\npreview = 'serve'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tasks]\nbuild = 'make'\n[env]\nHOST = '0.0.0.0'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mise-tasks", "lint"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	set := projectCommands(dir, root)
	if set.Files[0] != filepath.Join(dir, "mise.toml") || len(set.Files) != 2 {
		t.Errorf("the project folder's config comes first, the root's follows: %v", set.Files)
	}
	if strings.Join(set.Names, " ") != "build lint preview" || !set.has(commandPreview) {
		t.Errorf("tasks from both configs and file tasks: %v", set.Names)
	}
	if strings.Join(set.EnvOver, " ") != "HOST" || len(set.missing()) != 0 {
		t.Errorf("env keys exo sets are noted: %+v", set)
	}
}

func TestScaffoldCommandsAppendsWithoutTouchingOthers(t *testing.T) {
	dir := t.TempDir()
	path, err := scaffoldCommands(dir, dir)
	if err != nil || path != filepath.Join(dir, "mise.toml") {
		t.Fatalf("a project without a config gets one: %q %v", path, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "\n[tasks.preview]\n") || !strings.Contains(string(b), "$HOST:$PORT") {
		t.Errorf("the stub is a task naming the contract:\n%s", b)
	}
	cfg, err := readMise(path)
	if err != nil || strings.Join(cfg.Names, " ") != "preview" {
		t.Errorf("the stub parses: %+v %v", cfg, err)
	}
	if again, err := scaffoldCommands(dir, dir); err != nil || again != "" {
		t.Errorf("a complete config is left alone: %q %v", again, err)
	}

	own := "[tools]\nnode = \"24\"\n\n[tasks]\nbuild = 'make'\ntest = 'go test ./...'"
	if err := os.WriteFile(path, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := scaffoldCommands(dir, dir); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.HasPrefix(string(b), own+"\n\n# exo sets PORT and HOST") {
		t.Errorf("existing tasks stay as they were and the stub follows:\n%s", b)
	}
	if cfg, err = readMise(path); err != nil || strings.Join(cfg.Names, " ") != "build preview test" {
		t.Errorf("names: %+v %v", cfg, err)
	}
}

func TestCommandsStepIsAdvisory(t *testing.T) {
	dir := t.TempDir()
	step := commandsStep(dir, dir)
	if !step.OK || step.Step != checkCommands || !strings.Contains(step.Output, "Advisory") || !strings.Contains(step.Output, "a mise.toml in the project folder") || !strings.Contains(step.Output, "[tasks.preview]") {
		t.Errorf("a project without a config passes and is told what to add: %+v", step)
	}
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tasks]\nbuild = 'make'\n[env]\nPORT = '1'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	step = commandsStep(dir, dir)
	if !step.OK || !strings.Contains(step.Output, "Missing from "+filepath.Join(dir, "mise.toml")) || !strings.Contains(step.Output, "env table sets PORT") {
		t.Errorf("a config without the task, and one overriding exo's env, are named: %+v", step)
	}
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tasks]\nbuild = 'make'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := scaffoldCommands(dir, dir); err != nil {
		t.Fatal(err)
	}
	if step = commandsStep(dir, dir); !step.OK || step.Output != "" {
		t.Errorf("a complete config has nothing to say: %+v", step)
	}
}

func TestProjectRoot(t *testing.T) {
	if got := projectRoot("/repo/apps/web", Project{Path: "apps/web"}); got != "/repo" {
		t.Errorf("nested project: %q", got)
	}
	if got := projectRoot("/repo", Project{}); got != "/repo" {
		t.Errorf("root project: %q", got)
	}
}

func TestMiseTarget(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"linux", "arm64"}: "linux-arm64", {"linux", "amd64"}: "linux-x64",
		{"darwin", "arm64"}: "macos-arm64", {"darwin", "amd64"}: "macos-x64",
	} {
		got, err := miseTarget(in[0], in[1])
		if err != nil || got != want {
			t.Errorf("%v: %q %v", in, got, err)
		}
		if _, ok := miseChecksums[got]; !ok {
			t.Errorf("%s has no checksum", got)
		}
	}
	if _, err := miseTarget("windows", "amd64"); err == nil || !strings.Contains(err.Error(), "install mise yourself") {
		t.Errorf("an unknown platform says what to do: %v", err)
	}
}

func TestTrustedPathsStopAtTheRepo(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{dir, filepath.Join(root, "apps"), root}
	if got := trustedPaths(dir); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the folder and its parents up to the worktree root: %v", got)
	}
}

func TestCheckPolicyGuideNamesTheCommands(t *testing.T) {
	dir := t.TempDir()
	text := checkPolicyGuide(Project{Slug: "p"}, dir, 3)
	if !strings.Contains(text, "mise.toml") || !strings.Contains(text, "preview (serves the project's web interface on $HOST:$PORT") {
		t.Errorf("agents learn the task contract: %s", text)
	}
	off := checkPolicyGuide(Project{Slug: "p", CheckPolicy: CheckPolicy{Disabled: []string{checkCommands, checkTools}}}, dir, 3)
	if strings.Contains(off, "mise.toml") {
		t.Error("disabled commands and tools checks say nothing about mise")
	}
}

func TestToolVersion(t *testing.T) {
	for in, want := range map[string]any{"24": "24", "": []any{"3.13.1", "3.12"}, "x": map[string]any{"version": "1.27.3"}, "none": map[string]any{"os": "linux"}} {
		got := toolVersion(want)
		switch in {
		case "24":
			if got != "24" {
				t.Errorf("string: %q", got)
			}
		case "":
			if got != "3.13.1" {
				t.Errorf("list: %q", got)
			}
		case "x":
			if got != "1.27.3" {
				t.Errorf("table: %q", got)
			}
		case "none":
			if got != "" {
				t.Errorf("table without version: %q", got)
			}
		}
	}
}

// toolsApp is an App whose deps cache knows two Go releases: one a day old,
// one old enough.
func toolsApp(t *testing.T) *App {
	t.Helper()
	cache := filepath.Join(t.TempDir(), "deps.json")
	dates := map[string]int64{
		"github:golang/go@go1.27.3": time.Now().AddDate(0, 0, -30).UnixMilli(),
		"github:golang/go@go1.28.0": time.Now().Add(-time.Hour).UnixMilli(),
	}
	if err := jsonfile.Write(cache, dates); err != nil {
		t.Fatal(err)
	}
	return &App{deps: deps.New(cache)}
}

func TestToolsStepTypesTheToolsTable(t *testing.T) {
	a := toolsApp(t)
	dir := t.TempDir()
	p := Project{Slug: "p"}
	goFiles := map[string][]string{"go": {"main.go"}}

	step := a.toolsStep(p, dir, goFiles, false)
	if !step.OK || step.Step != checkTools || !strings.Contains(step.Output, "Declare the languages") || !strings.Contains(step.Output, "go = ") {
		t.Errorf("an undeclared language is reported with the entry to add: %+v", step)
	}

	write := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("[tools]\ngo = \"1.27.3\"\n")
	if step = a.toolsStep(p, dir, goFiles, false); !step.OK || step.Output != "" {
		t.Errorf("a declared, pinned, old enough tool has nothing to say: %+v", step)
	}
	write("[tools]\ngo = \"1.28.0\"\n")
	if step = a.toolsStep(p, dir, goFiles, false); !strings.Contains(step.Output, "less than 7 days") {
		t.Errorf("a release under a week old is reported: %+v", step)
	}
	write("[tools]\ngo = \"latest\"\njq = \"1.7\"\n")
	step = a.toolsStep(p, dir, goFiles, false)
	if !strings.Contains(step.Output, "isn't an exact version") || !strings.Contains(step.Output, "jq isn't a language exo knows") {
		t.Errorf("loose pins and unknown tools are reported: %+v", step)
	}
	if step = a.toolsStep(Project{Slug: "p", LanguageChoices: map[string]bool{"go": false}}, dir, goFiles, false); strings.Contains(step.Output, "Declare") {
		t.Errorf("a disabled language isn't asked for: %+v", step)
	}

	// Fix mode writes what it can detect into an existing config.
	write("[tasks]\npreview = 'serve'\n")
	if installedVersion("go") == "" {
		t.Skip("no go on this machine to detect a version from")
	}
	step = a.toolsStep(p, dir, goFiles, true)
	b, _ := os.ReadFile(filepath.Join(dir, "mise.toml"))
	if !strings.Contains(step.Output, "Added to") || !strings.Contains(string(b), "\n[tools]\ngo = \"") {
		t.Errorf("fix mode appends the detected version: %+v\n%s", step, b)
	}
	if cfg, err := readMise(filepath.Join(dir, "mise.toml")); err != nil || len(cfg.Tools) != 1 || !exactVersion.MatchString(cfg.Tools[0].Version) {
		t.Errorf("the written table parses with an exact version: %+v %v", cfg, err)
	}
}

func TestAppendToolsUsesTheExistingTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mise.toml")
	if err := os.WriteFile(path, []byte("[tools]\nnode = \"24.14.1\"\n\n[tasks]\nx = 'y'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendTools(path, []string{`go = "1.27.3"`}); err != nil {
		t.Fatal(err)
	}
	cfg, err := readMise(path)
	if err != nil || len(cfg.Tools) != 2 || strings.Join(cfg.Names, " ") != "x" {
		t.Errorf("the entry joins the table that exists: %+v %v", cfg, err)
	}
}

func TestVersionIn(t *testing.T) {
	for in, want := range map[string]string{"go1.27.3": "1.27.3", "v24.14.1\n": "24.14.1", "Python 3.13.1": "3.13.1", "rustc 1.99.1 (abc 2026-01-01)": "1.99.1", "nope": ""} {
		if got := versionIn(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// install.sh runs before the clone exists and the sandbox image is built from
// its own file, so each carries the mise release by hand; they must agree.
func TestMisePinsAgree(t *testing.T) {
	for _, file := range []string{"../../install.sh", "../../sandbox/Containerfile"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		if !strings.Contains(text, `"`+miseVersion+`"`) && !strings.Contains(text, "="+miseVersion) {
			t.Errorf("%s doesn't pin mise %s", file, miseVersion)
		}
		for target, sum := range miseChecksums {
			if strings.HasPrefix(target, "linux") || file == "../../install.sh" {
				if !strings.Contains(text, sum) {
					t.Errorf("%s lacks the %s checksum", file, target)
				}
			}
		}
		if strings.HasSuffix(file, "Containerfile") && !strings.Contains(text, "uv:"+uvVersion+"@") {
			t.Errorf("%s doesn't copy uv %s", file, uvVersion)
		}
	}
}
