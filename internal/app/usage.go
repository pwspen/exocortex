package app

// What chats cost. Each turn adds one Turn per model to private SQLite history,
// and every total is summed from those. Dollars mean two things, kept apart: an
// API login is billed, while a subscription's cost is only what the same work
// would have cost at API rates. Subscriptions are limited by quota instead.

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"exocortex/internal/history"
	"exocortex/internal/jsonfile"
)

// Counts is a running total of the four token kinds, for a chat or a row of
// the Usage page.
type Counts struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

func (c *Counts) add(t Turn) {
	c.Input += t.Input
	c.Output += t.Output
	c.CacheRead += t.CacheRead
	c.CacheWrite += t.CacheWrite
}

var periods = map[string]time.Duration{
	"hour":  time.Hour,
	"day":   24 * time.Hour,
	"week":  7 * 24 * time.Hour,
	"month": 30 * 24 * time.Hour,
}

func quotaPath() string { return filepath.Join(exoHome(), "quota.json") }

// setQuota records a reading, and marks the chat that hit the limit so the
// queue can say why it stopped.
func (a *App) setQuota(id string, q Quota) {
	a.mu.Lock()

	name := "claude"
	project := ""
	if c := a.chats[id]; c != nil {
		project = c.Project
		if c.Agent != "" {
			name = c.Agent
		}
		if q.Status == "rejected" || q.Status == "subscription_required" {
			c.Limited = true
		}
	}
	a.saveQuotaLocked(name, project, q)
	a.mu.Unlock()
	a.publish(id)
}

func (a *App) saveQuotaLocked(name, project string, q Quota) {
	if a.quota.ByAgent == nil {
		a.quota.ByAgent = map[string]Quota{}
	}
	a.recordQuotaLocked(project, name, q, time.Now())
	if len(q.Windows) == 0 {
		q.Windows = a.quota.ByAgent[name].Windows
	}
	a.quota.ByAgent[name] = q
	// Snapshot under the lock so concurrent readings cannot race JSON encoding.
	err := jsonfile.Write(quotaPath(), quotaState{a.quota, a.pacing})
	if err != nil {
		log.Print(err)
	}
}

// Meter supplies the sidebar usage bars.
type Meter struct {
	// Resets is when the next counted API charge leaves the rolling budget window.
	Resets      int64         `json:"resets,omitempty"`
	UnknownCost int           `json:"unknown_cost"`
	Spent       float64       `json:"spent"`
	Limit       float64       `json:"limit"`
	Period      string        `json:"period"`
	Quota       []QuotaWindow `json:"quota"`
	// Tokens sums each agent's token counts over the period, whatever the billing.
	Tokens map[string]Counts `json:"tokens"`
}

func (a *App) meter(now time.Time) Meter {
	a.mu.RLock()
	m := Meter{Limit: a.cfg.Budget.Limit, Period: a.cfg.Budget.Period, Quota: []QuotaWindow{}, Tokens: map[string]Counts{}}
	scope := a.usageScopeLocked()
	// A reading from before the reset says nothing about the new window.

	for _, name := range slices.Sorted(maps.Keys(a.quota.ByAgent)) {
		for _, w := range a.quota.ByAgent[name].Windows {
			if w.Resets > now.UnixMilli() {
				w.Agent = name
				m.Quota = append(m.Quota, w)
			}
		}
	}

	a.mu.RUnlock()
	db, err := a.historyDB()
	if err == nil {
		var totals history.BudgetUsage
		totals, err = db.UsageMeter(scope, now.Add(-periods[m.Period]).UnixMilli(), periods[m.Period].Milliseconds())
		if err == nil {
			m.Spent, m.UnknownCost, m.Resets = totals.Spent, totals.Unknown, totals.Resets
			for _, row := range totals.Agents {
				m.Tokens[row.Agent] = Counts{row.Input, row.Output, row.CacheRead, row.CacheWrite}
			}
		}
	}
	if err != nil {
		m.UnknownCost++
		log.Printf("usage meter: %v", err)
	}

	return m
}

// SetBudget saves the bar's scale and applies it at once.
func (a *App) SetBudget(b Budget) error {
	if err := saveBudget(b); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Budget = b
	a.mu.Unlock()
	return nil
}

// UsageRow totals one project, model, chat or stretch of time.
type UsageRow struct {
	Key string `json:"key"`
	// Label is empty for time buckets, whose Key is their start.
	Label string `json:"label,omitempty"`
	// Billed is real money. Equivalent is subscription use at API rates.
	Billed     float64 `json:"billed"`
	Equivalent float64 `json:"equivalent"`
	Tokens     int64   `json:"tokens"`
	Counts
	Turns             int `json:"turns"`
	UnknownBilled     int `json:"unknown_billed"`
	UnknownEquivalent int `json:"unknown_equivalent"`
}

type UsageReport struct {
	Period   string     `json:"period"`
	Total    UsageRow   `json:"total"`
	Buckets  []UsageRow `json:"buckets"`
	Projects []UsageRow `json:"projects"`
	Models   []UsageRow `json:"models"`
	Chats    []UsageRow `json:"chats"`
	// Flows are decisions and small tasks, by provider. See flows.go.
	Flows []UsageRow `json:"flows"`
}

// bucketStarts divides a period into bars. A rolling period starts partway
// through its first bucket, which is why a week has eight days.
func bucketStarts(since, now time.Time, period string) []time.Time {
	var out []time.Time
	if step := map[string]time.Duration{"hour": 5 * time.Minute, "day": time.Hour}[period]; step > 0 {
		for t := since.Truncate(step); !t.After(now); t = t.Add(step) {
			out = append(out, t)
		}
		return out
	}
	y, m, d := since.Date()
	for t := time.Date(y, m, d, 0, 0, 0, 0, since.Location()); !t.After(now); t = t.AddDate(0, 0, 1) {
		out = append(out, t)
	}
	return out
}

// usageScopeLocked snapshots the active project roster, not individual ledger rows.
func (a *App) usageScopeLocked() history.UsageScope {
	var scope history.UsageScope
	for _, p := range a.projects {
		scope.Projects = append(scope.Projects, p.Slug)
	}
	for _, f := range flows {
		scope.Flows = append(scope.Flows, f.ID)
	}
	return scope
}

func (a *App) usageReport(period string, now time.Time) (UsageReport, error) {
	window, ok := periods[period]
	if !ok && period != "all" {
		return UsageReport{}, fmt.Errorf("unknown period %q", period)
	}
	a.mu.RLock()
	scope := a.usageScopeLocked()
	names := map[string]string{}
	for _, p := range a.projects {
		names[p.Slug] = p.Name
	}
	top := cmp.Or(a.cfg.Limits.UsageTopChats, defaultConfig().Limits.UsageTopChats)
	a.mu.RUnlock()
	db, err := a.historyDB()
	if err != nil {
		return UsageReport{}, err
	}
	since := now.Add(-window)
	if !ok {
		first, e := db.FirstUsage(scope, now.UnixMilli())
		if e != nil {
			return UsageReport{}, e
		}
		since = time.UnixMilli(first).In(now.Location())
	}
	starts := bucketStarts(since, now, period)
	bounds := make([]int64, len(starts))
	r := UsageReport{Period: period, Buckets: make([]UsageRow, len(starts)), Projects: []UsageRow{}, Models: []UsageRow{}, Chats: []UsageRow{}, Flows: []UsageRow{}}
	bucketIndex := map[string]int{}
	for i, t := range starts {
		bounds[i] = t.UnixMilli()
		r.Buckets[i].Key = fmt.Sprint(bounds[i])
		bucketIndex[r.Buckets[i].Key] = i
	}
	groups, err := db.UsageReport(scope, since.UnixMilli(), bounds)
	if err != nil {
		return r, err
	}
	for _, g := range groups {
		row := UsageRow{Key: g.Key, Label: g.Label, Billed: g.Billed, Equivalent: g.Equivalent, Tokens: g.Input + g.Output + g.CacheWrite,
			Counts: Counts{g.Input, g.Output, g.CacheRead, g.CacheWrite}, Turns: g.Turns, UnknownBilled: g.UnknownBilled, UnknownEquivalent: g.UnknownEquivalent}
		switch g.Kind {
		case "total":
			r.Total = row
		case "bucket":
			if i, ok := bucketIndex[g.Key]; ok {
				r.Buckets[i] = row
			}
		case "project":
			row.Label = cmp.Or(names[g.Key], g.Key)
			r.Projects = append(r.Projects, row)
		case "model":
			r.Models = append(r.Models, row)
		case "chat":
			r.Chats = append(r.Chats, row)
		case "flow":
			for _, f := range flows {
				if f.ID == g.Label {
					row.Label = f.Title + ": " + strings.TrimPrefix(g.Key, f.ID+"/")
					break
				}
			}
			r.Flows = append(r.Flows, row)
		}
	}
	r.Projects, r.Models, r.Chats = ranked(r.Projects, 0), ranked(r.Models, 0), ranked(r.Chats, top)
	r.Flows = ranked(r.Flows, 0)
	return r, nil
}

// ranked sorts biggest first. Billed and equivalent dollars are added only to
// put rows in order; no total of the two is ever shown.
func ranked(out []UsageRow, limit int) []UsageRow {
	slices.SortFunc(out, func(x, y UsageRow) int {
		switch a, b := x.Billed+x.Equivalent, y.Billed+y.Equivalent; {
		case a != b && a > b:
			return -1
		case a != b:
			return 1
		case x.Tokens != y.Tokens:
			return int(y.Tokens - x.Tokens)
		}
		return strings.Compare(x.Key, y.Key)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func loadQuota() quotaState {
	var q quotaState
	if err := jsonfile.Read(quotaPath(), &q); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print(err)
	}
	return q
}
