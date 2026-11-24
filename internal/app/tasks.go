package app

// Work is proposed by agents and approved by people. Dispatch consumes the same exact approval as a manual start.
import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// Origin says who filed the work.
const (
	OriginHuman = "human"
	OriginChat  = "chat"
	OriginSync  = "sync"
	OriginGuide = "guide"
)

// Each item sits in one lane, derived from its stored state and linked chats on
// every read, so a chat closing or merging moves its work without a write.
const (
	LaneDecide   = "decide"    // proposed; a person approves, edits or dismisses it
	LaneReady    = "ready"     // approved and waiting to be started
	LaneStarting = "starting"  // reserved and preparing its execution chat
	LaneInFlight = "in_flight" // its execution chat is open
	LaneStalled  = "stalled"   // its execution ended without merging this scope
	LaneStale    = "stale"     // never started, and its source chat ended long ago
	LaneClosed   = "closed"    // done or dismissed
)

// staleAfter is how long unstarted work from an ended chat stays in view.
const staleAfter = 14 * 24 * time.Hour

type WorkItem struct {
	GuideBatch      int64      `json:"guide_batch,omitempty"`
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
	Origin          string     `json:"origin,omitempty"`
	// Slot pins the roster slot the work starts on; empty uses the Worker role.
	// It isn't part of the approved scope, so changing it keeps approval.
	// Views of started work show their chat's slot instead.
	Slot string `json:"slot,omitempty"`
	// Display-only fields are derived from chats, never persisted.
	Lane     string `json:"lane,omitempty"`
	Status   string `json:"status,omitempty"`
	CanRetry bool   `json:"can_retry,omitempty"`
}

func (w WorkItem) approvedScope() bool {
	return w.Approval != nil && w.Approval.Scope == w.Abstract && w.Approval.Revoked == 0 && w.Approval.Completed == 0
}

// workOrigin fills in the origin of items saved before it was recorded.
func workOrigin(w WorkItem) string {
	first := w.Approval
	if len(w.ApprovalHistory) > 0 {
		first = &w.ApprovalHistory[0]
	}
	switch {
	case w.Origin != "":
		return w.Origin
	case strings.HasPrefix(w.ID, reconcilePrefix):
		return OriginSync
	case first != nil && first.Source == "proposal":
		return OriginHuman
	}
	return OriginChat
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
	w.Lane, w.Status, w.CanRetry = "", "", false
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
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		return nil, err
	}
	now := nowMs()
	for i := range items {
		a.classify(&items[i], now)
	}
	return struct {
		Items []WorkItem `json:"items"`
	}{items}, nil
}

// Decide and Ready both count toward the project target. Hold a.mu.
func (a *App) inBacklogLocked(w WorkItem, now int64) bool {
	if w.State != "pending" && w.State != "queued" {
		return false
	}
	source := a.chats[w.SourceChat]
	return now-w.Updated <= staleAfter.Milliseconds() || source != nil && source.open()
}

// classify fills the display fields with tasks held. Status refines the lane for its label.
func (a *App) classify(w *WorkItem, now int64) {
	w.Origin, w.Status, w.Lane = workOrigin(*w), w.State, LaneClosed
	switch w.State {
	case "done", "dismissed":
		return
	case "pending", "queued":
		w.Lane = LaneReady
		if w.State == "pending" {
			w.Lane = LaneDecide
		}
		a.mu.RLock()
		active := a.inBacklogLocked(*w, now)
		a.mu.RUnlock()
		if !active {
			w.Lane = LaneStale
		}
		return
	}
	if a.startingWork[w.ID] {
		w.Lane, w.Status = LaneStarting, "starting"
		return
	}
	c, ok := a.chat(w.Chat)
	if ok {
		// Started work runs on its chat's slot, which the pin no longer sets.
		w.Slot = c.Slot
	}
	switch {
	case !ok:
		w.Lane, w.Status = LaneStalled, "needs_you"
		w.CanRetry = w.Approval != nil
		if w.CanRetry && w.Note == "" {
			w.Note = "Start interrupted before execution chat was saved. Retry preparation to reuse its reserved identity."
		}
	case w.Approval != nil && c.QueueTask != "" && c.QueueTask != w.ID:
		w.Lane, w.Status = LaneStalled, "needs_you"
		w.Note = "The execution chat moved to another approved scope. Review this original work separately."
	case c.Status == StatusMerged:
		w.Status = "done"
	case !c.open():
		w.Lane, w.Status = LaneStalled, "closed"
	case c.Status == StatusIdle && c.approved():
		w.Lane, w.Status = LaneInFlight, "needs_you"
	case c.Status == StatusIdle && c.Proposal == nil:
		w.Lane, w.Status = LaneInFlight, "review"
	default:
		w.Lane, w.Status = LaneInFlight, c.Status
	}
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
	batchAt := int64(0)
	origin := OriginChat
	if c.Role == roleGuide {
		origin = OriginGuide
		if c.Scheduled {
			batchAt = c.GuideBatchAt
			p, _ := a.project(c.Project)
			count, queued := 0, 0
			a.mu.RLock()
			for _, w := range items {
				if w.Project == c.Project && a.inBacklogLocked(w, nowMs()) {
					queued++
				}
				if w.fromGuideBatch(c) {
					count++
				}
			}
			a.mu.RUnlock()
			// Older scheduled turns used a fixed batch of three.
			batch := c.GuideBatchSize
			if batch == 0 {
				batch = 3
			}
			if queued >= p.queueTarget() || count >= batch {
				return WorkItem{}, errors.New("the guide batch is full; wait for the person to review it")
			}
		}
	}
	w := WorkItem{GuideBatch: batchAt, ID: newID(), Project: c.Project, Title: title, Abstract: abstract, SourceChat: chat, State: "pending", Origin: origin, Created: nowMs(), Updated: nowMs()}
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
	w := WorkItem{ID: newID(), Project: c.Project, Title: clean(planTitle), Abstract: abstract, SourceChat: c.ID, State: "queued", Origin: OriginHuman, Created: nowMs(), Updated: nowMs(), ImagesChat: c.ID}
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
	dispatchSlot *Slot
	Action       string `json:"action"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Abstract     string `json:"abstract"`
	Slot         string `json:"slot"`
	// Note is the person's context typed with Approve or Start.
	Note string `json:"note"`
	// Updated rejects stale approvals and edits from another pane.
	Updated int64 `json:"updated"`
}

// noteByPerson labels notes from human HTTP actions. Another approver, such as
// the guide, passes its own label to addNote.
const noteByPerson = "the person"

// addNote appends a note to the abstract under who wrote it, so it joins the
// approved scope and reaches the execution chat with it.
func (a *App) addNote(w *WorkItem, note, by string) (bool, error) {
	note = strings.TrimSpace(a.chatRedactor(w.SourceChat).Clean(note))
	if note == "" {
		return false, nil
	}
	abstract := w.Abstract + "\n\nNote from " + by + " when approving:\n" + note
	if len(abstract) > 30000 {
		return false, errors.New("the note makes the abstract too long")
	}
	w.Abstract = abstract
	return true, nil
}

// approve queues pending work on its abstract plus the note, recording the
// approval's source and, for an approver other than the person, who it was.
// The caller holds tasks and saves w.
func (a *App) approve(w *WorkItem, note, label, source, by string) error {
	if w.State != "pending" {
		return errors.New("only pending work needs approval")
	}
	if _, err := a.addNote(w, note, label); err != nil {
		return err
	}
	w.Approval, w.State = approval(source, w.Abstract), "queued"
	w.Approval.By = by
	w.Approval.Images = append([]string(nil), w.Images...)
	return nil
}

// workForEdit reads the current version with tasks held.
func (a *App) workForEdit(id string, updated int64) (WorkItem, error) {
	items, err := a.workItems()
	if err != nil {
		return WorkItem{}, err
	}
	for _, w := range items {
		if w.ID != id {
			continue
		}
		if updated != w.Updated {
			return w, errors.New("work item changed; refresh before deciding")
		}
		return w, nil
	}
	return WorkItem{}, errors.New("no such work item")
}

func (a *App) editTask(e taskEdit) (WorkItem, error) {
	if e.Action == "start" || e.Action == "retry-start" {
		return a.startWork(e)
	}
	if e.Action == "slot" {
		return a.pinWork(e)
	}
	a.tasks.Lock()
	defer a.tasks.Unlock()
	w, err := a.workForEdit(e.ID, e.Updated)
	if err != nil {
		return w, err
	}
	// Only a stalled execution may be closed here; open ones continue in their chat.
	if view := w; w.Chat != "" {
		if a.classify(&view, nowMs()); view.Lane != LaneStalled || e.Action != "dismiss" {
			return w, errors.New("work already has an execution chat; continue it there")
		}
	}
	switch e.Action {
	case "approve":
		if err := a.approve(&w, e.Note, noteByPerson, "queue", ""); err != nil {
			return w, err
		}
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

// pinWork changes the model work runs on. Work without a chat keeps the pin
// for its start or retry. A started chat switches slot itself, so the pin
// isn't saved: the row shows the chat's slot.
func (a *App) pinWork(e taskEdit) (WorkItem, error) {
	a.mu.RLock()
	to, ok := namedSlot(a.cfg.Roster, e.Slot)
	a.mu.RUnlock()
	if e.Slot != "" && !ok {
		return WorkItem{}, fmt.Errorf("no roster slot named %q", e.Slot)
	}
	a.tasks.Lock()
	w, err := a.workForEdit(e.ID, e.Updated)
	view := w
	if err == nil {
		a.classify(&view, nowMs())
	}
	c, started := a.chat(w.Chat)
	switch {
	case err != nil:
	case view.Lane == LaneClosed || view.Lane == LaneStarting:
		err = errors.New("this work can't change its model now")
	case !started:
		w.Slot, w.Updated = e.Slot, max(nowMs(), w.Updated+1)
		if err = a.saveWork(w); err == nil {
			view.Slot, view.Updated = w.Slot, w.Updated
		}
	case w.Approval != nil && c.QueueTask != "" && c.QueueTask != w.ID:
		err = errors.New("its chat moved to other work; change the model there")
	case !ok:
		err = errors.New("pick a model for started work")
	}
	a.tasks.Unlock()
	if err == nil && started {
		if err = a.switchChat(c.ID, to); err == nil {
			view.Slot = to.Name
		}
	}
	if err == nil {
		a.workChanged()
	}
	return view, err
}
