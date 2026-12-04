package app

import (
	"errors"
	"maps"
	"net/url"
	"slices"
	"time"

	"exocortex/internal/history"
)

// UTC bounds are inclusive at start and exclusive at end. An omitted start
// includes the whole project, including usage recorded before the first commit.
type chartWindow struct {
	start, end time.Time
}

func parseChartWindow(query url.Values, now time.Time) (*chartWindow, error) {
	if !query.Has("to") && !query.Has("from") {
		return nil, nil
	}
	to, err := time.Parse(time.DateOnly, query.Get("to"))
	if err != nil || to.After(now.UTC()) {
		return nil, errors.New("invalid history end date")
	}
	var from time.Time
	if raw := query.Get("from"); raw != "" {
		from, err = time.Parse(time.DateOnly, raw)
		if err != nil || from.After(to) {
			return nil, errors.New("invalid history start date")
		}
	}
	return &chartWindow{from, to.AddDate(0, 0, 1)}, nil
}

func (a *App) projectUsageDays(slug string, window chartWindow) ([]history.ProjectUsageDay, error) {
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	return db.ProjectUsageDays(slug, window.start.UnixMilli(), window.end.UnixMilli())
}

// frictionEventLimit caps the corrections listed under the friction chart;
// the day counts stay complete.
const frictionEventLimit = 200

type projectFriction struct {
	Days   []history.FrictionDay   `json:"days"`
	Events []history.FrictionEvent `json:"events"`
}

func (a *App) projectFriction(slug string, window chartWindow) (projectFriction, error) {
	db, err := a.historyDB()
	if err != nil {
		return projectFriction{}, err
	}
	start, end := window.start.UnixMilli(), window.end.UnixMilli()
	days, err := db.ProjectFrictionDays(slug, start, end)
	if err != nil {
		return projectFriction{}, err
	}
	events, err := db.ProjectFrictionEvents(slug, start, end, frictionEventLimit)
	return projectFriction{days, events}, err
}

// Count activity before sampling and include the opening tree even on quiet days.
func (window chartWindow) sample(all []locCommit, h *locHistory) []locCommit {
	start, end := window.start.UnixMilli(), window.end.UnixMilli()
	h.start = window.end.AddDate(0, 0, -1).UnixMilli()
	var before locCommit
	var inside []locCommit
	counts := map[string]int{}
	h.activity = []commitDay{}
	for _, c := range all {
		switch {
		case c.time < start:
			before = c
		case c.time < end:
			inside = append(inside, c)
			day := time.UnixMilli(c.time).UTC().Format(time.DateOnly)
			counts[day]++
			h.start = min(h.start, c.time)
		}
	}
	if !window.start.IsZero() {
		h.start = start
	}
	for _, date := range slices.Sorted(maps.Keys(counts)) {
		h.activity = append(h.activity, commitDay{date, counts[date]})
	}
	cs := sampleCommits(inside, locMaxPoints)
	if before.sha != "" {
		// Keep the original SHA and timestamp for inspection.
		cs = append([]locCommit{before}, cs...)
	} else {
		h.points = append(h.points, LOCPoint{Time: h.start})
	}
	return cs
}
