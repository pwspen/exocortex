package app

// Writing to the event ledger (see internal/history/events.go) and reading
// series from it. Writes never block a merge or a turn: a failed write is
// logged and the operation goes on.

import (
	"encoding/json"
	"log"
	"net/url"
	"strings"
	"time"

	"exocortex/internal/history"
)

func (a *App) logEvent(e history.Event) {
	if e.Time == 0 {
		e.Time = nowMs()
	}
	db, err := a.historyDB()
	if err == nil {
		err = db.RecordEvent(e)
	}
	if err != nil {
		log.Printf("log event %s %s: %v", e.Kind, e.Ref, err)
	}
}

// logLanded records a merge: each commit that reached the base, valued by its
// lines changed, and the merge itself with the tree the LOC cache is keyed by.
func (a *App) logLanded(p Project, chat, base string, commits []Commit) {
	now := nowMs()
	for _, c := range commits {
		data, _ := json.Marshal(map[string]int{"adds": c.Adds, "dels": c.Dels})
		a.logEvent(history.Event{Time: now, Project: p.Slug, Kind: history.EventCommitLanded,
			Value: float64(c.Adds + c.Dels), Ref: c.SHA, Chat: chat, Data: data})
	}
	tree, _ := gitLine(p.Repo, "rev-parse", base+"^{tree}")
	data, _ := json.Marshal(map[string]string{"tree": tree})
	a.logEvent(history.Event{Time: now, Project: p.Slug, Kind: history.EventMerge, Value: 1, Ref: base, Chat: chat, Data: data})
}

// logCheck records a check run as 1 for passed and 0 for failed, with how many
// steps failed. Ref dedupes runs of the same commit; empty means every run counts.
func (a *App) logCheck(p Project, kind, chat, ref string, r CheckResult) {
	failed := 0
	for _, s := range r.Steps {
		if !s.OK && !s.Skipped {
			failed++
		}
	}
	value := 0.0
	if r.OK {
		value = 1
	}
	data, _ := json.Marshal(map[string]int{"failed": failed})
	a.logEvent(history.Event{Project: p.Slug, Kind: kind, Value: value, Ref: ref, Chat: chat, Data: data})
}

// metricsSeries answers GET /api/metrics: day buckets of the metrics view for
// a project or all of them, optionally limited to kinds, within from and to.
func (a *App) metricsSeries(q url.Values, now time.Time) ([]history.SeriesDay, error) {
	window, err := parseChartWindow(q, now)
	if err != nil {
		return nil, err
	}
	if window == nil {
		window = &chartWindow{end: now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)}
	}
	var kinds []string
	for k := range strings.SplitSeq(q.Get("kinds"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			kinds = append(kinds, k)
		}
	}
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	return db.Series(q.Get("project"), kinds, window.start.UnixMilli(), window.end.UnixMilli())
}
