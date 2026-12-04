package history

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEventLedgerAndMetricsView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const day = 86_400_000
	events := []Event{
		{Time: day + 1, Project: "p", Kind: EventCommitLanded, Value: 12, Ref: "sha1", Chat: "a", Data: json.RawMessage(`{"adds":10,"dels":2}`)},
		{Time: day + 2, Project: "p", Kind: EventCommitLanded, Value: 3, Ref: "sha2", Chat: "a"},
		// The same commit landing twice, as a retried merge would record, counts once.
		{Time: day + 3, Project: "p", Kind: EventCommitLanded, Value: 3, Ref: "sha2", Chat: "a"},
		{Time: day + 4, Project: "p", Kind: EventMerge, Value: 1, Ref: "sha2", Data: json.RawMessage(`{"tree":"t1"}`)},
		{Time: day + 5, Project: "p", Kind: EventCheckMerge, Value: 0, Ref: "sha0"},
		{Time: day + 6, Project: "p", Kind: EventCheckMerge, Value: 1, Ref: "sha2"},
		// Events without a ref are never deduplicated.
		{Time: 2*day + 1, Project: "q", Kind: EventCheckTurn, Value: 1},
		{Time: 2*day + 2, Project: "q", Kind: EventCheckTurn, Value: 1},
	}
	for _, e := range events {
		if err := s.RecordEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordEvent(Event{Time: 1, Kind: "x"}); err == nil {
		t.Fatal("an event needs a project")
	}
	// Usage and corrections join the view from their own tables.
	chat := json.RawMessage(`{"id":"a","title":"Chat","project":"p","status":"merged","updated":10}`)
	if err := s.Save("a", Record{Chat: chat, Usage: []json.RawMessage{json.RawMessage(`{"time":` + itoa(day+7) + `,"billing":"api","cost":1,"input":100,"output":20,"cache_write":5,"cache_read":900}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCall(Call{ID: "call", Chat: "a", Tool: "Bash", Title: "rm", Held: day + 8}); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideCall("call", "deny", "human", day+8); err != nil {
		t.Fatal(err)
	}

	got, err := s.Series("p", nil, day, 2*day)
	if err != nil {
		t.Fatal(err)
	}
	want := []SeriesDay{
		{Date: "1970-01-02", Kind: EventCheckMerge, Count: 2, Sum: 1},
		{Date: "1970-01-02", Kind: EventCommitLanded, Count: 2, Sum: 15},
		{Date: "1970-01-02", Kind: "friction.denied", Count: 1, Sum: 1},
		{Date: "1970-01-02", Kind: EventMerge, Count: 1, Sum: 1},
		{Date: "1970-01-02", Kind: EventTokens, Count: 1, Sum: 125},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("series:\n%+v\nwant\n%+v", got, want)
	}
	// Kind filters take exact kinds and families; an empty project spans all.
	got, err = s.Series("", []string{EventFriction, EventCheckTurn}, 0, 3*day)
	if err != nil {
		t.Fatal(err)
	}
	want = []SeriesDay{
		{Date: "1970-01-02", Kind: "friction.denied", Count: 1, Sum: 1},
		{Date: "1970-01-03", Kind: EventCheckTurn, Count: 2, Sum: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filtered series:\n%+v", got)
	}
	if got, err = s.Series("p", []string{EventCommitLanded}, day+2, day+3); err != nil || !reflect.DeepEqual(got, []SeriesDay{{Date: "1970-01-02", Kind: EventCommitLanded, Count: 1, Sum: 3}}) {
		t.Fatalf("window: %+v %v", got, err)
	}
	// The ledger survives reopening at the current schema version.
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err = s.Series("q", nil, 0, 3*day); err != nil || len(got) != 1 || got[0].Count != 2 {
		t.Fatalf("after reopen: %+v %v", got, err)
	}
}
