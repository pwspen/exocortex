package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"exocortex/internal/jsonfile"
)

// Read-only legacy shapes; scheduling and automatic suggestion extraction are gone.
type Followup struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Chat   string `json:"chat,omitempty"`
}
type QueueTask struct {
	ID           string   `json:"id"`
	Project      string   `json:"project"`
	Text         string   `json:"text"`
	State        string   `json:"state"`
	Chat         string   `json:"chat,omitempty"`
	ApprovalID   string   `json:"approval_id,omitempty"`
	Note         string   `json:"note,omitempty"`
	Dependencies []string `json:"dependencies"`
}

func taskPath() string { return filepath.Join(exoHome(), "tasks.json") }

func (a *App) loadTasks() error {
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	imported, err := db.WorkImported()
	if err != nil {
		return err
	}
	if !imported {
		var old struct {
			Items []QueueTask `json:"items"`
		}
		if err := jsonfile.Read(taskPath(), &old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		rows := []json.RawMessage{}
		for _, t := range old.Items {
			c, ok := a.chat(t.Chat)
			w := WorkItem{ID: t.ID, Project: t.Project, Title: title(t.Text), Abstract: t.Text, SourceChat: t.Chat, State: "pending", Created: nowMs(), Updated: nowMs(), Note: t.Note}
			if ok {
				w.Created, w.Updated = c.Created, max(c.Updated, int64(1))
				if c.Approval != nil && c.Approval.ID == t.ApprovalID {
					w.Approval, w.Abstract, w.ImagesChat = c.Approval, c.Approval.Scope, c.ID
					w.Images = append([]string(nil), c.Approval.Images...)
					if c.approved() {
						w.State = "queued"
					}
				}
				if !c.Deferred {
					w.Chat, w.State = c.ID, "active"
				}
			} else if t.Chat != "" && t.State != "ready" && t.State != "inbox" && t.State != "paused" {
				w.Chat, w.State, w.Note = t.Chat, "active", "Execution chat is missing. Inspect the original task before continuing."
			}
			if t.State == "done" {
				w.State = "done"
			}
			if t.State == "cancelled" {
				w.State = "dismissed"
			}
			if len(t.Dependencies) > 0 {
				w.Note += " Previous dependencies (now checked manually): " + strings.Join(t.Dependencies, ", ")
			}
			clean := a.chatRedactor(t.Chat)
			w.Title, w.Abstract, w.Note = clean(w.Title), clean(w.Abstract), clean(w.Note)
			data, err := json.Marshal(w)
			if err != nil {
				return err
			}
			rows = append(rows, data)
		}
		a.mu.RLock()
		chats := make([]Chat, 0, len(a.chats))
		for _, c := range a.chats {
			chats = append(chats, *c)
		}
		a.mu.RUnlock()
		for _, c := range chats {
			for _, f := range c.Followups {
				clean := a.chatRedactor(c.ID)
				w := WorkItem{ID: "followup-" + c.ID + "-" + f.ID, Project: c.Project, Title: clean(f.Title), Abstract: clean(f.Detail), SourceChat: c.ID, DiscussionChat: f.Chat, State: "pending", Created: c.Updated, Updated: max(c.Updated, int64(1))}
				data, err := json.Marshal(w)
				if err != nil {
					return err
				}
				rows = append(rows, data)
			}
		}
		if err := db.ImportWork(rows); err != nil {
			return err
		}
	}
	// Recover a crash between importing work and releasing the parked source chat.
	a.mu.Lock()
	var released []string
	for _, c := range a.chats {
		if !c.Deferred {
			continue
		}
		c.Deferred, c.QueueTask, c.Mode, c.Task = false, "", "", false
		if c.approved() {
			old := *c.Approval
			old.Revoked = nowMs()
			c.Approval = &old
		}
		released = append(released, c.ID)
	}
	a.mu.Unlock()
	for _, id := range released {
		if !a.persist(id, "migrated queued work") {
			return errors.New("could not save released source chat")
		}
	}
	return nil
}
