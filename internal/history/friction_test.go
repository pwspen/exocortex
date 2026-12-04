package history

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func TestProjectFriction(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const day = 86_400_000
	chats := []string{
		`{"id":"a","title":"Denied here","project":"p","status":"merged","updated":10}`,
		// Closed with one of two commits landed: friction on day 2.
		`{"id":"b","title":"Half landed","project":"p","status":"closed","updated":` + itoa(2*day+5) + `,"commits":[{"sha":"1"},{"sha":"2"}],"landed":1}`,
		// Closed with everything landed, and a closed chat with no commits: neither counts.
		`{"id":"c","title":"All landed","project":"p","status":"closed","updated":` + itoa(2*day+6) + `,"commits":[{"sha":"3"}],"landed":1}`,
		`{"id":"d","title":"Talk only","project":"p","status":"closed","updated":` + itoa(2*day+7) + `}`,
		`{"id":"e","title":"Elsewhere","project":"q","status":"closed","updated":` + itoa(2*day+8) + `,"commits":[{"sha":"4"}]}`,
	}
	for _, c := range chats {
		var id struct{ ID string }
		if err := json.Unmarshal([]byte(c), &id); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(id.ID, Record{Chat: json.RawMessage(c)}); err != nil {
			t.Fatal(err)
		}
	}
	calls := []struct {
		id, decision, source string
		at                   int64
	}{
		{"deny1", "deny", "human", day + 1},
		{"deny2", "deny", "human", day + 2},
		{"policy", "deny", "policy", day + 3},
		{"ok", "allow", "human", day + 4},
	}
	for _, c := range calls {
		if err := s.RecordCall(Call{ID: c.id, Chat: "a", Tool: "Bash", Title: "rm -rf build", Held: c.at}); err != nil {
			t.Fatal(err)
		}
		if err := s.DecideCall(c.id, c.decision, c.source, c.at); err != nil {
			t.Fatal(err)
		}
	}
	work := []string{
		`{"id":"w1","project":"p","source_chat":"a","title":"Rewrite everything","state":"dismissed","updated":` + itoa(day+9) + `}`,
		`{"id":"w2","project":"p","source_chat":"a","title":"Reconcile","state":"dismissed","origin":"sync","updated":` + itoa(day+9) + `}`,
		`{"id":"w3","project":"p","source_chat":"a","title":"Approved","state":"approved","updated":` + itoa(day+9) + `}`,
	}
	for _, w := range work {
		var id struct{ ID string }
		if err := json.Unmarshal([]byte(w), &id); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveWork(id.ID, json.RawMessage(w)); err != nil {
			t.Fatal(err)
		}
	}

	days, err := s.ProjectFrictionDays("p", 0, 3*day)
	if err != nil {
		t.Fatal(err)
	}
	want := []FrictionDay{
		{Date: "1970-01-02", Denied: 2, Dismissed: 1},
		{Date: "1970-01-03", Unmerged: 1},
	}
	if !reflect.DeepEqual(days, want) {
		t.Fatalf("days: %+v", days)
	}
	// The window is inclusive at the start and exclusive at the end.
	if days, err = s.ProjectFrictionDays("p", day+2, 2*day+5); err != nil || !reflect.DeepEqual(days, []FrictionDay{{Date: "1970-01-02", Denied: 1, Dismissed: 1}}) {
		t.Fatalf("window: %+v %v", days, err)
	}
	events, err := s.ProjectFrictionEvents("p", 0, 3*day, 2)
	if err != nil {
		t.Fatal(err)
	}
	wantEvents := []FrictionEvent{
		{Kind: "unmerged", Time: 2*day + 5, Chat: "b", Title: "Half landed", Detail: "1 commit not landed"},
		{Kind: "dismissed", Time: day + 9, Chat: "a", Title: "Denied here", Detail: "Rewrite everything"},
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("events: %+v", events)
	}
	if days, err = s.ProjectFrictionDays("q", 0, 3*day); err != nil || len(days) != 1 || days[0].Unmerged != 1 {
		t.Fatalf("other project: %+v %v", days, err)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
