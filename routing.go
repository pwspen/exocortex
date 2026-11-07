package main

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"exocortex/agent"
)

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
