package history

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestToolCallLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCall(Call{ID: "x", Chat: "a", Tool: "host_run", Title: "run", Args: `{"command":"ls"}`, Held: 1}); err != nil {
		t.Fatal(err)
	}
	if err = s.DecideCall("x", "allow", "human", 2); err != nil {
		t.Fatal(err)
	}
	if err = s.StartCall("x", 2); err != nil {
		t.Fatal(err)
	}
	if err = s.StartCall("x", 2); err == nil {
		t.Fatal("an approved call cannot start twice")
	}
	if err = s.FinishCall("x", 3, "Exit code 0.", ""); err != nil {
		t.Fatal(err)
	}
	// Simulate a pre-review ledger with a finished call.
	if _, err := s.db.Exec("DROP TABLE tool_call_reviews; PRAGMA user_version=6"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// The log survives reopening at the current schema.
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := s.LoadCall("x")
	want := Call{ID: "x", Chat: "a", Tool: "host_run", Title: "run", Args: `{"command":"ls"}`, Held: 1, Decision: "allow", Source: "human", Decided: 2, Started: 2, Finished: 3, Result: "Exit code 0."}
	if err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v %v", c, err)
	}
	if _, err = s.LoadCall("missing"); err == nil {
		t.Fatal("an unknown call isn't found")
	}
}

func TestCallReviewsKeepEveryStage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCall(Call{ID: "x", Chat: "a", Tool: "Bash", Held: 1}); err != nil {
		t.Fatal(err)
	}
	// A schema 7 ledger held one review per call.
	if _, err = s.db.Exec(`DROP TABLE tool_call_reviews;
CREATE TABLE tool_call_reviews (call_id TEXT PRIMARY KEY REFERENCES tool_calls(id) ON DELETE CASCADE,
 safety REAL, threshold REAL NOT NULL, outcome TEXT NOT NULL, reason TEXT NOT NULL);
INSERT INTO tool_call_reviews VALUES('x',0.6,0.9,'deferred','');
PRAGMA user_version=7`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	safety := 0.99
	if err = s.RecordCallReview("x", Review{Stage: "frontier", Position: 1, Safety: &safety, Threshold: 0.95, Outcome: "allow", Summary: "Lists files."}); err != nil {
		t.Fatal(err)
	}
	c, err := s.LoadCall("x")
	if err != nil || len(c.Reviews) != 2 {
		t.Fatalf("got %+v %v", c.Reviews, err)
	}
	first, second := c.Reviews[0], c.Reviews[1]
	if first.Stage != "decision" || *first.Safety != 0.6 || first.Outcome != "deferred" ||
		second.Stage != "frontier" || *second.Safety != 0.99 || second.Outcome != "allow" || second.Summary != "Lists files." {
		t.Fatalf("got %+v", c.Reviews)
	}
}

func TestCallReviewsGainSummary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCall(Call{ID: "x", Chat: "a", Tool: "Bash", Held: 1}); err != nil {
		t.Fatal(err)
	}
	// A schema 9 ledger had no summary column.
	if _, err = s.db.Exec("ALTER TABLE tool_call_reviews DROP COLUMN summary; PRAGMA user_version=9"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.RecordCallReview("x", Review{Stage: "second", Threshold: 0.9, Outcome: "deferred", Summary: "Deletes the build folder."}); err != nil {
		t.Fatal(err)
	}
	c, err := s.LoadCall("x")
	if err != nil || len(c.Reviews) != 1 || c.Reviews[0].Summary != "Deletes the build folder." {
		t.Fatalf("got %+v %v", c.Reviews, err)
	}
}
