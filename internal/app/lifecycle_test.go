package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A controlled toolchain exercises the real merge pipeline without installing
// dependencies or launching an agent. Each command records which work ran.
func mergeToolchain(t *testing.T, dir string, validate func()) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	old := languages
	languages = []Language{{Name: "Fixture", Exts: []string{".txt"}, Steps: func(_ string, _ []string, format bool) []command {
		step := func(name string) command {
			return command{name, dir, []string{"sh", "-c", `printf '%s\n' "$1" >> "$2"`, "fixture", name, calls}}
		}
		if format {
			return []command{step("format"), step("lint"), step("types")}
		}
		if validate != nil {
			validate()
		}
		return []command{step("format"), step("lint"), step("types")}
	}}}
	t.Cleanup(func() { languages = old })
	return calls
}

func TestMergeFormatsWithoutDuplicateValidation(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, repo := mergeSetup(t)
	calls := mergeToolchain(t, repo, func() {
		// The repository lock is available throughout validation.
		lock := repoLock(repo)
		if !lock.TryLock() {
			t.Fatal("validation holds the repository lock")
		}
		lock.Unlock()
	})
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "format\nformat\nlint\ntypes\n" {
		t.Fatalf("unexpected pipeline: %s", data)
	}
	a.waitCleanup("c")
}

func TestMergeRevalidatesIfBaseMovesDuringChecks(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, repo := mergeSetup(t)
	validations := 0
	calls := mergeToolchain(t, repo, func() {
		validations++
		if validations == 1 {
			write(t, repo, "other.txt", "another chat landed\n")
			commitAll(t, repo, "advance while checking")
		}
	})
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	if validations != 2 {
		t.Fatalf("validated %d times, want 2", validations)
	}
	if _, err := os.Stat(filepath.Join(repo, "other.txt")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "lint\n") != 2 || strings.Count(string(data), "types\n") != 2 {
		t.Fatalf("rebased result was not revalidated: %s", data)
	}
	a.waitCleanup("c")
}

func TestMergeBaseChurnIsBounded(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, repo := mergeSetup(t)
	validations := 0
	mergeToolchain(t, repo, func() {
		validations++
		write(t, repo, "other.txt", strings.Repeat("advance\n", validations))
		commitAll(t, repo, "advance while checking")
	})
	if _, err := a.Merge("c"); err == nil || !strings.Contains(err.Error(), "three times") {
		t.Fatalf("got %v", err)
	}
	if validations != 3 {
		t.Fatalf("validated %d times", validations)
	}
	c, _ := a.chat("c")
	if c.Status == StatusMerged {
		t.Fatal("landed without checks against the current base")
	}
	body, err := os.ReadFile(filepath.Join(repo, "f.txt"))
	if err != nil || string(body) != "base\n" {
		t.Fatalf("base contains unvalidated chat changes: %q, %v", body, err)
	}
}

type slowForgetRunner struct {
	quietRunner
	entered chan struct{}
	release chan struct{}
}

func (r slowForgetRunner) Forget(string) { close(r.entered); <-r.release }

func TestMergePublishesBeforeCleanupAndReopenWaits(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	mergeToolchain(t, repo, nil)
	run := slowForgetRunner{entered: make(chan struct{}), release: make(chan struct{})}
	a.runners["fake"] = run
	released := false
	defer func() {
		if !released {
			close(run.release)
		}
		a.waitCleanup("c")
	}()
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	<-run.entered
	got, _ := a.chat("c")
	if got.Status != StatusMerged {
		t.Fatalf("completion hidden by cleanup: %s", got.Status)
	}
	reopened := make(chan error, 1)
	go func() { _, err := a.Reopen("c"); reopened <- err }()
	select {
	case err := <-reopened:
		t.Fatalf("reopen raced cleanup: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(run.release)
	released = true
	select {
	case err := <-reopened:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reopen did not finish")
	}
	a.waitSetup("c")
	if _, err := os.Stat(c.Worktree); err != nil {
		t.Fatal(err)
	}
}
