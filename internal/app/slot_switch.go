package app

import (
	"errors"
	"fmt"
)

// switchSlot moves a chat that isn't mid-turn to another roster slot. The same
// harness resumes its session on the new model. Another harness can't read the
// old session, so it starts a new one and its next turn gets the conversation
// as text: a new cache write and no tool output. check runs under the lock
// just before the switch; it may refuse or mark the chat. Hold neither lock.
func (a *App) switchSlot(id string, to Slot, check func(*Chat) error) (Chat, error) {
	from, ok := a.chat(id)
	if !ok {
		return from, errors.New("no such chat")
	}
	effort := from.Effort
	if p, ok := a.project(from.Project); !ok || a.validateEffort(Chat{Agent: to.Agent, Model: to.Model}, p.Dir(), effort) != nil {
		effort = ""
	}

	a.mu.Lock()
	live := a.chats[id]
	if live == nil || live.Agent != from.Agent || live.Model != from.Model {
		a.mu.Unlock()
		return from, errors.New("chat changed; refresh and try again")
	}
	if live.Status == StatusWorking || live.Status == StatusBlocked {
		a.mu.Unlock()
		return from, errors.New("stop the chat before changing its model")
	}
	if err := check(live); err != nil {
		a.mu.Unlock()
		return from, err
	}
	live.Slot, live.Model, live.Effort, live.Updated = to.Name, to.Model, effort, nowMs()
	moved := to.Agent != from.Agent
	if moved {
		live.Agent, live.Replay = to.Agent, true
		live.Session, live.Fork, live.Totals, live.Context, live.ContextAt = "", false, nil, 0, 0
	}
	a.mu.Unlock()
	if run := a.runners[from.Agent]; moved && run != nil {
		run.Forget(id)
	}
	a.publish(id)
	return from, nil
}

// SwitchChat is the person's model change from a chat's header. Work rows show
// their chat's slot, so started work follows without a pin of its own.
func (a *App) SwitchChat(id, name string) (Chat, error) {
	a.mu.RLock()
	to, ok := namedSlot(a.cfg.Roster, name)
	a.mu.RUnlock()
	if !ok {
		return Chat{}, fmt.Errorf("no roster slot named %q", name)
	}
	if err := a.switchChat(id, to); err != nil {
		return Chat{}, err
	}
	c, _ := a.chat(id)
	if c.QueueTask != "" {
		a.workChanged()
	}
	return c, nil
}

// switchChat is the person's model change on a chat or its started work.
func (a *App) switchChat(id string, to Slot) error {
	from, err := a.switchSlot(id, to, func(c *Chat) error {
		c.Notice = fmt.Sprintf("Switched to %s (%s) here.", to.Name, to.Model)
		if c.Agent != to.Agent {
			c.Notice += " Its next turn starts a new session that re-reads the whole conversation: a new cache write, without earlier tool output."
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !from.open() {
		_, err = a.Reopen(id)
	}
	a.persist(id, "switched model")
	return err
}
