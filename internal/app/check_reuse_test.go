package app

import (
	"slices"
	"strings"
	"testing"
)

// A file no toolchain claims fails the language check, so a merge only passes
// when it reuses the turn's result instead of running the checks again.
func TestMergeReusesTurnChecksOnUnchangedTree(t *testing.T) {
	for _, moved := range []bool{false, true} {
		a, c, _, repo := mergeSetup(t)
		write(t, c.Worktree, "x.zzz", "no toolchain\n")
		commitAll(t, c.Worktree, "unchecked file")
		turn := CheckResult{OK: true, Steps: []CheckStep{{Step: "turn", OK: true}}}
		a.markTree(&turn, a.projects[0], c.Worktree)
		if turn.Tree == "" {
			t.Fatal("a clean worktree should have a tree to record")
		}
		c.Checks = &turn
		if moved {
			write(t, repo, "other.txt", "base moved\n")
			commitAll(t, repo, "base change")
		}
		got, err := a.Merge("c")
		if moved {
			if err == nil || !strings.Contains(err.Error(), "checks failed") {
				t.Fatal("a rebased tree should run the checks again")
			}
			continue
		}
		if err != nil {
			t.Fatalf("an unchanged tree should reuse the turn's checks: %v", err)
		}
		if !slices.ContainsFunc(got.Checks.Steps, func(s CheckStep) bool { return s.Step == "turn" }) {
			t.Fatalf("the merge should show the reused steps: %+v", got.Checks)
		}
	}
}

func TestCheckedTreeFollowsSettingsAndUncommittedWork(t *testing.T) {
	a, c, _, _ := mergeSetup(t)
	p := a.projects[0]
	before := a.checkedTree(p, c.Worktree)
	a.projects[0].CheckPolicy.Disabled = []string{"tests"}
	if after := a.checkedTree(p, c.Worktree); after == before || after == "" {
		t.Fatalf("a policy change should change the key: %q %q", before, after)
	}
	write(t, c.Worktree, "f.txt", "uncommitted\n")
	if got := a.checkedTree(p, c.Worktree); got != "" {
		t.Fatalf("uncommitted work has no tree to record: %q", got)
	}
}
