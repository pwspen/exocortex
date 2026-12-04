package history

// The event ledger is the one shape every countable thing takes: a time, a
// project, a kind, a value and the thing that produced it. Merges, landed
// commits and check runs are written here as they happen. Token usage and the
// person's corrections already live in their own tables, so the metrics view
// presents them in the same shape rather than copying them. Series queries
// read the view, so a day bucket, a ratio or a cross-project rollup is one
// query with a kind filter.

import (
	"encoding/json"
	"errors"
	"strings"
)

// Event kinds. Keep this list short and name every kind here; a kind nobody
// charts is a row nobody reads.
const (
	// EventCommitLanded is one commit reaching the base through a merge. Value
	// is lines added plus deleted; ref is the SHA.
	EventCommitLanded = "commit.landed"
	// EventMerge is one merge landing on the base. Ref is the new base SHA; data
	// carries the tree hash, which the LOC cache is keyed by.
	EventMerge = "merge"
	// EventCheckMerge is a check run before a merge: value 1 passed, 0 failed.
	// Ref is the SHA checked.
	EventCheckMerge = "check.merge"
	// EventCheckTurn is a check run after an agent's turn, same values.
	EventCheckTurn = "check.turn"
	// Kinds the metrics view derives from other tables.
	EventTokens = "tokens"
	// Friction kinds are "friction." plus the correction: denied, dismissed, unmerged.
	EventFriction = "friction."
)

type Event struct {
	Time    int64           `json:"time"`
	Project string          `json:"project"`
	Kind    string          `json:"kind"`
	Value   float64         `json:"value"`
	Ref     string          `json:"ref,omitempty"`
	Chat    string          `json:"chat,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// RecordEvent appends to the ledger. An event with a ref is recorded once per
// kind and ref, so a retried merge or check doesn't count twice.
func (s *Store) RecordEvent(e Event) error {
	if e.Kind == "" || e.Project == "" {
		return errors.New("an event needs a kind and a project")
	}
	data := string(e.Data)
	if data == "" {
		data = "{}"
	}
	_, err := s.db.Exec(`INSERT INTO events(time,project,kind,value,ref,chat,data) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(kind,ref) WHERE ref<>'' DO NOTHING`, e.Time, e.Project, e.Kind, e.Value, e.Ref, e.Chat, data)
	return err
}

// SeriesDay is one kind's events on one UTC day.
type SeriesDay struct {
	Date  string  `json:"date"`
	Kind  string  `json:"kind"`
	Count int     `json:"count"`
	Sum   float64 `json:"sum"`
}

// Series counts and sums the metrics view per UTC day in [start, end). An
// empty project means every project; no kinds means every kind. A kind ending
// in "." matches its family, so "friction." is all corrections.
func (s *Store) Series(project string, kinds []string, start, end int64) ([]SeriesDay, error) {
	where := []string{"time>=?", "time<?"}
	args := []any{start, end}
	if project != "" {
		where = append(where, "project=?")
		args = append(args, project)
	}
	if len(kinds) > 0 {
		var ors []string
		for _, k := range kinds {
			if strings.HasSuffix(k, ".") {
				ors = append(ors, "kind LIKE ? ESCAPE '\\'")
				args = append(args, strings.ReplaceAll(k, "_", "\\_")+"%")
			} else {
				ors = append(ors, "kind=?")
				args = append(args, k)
			}
		}
		where = append(where, "("+strings.Join(ors, " OR ")+")")
	}
	rows, err := s.db.Query(`SELECT date(time/1000,'unixepoch'),kind,count(*),coalesce(sum(value),0)
 FROM metrics WHERE `+strings.Join(where, " AND ")+` GROUP BY 1,2 ORDER BY 1,2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := []SeriesDay{}
	for rows.Next() {
		var d SeriesDay
		if err := rows.Scan(&d.Date, &d.Kind, &d.Count, &d.Sum); err != nil {
			return nil, err
		}
		days = append(days, d)
	}
	return days, rows.Err()
}
