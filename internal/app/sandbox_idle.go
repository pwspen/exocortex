package app

import (
	"log"
	"sync"
	"time"
)

// sandboxUse protects operations that outlive an agent turn. Its mutex also
// keeps a new operation from starting halfway through an idle shutdown.
type sandboxUse struct {
	mu      sync.Mutex
	active  int
	used    time.Time
	stopped bool
}

func (a *App) sandboxUse(id string) *sandboxUse {
	v, _ := a.sandboxUses.LoadOrStore(id, &sandboxUse{})
	return v.(*sandboxUse)
}

// useSandbox pins setup, checks and screenshots until their caller finishes.
// The returned function starts the idle interval afresh, even for failed work.
func (a *App) useSandbox(id string) func() {
	u := a.sandboxUse(id)
	u.mu.Lock()
	u.active++
	u.stopped = false
	u.mu.Unlock()
	return func() {
		u.mu.Lock()
		u.active--
		u.used = time.Now()
		u.mu.Unlock()
	}
}

// stopIdleSandboxes shares the agent-process timeout, but leaves chats open.
// A minute's polling bounds extra idle time without a timer for every chat.
func (a *App) stopIdleSandboxes(now time.Time) {
	a.mu.RLock()
	var ids []string
	for id, c := range a.chats {
		if c.open() && a.sandbox(*c).Contained() {
			ids = append(ids, id)
		}
	}
	a.mu.RUnlock()
	for _, id := range ids {
		a.stopIdleSandbox(id, now)
	}
}

func (a *App) stopIdleSandbox(id string, now time.Time) {
	// Sending, merging, closing and reopening use this same lock. Skip busy
	// chats so one slow merge can't delay other idle containers.
	l := repoLock("chat:" + id)
	if !l.TryLock() {
		return
	}
	defer l.Unlock()
	u := a.sandboxUse(id)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.active > 0 || u.stopped {
		return
	}
	// Setup may be queued but not yet have acquired its activity lease.
	if v, ok := a.setups.Load(id); ok {
		select {
		case <-v.(*worktreeSetup).done:
		default:
			return
		}
	}
	a.mu.RLock()
	c, ok := a.chats[id]
	_, finishing := a.finishing.Load(id)
	if !ok || !c.open() || c.Status == StatusWorking || c.Status == StatusBlocked || len(c.Asks) > 0 || finishing || a.cfg.IdleMinutes <= 0 {
		a.mu.RUnlock()
		return
	}
	snap := *c
	sb, run := a.sandbox(snap), a.runners[c.Agent]
	idle := time.Duration(a.cfg.IdleMinutes) * time.Minute
	last := time.UnixMilli(max(c.Updated, a.boot))
	a.mu.RUnlock()
	if !sb.Contained() {
		return
	}
	if u.used.After(last) {
		last = u.used
	}
	if now.Sub(last) < idle {
		return
	}
	// Forget before stopping: the adapter must launch a fresh process and
	// resume its saved session on the next Send, not reuse a dead exec client.
	if run != nil {
		run.Forget(id)
	}
	a.previews.stop(id)
	if err := sb.Stop(id); err != nil {
		log.Printf("stop idle sandbox %s: %v", id, err)
		return
	}
	u.stopped = true
}
