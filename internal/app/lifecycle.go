package app

import (
	"log"
	"time"
)

// Lifecycle timings contain identifiers and phase names, never prompts or tool output.
type lifecycleTiming struct {
	id, operation string
	started, last time.Time
}

func timeLifecycle(id, operation string) *lifecycleTiming {
	now := time.Now()
	return &lifecycleTiming{id: id, operation: operation, started: now, last: now}
}

func (t *lifecycleTiming) phase(name string) {
	now := time.Now()
	log.Printf("timing chat=%s operation=%s phase=%s elapsed=%s", t.id, t.operation, name, now.Sub(t.last).Round(time.Millisecond))
	t.last = now
}

func (t *lifecycleTiming) done() {
	log.Printf("timing chat=%s operation=%s phase=total elapsed=%s", t.id, t.operation, time.Since(t.started).Round(time.Millisecond))
}

// Reopening must wait for the old sandbox and worktree to finish disappearing.
func (a *App) waitCleanup(id string) {
	if done, ok := a.cleanups.Load(id); ok {
		<-done.(chan struct{})
	}
}
