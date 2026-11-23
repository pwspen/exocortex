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
	days, err := s.ProjectUsageDays("p", 100, 102)
	if err != nil || len(days) != 1 || days[0] != (ProjectUsageDay{Date: "1970-01-01", Turns: 2, Input: 3, Output: 4, CacheRead: 90, CacheWrite: 5}) {
		t.Fatalf("project range: %+v %v", days, err)
	}
	days, err = s.ProjectUsageDays("other", 0, 203)
	if err != nil || len(days) != 0 {
		t.Fatalf("other project included usage: %+v %v", days, err)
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
