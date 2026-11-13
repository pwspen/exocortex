package history

import (
	"path/filepath"
	"testing"
)

func TestHeldCallLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.HoldCall(Call{ID: "x", Chat: "a", Tool: "host_run", Title: "run", Args: `{"command":"ls"}`, Held: 1}); err != nil {
		t.Fatal(err)
	}
	if err = s.DecideCall("x", "approve", 2); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishCall("x", 3, "Exit code 0.", ""); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// The log survives reopening at the current schema.
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := s.LoadCall("x")
	want := Call{ID: "x", Chat: "a", Tool: "host_run", Title: "run", Args: `{"command":"ls"}`, Held: 1, Decision: "approve", Decided: 2, Finished: 3, Result: "Exit code 0."}
	if err != nil || c != want {
		t.Fatalf("got %+v %v", c, err)
	}
	if _, err = s.LoadCall("missing"); err == nil {
		t.Fatal("an unknown call isn't found")
	}
}

func TestCallsUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the previous schema.
	if _, err = s.db.Exec("DROP TABLE held_calls; DROP TABLE work_items; DROP TABLE work_imports; PRAGMA user_version=2;"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.HoldCall(Call{ID: "x", Chat: "a", Tool: "t", Title: "t", Args: "{}", Held: 1}); err != nil {
		t.Fatal(err)
	}
}
