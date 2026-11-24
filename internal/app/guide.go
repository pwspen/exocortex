package app

import (
	"errors"
	"fmt"
	"strings"
)

const guidePrompt = "You are the project guide. Discuss priorities with the person, read project context as needed, " +
	"and propose a small batch of independent, commit-sized tasks with the exo queue tool. Each abstract must stand alone " +
	"and include the intended outcome, why it matters, and how to verify completion. Use the current project context " +
	"to avoid duplicating queued or recently completed work. Use exo search and read_chat for earlier decisions " +
	"and exo ask for clarification when needed. Work in conversation and leave code changes to workers. " +
	"Every queued task needs explicit human approval before a worker can start."

func (a *App) openGuide(slug string) (Chat, error) {
	lock := repoLock("guide:" + slug)
	lock.Lock()
	defer lock.Unlock()
	p, ok := a.project(slug)
	if !ok || p.Archived || slug == chatsProject {
		return Chat{}, errors.New("choose an active project to open its guide")
	}
	for _, c := range a.chatsFor(slug) {
		if c.Role != roleGuide {
			continue
		}
		if c.open() {
			return c, nil
		}
		return a.Reopen(c.ID)
	}
	s, auto, err := a.roleSlot(roleGuide)
	if err != nil {
		return Chat{}, err
	}
	return a.newChat(slug, s, "", Reply{}, chatStart{role: roleGuide, auto: auto})
}

// The guide's worktree reflects the base at chat creation. Supply current
// activity and queue titles on each turn so the conversation can stay open.
func (a *App) guideContext(p Project, worktree string) string {
	var b strings.Builder
	args := []string{"log", "-8", "--format=%s", p.Base}
	if p.Path != "" {
		args = append(args, "--", p.Path)
	}
	if recent, err := gitLine(p.Repo, args...); err == nil && recent != "" {
		fmt.Fprintf(&b, "Recent commits on the current project base:\n%s\n\n", recent)
	}
	if items, err := a.workItems(); err == nil {
		count := 0
		for i := len(items) - 1; i >= 0 && count < 12; i-- {
			w := items[i]
			if w.Project != p.Slug || w.State == "done" || w.State == "dismissed" {
				continue
			}
			if count == 0 {
				b.WriteString("Current project work (most recent first):\n")
			}
			fmt.Fprintf(&b, "- [%s] %q\n", w.State, w.Title)
			count++
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return a.redactor(p, worktree).Clean(b.String()) + "\n\n"
}
