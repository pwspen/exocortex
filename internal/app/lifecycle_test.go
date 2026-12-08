package app

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"exocortex/internal/history"
)

// A controlled toolchain exercises the real merge pipeline without installing
// dependencies or launching an agent. Each command records which work ran.
func mergeToolchain(t *testing.T, a *App, validate func()) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	step := func(name, script string) []string {
		return []string{"sh", "-c", `printf '%s\n' "$1" >> "$2"; ` + script, "fixture", name, calls}
	}
	var validation string
	if validate != nil {
		// Hand off each format check to the Go fixture before continuing the merge.
		validation = `: > "$2.ready"; i=0; while [ "$i" -lt 500 ]; do
			i=$((i + 1))
			if [ -f "$2.done" ]; then rm "$2.done"; exit 0; fi
			sleep 0.01
		done; exit 1`
		stop, exited := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() { close(stop); <-exited })
		go func() {
			defer close(exited)
			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if os.Remove(calls+".ready") == nil {
						validate()
						write(t, filepath.Dir(calls), "calls.done", "")
					}
				}
			}
		}()
	}
	a.projects[0].Toolchains = []Toolchain{{ID: "fixture", Name: "Fixture", Extensions: []string{".txt"},
		Commands: map[string][]string{formatWrite: step("format", ""), formatCheck: step("format", validation),
			"lint": step("lint", ""), "types": step("types", "")}}}
	a.projects[0].LanguageChoices = map[string]bool{"fixture": true}
	return calls
}

func TestMergeFormatsWithoutDuplicateValidation(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, repo := mergeSetup(t)
	calls := mergeToolchain(t, a, func() {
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
	var validations atomic.Int32
	calls := mergeToolchain(t, a, func() {
		if validations.Add(1) == 1 {
			write(t, repo, "other.txt", "another chat landed\n")
			commitAll(t, repo, "advance while checking")
		}
	})
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	if validations.Load() != 2 {
		t.Fatalf("validated %d times, want 2", validations.Load())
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
	var validations atomic.Int32
	mergeToolchain(t, a, func() {
		write(t, repo, "other.txt", strings.Repeat("advance\n", int(validations.Add(1))))
		commitAll(t, repo, "advance while checking")
	})
	if _, err := a.Merge("c"); err == nil || !strings.Contains(err.Error(), "three times") {
		t.Fatalf("got %v", err)
	}
	if validations.Load() != 3 {
		t.Fatalf("validated %d times", validations.Load())
	}
	c, _ := a.chat("c")
	if c.Commit != "" {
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

func TestMergeKeepsChatOpen(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	mergeToolchain(t, a, nil)
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	got, _ := a.chat("c")
	if got.Status != StatusIdle || got.Landed != 1 || len(got.Commits) != 1 {
		t.Fatalf("merge should keep the chat open with its commit landed: %+v", got)
	}
	if _, err := os.Stat(c.Worktree); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Merge("c"); err == nil {
		t.Fatal("nothing new should be left to merge")
	}
	write(t, c.Worktree, "g.txt", "more\n")
	commitAll(t, c.Worktree, "second change")
	if _, err := a.Merge("c"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "g.txt")); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.chat("c"); got.Landed != 2 || len(got.Commits) != 2 {
		t.Fatalf("second merge lost commits: %+v", got)
	}
	// Each merge wrote the ledger: its commits, itself and its passing check.
	db, err := a.historyDB()
	if err != nil {
		t.Fatal(err)
	}
	days, err := db.Series("p", nil, 0, nowMs()+1)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, d := range days {
		counts[d.Kind] += d.Count
	}
	if counts[history.EventCommitLanded] != 2 || counts[history.EventMerge] != 2 || counts[history.EventCheckMerge] != 2 {
		t.Fatalf("ledger after two merges: %+v", days)
	}
	if days, err = a.metricsSeries(url.Values{"kinds": {history.EventMerge}}, time.Now()); err != nil || len(days) != 1 || days[0].Count != 2 {
		t.Fatalf("metrics endpoint: %+v %v", days, err)
	}
}

func TestMergeTurnsLandsCommittedTurnsOnlyWhenOn(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, repo := mergeSetup(t)
	mergeToolchain(t, a, nil)
	a.afterTurn("c")
	if got, _ := a.chat("c"); got.Commit != "" {
		t.Fatal("a project that merges on close merged after a turn")
	}
	a.projects[0].MergeTurns = true
	a.afterTurn("c")
	if got, _ := a.chat("c"); got.Commit == "" || got.Status != StatusIdle {
		t.Fatalf("a merge-every-turn project should merge after a committed turn: %+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "f.txt")); string(b) != "chat\n" {
		t.Fatalf("main has %q", b)
	}
	// A picked task's chat stays implementing once merged, so the next
	// committed turn lands too.
	c := a.chats["c"]
	a.mu.Lock()
	c.Mode, c.Task = ModeImplement, true
	a.mu.Unlock()
	write(t, c.Worktree, "g.txt", "more\n")
	commitAll(t, c.Worktree, "second change")
	a.afterTurn("c")
	got, _ := a.chat("c")
	if got.Landed != 2 || len(got.Commits) != 2 || got.ideating() || got.Task {
		t.Fatalf("the second committed turn should land and keep the chat implementing: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(repo, "g.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestIdeatingTurnThatCommittedLands(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	mergeToolchain(t, a, nil)
	a.projects[0].MergeTurns = true
	// mergeSetup's commit happened before this ideating turn began.
	a.turnStart.Store("c", worktreeState(c.Worktree))
	a.afterTurn("c")
	if got, _ := a.chat("c"); got.Commit != "" || got.Stray {
		t.Fatalf("an ideating turn that changed nothing should neither merge nor flag: %+v", got)
	}
	start := worktreeState(c.Worktree)
	write(t, c.Worktree, "g.txt", "more\n")
	commitAll(t, c.Worktree, "committed while ideating")
	a.turnStart.Store("c", start)
	a.afterTurn("c")
	got, _ := a.chat("c")
	if got.Stray || got.Landed != 2 || len(got.Commits) != 2 || !got.ideating() {
		t.Fatalf("an ideating turn that committed should land without flagging: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(repo, "g.txt")); err != nil {
		t.Fatal(err)
	}
	start = worktreeState(c.Worktree)
	write(t, c.Worktree, "h.txt", "left over\n")
	a.turnStart.Store("c", start)
	a.afterTurn("c")
	if got, _ := a.chat("c"); !got.Stray || got.Landed != 2 {
		t.Fatalf("uncommitted ideating changes should flag stray edits, not merge: %+v", got)
	}
}

func TestCloseLandsCommitsAndEndsMerged(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	mergeToolchain(t, a, nil)
	branch, dir := c.Branch, c.Worktree
	c.Status = StatusWorking
	if err := a.Close("c"); err == nil {
		t.Fatal("closing a working chat with commits should ask to stop or shelve")
	}
	c.Status = StatusIdle
	if err := a.Close("c"); err != nil {
		t.Fatal(err)
	}
	a.waitCleanup("c")
	got, _ := a.chat("c")
	if got.Status != StatusMerged || got.Landed != 1 || len(got.Commits) != 1 {
		t.Fatalf("close should land and end merged: %+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "f.txt")); string(b) != "chat\n" {
		t.Fatalf("main has %q", b)
	}
	if branchExists(repo, branch) {
		t.Fatal("a merged chat's branch should go")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("close should remove the worktree")
	}
}

func TestShelveKeepsCommitsOffTheBase(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, repo := mergeSetup(t)
	if err := a.Shelve("c"); err != nil {
		t.Fatal(err)
	}
	a.waitCleanup("c")
	got, _ := a.chat("c")
	if got.Status != StatusClosed || got.Landed != 0 || len(got.Commits) != 1 {
		t.Fatalf("shelve should end closed with its commit unlanded: %+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "f.txt")); string(b) != "base\n" {
		t.Fatalf("main has %q", b)
	}
	if !branchExists(repo, c.Branch) {
		t.Fatal("shelving should keep the branch")
	}
}

func TestAutoCloseOnlyAfterEverythingMerged(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, _, _, _ := mergeSetup(t)
	mergeToolchain(t, a, nil)
	a.projects[0].MergeTurns, a.projects[0].AutoClose = true, true
	a.noteCommits("c", a.chats["c"].Worktree, "main")
	a.closeMerged("c")
	if got, _ := a.chat("c"); !got.open() {
		t.Fatal("closed a chat with unmerged commits")
	}
	a.afterTurn("c")
	if got, _ := a.chat("c"); got.Status != StatusClosed || got.Landed != len(got.Commits) || got.Landed == 0 {
		t.Fatalf("a merged chat in an auto-close project stayed open: %+v", got)
	}
}

func TestClosePublishesBeforeCleanupAndReopenWaits(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, _ := mergeSetup(t)
	mergeToolchain(t, a, nil)
	run := slowForgetRunner{entered: make(chan struct{}), release: make(chan struct{})}
	a.runners["fake"] = run
	released := false
	defer func() {
		if !released {
			close(run.release)
		}
		a.waitCleanup("c")
	}()
	if err := a.Shelve("c"); err != nil {
		t.Fatal(err)
	}
	<-run.entered
	got, _ := a.chat("c")
	if got.Status != StatusClosed {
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
