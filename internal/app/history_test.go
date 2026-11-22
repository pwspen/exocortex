package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"exocortex/internal/history"
)

func historyApp(t *testing.T, p Project) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{projects: []Project{p}, chats: map[string]*Chat{}, msgs: map[string][]Msg{}}
	t.Cleanup(a.closeHistory)
	return a
}

func TestHistoryReadsBeforeAndAfterSchemaConsolidation(t *testing.T) {
	for _, version := range []int{0, 1, 2, 3, 4} {
		t.Run(fmt.Sprintf("schema_%d", version), func(t *testing.T) {
			a := historyApp(t, Project{Slug: "p"})
			c := Chat{ID: "c", Ref: newChatRef(), Project: "p", Title: "Repair plan", Status: StatusClosed, Agent: "pi"}
			msgs := []Msg{{Role: "user", Text: "Fix the merge", Time: 1}, {Role: "assistant", Text: "Checks have passed", Time: 2}}
			if err := a.storeChat(c, msgs, []Turn{{Time: 1, Input: 7}}); err != nil {
				t.Fatal(err)
			}
			a.closeHistory()

			if version > 0 {
				// Recreate the objects present in the old version while preserving history rows.
				db, err := sql.Open("sqlite", filepath.Join(exoHome(), "history", "history.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				schema := "CREATE TABLE flow_imports (flow TEXT PRIMARY KEY);"
				if version < 4 {
					schema += `DROP VIEW approvals; DROP TABLE work_items;
CREATE VIEW approvals AS SELECT id AS chat,-1 AS position,json_extract(data,'$.approval') AS data,1 AS current
FROM chats WHERE json_type(data,'$.approval')='object';`
				} else {
					schema += "CREATE TABLE work_imports (name TEXT PRIMARY KEY);"
				}
				if version < 3 {
					schema += "DROP TABLE tool_calls;"
				}
				if version < 2 {
					schema += "DROP VIEW usage_records; DROP INDEX flow_usage_time;"
				}
				if _, err := db.Exec(schema + fmt.Sprintf("PRAGMA user_version=%d;", version)); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.loadChats(); err != nil {
				t.Fatal(err)
			}
			db, err := a.historyDB()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.WorkItems(); err != nil {
				t.Fatal(err)
			}
			if err := db.RecordCall(history.Call{ID: "call", Chat: c.ID, Tool: "example"}); err != nil {
				t.Fatal(err)
			}
			usage, err := db.UsageMeter(history.UsageScope{Projects: []string{"p"}}, 0, 10)
			if err != nil || len(usage.Agents) != 1 || usage.Agents[0].Input != 7 {
				t.Fatalf("usage: %+v %v", usage, err)
			}
			page, err := a.readHistory(historyRequest{Ref: c.Ref})
			if err != nil || len(page.Messages) != 2 || page.Messages[0].Text != msgs[0].Text || page.Messages[1].Text != msgs[1].Text {
				t.Fatalf("read: %+v %v", page, err)
			}
			hits, err := a.searchHistory("passed", history.Filter{Project: "p"}, 10)
			if err != nil || len(hits) != 1 || hits[0].Ref != c.Ref {
				t.Fatalf("search: %+v %v", hits, err)
			}
			exported, err := a.exportHistory(c.Ref, "markdown")
			if err != nil || !strings.Contains(string(exported), msgs[0].Text) || !strings.Contains(string(exported), msgs[1].Text) {
				t.Fatalf("export: %s %v", exported, err)
			}
		})
	}
}

func TestHistoryClosesRetiredParkedChat(t *testing.T) {
	a := historyApp(t, Project{Slug: "p"})
	c := Chat{ID: "c", Ref: newChatRef(), Project: "p", Status: StatusIdle, Mode: ModeImplement,
		Task: true, QueueTask: "old", Approval: approval("proposal", "old scope")}
	record, err := historyRecord(c, []Msg{{Role: "user", Text: "Keep this transcript"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	record.Chat, err = json.Marshal(struct {
		Chat
		Deferred bool `json:"deferred"`
	}{c, true})
	if err != nil {
		t.Fatal(err)
	}
	db, err := a.historyDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Save(c.ID, record); err != nil {
		t.Fatal(err)
	}
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(c.ID, Reply{Text: "Continue"}); err == nil {
		t.Fatal("retired parked chat accepted a turn")
	}
	page, err := a.readHistory(historyRequest{Ref: c.Ref})
	if err != nil || page.Chat.Status != StatusClosed || !page.Chat.ideating() || page.Chat.approved() || page.Chat.Task || page.Chat.QueueTask != "" {
		t.Fatalf("retired scope still active: %+v %v", page.Chat, err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Text != "Keep this transcript" {
		t.Fatalf("parked chat lost its messages: %+v", page.Messages)
	}
}

func TestHistoryReadExportAndAgentParity(t *testing.T) {
	a := searchApp(t)
	a.projects = []Project{{Slug: "p", Repo: t.TempDir()}, {Slug: "q", Repo: t.TempDir()}}
	a.chats["w"] = &Chat{ID: "w", Project: "p", Status: StatusIdle, Worktree: "/wt"}
	saveSearchChats(t, a)
	page, e := a.readHistory(historyRequest{Ref: a.chats["a"].Ref, Limit: 1})
	if e != nil || len(page.Messages) != 1 || page.Next == nil {
		t.Fatalf("page %+v %v", page, e)
	}
	next, e := a.readHistory(historyRequest{Ref: "a", Offset: *page.Next, Limit: 1})
	if e != nil || len(next.Messages) != 1 || next.Messages[0].Time != 11 || next.Next != nil {
		t.Fatalf("next %+v %v", next, e)
	}
	if _, e = a.readChatCall("wrong", []byte(`{"dir":"/wt","ref":"a"}`)); e == nil {
		t.Fatal("wrong chat token accepted")
	}
	out, e := a.searchCall("w", []byte(`{"dir":"/wt","query":"merge","status":"merged"}`))
	if e != nil {
		t.Fatal(e)
	}
	var got []SearchHit
	if e = json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatal(e)
	}
	want, e := a.searchHistory("merge", history.Filter{Project: "p"}, 5)
	if e != nil || len(got) != len(want) || got[0].Chat != want[0].Chat {
		t.Fatalf("parity: %s %+v %v", out, want, e)
	}
	m := Msg{Role: "assistant", Text: "done ![secret](/api/chats/a/images/x.png)", Time: 99, Tools: []Tool{{Output: "private-tool"}}, Images: []string{"private-image"}}
	// Store an attachment through its real message type without exposing it in exports.
	if err := a.storeChat(*a.chats["a"], []Msg{m}, nil); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"markdown", "jsonl"} {
		b, e := a.exportHistory("a", format)
		if e != nil || strings.Contains(string(b), "private-tool") || strings.Contains(string(b), "private-image") || strings.Contains(string(b), "x.png") {
			t.Fatalf("export %s: %s %v", format, b, e)
		}
	}
}

func mustChatMessages(t *testing.T, a *App, id string) []Msg {
	t.Helper()
	msgs, err := a.chatMessages(id)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}

func TestToolReviewAudit(t *testing.T) {
	a := historyApp(t, Project{Slug: "p"})
	a.hub = &Hub{}
	a.chats["c"] = &Chat{ID: "c", Project: "p", Status: StatusWorking, Worktree: t.TempDir()}
	t.Setenv("REVIEW_SECRET", "private-value-for-test")
	db, err := a.historyDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ decision, source string }{{"allow", "human"}, {"deny", "human"}, {"expired", "lifecycle"}, {"", "native"}} {
		tool := Tool{ID: "cmd-" + tc.source + tc.decision, Name: "Bash", Arguments: `{"command":"echo private-value-for-test"}`, Start: 1}
		q := Ask{ID: "request", CallID: tool.ID, Tool: tool.Name, Kind: "shell", Args: json.RawMessage(tool.Arguments)}
		a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{tool}}})
		if tc.source != "native" {
			a.event("c", Event{Kind: "ask", Ask: &q})
			decision := tc.decision
			if decision == "expired" {
				decision = ""
			}
			a.event("c", Event{Kind: "ask_done", AskID: q.ID, Decision: decision})
		}
		if tc.decision == "allow" || tc.source == "native" {
			tool.Output, tool.End = "private-value-for-test", 2
			a.event("c", Event{Kind: "update", Msg: &Msg{Role: "assistant", Tools: []Tool{tool}}})
		}
		row, err := db.LoadCall(toolLogID("c", q))
		if err != nil || row.Decision != tc.decision || row.Source != tc.source || row.Finished == 0 || row.Boundary != "host" ||
			!strings.Contains(row.Args, "[REDACTED]") || strings.Contains(row.Result, "private-value-for-test") {
			t.Fatalf("audit row: %+v, %v", row, err)
		}
	}
}
