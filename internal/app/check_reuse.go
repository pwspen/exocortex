package app

// Lets a merge reuse the turn's checks when it lands the very tree they passed on.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// checkedTree names what a check run covers: the worktree's committed tree and
// the project settings that decide which checks run. It is "" while the
// worktree has uncommitted changes, since the checks saw those too.
func (a *App) checkedTree(p Project, worktree string) string {
	if current, ok := a.project(p.Slug); ok {
		p = current
	}
	if dirty(worktree) {
		return ""
	}
	tree, err := gitLine(worktree, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return ""
	}
	settings, err := json.Marshal([]any{p.Path, p.CheckPolicy, p.Toolchains, p.LanguageChoices})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(settings)
	return tree + ":" + hex.EncodeToString(sum[:8])
}

// markTree records the tree a passing run covers. Call it before adding the
// commit steps, which depend on the branch's commits rather than its tree.
func (a *App) markTree(res *CheckResult, p Project, worktree string) {
	if res.OK {
		res.Tree, res.TreeSteps = a.checkedTree(p, worktree), len(res.Steps)
	}
}

// reusedChecks returns prior's tree checks when the worktree still holds the
// tree they passed on. A rebase onto a moved base changes the tree, so those
// merges run the checks again.
func (a *App) reusedChecks(prior *CheckResult, p Project, worktree string) (CheckResult, bool) {
	if prior == nil || prior.Tree == "" || prior.TreeSteps > len(prior.Steps) || prior.Tree != a.checkedTree(p, worktree) {
		return CheckResult{}, false
	}
	return CheckResult{
		OK: true, Time: nowMs(), Steps: slices.Clone(prior.Steps[:prior.TreeSteps]),
		Tree: prior.Tree, TreeSteps: prior.TreeSteps,
	}, true
}
