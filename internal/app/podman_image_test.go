package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectImageIsTheBaseWithoutARecipe(t *testing.T) {
	spec, err := projectImage(Project{Slug: "p", Repo: t.TempDir(), Path: "."})
	if err != nil {
		t.Fatal(err)
	}
	if spec.tag != image() || spec.base != "" || spec.context != "" {
		t.Errorf("got %+v", spec)
	}
}

func TestProjectImageLayersTheRecipeOnTheBase(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "sandbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "exo.json", `{"container": "sandbox/Containerfile"}`)
	write(t, repo, "sandbox/Containerfile", "ARG EXO_BASE\nFROM ${EXO_BASE}\nRUN apt-get install -y libfoo\n")
	p := Project{Slug: "sim", Name: "Sim", Repo: repo, Path: "."}
	spec, err := projectImage(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(spec.tag, "localhost/exo-sandbox-sim:") || spec.tag == image() {
		t.Errorf("tag %q", spec.tag)
	}
	if spec.base != image() || spec.context != filepath.Join(repo, "sandbox") || spec.log != "build-sim.log" {
		t.Errorf("got %+v", spec)
	}
	write(t, repo, "sandbox/Containerfile", "ARG EXO_BASE\nFROM ${EXO_BASE}\nRUN apt-get install -y libbar\n")
	changed, err := projectImage(p)
	if err != nil {
		t.Fatal(err)
	}
	if changed.tag == spec.tag {
		t.Error("a changed recipe should get a new tag")
	}
}

func TestProjectImageRefusesRecipesOffTheBase(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "exo.json", `{"container": "Containerfile"}`)
	write(t, repo, "Containerfile", "FROM docker.io/library/ubuntu\n")
	p := Project{Slug: "p", Repo: repo, Path: "."}
	if _, err := projectImage(p); err == nil || !strings.Contains(err.Error(), "EXO_BASE") {
		t.Errorf("a recipe off the base should say what to start with: %v", err)
	}
	write(t, repo, "exo.json", `{"container": "../Containerfile"}`)
	if _, err := projectImage(p); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("a path outside the project: %v", err)
	}
	write(t, repo, "exo.json", `{"container": "missing/Containerfile"}`)
	if _, err := projectImage(p); err == nil {
		t.Error("a missing recipe should fail")
	}
}

func TestBuildPassesTheBaseAndPrunes(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	calls := filepath.Join(t.TempDir(), "calls")
	fake := filepath.Join(t.TempDir(), "podman")
	// image exists fails, images lists two old tags and one of another repo.
	script := "#!/bin/sh\necho \"$@\" >> " + calls + "\ncase \"$1\" in\n" +
		"image) exit 1 ;;\n" +
		"images) printf 'localhost/exo-sandbox-sim:old1\\nlocalhost/exo-sandbox-sim:old2\\nlocalhost/exo-sandbox:base\\n' ;;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	o := newOCI(fake)
	spec := imageSpec{tag: "localhost/exo-sandbox-sim:new", name: "Sim container", file: []byte("FROM x\n"), context: t.TempDir(), base: "localhost/exo-sandbox:base", log: "build-sim.log"}
	if err := o.build(spec); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(calls)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 5 {
		t.Fatalf("calls:\n%s", got)
	}
	if !strings.HasPrefix(lines[1], "build -t localhost/exo-sandbox-sim:new -f ") || !strings.Contains(lines[1], " --build-arg EXO_BASE=localhost/exo-sandbox:base "+spec.context) {
		t.Errorf("build: %s", lines[1])
	}
	if lines[3] != "rmi localhost/exo-sandbox-sim:old1" || lines[4] != "rmi localhost/exo-sandbox-sim:old2" {
		t.Errorf("prune: %v", lines[3:])
	}
}

func TestPruneTargets(t *testing.T) {
	refs := []string{"localhost/exo-sandbox:a", "localhost/exo-sandbox:b", "localhost/exo-sandbox-sim:c", "<none>:<none>", "docker.io/library/node:24"}
	if got := strings.Join(pruneTargets(refs, "localhost/exo-sandbox:b"), " "); got != "localhost/exo-sandbox:a" {
		t.Errorf("base: %q", got)
	}
	if got := pruneTargets(refs, "localhost/exo-sandbox-sim:c"); len(got) != 0 {
		t.Errorf("project: %v", got)
	}
}
