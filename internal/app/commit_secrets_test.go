package app

import (
	"os/exec"
	"strings"
	"testing"

	"exocortex/internal/jsonfile"
)

// Keys are built here so this file doesn't trip the check it tests.
var fakeGitHubToken = "ghp" + "_" + strings.Repeat("a1", 18)

func TestBranchSecrets(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	if err := jsonfile.Write(secretsPath(), map[string]string{"service": "literal-service-secret"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	gitInit(t, dir)
	write(t, dir, "README.md", "base\n")
	commitAll(t, dir, "base")
	if out, err := exec.Command("git", "-C", dir, "checkout", "-qb", "chat").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	write(t, dir, "ok.go", "package x // password = \"hunter22hunter\"\n")
	commitAll(t, dir, "Name-based guesses don't block")
	if step := branchSecrets(dir, "main", "", nil); !step.OK {
		t.Fatalf("ordinary code blocked: %s", step.Output)
	}
	write(t, dir, "config.go", "package x\nconst key = \""+fakeGitHubToken+"\"\n")
	commitAll(t, dir, "Add config")
	write(t, dir, "config.go", "package x\n")
	commitAll(t, dir, "Mention literal-service-secret")
	step := branchSecrets(dir, "main", "", nil)
	if step.OK || !strings.Contains(step.Output, `"Add config" adds a GitHub token in config.go`) ||
		!strings.Contains(step.Output, "a secret value from this machine in its message") || strings.Contains(step.Output, fakeGitHubToken) {
		t.Fatalf("a removed key still lands, and output never shows it: %s", step.Output)
	}
	if step := branchSecrets(dir, "main", "", []string{"config.go"}); strings.Contains(step.Output, "config.go") {
		t.Fatalf("exempt path still reported: %s", step.Output)
	}
	// Already on GitHub's base: someone else's history, not this chat's.
	if _, err := git(dir, "update-ref", "refs/remotes/origin/main", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if step := branchSecrets(dir, "main", "", nil); !step.OK {
		t.Fatalf("published commits rechecked: %s", step.Output)
	}
}

func TestStagedSecretsInProject(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	dir := t.TempDir()
	gitInit(t, dir)
	write(t, dir, "README.md", "base\n")
	commitAll(t, dir, "base")
	write(t, dir, "fixture.txt", fakeGitHubToken+"\n")
	if _, err := git(dir, "add", "fixture.txt"); err != nil {
		t.Fatal(err)
	}
	if step := stagedSecrets(dir, "", "", nil); step.OK || !strings.Contains(step.Output, "a GitHub token in fixture.txt") {
		t.Fatalf("staged key passed: %+v", step)
	}
	if step := stagedSecrets(dir, "", "", []string{"fixture.txt"}); !step.OK {
		t.Fatalf("exempt fixture blocked: %s", step.Output)
	}
	// A project in a subfolder exempts paths relative to itself.
	if step := stagedSecrets(dir, "", "app/", []string{"fixture.txt"}); step.OK {
		t.Fatal("a path outside the project matched its exemption")
	}
}

func TestPatchSecretsReadsAddedLinesOnly(t *testing.T) {
	patch := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-" + fakeGitHubToken + "\n+++ plain added line\n"
	if got := patchSecrets(patch, "", secretFinder(), nil); len(got) != 0 {
		t.Fatalf("removed lines or an added line starting with ++ misread: %q", got)
	}
}
