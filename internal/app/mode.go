package app

// A chat is either ideating, where the agent reads and talks but can't edit, or
// implementing, where every turn has to end with its work committed. Chats
// start out ideating; approving a proposed plan enables Build for that task.

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strings"
)

const ModeImplement = "implement"

const commitNudge = "You're implementing, so commit your work before ending the turn. " +
	"The commit runs exo's checks; fix anything they report rather than skipping them. " +
	commitDescriptionGuidance

const commitDescriptionGuidance = "Scale commit description detail roughly with log(added + deleted lines): small edits can use a subject alone; larger changes should explain behavior, reasoning and validation without filler."

// Warnings are advisory: message length cannot establish explanation quality.
func commitDescriptionWarnings(dir, base string) []string {
	var warnings []string
	for _, c := range chatCommits(dir, base) {
		edits := c.Adds + c.Dels
		if edits < 100 {
			continue
		}
		message, err := git(dir, "show", "-s", "--format=%B", c.SHA)
		if err != nil {
			continue
		}
		minimum := int(10 * math.Log10(float64(edits)))
		if len(strings.Fields(message)) < minimum {
			warnings = append(warnings, fmt.Sprintf("Commit %.8s changes %d lines but has a terse description; consider about %d words covering behavior, reasoning and validation, without filler.", c.SHA, edits, minimum))
		}
	}
	return warnings
}

func (c *Chat) ideating() bool { return c.Mode != ModeImplement }

// finishTask completes a picked task once its turn ends committed. The chat
// stays implementing, since merging keeps it open for follow-ups that should
// land the same way; Propose plans takes it back to ideating.
func (a *App) finishTask(id, worktree string) {
	if dirty(worktree) {
		return
	}
	a.mu.Lock()
	c := a.chats[id]
	done := c != nil && c.Task && c.Status == StatusIdle
	if done {
		c.Task = false
		if c.approved() {
			done := *c.Approval
			done.Completed = nowMs()
			c.Approval = &done
		}
	}
	a.mu.Unlock()
	if done {
		a.publish(id)
		a.persist(id, "settings")
	}
}

// ideaCommitted reports whether an ideating turn that began at state start
// moved HEAD and left the tree clean. Such a turn committed like an
// implementing one, so its commits get the same checks and auto-merge.
func ideaCommitted(worktree, start string) bool {
	head, err := gitLine(worktree, "rev-parse", "HEAD")
	startHead, _, _ := strings.Cut(start, " ")
	return err == nil && head != startHead && !dirty(worktree)
}

// checkIdea flags an ideating turn that changed files without committing them,
// through a shell command the read-only mode didn't catch. Nothing is
// reverted: the person decides whether to keep it.
func (a *App) checkIdea(id, worktree, start string) {
	if worktreeState(worktree) == start {
		return
	}
	a.mu.Lock()
	if c := a.chats[id]; c != nil {
		c.Stray = true
	}
	a.mu.Unlock()
	a.publish(id)
	a.persist(id, "stray edits")
}

// nudgeCommit asks the agent to commit what it left, sharing auto-fix's limit.
// Claude Code's Stop hook usually catches this inside the turn, so this is for
// other adapters and for a hook that let the turn go.
func (a *App) nudgeCommit(id string) bool {
	a.mu.Lock()
	live := a.chats[id]
	if live == nil || live.Status != StatusIdle || live.AutoFixes >= a.cfg.AutoFixRounds {
		a.mu.Unlock()
		return false
	}
	live.AutoFixes++
	a.mu.Unlock()
	if _, err := a.send(id, Reply{Text: commitNudge}, true); err != nil {
		log.Printf("commit nudge %s: %v", id, err)
		return false
	}
	return true
}

// worktreeState fingerprints HEAD and every file in a worktree, tracked or not,
// as the tree a commit of it would have. A copy of the index leaves the real
// one alone and lets git skip files whose stat hasn't changed.
func worktreeState(dir string) string {
	head, _ := gitLine(dir, "rev-parse", "HEAD")
	index, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return head
	}
	tmp, err := os.CreateTemp("", "exo-index-*")
	if err != nil {
		return head
	}
	defer os.Remove(tmp.Name())
	b, err := os.ReadFile(index)
	_, _ = tmp.Write(b)
	_ = tmp.Close()
	// git reads an empty file as a broken index, but a missing one as new.
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	env := []string{"GIT_INDEX_FILE=" + tmp.Name()}
	if _, err := gitEnv(dir, env, "add", "-A"); err != nil {
		return head
	}
	tree, _ := gitEnv(dir, env, "write-tree")
	return head + " " + tree
}

// stopHook runs when Claude Code is about to end a turn, and sends it back to
// commit if it's implementing with work outstanding. It lets the turn end when
// it already sent the agent back once, so a commit the checks keep refusing
// can't loop; exo's own nudge takes over from there.
func stopHook(worktree string) {
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return
	}
	if out := stopBlock(b, worktree); out != nil {
		fmt.Println(string(out))
	}
}

func stopBlock(input []byte, worktree string) []byte {
	var in struct {
		Active bool   `json:"stop_hook_active"`
		Mode   string `json:"permission_mode"`
	}
	if json.Unmarshal(input, &in) != nil || in.Active || in.Mode == "plan" || !dirty(worktree) {
		return nil
	}
	out, _ := json.Marshal(map[string]string{"decision": "block", "reason": commitNudge})
	return out
}
