package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	names, env, err := readMise(path)
	if err != nil || strings.Join(names, " ") != "lint preview test:unit" || strings.Join(env, " ") != "PORT" {
		t.Errorf("tasks and exo's env keys: %v %v %v", names, env, err)
	}
	if err := os.WriteFile(path, []byte("[tasks\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readMise(path); err == nil {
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
	names, _, err := readMise(path)
	if err != nil || strings.Join(names, " ") != "preview" {
		t.Errorf("the stub parses: %v %v", names, err)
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
	if names, _, err = readMise(path); err != nil || strings.Join(names, " ") != "build preview test" {
		t.Errorf("names: %v %v", names, err)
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
	off := checkPolicyGuide(Project{Slug: "p", CheckPolicy: CheckPolicy{Disabled: []string{checkCommands}}}, dir, 3)
	if strings.Contains(off, "mise.toml") {
		t.Error("a disabled commands check says nothing about mise")
	}
}
