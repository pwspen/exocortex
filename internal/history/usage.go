package history

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// UsageScope keeps removed projects and unknown flows out of application totals.
type UsageScope struct{ Projects, Flows []string }

type UsageTotals struct {
	Billed, Equivalent                      float64
	Input, Output, CacheRead, CacheWrite    int64
	Turns, UnknownBilled, UnknownEquivalent int
}

type UsageGroup struct {
	Kind, Key, Label string
	UsageTotals
}

type AgentUsage struct {
	Agent                                string
	Input, Output, CacheRead, CacheWrite int64
}

type BudgetUsage struct {
	Spent   float64
	Unknown int
	Resets  int64
	Agents  []AgentUsage
}

func (scope UsageScope) args() []any {
	p, _ := json.Marshal(scope.Projects)
	f, _ := json.Marshal(scope.Flows)
	return []any{string(p), string(f)}
}

const scopedUsage = `SELECT * FROM usage_records WHERE (project IN (SELECT value FROM json_each(?)) OR flow IN (SELECT value FROM json_each(?)))`

func (s *Store) FirstUsage(scope UsageScope, now int64) (int64, error) {
	args := scope.args()
	var first int64
	err := s.db.QueryRow("SELECT coalesce(min(time),?) FROM ("+scopedUsage+")", append([]any{now}, args...)...).Scan(&first)
	return min(first, now), err
}

const usageSums = `coalesce(sum(CASE WHEN billing='api' THEN cost ELSE 0 END),0),
 coalesce(sum(CASE WHEN billing<>'api' THEN cost ELSE 0 END),0),
 coalesce(sum(input),0),coalesce(sum(output),0),coalesce(sum(cache_read),0),coalesce(sum(cache_write),0),
 count(*),coalesce(sum(CASE WHEN billing='api' THEN unknown ELSE 0 END),0),
 coalesce(sum(CASE WHEN billing<>'api' THEN unknown ELSE 0 END),0)`

// UsageReport groups in SQL; only aggregate rows cross into Go. Bucket starts
// are supplied by the caller so local calendar days (including DST) stay exact.
func (s *Store) UsageReport(scope UsageScope, since int64, starts []int64) ([]UsageGroup, error) {
	args := scope.args()
	args = append(args, since)
	b, _ := json.Marshal(starts)
	args = append(args, string(b))
	query := `WITH records AS MATERIALIZED (` + scopedUsage + ` AND time>=?),
 buckets AS (SELECT cast(value AS INTEGER) AS start,lead(cast(value AS INTEGER)) OVER(ORDER BY key) AS end FROM json_each(?)) `
	parts := []string{"SELECT 'total','',''," + usageSums + " FROM records"}
	for _, g := range []struct{ kind, key, label, where string }{
		{"project", "project", "project", "flow=''"},
		{"model", "model", "model", "flow=''"},
		{"chat", "chat", "title", "flow=''"},
		{"flow", "flow||'/'||model", "flow", "flow<>''"},
	} {
		parts = append(parts, "SELECT '"+g.kind+"',"+g.key+","+g.label+","+usageSums+" FROM records WHERE "+g.where+" GROUP BY "+g.key)
	}
	parts = append(parts, "SELECT 'bucket',cast(b.start AS TEXT),'',"+usageSums+" FROM records r JOIN buckets b ON r.time>=b.start AND (b.end IS NULL OR r.time<b.end) GROUP BY b.start")
	rows, err := s.db.Query(query+strings.Join(parts, " UNION ALL "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageGroup{}
	for rows.Next() {
		var g UsageGroup
		if err = rows.Scan(&g.Kind, &g.Key, &g.Label, &g.Billed, &g.Equivalent, &g.Input, &g.Output, &g.CacheRead, &g.CacheWrite, &g.Turns, &g.UnknownBilled, &g.UnknownEquivalent); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) UsageMeter(scope UsageScope, since, window int64) (BudgetUsage, error) {
	args := scope.args()
	args = append(args, since, window)
	query := `WITH records AS MATERIALIZED (` + scopedUsage + ` AND time>?)
 SELECT 0,'',coalesce(sum(CASE WHEN billing='api' THEN cost ELSE 0 END),0),
 coalesce(sum(CASE WHEN billing='api' THEN unknown ELSE 0 END),0),
 coalesce(min(CASE WHEN billing='api' AND (cost>0 OR unknown) THEN time+? END),0),0,0,0,0 FROM records
 UNION ALL SELECT 1,agent,0,0,0,sum(input),sum(output),sum(cache_read),sum(cache_write) FROM records WHERE flow='' GROUP BY agent`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return BudgetUsage{}, err
	}
	defer rows.Close()
	var out BudgetUsage
	for rows.Next() {
		var kind int
		var a AgentUsage
		var spent float64
		var unknown int
		var resets int64
		if err = rows.Scan(&kind, &a.Agent, &spent, &unknown, &resets, &a.Input, &a.Output, &a.CacheRead, &a.CacheWrite); err != nil {
			return out, err
		}
		if kind == 0 {
			out.Spent, out.Unknown, out.Resets = spent, unknown, resets
		} else {
			out.Agents = append(out.Agents, a)
		}
	}
	return out, rows.Err()
}

// AppendUsage is part of the chat save transaction; positions are assigned by
// SQLite, so retries never replace previously committed usage.
func appendUsage(tx *sql.Tx, id string, records []json.RawMessage) error {
	for _, data := range records {
		if _, err := tx.Exec("INSERT INTO usage(chat,position,data) SELECT ?,coalesce(max(position)+1,0),? FROM usage WHERE chat=?", id, string(data), id); err != nil {
			return fmt.Errorf("append usage: %w", err)
		}
	}
	return nil
}

// ProjectUsageDay reports recorded chat turns and token categories on UTC days.
type ProjectUsageDay struct {
	Date       string `json:"date"`
	Turns      int    `json:"turns"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheWrite int64  `json:"cache_write"`
	CacheRead  int64  `json:"cache_read"`
}

func (s *Store) ProjectUsageDays(project string, start, end int64) ([]ProjectUsageDay, error) {
	rows, err := s.db.Query(`SELECT date(time/1000,'unixepoch'),count(*),sum(input),sum(output),sum(cache_write),sum(cache_read)
 FROM usage_records WHERE project=? AND flow='' AND time>=? AND time<? GROUP BY 1 ORDER BY 1`, project, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := []ProjectUsageDay{}
	for rows.Next() {
		var d ProjectUsageDay
		if err := rows.Scan(&d.Date, &d.Turns, &d.Input, &d.Output, &d.CacheWrite, &d.CacheRead); err != nil {
			return nil, err
		}
		days = append(days, d)
	}
	return days, rows.Err()
}

// RoleTokens returns measured subscription tokens using the same token
// definition as the usage report. Roles are fixed when chats are created.
func (s *Store) RoleTokens(project string, since int64) (map[string]map[string]int64, error) {
	rows, err := s.db.Query(`SELECT u.agent,coalesce(json_extract(c.data,'$.role'),''),sum(u.input+u.output+u.cache_write)
 FROM usage_records u JOIN chats c ON c.id=u.chat
 WHERE u.project=? AND u.time>=? AND u.billing='subscription'
 GROUP BY 1,2
 UNION ALL SELECT json_extract(data,'$.agent'),'',
 sum(coalesce(json_extract(data,'$.input'),0)+coalesce(json_extract(data,'$.output'),0)+coalesce(json_extract(data,'$.cache_write'),0))
 FROM flow_usage WHERE json_extract(data,'$.project')=? AND json_extract(data,'$.time')>=?
 AND json_extract(data,'$.billing')='subscription' AND json_extract(data,'$.agent') IS NOT NULL GROUP BY 1`, project, since, project, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int64{}
	for rows.Next() {
		var name, role string
		var tokens int64
		if err := rows.Scan(&name, &role, &tokens); err != nil {
			return nil, err
		}
		if out[name] == nil {
			out[name] = map[string]int64{}
		}
		out[name][role] += tokens
	}
	return out, rows.Err()
}
