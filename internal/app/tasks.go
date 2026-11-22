package app

// Work is proposed by agents and approved by people. Execution is always manual.
import (
	"encoding/json"
	"errors"
	"log"
	"strings"
)

type WorkItem struct {
	ID              string     `json:"id"`
	Project         string     `json:"project"`
	Title           string     `json:"title"`
	Abstract        string     `json:"abstract"`
	DiscussionChat  string     `json:"discussion_chat,omitempty"`
	SourceChat      string     `json:"source_chat"`
	Chat            string     `json:"chat,omitempty"`
	State           string     `json:"state"`
	Created         int64      `json:"created"`
	Updated         int64      `json:"updated"`
	Approval        *Approval  `json:"approval,omitempty"`
	ApprovalHistory []Approval `json:"approval_history,omitempty"`
	Images          []string   `json:"images,omitempty"`
	ImagesChat      string     `json:"images_chat,omitempty"`
	Note            string     `json:"note,omitempty"`
	// Display-only fields are derived from chats, never persisted.
	Status   string `json:"status,omitempty"`
	Remind   bool   `json:"remind,omitempty"`
	CanRetry bool   `json:"can_retry,omitempty"`
}

func (a *App) workItems() ([]WorkItem, error) {
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.WorkItems()
	if err != nil {
		return nil, err
	}
	return decodeRecords[WorkItem](rows)
}
func (a *App) saveWork(w WorkItem) error {
	w.Status, w.Remind, w.CanRetry = "", false, false
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return db.SaveWork(w.ID, data)
}

// completeWork marks an execution chat's work done once the chat merges it.
func (a *App) completeWork(id string) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		log.Printf("complete work %s: %v", id, err)
		return
	}
	for _, w := range items {
		if w.ID == id && w.State == "active" {
			w.State, w.Updated = "done", max(nowMs(), w.Updated+1)
			if err := a.saveWork(w); err != nil {
				log.Printf("complete work %s: %v", id, err)
			}
		}
	}
}

func (a *App) workChanged() { a.hub.send([]byte(`{"tasks":true}`)) }

func (a *App) taskView() (any, error) {
	items, err := a.workItems()
	if err != nil {
		return nil, err
	}
	for i := range items {
		w := &items[i]
		w.Status = w.State
		if w.Chat != "" && w.State != "dismissed" && w.State != "done" {
			c, ok := a.chat(w.Chat)
			switch {
			case !ok:
				w.Status = "needs_you"
				w.CanRetry = w.State == "active" && w.Approval != nil
				if w.CanRetry && w.Note == "" {
					w.Note = "Start interrupted before execution chat was saved. Retry preparation to reuse its reserved identity."
				}
			case w.Approval != nil && c.QueueTask != "" && c.QueueTask != w.ID:
				w.Status = "needs_you"
				w.Note = "The execution chat moved to another approved scope. Review this original work separately."
				w.Remind = true
			case c.Status == StatusMerged:
				w.Status = "done"
			case c.Status == StatusClosed:
				w.Status = "closed"
			case c.Status == StatusIdle && c.approved():
				w.Status = "needs_you"
			case c.Status == StatusIdle && c.Proposal == nil:
				w.Status = "review"
			default:
				w.Status = c.Status
			}
		}
		source, ok := a.chat(w.SourceChat)
		w.Remind = w.Remind || w.State == "pending" || (w.State == "queued" && (!ok || (source.Status != StatusWorking && source.Status != StatusBlocked)))
	}
	return struct {
		Items []WorkItem `json:"items"`
	}{items}, nil
}

// The source identity comes from the authenticated tool connection, not arguments.
func (a *App) proposeWork(chat, title, abstract string) (WorkItem, error) {
	c, ok := a.chat(chat)
	if !ok || !c.open() {
		return WorkItem{}, errors.New("queue requests need a live source chat")
	}
	clean := a.chatRedactor(chat).Clean
	title, abstract = strings.TrimSpace(clean(title)), strings.TrimSpace(clean(abstract))
	if title == "" || abstract == "" {
		return WorkItem{}, errors.New("give a title and a self-contained abstract")
	}
	if len(title) > 300 || len(abstract) > 30000 {
		return WorkItem{}, errors.New("title or abstract is too long")
	}
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		return WorkItem{}, err
	}
	// Retried identical tool calls should not create repeated approval requests.
	for _, w := range items {
		if w.SourceChat == chat && w.Title == title && w.Abstract == abstract && w.State != "dismissed" {
			return w, nil
		}
	}
	w := WorkItem{ID: newID(), Project: c.Project, Title: title, Abstract: abstract, SourceChat: chat, State: "pending", Created: nowMs(), Updated: nowMs()}
	if err := a.saveWork(w); err != nil {
		return WorkItem{}, err
	}
	a.workChanged()
	return w, nil
}

// approvePlan shares the exact scope record with work created through queue.
func (a *App) approvePlan(c Chat, abstract, planTitle string, images []string, later bool) (WorkItem, error) {
	clean := a.chatRedactor(c.ID).Clean
	abstract = clean(abstract)
	w := WorkItem{ID: newID(), Project: c.Project, Title: clean(planTitle), Abstract: abstract, SourceChat: c.ID, State: "queued", Created: nowMs(), Updated: nowMs(), ImagesChat: c.ID}
	w.Approval = approval("proposal", abstract)
	w.Images = append([]string(nil), images...)
	w.Approval.Images = append([]string(nil), images...)
	if !later {
		w.State, w.Chat = "active", c.ID
	}
	a.tasks.Lock()
	defer a.tasks.Unlock()
	if err := a.saveWork(w); err != nil {
		return WorkItem{}, err
	}
	a.workChanged()
	return w, nil
}

// taskEdit deliberately has no approval fields. Only human HTTP actions reach here.
type taskEdit struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Abstract string `json:"abstract"`
	// Updated rejects stale approvals and edits from another pane.
	Updated int64 `json:"updated"`
}

func (a *App) editTask(e taskEdit) (WorkItem, error) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		return WorkItem{}, err
	}
	for _, w := range items {
		if w.ID != e.ID {
			continue
		}
		if e.Updated != w.Updated {
			return w, errors.New("work item changed; refresh before deciding")
		}
		if e.Action == "start" || e.Action == "retry-start" {
			return a.startWork(w, e.Action == "retry-start")
		}
		if w.Chat != "" {
			return w, errors.New("work already has an execution chat; continue it there")
		}
		switch e.Action {
		case "approve":
			if w.State != "pending" {
				return w, errors.New("only pending work needs approval")
			}
			w.Approval, w.State = approval("queue", w.Abstract), "queued"
			w.Approval.Images = append([]string(nil), w.Images...)
		case "edit":
			clean := a.chatRedactor(w.SourceChat).Clean
			title, abstract := strings.TrimSpace(clean(e.Title)), strings.TrimSpace(clean(e.Abstract))
			if title == "" || abstract == "" || len(title) > 300 || len(abstract) > 30000 {
				return w, errors.New("give a title and a self-contained abstract within the size limits")
			}
			if title == w.Title && abstract == w.Abstract {
				return w, nil
			}
			if w.Approval != nil {
				old := *w.Approval
				old.Revoked = nowMs()
				w.ApprovalHistory = append(w.ApprovalHistory, old)
			}
			w.Title, w.Abstract, w.State, w.Approval = title, abstract, "pending", nil
		case "dismiss":
			w.State = "dismissed"
			if w.Approval != nil {
				old := *w.Approval
				old.Revoked = nowMs()
				w.Approval = &old
			}
		default:
			return w, errors.New("unknown work action")
		}
		w.Updated = max(nowMs(), w.Updated+1)
		if err := a.saveWork(w); err != nil {
			return w, err
		}
		a.workChanged()
		return w, nil
	}
	return WorkItem{}, errors.New("no such work item")
}
