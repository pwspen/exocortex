package history

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestWorkAndApprovalsSurviveReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	work := json.RawMessage(`{"id":"x","project":"p","source_chat":"c","abstract":"edited","approval":{"scope":"edited"},"approval_history":[{"scope":"approved","revoked":2}]}`)
	if err := s.SaveWork("wrong-id", work); err == nil {
		t.Fatal("mismatched identity accepted")
	}
	if err := s.SaveWork("x", work); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TABLE work_imports (name TEXT PRIMARY KEY); PRAGMA user_version=4;"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.WorkItems()
	if err != nil || len(rows) != 1 || string(rows[0]) != string(work) {
		t.Fatalf("saved work: %s %v", rows, err)
	}
	var count, current int
	if err := s.db.QueryRow("SELECT count(*), sum(current) FROM approvals WHERE chat='c'").Scan(&count, &current); err != nil || count != 2 || current != 1 {
		t.Fatalf("saved approvals: %d total, %d current, %v", count, current, err)
	}
	var markers int
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('flow_imports','work_imports')").Scan(&markers); err != nil || markers != 0 {
		t.Fatalf("obsolete import markers: %d %v", markers, err)
	}
}
