package app

import (
	"fmt"
	"log"
)

// quotaFallback moves a chat whose agent stopped on a subscription limit to
// another roster agent with quota left, then has it carry on. The chat keeps
// its worktree and branch; the new agent starts a fresh session with the
// conversation pasted in, so it pays for a new cache write. It happens once per
// message from the person, so two exhausted agents can't hand a chat back and
// forth.
func (a *App) quotaFallback(id string) bool {
	a.mu.RLock()
	live := a.chats[id]
	if live == nil || !a.cfg.ContinueOnQuota || !live.open() || live.Status != StatusFailed || !live.Limited || live.QuotaFallback {
		a.mu.RUnlock()
		return false
	}
	from := *live
	var others []Slot
	for _, s := range a.cfg.Roster {
		if s.Agent != from.Agent {
			others = append(others, s)
		}
	}
	a.mu.RUnlock()
	to, err := autoSlot(others, a.quotaSnapshot(), nowMs())
	if err != nil {
		return false
	}
	effort := from.Effort
	if p, ok := a.project(from.Project); !ok || a.validateEffort(Chat{Agent: to.Agent, Model: to.Model}, p.Dir(), effort) != nil {
		effort = ""
	}

	a.mu.Lock()
	live = a.chats[id]
	if live == nil || live.Status != StatusFailed || !live.Limited || live.Agent != from.Agent || live.QuotaFallback {
		a.mu.Unlock()
		return false
	}
	live.Slot, live.Agent, live.Model, live.Effort = to.Name, to.Agent, to.Model, effort
	live.Session, live.Fork, live.Totals, live.Context, live.ContextAt = "", false, nil, 0, 0
	live.QuotaFallback = true
	live.Notice = fmt.Sprintf("%s ran out of quota, so %s (%s) continued this chat in a new session. "+
		"It re-read the whole conversation: a new cache write and much more context than a resume.", from.Model, to.Name, to.Model)
	a.mu.Unlock()
	if run := a.runners[from.Agent]; run != nil {
		run.Forget(id)
	}
	a.publish(id)

	text := fmt.Sprintf("The previous agent (%s) ran out of quota partway through the last turn, so you (%s) are continuing this chat. "+
		"The conversation so far is above; its tool output is not. Check `git status` and `git log` in the worktree for what it left, "+
		"then carry on with the last request.", from.Model, to.Model)
	if _, err := a.send(id, Reply{Text: text, replay: true}, true); err != nil {
		log.Printf("quota fallback %s: %v", id, err)
	}
	return true
}
