package history

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestWorkUpgradeImportAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// A v3 store has chat approvals but no work tables or imports.
	if _, err := s.db.Exec(`DROP VIEW approvals; CREATE VIEW approvals AS SELECT id AS chat,-1 AS position,json_extract(data,'$.approval') AS data,1 AS current FROM chats WHERE json_type(data,'$.approval')='object'; DROP TABLE work_items; DROP TABLE work_imports; PRAGMA user_version=3;`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := json.RawMessage(`{"id":"x","project":"p","source_chat":"c","abstract":"approved","approval":{"scope":"approved"}}`)
	if err := s.ImportWork([]json.RawMessage{first, json.RawMessage(`{"id":"broken"`)}); err == nil {
		t.Fatal("broken import accepted")
	}
	rows, err := s.WorkItems()
	done, e := s.WorkImported()
	if err != nil || e != nil || len(rows) != 0 || done {
		t.Fatalf("partial import: %s %v %v", rows, err, e)
	}
	if err := s.ImportWork([]json.RawMessage{first}); err != nil {
		t.Fatal(err)
	}
	next := json.RawMessage(`{"id":"x","project":"p","source_chat":"c","abstract":"edited","approval_history":[{"scope":"approved","revoked":2}]}`)
	if err := s.SaveWork("x", next); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportWork([]json.RawMessage{first}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.WorkItems()
	done, e = s.WorkImported()
	if err != nil || e != nil || !done || len(rows) != 1 || string(rows[0]) != string(next) {
		t.Fatalf("import overwrote decision: %s %v", rows, err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM approvals WHERE chat='c'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("work approval history missing: %d %v", n, err)
	}
	if err := s.SaveWork("wrong-id", next); err == nil {
		t.Fatal("mismatched identity accepted")
	}
}
