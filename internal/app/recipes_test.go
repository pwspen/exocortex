package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecipeNames(t *testing.T) {
	text := `# comment
set dotenv-load
export PORT := "8000"
alias p := preview

[private]
_helper:
    echo hidden

# Serve it
preview:
    echo serving

@build target="all": _helper
    make {{target}}

test *args:
    go test ./... {{args}}
value := "x:y"
`
	got := strings.Join(recipeNames(text), " ")
	if got != "_helper preview build test" {
		t.Errorf("recipe names: %q", got)
	}
}

func TestFindJustfilePrefersTheProjectFolder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := findJustfile(dir, root); ok {
		t.Fatal("no justfile yet")
	}
	if err := os.WriteFile(filepath.Join(root, "Justfile"), []byte("preview:\n    true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if path, ok := findJustfile(dir, root); !ok || path != filepath.Join(root, "Justfile") {
		t.Errorf("the repo root's justfile serves a project folder without one: %q %v", path, ok)
	}
	if err := os.WriteFile(filepath.Join(dir, "justfile"), []byte("build:\n    true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set := projectRecipes(dir, root)
	if set.File != filepath.Join(dir, "justfile") || set.has(recipePreview) {
		t.Errorf("the project folder's justfile wins, and only it is read: %+v", set)
	}
	if missing := set.missing(); len(missing) != 1 || missing[0].Name != recipePreview {
		t.Errorf("preview is the standard recipe it lacks: %+v", missing)
	}
}

func TestScaffoldRecipesAppendsWithoutTouchingOthers(t *testing.T) {
	dir := t.TempDir()
	path, err := scaffoldRecipes(dir, dir)
	if err != nil || path != filepath.Join(dir, "justfile") {
		t.Fatalf("a project without a justfile gets one: %q %v", path, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "\npreview:\n    echo \"no web interface yet") || !strings.Contains(string(b), "$HOST:$PORT") {
		t.Errorf("the stub is plain shell naming the contract:\n%s", b)
	}
	if again, err := scaffoldRecipes(dir, dir); err != nil || again != "" {
		t.Errorf("a complete justfile is left alone: %q %v", again, err)
	}

	own := "# mine\nbuild:\n    make\n\ntest:\n    go test ./..."
	if err := os.WriteFile(path, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := scaffoldRecipes(dir, dir); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.HasPrefix(string(b), own+"\n\n# Serve the project's web interface") {
		t.Errorf("existing recipes stay as they were and the stub follows:\n%s", b)
	}
	if names := recipeNames(string(b)); strings.Join(names, " ") != "build test preview" {
		t.Errorf("names: %v", names)
	}
}

func TestRecipesStepIsAdvisory(t *testing.T) {
	dir := t.TempDir()
	step := recipesStep(dir, dir)
	if !step.OK || step.Step != checkRecipes || !strings.Contains(step.Output, "Advisory") || !strings.Contains(step.Output, "a justfile in the project folder") || !strings.Contains(step.Output, "preview:") {
		t.Errorf("a project without a justfile passes and is told what to add: %+v", step)
	}
	if err := os.WriteFile(filepath.Join(dir, "justfile"), []byte("build:\n    make\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	step = recipesStep(dir, dir)
	if !step.OK || !strings.Contains(step.Output, "the justfile at "+filepath.Join(dir, "justfile")) {
		t.Errorf("a justfile without the recipe is named: %+v", step)
	}
	if _, err := scaffoldRecipes(dir, dir); err != nil {
		t.Fatal(err)
	}
	if step = recipesStep(dir, dir); !step.OK || step.Output != "" {
		t.Errorf("a complete justfile has nothing to say: %+v", step)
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

func TestJustTarget(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"linux", "arm64"}: "aarch64-unknown-linux-musl", {"linux", "amd64"}: "x86_64-unknown-linux-musl",
		{"darwin", "arm64"}: "aarch64-apple-darwin", {"darwin", "amd64"}: "x86_64-apple-darwin",
	} {
		got, err := justTarget(in[0], in[1])
		if err != nil || got != want {
			t.Errorf("%v: %q %v", in, got, err)
		}
		if _, ok := justChecksums[got]; !ok {
			t.Errorf("%s has no checksum", got)
		}
	}
	if _, err := justTarget("windows", "amd64"); err == nil || !strings.Contains(err.Error(), "install just yourself") {
		t.Errorf("an unknown platform says what to do: %v", err)
	}
}

func TestCheckPolicyGuideNamesTheRecipes(t *testing.T) {
	dir := t.TempDir()
	text := checkPolicyGuide(Project{Slug: "p"}, dir, 3)
	if !strings.Contains(text, "justfile") || !strings.Contains(text, "preview (serves the project's web interface on $HOST:$PORT") {
		t.Errorf("agents learn the recipe contract: %s", text)
	}
	off := checkPolicyGuide(Project{Slug: "p", CheckPolicy: CheckPolicy{Disabled: []string{checkRecipes}}}, dir, 3)
	if strings.Contains(off, "justfile") {
		t.Error("a disabled recipes check says nothing about justfiles")
	}
}
