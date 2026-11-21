package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func runTestCLI(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "EXO_TEST_CLI=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("exo %v: %v\n%s", args, err, out)
	}
	return out
}

func TestCheckCommandsDoNotProvision(t *testing.T) {
	isolatedGitHooks(t)
	repo := t.TempDir()
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "base")
	if err := os.WriteFile(filepath.Join(repo, "note.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := git(repo, "add", "note.txt"); err != nil {
		t.Fatal(err)
	}
	repo, err := repoRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(os.Getenv("GIT_CONFIG_VALUE_0"), "pre-commit")
	script := []byte("#!/bin/sh\necho unexpected bootstrap hook >&2\nexit 1\n")
	if err := os.WriteFile(hook, script, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check"}, {"check", "--hook"}, {"sandbox-check", repo}, {"sandbox-setup", repo}, {"preview", "snapshot"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Setenv("EXO_HOME", t.TempDir())
			if err := saveProjects([]Project{{Slug: "fixture", Repo: repo, Path: ".", Base: "main"}}); err != nil {
				t.Fatal(err)
			}
			out := runTestCLI(t, repo, args...)
			if args[0] == "sandbox-check" {
				var res CheckResult
				if err := json.Unmarshal(out, &res); err != nil || !res.OK {
					t.Fatalf("sandbox checks: %s (%v)", out, err)
				}
			}
			if _, err := os.Stat(filepath.Join(exoHome(), "chats")); !os.IsNotExist(err) {
				t.Fatalf("utility command provisioned Chats: %v", err)
			}
			if got, err := os.ReadFile(hook); err != nil || !bytes.Equal(got, script) {
				t.Fatalf("utility command changed the global hook: %q (%v)", got, err)
			}
		})
	}
}

func TestHookPreservesCallerIndex(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	gitInit(t, repo)
	fakeSCC(t)
	for name, body := range map[string]string{"README.md": "# Fixture\n![Lines of code](loc.svg)\n", "code.sh": "echo base\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitAll(t, repo, "base")
	repo, err := repoRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveProjects([]Project{{Slug: "fixture", Repo: repo, Path: ".", Base: "main"}}); err != nil {
		t.Fatal(err)
	}
	// A commit of named paths uses another index. The ordinary index stays clean.
	index := filepath.Join(t.TempDir(), "commit-index")
	if _, err := gitEnv(repo, indexEnv(index), "read-tree", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "code.sh"), []byte("echo staged\necho another line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitEnv(repo, indexEnv(index), "add", "code.sh"); err != nil {
		t.Fatal(err)
	}
	ordinary, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	// These variables must not redirect startup or checks into another repo.
	other := t.TempDir()
	gitInit(t, other)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_COMMON_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(other, ".git", "objects"))
	t.Setenv("GIT_PREFIX", "unrelated/")
	t.Setenv("GIT_INDEX_FILE", index)
	runTestCLI(t, repo, "check", "--hook")
	clearGitEnv()
	staged, err := gitEnv(repo, indexEnv(index), "diff", "--cached", "--name-only")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"code.sh", "loc.svg", ".gitattributes"} {
		if !slices.Contains(strings.Split(staged, "\n"), name) {
			t.Fatalf("caller index missing %s: %s", name, staged)
		}
	}
	if got, err := os.ReadFile(filepath.Join(repo, ".git", "index")); err != nil || !bytes.Equal(got, ordinary) {
		t.Fatalf("hook changed the ordinary index: %v", err)
	}
	if hasCommits(other) {
		t.Fatal("hook committed into the inherited repository")
	}
	if _, err := os.Stat(filepath.Join(exoHome(), "chats")); !os.IsNotExist(err) {
		t.Fatalf("hook provisioned Chats: %v", err)
	}
}
