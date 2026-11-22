package history

import (
	"path/filepath"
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
	if err != nil || c != want {
		t.Fatalf("got %+v %v", c, err)
	}
	if _, err = s.LoadCall("missing"); err == nil {
		t.Fatal("an unknown call isn't found")
	}
}
