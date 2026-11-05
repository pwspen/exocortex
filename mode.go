package main

// A chat is either ideating, where the agent reads and talks but can't edit, or
// implementing, where every turn has to end with its work committed. Chats
// start out ideating, and only the person moves one on: with the toggle, or by
// approving a plan the agent proposed, which lasts for that one task. With the
// toggle there was no plan, so each request first gets a few directions to pick
// from. Merging is
// separate from both and ends the chat in either mode.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const ModeImplement = "implement"

const commitNudge = "You're implementing, so commit your work before ending the turn. " +
	"The commit runs exo's checks; fix anything they report rather than skipping them."

// directionsPrompt goes before each message the person sends while the toggle
// has a chat implementing. It goes in the message rather than the system prompt
// so switching modes keeps the cached history.
const directionsPrompt = "Before editing, call AskUserQuestion with 2-5 distinct directions for this request: " +
	"2 when it's specific, up to 5 when it's open-ended. Then do the one picked. " +
	"If there's truly only one reasonable reading, say so in a sentence and proceed."

func (c *Chat) ideating() bool { return c.Mode != ModeImplement }

// wantsDirections reports whether a message should ask the agent to offer
// directions first. A picked task already settled its direction when the plan
// was approved, and exo's own messages aren't new requests.
func wantsDirections(c Chat, auto bool) bool {
	return !c.ideating() && !c.Task && !auto
}

// claudeMode is the Claude Code permission mode for a chat's next turn.
func (a *App) claudeMode(c Chat) string {
	if c.ideating() {
		return "plan"
	}
	return a.cfg.ClaudeMode
}

// opencodeAgent is OpenCode's built-in agent for the same thing.
func opencodeAgent(c Chat) string {
	if c.ideating() {
		return "plan"
	}
	return "build"
}

// SetMode switches a chat by hand, until it's switched back. It applies from
// the next message. Switching to implement keeps whatever ideation left behind,
// so the flag for it goes.
func (a *App) SetMode(id string, implement bool) error {
	a.mu.Lock()
	c, ok := a.chats[id]
	if !ok {
		a.mu.Unlock()
		return errors.New("no such chat")
	}
	c.Mode, c.Task = "", false
	if implement {
		c.Mode, c.Stray = ModeImplement, false
		a.turnStart.Delete(id)
	}
	a.mu.Unlock()
	a.publish(id)
	go a.persist(id, "settings")
	return nil
}

// startTask moves a chat to implement for one task the person picked from the
// agent's proposals. The turn that picked it may already be under way.
func (a *App) startTask(id string) {
	a.mu.Lock()
	if c := a.chats[id]; c != nil {
		c.Mode, c.Task, c.Stray = ModeImplement, true, false
	}
	a.turnStart.Delete(id)
	a.mu.Unlock()
	a.publish(id)
	go a.persist(id, "settings")
}

// finishTask goes back to ideating once a picked task's turn ends committed.
func (a *App) finishTask(id, worktree string) {
	if dirty(worktree) {
		return
	}
	a.mu.Lock()
	c := a.chats[id]
	done := c != nil && c.Task && c.Status == StatusIdle
	if done {
		c.Mode, c.Task = "", false
	}
	a.mu.Unlock()
	if done {
		a.publish(id)
		a.persist(id, "settings")
	}
}

// checkIdea flags an ideating turn that changed files anyway, through a shell
// command the read-only mode didn't catch. Nothing is reverted: the person
// decides whether to keep it.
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
// OpenCode and for a hook that let the turn go.
func (a *App) nudgeCommit(id string) bool {
	a.mu.Lock()
	live := a.chats[id]
	if live == nil || live.Status != StatusIdle || live.AutoFixes >= a.cfg.AutoFixRounds {
		a.mu.Unlock()
		return false
	}
	live.AutoFixes++
	a.mu.Unlock()
	if _, err := a.send(id, commitNudge, nil, nil, true); err != nil {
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

// stopHookConfig is the settings entry for stopHook.
func stopHookConfig(self, worktree string) []any {
	return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "timeout": 10,
		"command": fmt.Sprintf("%q stop-hook %q", self, filepath.Clean(worktree))}}}}
}

// isPlanApproval reports whether answering an ask approves a plan the agent
// proposed while ideating, which starts that task.
func isPlanApproval(q Ask, ans Answer) bool {
	return q.Kind == "permission" && strings.EqualFold(q.Tool, "ExitPlanMode") && ans.Decision != "deny"
}
