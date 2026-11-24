package app

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const guidePrompt = "You are the project guide. Discuss priorities with the person, read project context as needed, " +
	"and propose a small batch of independent, commit-sized tasks with the exo queue tool. Each abstract must stand alone " +
	"and include the intended outcome, why it matters, and how to verify completion. Use the current project context " +
	"to avoid duplicating queued or recently completed work. Use exo search and read_chat for earlier decisions " +
	"and exo ask for clarification when needed. Work in conversation and leave code changes to workers. " +
	"Every queued task needs explicit human approval before a worker can start."

func (w WorkItem) fromGuideBatch(c Chat) bool {
	if w.SourceChat != c.ID || c.GuideBatchAt == 0 {
		return false
	}
	if c.GuideBatchSize == 0 {
		return w.Created >= c.GuideBatchAt
	}
	return w.GuideBatch == c.GuideBatchAt
}

// A dismissal or an empty batch holds automatic proposals until another
// human guide message or the next UTC day.
func guideHolding(c Chat, items []WorkItem, msgs []Msg, now time.Time) bool {
	today := now.UTC().Truncate(24 * time.Hour).UnixMilli()
	hold := int64(0)
	produced := false
	for _, w := range items {
		if w.Project != c.Project {
			continue
		}
		if w.fromGuideBatch(c) {
			produced = true
		}
		if w.State == "dismissed" && workOrigin(w) != OriginSync {
			hold = max(hold, w.Updated)
		}
	}
	if !produced {
		hold = max(hold, c.GuideBatchAt)
	}
	if hold < today {
		return false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Time <= hold {
			break
		}
		if msgs[i].Role == "user" && !msgs[i].Auto {
			return false
		}
	}
	return true
}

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
		// Sample each outcome so a run of approvals does not hide recent dismissals.
		for _, outcome := range []string{"approved", "dismissed"} {
			var examples []WorkItem
			for _, w := range items {
				if w.Project != p.Slug {
					continue
				}
				if outcome == "dismissed" && w.State == "dismissed" && workOrigin(w) != OriginSync {
					examples = append(examples, w)
				}
				if outcome == "approved" && w.approvedScope() {
					w.Updated = w.Approval.At
					examples = append(examples, w)
				}
			}
			slices.SortStableFunc(examples, func(a, b WorkItem) int { return cmp.Compare(b.Updated, a.Updated) })
			for _, w := range examples[:min(3, len(examples))] {
				fmt.Fprintf(&b, "Recent human decision [%s]: %q — %.400s\n", outcome, w.Title, w.Abstract)
			}
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return a.redactor(p, worktree).Clean(b.String()) + "\n\n"
}
