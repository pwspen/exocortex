package history

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestSQLUsageBoundariesAndScope(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Record{Chat: json.RawMessage(`{"id":"a","title":"Chat","project":"p","agent":"pi"}`), Usage: []json.RawMessage{
		json.RawMessage(`{"cost":0}`),
		json.RawMessage(`{"time":50,"billing":"api","cost":5}`),
		json.RawMessage(`{"time":100,"billing":"api","cost":2,"input":3}`),
		json.RawMessage(`{"time":101,"billing":"subscription","cost":8,"cost_unknown":true,"output":4,"cache_read":90,"cache_write":5}`),
		json.RawMessage(`{"time":102,"billing":"api","cost":0,"cost_unknown":true}`),
	}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendFlow("speech", json.RawMessage(`{"time":201,"billing":"api","cost":1,"input":7}`)); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendFlow("obsolete", json.RawMessage(`{"time":202,"billing":"api","cost":99}`)); err != nil {
		t.Fatal(err)
	}
	scope := UsageScope{Projects: []string{"p"}, Flows: []string{"speech"}}
	meter, err := s.UsageMeter(scope, 100, 1000)
	if err != nil || meter.Spent != 1 || meter.Unknown != 1 || meter.Resets != 1102 || len(meter.Agents) != 1 || meter.Agents[0].CacheWrite != 5 {
		t.Fatalf("meter %+v %v", meter, err)
	}
	groups, err := s.UsageReport(scope, 100, []int64{0, 100, 200})
	if err != nil {
		t.Fatal(err)
	}
	var total UsageTotals
	var buckets float64
	for _, g := range groups {
		switch g.Kind {
		case "total":
			total = g.UsageTotals
		case "bucket":
			buckets += g.Billed + g.Equivalent
		}
	}
	if total.Billed != 3 || total.Equivalent != 8 || total.Turns != 4 || total.Input != 10 || total.Output != 4 || total.CacheRead != 90 || total.UnknownBilled != 1 || total.UnknownEquivalent != 1 || buckets != 11 {
		t.Fatalf("total %+v buckets %v", total, buckets)
	}
	if first, e := s.FirstUsage(scope, 1000); e != nil || first != 0 {
		t.Fatalf("first %d %v", first, e)
	}
	removed, e := s.UsageMeter(UsageScope{Flows: []string{"speech"}}, 0, 1000)
	if e != nil || removed.Spent != 1 || len(removed.Agents) != 0 {
		t.Fatalf("removed projects counted: %+v %v", removed, e)
	}
}

func TestUsageUpgradePreservesAdapterAttribution(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := Record{Chat: json.RawMessage(`{"id":"a","project":"p","agent":"old"}`), Usage: []json.RawMessage{json.RawMessage(`{"time":1,"input":7,"cache_read":9}`)}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	// Recreate the previous schema's ledger and stale snapshot counters.
	if _, err = s.db.Exec("DROP VIEW usage_records; DROP INDEX flow_usage_time; DROP TABLE held_calls; DROP TABLE work_items; DROP TABLE work_imports; PRAGMA user_version=1;"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.Resolve("a")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Counts struct {
			Input int64 `json:"input"`
			Read  int64 `json:"cache_read"`
		} `json:"counts"`
	}
	if err = json.Unmarshal(b, &c); err != nil || c.Counts.Input != 7 || c.Counts.Read != 9 {
		t.Fatalf("counters %s %v", b, err)
	}
	r.Chat = json.RawMessage(`{"id":"a","project":"p","agent":"new"}`)
	r.Usage = nil
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	m, e := s.UsageMeter(UsageScope{Projects: []string{"p"}}, 0, 10)
	if e != nil || len(m.Agents) != 1 || m.Agents[0].Agent != "old" {
		t.Fatalf("attribution %+v %v", m, e)
	}
}

func TestUsageAppendRollsBackWithChat(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Record{Chat: json.RawMessage(`{"id":"a","project":"p"}`), Usage: []json.RawMessage{json.RawMessage(`{"time":1}`)}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	r.Usage = nil
	r.AppendUsage = []json.RawMessage{json.RawMessage(`{"time":2}`), json.RawMessage(`invalid`)}
	if s.Save("a", r) == nil {
		t.Fatal("invalid append accepted")
	}
	rows, e := s.Records("a", "usage", 0, -1)
	if e != nil || len(rows) != 1 {
		t.Fatalf("partial append %s %v", rows, e)
	}
	r.AppendUsage = r.AppendUsage[:1]
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	r.AppendUsage = nil
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	rows, e = s.Records("a", "usage", 0, -1)
	if e != nil || len(rows) != 2 {
		t.Fatalf("snapshot duplicated or lost usage: %s %v", rows, e)
	}
}
