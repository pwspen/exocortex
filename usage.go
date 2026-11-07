package main

// What chats cost. Each turn adds one Turn per model to the chat's usage.jsonl,
// and every total is summed from those. Dollars mean two things, kept apart: an
// API login is billed, while a subscription's cost is only what the same work
// would have cost at API rates. Subscriptions are limited by quota instead.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	BillingAPI          = "api"
	BillingSubscription = "subscription"
)

// Turn is one model's share of one agent turn.
type Turn struct {
	Time       int64   `json:"time,omitempty"`
	Model      string  `json:"model,omitempty"`
	Billing    string  `json:"billing,omitempty"`
	Cost       float64 `json:"cost"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
}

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

// tokens leaves out cache reads, which can outnumber everything else a hundred
// to one while costing a tenth as much.
func (t Turn) tokens() int64 { return t.Input + t.Output + t.CacheWrite }

// turnDelta is what happened between two readings of a cumulative counter.
func turnDelta(prev, now Turn) Turn {
	// A lower reading means the counter started over.
	if now.Cost < prev.Cost || now.Input < prev.Input || now.Output < prev.Output ||
		now.CacheRead < prev.CacheRead || now.CacheWrite < prev.CacheWrite {
		prev = Turn{}
	}
	return Turn{Cost: now.Cost - prev.Cost, Input: now.Input - prev.Input, Output: now.Output - prev.Output,
		CacheRead: now.CacheRead - prev.CacheRead, CacheWrite: now.CacheWrite - prev.CacheWrite}
}

// claudeTurns works out one turn from Claude Code's per-model counters.
func claudeTurns(prev, now map[string]Turn, billing string) []Turn {
	var out []Turn
	for _, model := range slices.Sorted(maps.Keys(now)) {
		d := turnDelta(prev[model], now[model])
		if d == (Turn{}) {
			continue
		}
		d.Model, d.Billing = model, billing
		out = append(out, d)
	}
	return out
}

// ocTurns sums OpenCode's per-message figures by model. A ChatGPT login would
// count as API here with a cost of 0, since OpenCode doesn't say which it is.
func ocTurns(turn []ocMessage) []Turn {
	var out []Turn
	for _, m := range turn {
		if m.Type != "assistant" {
			continue
		}
		model := strings.TrimPrefix(m.Model.Provider+"/"+m.Model.ID, "/")
		i := slices.IndexFunc(out, func(t Turn) bool { return t.Model == model })
		if i < 0 {
			out = append(out, Turn{Model: model, Billing: BillingAPI})
			i = len(out) - 1
		}
		t := &out[i]
		t.Cost += m.Cost
		t.Input += m.Tokens.Input
		t.Output += m.Tokens.Output + m.Tokens.Reasoning
		t.CacheRead += m.Tokens.Cache.Read
		t.CacheWrite += m.Tokens.Cache.Write
	}
	return out
}

func writeUsage(dir string, turns []Turn) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, t := range turns {
		if err := enc.Encode(t); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "usage.jsonl"), b.Bytes(), 0o644)
}

// appendUsage adds one turn to dir's usage.jsonl.
func appendUsage(dir string, t Turn) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "usage.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(t); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func readUsage(dir string) ([]Turn, error) {
	b, err := os.ReadFile(filepath.Join(dir, "usage.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []Turn
	for line := range bytes.Lines(b) {
		var t Turn
		if err := json.Unmarshal(line, &t); err != nil {
			return out, err
		}
		out = append(out, t)
	}
	return out, nil
}

// pastTurns gives a chat from before usage.jsonl existed one turn holding its
// whole cost, so it still shows up. That total can be too high, since resumes
// used to count the session's cost again.
func pastTurns(c *Chat) []Turn {
	if c.Cost <= 0 {
		return nil
	}
	if c.Billing == "" {
		c.Billing = BillingSubscription
		if c.Agent == "opencode" {
			c.Billing = BillingAPI
		}
	}
	return []Turn{{Time: c.Updated, Model: c.Model, Billing: c.Billing, Cost: c.Cost}}
}

var periods = map[string]time.Duration{
	"hour":  time.Hour,
	"day":   24 * time.Hour,
	"week":  7 * 24 * time.Hour,
	"month": 30 * 24 * time.Hour,
}

// QuotaWindow is how much of a subscription limit is used, from 0 to 1.
type QuotaWindow struct {
	Name   string  `json:"name"`
	Used   float64 `json:"used"`
	Resets int64   `json:"resets"`
}

// Quota is the latest reading. Claude Code reports it with each turn, so it only
// moves while Claude chats run.
type Quota struct {
	Status  string        `json:"status"`
	Windows []QuotaWindow `json:"windows"`
}

func quotaPath() string { return filepath.Join(exoHome(), "quota.json") }

// setQuota records a reading, and marks the chat that hit the limit so the
// queue can say why it stopped.
func (a *App) setQuota(id string, q Quota) {
	a.mu.Lock()
	if len(q.Windows) == 0 {
		q.Windows = a.quota.Windows
	}
	a.quota = q
	if c := a.chats[id]; c != nil && q.Status == "rejected" {
		c.Limited = true
	}
	a.mu.Unlock()
	if err := writeJSON(quotaPath(), q); err != nil {
		log.Print(err)
	}
	a.publish(id)
}

// Meter is what the bar at the top of the app shows.
type Meter struct {
	Spent  float64       `json:"spent"`
	Limit  float64       `json:"limit"`
	Period string        `json:"period"`
	Quota  []QuotaWindow `json:"quota"`
	// Tokens sums each agent's token counts over the period, whatever the billing.
	Tokens map[string]Counts `json:"tokens"`
}

func (a *App) meter(now time.Time) Meter {
	a.mu.RLock()
	defer a.mu.RUnlock()
	m := Meter{Limit: a.cfg.Budget.Limit, Period: a.cfg.Budget.Period, Quota: []QuotaWindow{}, Tokens: map[string]Counts{}}
	since := now.Add(-periods[m.Period]).UnixMilli()
	for id, turns := range a.turns {
		c := a.chats[id]
		for _, t := range turns {
			if t.Time < since {
				continue
			}
			if t.Billing == BillingAPI {
				m.Spent += t.Cost
			}
			if c == nil {
				continue
			}
			sum := m.Tokens[c.Agent]
			sum.add(t)
			m.Tokens[c.Agent] = sum
		}
	}
	// A reading from before the reset says nothing about the new window.
	for _, w := range a.quota.Windows {
		if w.Resets > now.UnixMilli() {
			m.Quota = append(m.Quota, w)
		}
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
	Turns int `json:"turns"`
}

func (r *UsageRow) add(t Turn) {
	if t.Billing == BillingAPI {
		r.Billed += t.Cost
	} else {
		r.Equivalent += t.Cost
	}
	r.Tokens += t.tokens()
	r.Counts.add(t)
	r.Turns++
}

type UsageReport struct {
	Period   string     `json:"period"`
	Total    UsageRow   `json:"total"`
	Buckets  []UsageRow `json:"buckets"`
	Projects []UsageRow `json:"projects"`
	Models   []UsageRow `json:"models"`
	Chats    []UsageRow `json:"chats"`
	// Flows are dictation, decisions and small tasks, by provider. See flows.go.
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

func (a *App) usageReport(period string, now time.Time) (UsageReport, error) {
	window, ok := periods[period]
	if !ok && period != "all" {
		return UsageReport{}, fmt.Errorf("unknown period %q", period)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	since := now.Add(-window)
	if !ok {
		since = now
		for _, turns := range a.turns {
			for _, t := range turns {
				if at := time.UnixMilli(t.Time); at.Before(since) {
					since = at
				}
			}
		}
	}
	starts := bucketStarts(since, now, period)
	r := UsageReport{Period: period, Buckets: make([]UsageRow, len(starts))}
	for i, t := range starts {
		r.Buckets[i].Key = fmt.Sprint(t.UnixMilli())
	}
	names := map[string]string{}
	for _, p := range a.projects {
		names[p.Slug] = p.Name
	}
	projects, models, chats := map[string]*UsageRow{}, map[string]*UsageRow{}, map[string]*UsageRow{}
	row := func(rows map[string]*UsageRow, key, label string) *UsageRow {
		if rows[key] == nil {
			rows[key] = &UsageRow{Key: key, Label: label}
		}
		return rows[key]
	}
	// counted adds a turn to the total and its bucket, reporting whether it's in the period.
	counted := func(t Turn) bool {
		at := time.UnixMilli(t.Time)
		if at.Before(since) {
			return false
		}
		r.Total.add(t)
		i, found := slices.BinarySearchFunc(starts, at, time.Time.Compare)
		if !found {
			i--
		}
		if i >= 0 {
			r.Buckets[i].add(t)
		}
		return true
	}
	for id, c := range a.chats {
		for _, t := range a.turns[id] {
			if !counted(t) {
				continue
			}
			project := names[c.Project]
			if project == "" {
				project = c.Project
			}
			row(projects, c.Project, project).add(t)
			row(models, t.Model, t.Model).add(t)
			row(chats, id, c.Title).add(t)
		}
	}
	flowRows := map[string]*UsageRow{}
	for _, f := range flows {
		for _, t := range a.turns[flowKey(f.ID)] {
			if counted(t) {
				row(flowRows, f.ID+"/"+t.Model, f.Title+": "+t.Model).add(t)
			}
		}
	}
	r.Projects, r.Models, r.Chats = ranked(projects, 0), ranked(models, 0), ranked(chats, cmp.Or(a.cfg.Limits.UsageTopChats, defaultConfig().Limits.UsageTopChats))
	r.Flows = ranked(flowRows, 0)
	return r, nil
}

// ranked sorts biggest first. Billed and equivalent dollars are added only to
// put rows in order; no total of the two is ever shown.
func ranked(rows map[string]*UsageRow, limit int) []UsageRow {
	out := make([]UsageRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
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

// claudeRateLimit is the rate_limit_info of a rate_limit_event.
type claudeRateLimit struct {
	Status         string `json:"status"`
	UnifiedWindows map[string]struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    int64   `json:"resetsAt"`
	} `json:"unifiedWindows"`
}

func (l claudeRateLimit) quota() Quota {
	q := Quota{Status: l.Status}
	for _, name := range slices.Sorted(maps.Keys(l.UnifiedWindows)) {
		w := l.UnifiedWindows[name]
		q.Windows = append(q.Windows, QuotaWindow{name, w.Utilization, w.ResetsAt * 1000})
	}
	return q
}

func loadQuota() Quota {
	var q Quota
	if err := readJSON(quotaPath(), &q); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print(err)
	}
	return q
}
