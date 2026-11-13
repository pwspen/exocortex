package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicHistoryAndSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "history.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := Record{Chat: json.RawMessage(`{"id":"a","ref":"opaque","project":"p","status":"closed","agent":"pi","model":"m","updated":10,"approval":{"scope":"fix"}}`),
		Messages:  []json.RawMessage{json.RawMessage(`{"role":"user","text":"merge failure","time":5,"tools":[{"name":"shell"}]}`)},
		Usage:     []json.RawMessage{json.RawMessage(`{"model":"m","cost":0.5,"time":6}`)},
		Documents: []Document{{Time: 5, Role: "user", Text: "merge failure", Terms: "merge failure"}}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve("opaque"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter Filter
		want   int
	}{{Filter{Project: "p", Agent: "pi", Model: "m", After: 10, Before: 11}, 1}, {Filter{Project: "q"}, 0}, {Filter{After: 11}, 0}, {Filter{Before: 10}, 0}} {
		hits, e := s.Search(`"merge"`, tc.filter, 10)
		if e != nil || len(hits) != tc.want {
			t.Fatalf("search %+v: %+v %v", tc.filter, hits, e)
		}
	}
	for _, view := range []string{"tools", "approvals"} {
		var n int
		if err = s.db.QueryRow("SELECT count(*) FROM " + view).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s: %d %v", view, n, err)
		}
	}
	bad := r
	bad.Messages = []json.RawMessage{json.RawMessage(`invalid`)}
	if s.Save("a", bad) == nil {
		t.Fatal("invalid update accepted")
	}
	rows, err := s.Records("a", "messages", 0, 1)
	if err != nil || len(rows) != 1 || string(rows[0]) != string(r.Messages[0]) {
		t.Fatalf("rollback: %s %v", rows, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if hits, e := s.Search(`"fail"*`, Filter{}, 10); e != nil || len(hits) != 1 {
		t.Fatalf("restart: %+v %v", hits, e)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("permissions: %v %v", st, err)
	}
}

func TestFlowImportIsOnce(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := []json.RawMessage{json.RawMessage(`{"cost":1}`)}
	if err = s.ImportFlow("speech", old); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendFlow("speech", json.RawMessage(`{"cost":2}`)); err != nil {
		t.Fatal(err)
	}
	if err = s.ImportFlow("speech", old); err != nil {
		t.Fatal(err)
	}
	var n int
	err = s.db.QueryRow("SELECT count(*) FROM flow_usage WHERE flow=?", "speech").Scan(&n)
	if err != nil || n != 2 {
		t.Fatalf("flow rows %d %v", n, err)
	}
}

func TestMetadataSavePreservesBodyAndExplicitEmptyClearsIt(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Record{Chat: json.RawMessage(`{"id":"a","status":"closed","title":"before"}`), Messages: []json.RawMessage{json.RawMessage(`{"role":"user","text":"body"}`)}, Documents: []Document{{Text: "before", Terms: "before"}, {Role: "user", Text: "body", Terms: "body"}}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	r.Chat = json.RawMessage(`{"id":"a","status":"closed","title":"after"}`)
	r.Messages = nil
	r.Documents = []Document{{Text: "after", Terms: "after"}}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{"body": 1, "after": 1, "before": 0} {
		hits, e := s.Search(query, Filter{}, 10)
		if e != nil || len(hits) != want {
			t.Fatalf("%s: %+v %v", query, hits, e)
		}
	}
	r.Messages = []json.RawMessage{}
	if err = s.Save("a", r); err != nil {
		t.Fatal(err)
	}
	if n, e := s.MessageCount("a"); e != nil || n != 0 {
		t.Fatalf("empty snapshot did not clear rows: %d %v", n, e)
	}
	if hits, e := s.Search("body", Filter{}, 10); e != nil || len(hits) != 0 {
		t.Fatalf("empty snapshot retained body index %+v %v", hits, e)
	}
}
