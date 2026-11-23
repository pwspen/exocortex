package app

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"exocortex/agent"
)

const (
	roleGuide  = "guide"
	roleWorker = "worker"
)

type ModelRoles struct {
	Guide  []string `json:"guide,omitempty"`
	Worker []string `json:"worker,omitempty"`
}

func (r ModelRoles) validate(roster []Slot) error {
	for _, role := range []string{roleGuide, roleWorker} {
		seen := map[string]bool{}
		for _, name := range r.forRole(role) {
			if _, ok := namedSlot(roster, name); !ok {
				return fmt.Errorf("%s uses unknown roster slot %q; reassign the role before removing or renaming it", role, name)
			}
			if seen[name] {
				return fmt.Errorf("%s lists roster slot %q more than once", role, name)
			}
			seen[name] = true
		}
	}
	return nil
}

func (r ModelRoles) forRole(role string) []string {
	if role == roleGuide {
		return r.Guide
	}
	return r.Worker
}

func namedSlot(roster []Slot, name string) (Slot, bool) {
	for _, s := range roster {
		if s.Name == name {
			return s, true
		}
	}
	return Slot{}, false
}

// roleSlot uses the configured order. An empty list keeps ordinary Auto routing.
func (a *App) roleSlot(role string) (Slot, bool, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	names := a.cfg.ModelRoles.forRole(role)
	now := nowMs()
	if len(names) == 0 {
		s, err := autoSlot(a.cfg.Roster, a.quota, now)
		return s, true, err
	}
	for _, name := range names {
		s, ok := namedSlot(a.cfg.Roster, name)
		_, _, blocked := shortQuota(a.quota.ByAgent[s.Agent], now)
		if ok && !blocked {
			return s, false, nil
		}
	}
	return Slot{}, false, fmt.Errorf("no %s model has available quota", role)
}

// Quota readings are snapshots; expired windows never imply a fresh allowance.
func shortQuota(q Quota, now int64) (float64, bool, bool) {
	used, known, blocked := 0.0, false, false
	for _, w := range q.Windows {
		if w.Resets <= now {
			continue
		}
		if w.Used >= 1 {
			blocked = true
		}
		minutes := 0
		if w.Name == "five_hour" {
			minutes = 300
		} else if strings.HasSuffix(w.Name, "m") {
			minutes, _ = strconv.Atoi(strings.TrimSuffix(w.Name, "m"))
		}
		if minutes > 0 && minutes <= 1440 && (!known || w.Used > used) {
			used, known = w.Used, true
		}
	}
	return used, known, blocked
}

func autoSlot(roster []Slot, quota Quota, now int64) (Slot, error) {
	best, fallback := -1, -1
	bestUsed := 2.0
	for i, s := range roster {
		used, known, blocked := shortQuota(quota.ByAgent[s.Agent], now)
		if blocked {
			continue
		}
		if fallback < 0 {
			fallback = i
		}
		if known && used < bestUsed {
			best, bestUsed = i, used
		}
	}
	if best >= 0 {
		return roster[best], nil
	}
	if fallback >= 0 {
		return roster[fallback], nil
	}
	return Slot{}, fmt.Errorf("no agent with available quota in the roster")
}

func autoReason(s Slot, q Quota, now int64) string {
	used, known, _ := shortQuota(q.ByAgent[s.Agent], now)
	if known {
		return fmt.Sprintf("%.0f%% short-term quota remaining", (1-used)*100)
	}
	return "roster-order fallback; short-term quota unknown"
}

func (a *App) quotaSnapshot() agent.Quota {
	a.mu.RLock()
	defer a.mu.RUnlock()
	q := a.quota
	q.ByAgent = maps.Clone(q.ByAgent)
	return q
}
