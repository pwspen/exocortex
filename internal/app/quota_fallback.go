package app

import (
	"errors"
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
	_, err = a.switchSlot(id, to, func(live *Chat) error {
		if live.Status != StatusFailed || !live.Limited || live.QuotaFallback {
			return errors.New("no longer stopped on quota")
		}
		live.QuotaFallback = true
		live.Notice = fmt.Sprintf("%s ran out of quota, so %s (%s) continued this chat in a new session. "+
			"It re-read the whole conversation: a new cache write and much more context than a resume.", from.Model, to.Name, to.Model)
		return nil
	})
	if err != nil {
		return false
	}

	text := fmt.Sprintf("The previous agent (%s) ran out of quota partway through the last turn, so you (%s) are continuing this chat. "+
		"The conversation so far is above; its tool output is not. Check `git status` and `git log` in the worktree for what it left, "+
		"then carry on with the last request.", from.Model, to.Model)
	if _, err := a.send(id, Reply{Text: text}, whyQuota); err != nil {
		log.Printf("quota fallback %s: %v", id, err)
	}
	return true
}
