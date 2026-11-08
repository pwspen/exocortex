package app

// Only people create and ready tasks. The scheduler contains no model calls.
import (
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

type QueueTask struct {
	ApprovalID   string   `json:"approval_id,omitempty"`
	ID           string   `json:"id"`
	Project      string   `json:"project"`
	Text         string   `json:"text"`
	State        string   `json:"state"`
	AutoMerge    bool     `json:"auto_merge"`
	Dependencies []string `json:"dependencies"`
	Chat         string   `json:"chat,omitempty"`
	Note         string   `json:"note,omitempty"`
	Retries      int      `json:"retries"`
	RetryAt      int64    `json:"retry_at,omitempty"`
}
type taskQueue struct {
	mu     sync.Mutex
	Items  []QueueTask `json:"items"`
	Paused bool        `json:"paused"`
	Clock  queueClock  `json:"-"`
}

// Integrate agent-seconds only when enough work and quota exist. Credit is
// capped on the positive side so idle time cannot turn into a later burst.
// Negative debt remains repayable after long tasks. Tasks are never preempted.
type queueClock struct {
	Last                           int64
	Credit, Eligible, AgentSeconds float64
}

func (c *queueClock) step(now int64, target float64, running int, eligible bool) int {
	dt := float64(now-c.Last) / 1000
	if c.Last == 0 || dt < 0 {
		dt = 0
	}
	dt = math.Min(dt, 5)
	c.Last = now
	if eligible {
		c.Eligible += dt
		c.AgentSeconds += dt * float64(running)
		c.Credit = math.Min(300, c.Credit+(target-float64(running))*dt)
	}
	n := int(math.Floor(target))
	if target > float64(n) && c.Credit > 0 {
		n++
	}
	return n
}
func taskPath() string { return filepath.Join(exoHome(), "tasks.json") }
func (q *taskQueue) save() error {
	return jsonfile.Write(taskPath(), struct {
		Items  []QueueTask `json:"items"`
		Paused bool        `json:"paused"`
	}{q.Items, q.Paused})
}
func (a *App) taskView() any {
	q := &a.tasks
	q.mu.Lock()
	defer q.mu.Unlock()
	avg := 0.0
	if q.Clock.Eligible > 0 {
		avg = q.Clock.AgentSeconds / q.Clock.Eligible
	}
	a.mu.RLock()
	target := a.cfg.ParallelAgents
	a.mu.RUnlock()
	return struct {
		Items   []QueueTask `json:"items"`
		Paused  bool        `json:"paused"`
		Target  float64     `json:"target"`
		Average float64     `json:"average"`
	}{slices.Clone(q.Items), q.Paused, target, avg}
}

type taskEdit struct {
	Action       string   `json:"action"`
	ID           string   `json:"id"`
	Project      string   `json:"project"`
	Text         string   `json:"text"`
	AutoMerge    bool     `json:"auto_merge"`
	Dependencies []string `json:"dependencies"`
	Before       string   `json:"before"`
}

func (a *App) editTask(e taskEdit) error {
	q := &a.tasks
	q.mu.Lock()
	defer q.mu.Unlock()
	old, paused := slices.Clone(q.Items), q.Paused
	idx := slices.IndexFunc(q.Items, func(t QueueTask) bool { return t.ID == e.ID })
	switch e.Action {
	case "pause-scheduler":
		q.Paused = true
	case "resume-scheduler":
		q.Paused = false
	case "add":
		if _, ok := a.project(e.Project); !ok {
			return errors.New("choose a project")
		}
		if strings.TrimSpace(e.Text) == "" {
			return errors.New("write a task")
		}
		q.Items = append(q.Items, QueueTask{ID: newID(), Project: e.Project, Text: strings.TrimSpace(e.Text), State: "inbox", AutoMerge: e.AutoMerge, Dependencies: []string{}})
	default:
		if idx < 0 {
			return errors.New("no such task")
		}
		t := &q.Items[idx]
		switch e.Action {
		case "ready":
			return errors.New("approve a plan in its chat before scheduling work")
		case "edit":
			if t.Chat != "" {
				return errors.New("task already dispatched")
			}
			if strings.TrimSpace(e.Text) == "" {
				return errors.New("write a task")
			}
			if _, ok := a.project(e.Project); !ok {
				return errors.New("choose a project")
			}
			for _, id := range e.Dependencies {
				if id == t.ID || !slices.ContainsFunc(q.Items, func(d QueueTask) bool { return d.ID == id }) {
					return errors.New("invalid dependency")
				}
			}
			candidate := slices.Clone(q.Items)
			candidate[idx].Dependencies = slices.Clone(e.Dependencies)
			if taskCycle(candidate, t.ID, map[string]bool{}) {
				return errors.New("dependencies form a cycle")
			}
			t.Project, t.Text, t.AutoMerge, t.Dependencies = e.Project, strings.TrimSpace(e.Text), e.AutoMerge, slices.Clone(e.Dependencies)
			t.State = "inbox"
		case "pause", "cancel":
			if t.State == "done" {
				return errors.New("task is done")
			}
			if t.Chat != "" {
				c, _ := a.chat(t.Chat)
				if c.Status == StatusWorking || c.Status == StatusBlocked {
					return errors.New("stop the chat before pausing or cancelling")
				}
			}
			t.State = "paused"
			if e.Action == "cancel" {
				t.State = "cancelled"
			}
		case "resume":
			if t.State != "paused" || t.Chat == "" {
				return errors.New("task is not paused")
			}
			c, _ := a.chat(t.Chat)
			if c.Deferred {
				t.State, t.Note = "ready", ""
			} else {
				t.State, t.Note = "running", ""
			}
		case "move":
			item := *t
			q.Items = slices.Delete(q.Items, idx, idx+1)
			dest := slices.IndexFunc(q.Items, func(d QueueTask) bool { return d.ID == e.Before })
			if dest < 0 {
				dest = len(q.Items)
			}
			q.Items = slices.Insert(q.Items, dest, item)
		default:
			return errors.New("unknown task action")
		}
	}
	if err := q.save(); err != nil {
		q.Items, q.Paused = old, paused
		return err
	}
	if e.Action == "cancel" && idx >= 0 {
		a.mu.Lock()
		c := a.chats[q.Items[idx].Chat]
		if c != nil && c.Deferred && c.QueueTask == e.ID {
			c.Deferred, c.QueueTask = false, ""
			if c.approved() {
				done := *c.Approval
				done.Revoked = nowMs()
				c.Approval = &done
			}
		}
		a.mu.Unlock()
		if c != nil {
			a.publish(c.ID)
			a.persist(c.ID, "cancelled queued approval")
		}
	}
	a.hub.send([]byte(`{"tasks":true}`))
	return nil
}
func taskCycle(items []QueueTask, id string, path map[string]bool) bool {
	if path[id] {
		return true
	}
	path[id] = true
	defer delete(path, id)
	for _, t := range items {
		if t.ID == id {
			for _, d := range t.Dependencies {
				if taskCycle(items, d, path) {
					return true
				}
			}
		}
	}
	return false
}
func taskReady(t QueueTask, items []QueueTask) bool {
	if t.State != "ready" {
		return false
	}
	for _, id := range t.Dependencies {
		if !slices.ContainsFunc(items, func(d QueueTask) bool { return d.ID == id && d.State == "done" }) {
			return false
		}
	}
	return true
}
func (a *App) startTasks() error {
	if err := a.loadTasks(); err != nil {
		return err
	}
	go func() {
		for range time.Tick(time.Second) {
			a.taskTick(nowMs())
		}
	}()
	return nil
}
func (a *App) loadTasks() error {
	q := &a.tasks
	if err := jsonfile.Read(taskPath(), q); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := range q.Items {
		t := &q.Items[i]
		if t.Chat != "" && t.State != "done" && t.State != "cancelled" {
			c, ok := a.chat(t.Chat)
			if ok && c.Status == StatusMerged {
				t.State, t.Note = "done", ""
			} else if t.State == "running" || t.State == "waiting" {
				t.State, t.Note = "needs_you", "Server restarted; inspect and continue the linked chat."
			}
		}
	}
	if err := q.save(); err != nil {
		return err
	}
	return nil
}
func (a *App) taskTick(now int64) {
	q := &a.tasks
	q.mu.Lock()
	before, _ := json.Marshal(q)
	var mergeID, resumeID string
	running, working := 0, 0
	busyRepos := map[string]bool{}
	for i := range q.Items {
		t := &q.Items[i]
		if t.Chat == "" || t.State == "done" || t.State == "cancelled" || t.State == "paused" {
			continue
		}
		if t.ApprovalID != "" && t.State == "ready" {
			continue
		}
		c, ok := a.chat(t.Chat)
		if !ok {
			t.State, t.Note = "needs_you", "Chat missing; inspect before retrying."
			continue
		}
		if t.ApprovalID != "" && (!c.approved() || c.Approval.ID != t.ApprovalID) && c.Status != StatusMerged {
			t.State, t.Note = "needs_you", "Approval changed; inspect the linked chat"
			continue
		}
		if c.Status == StatusMerged {
			t.State, t.Note = "done", ""
			continue
		}
		if _, pending := a.finishing.Load(c.ID); pending || c.Status == StatusWorking {
			t.State = "running"
			running++
			if c.Status == StatusWorking {
				working++
			}
			if p, ok := a.project(t.Project); ok {
				busyRepos[p.Repo] = true
			}
			continue
		}
		if p, ok := a.project(t.Project); ok && p.Archived {
			continue
		}
		if c.Limited {
			if t.State == "needs_you" {
				continue
			}
			if t.State != "waiting" {
				t.RetryAt = now + 60000
				for _, w := range a.quotaSnapshot().ByAgent[c.Agent].Windows {
					if w.Used >= 1 && w.Resets > t.RetryAt {
						t.RetryAt = w.Resets
					}
				}
			}
			t.State, t.Note = "waiting", "Waiting for quota recovery"
			if t.Retries >= 3 {
				t.State, t.Note = "needs_you", "Quota retry limit reached"
			} else if t.State != "needs_you" && !q.Paused && now >= t.RetryAt && resumeID == "" {
				_, _, blocked := shortQuota(a.quotaSnapshot().ByAgent[c.Agent], now)
				if !blocked {
					resumeID = c.ID
				}
			}
			continue
		}
		if c.Status == StatusIdle && c.Proposal == nil && len(c.Calls) == 0 && c.Error == "" && !dirty(c.Worktree) && c.Checks != nil && c.Checks.OK {
			if t.AutoMerge && t.State != "needs_you" {
				running++
				if !q.Paused && mergeID == "" {
					mergeID = c.ID
				}
				t.State = "running"
			} else {
				t.State, t.Note = "needs_you", "Checked work ready for review and merge"
			}
		} else {
			t.State, t.Note = "needs_you", "Continue the linked chat to resolve its question, approval, or failure"
		}
	}
	a.mu.RLock()
	target := a.cfg.ParallelAgents
	roster := slices.Clone(a.cfg.Roster)
	a.mu.RUnlock()
	if target < 1 {
		target = 1
	}
	// Human-started work also consumes the global concurrency target.
	a.mu.RLock()
	for _, c := range a.chats {
		if c.QueueTask == "" && c.Status == StatusWorking {
			working++
			running++
			for _, p := range a.projects {
				if p.Slug == c.Project {
					busyRepos[p.Repo] = true
				}
			}
		}
	}
	a.mu.RUnlock()
	slot, slotErr := autoSlot(roster, a.quotaSnapshot(), now)
	ready := []int{}
	for i, t := range q.Items {
		if p, ok := a.project(t.Project); ok && p.Archived {
			continue
		}
		if taskReady(t, q.Items) {
			if t.Chat != "" {
				c, ok := a.chat(t.Chat)
				if !ok || !c.Deferred || !c.approved() || c.Approval.ID != t.ApprovalID || c.Status != StatusIdle {
					q.Items[i].State, q.Items[i].Note = "needs_you", "Approval changed; inspect the linked chat"
					continue
				}
				_, _, blocked := shortQuota(a.quotaSnapshot().ByAgent[c.Agent], now)
				if blocked {
					q.Items[i].Note = "Waiting for quota recovery"
					continue
				}
			}
			ready = append(ready, i)
		}
	}
	slices.SortStableFunc(ready, func(i, j int) int {
		pi, _ := a.project(q.Items[i].Project)
		pj, _ := a.project(q.Items[j].Project)
		if busyRepos[pi.Repo] == busyRepos[pj.Repo] {
			return 0
		}
		if busyRepos[pi.Repo] {
			return 1
		}
		return -1
	})
	eligible := !q.Paused && slotErr == nil && len(ready)+working >= int(math.Ceil(target))
	capacity := q.Clock.step(now, target, working, eligible)
	if resumeID != "" {
		if running >= capacity {
			resumeID = ""
		} else {
			for i := range q.Items {
				if q.Items[i].Chat == resumeID {
					q.Items[i].Retries++
					q.Items[i].State = "running"
				}
			}
			running++
		}
	}
	var launch *QueueTask
	if !q.Paused && slotErr == nil && len(ready) > 0 && running < capacity && mergeID == "" && resumeID == "" {
		t := &q.Items[ready[0]]
		t.State, t.Note = "running", ""
		if t.Chat == "" {
			t.Chat = newID()
		}
		copy := *t
		launch = &copy
	}
	after, _ := json.Marshal(q)
	changed := string(before) != string(after)
	if changed {
		if err := q.save(); err != nil {
			q.Paused = true
			log.Printf("task queue paused: %v", err)
			q.mu.Unlock()
			return
		}
	}
	q.mu.Unlock()
	if mergeID != "" {
		if _, err := a.merge(mergeID, true); err != nil {
			a.taskNote(mergeID, err.Error())
		}
	}
	if resumeID != "" {
		a.mu.Lock()
		if c := a.chats[resumeID]; c != nil {
			c.Mode, c.Task = ModeImplement, true
		}
		a.mu.Unlock()
		if _, err := a.send(resumeID, Reply{Text: "Continue the authorized queued task from where you stopped. Commit completed work."}, true); err != nil {
			a.taskNote(resumeID, err.Error())
		}
	}
	if launch != nil {
		if launch.ApprovalID != "" {
			c, ok := a.chat(launch.Chat)
			valid := ok && c.Status == StatusIdle && c.Deferred && c.approved() && c.Approval.ID == launch.ApprovalID
			if !valid {
				a.taskNote(launch.Chat, "Approval changed before dispatch")
				return
			}
			images, err := a.approvalImages(c)
			if err != nil {
				a.taskNote(launch.Chat, "Cannot read approved attachments: "+err.Error())
				return
			}
			if _, err := a.send(launch.Chat, Reply{dispatchApproval: launch.ApprovalID, Images: images, Text: "Implement the approved plan below. Keep its scope and the person's note. Commit your work.\n\n" + launch.Text}, true); err != nil {
				a.taskNote(launch.Chat, err.Error())
			}
			return
		}
		prompt := "Implement this human-authorized queued task. Do not invent additional tasks. Ask the person if a decision is needed. Commit your work before ending.\n\n" + launch.Text
		q.mu.Lock()
		for _, id := range launch.Dependencies {
			for _, d := range q.Items {
				if d.ID == id {
					prompt += "\n\nCompleted dependency: " + d.Text + " (chat " + d.Chat + ")"
				}
			}
		}
		q.mu.Unlock()
		if _, err := a.newChat(launch.Project, slot.Name, "", Reply{Text: prompt}, launch.ID, launch.Chat); err != nil {
			a.taskNote(launch.Chat, err.Error())
		}
	}
	if changed || now/1000%10 == 0 {
		a.hub.send([]byte(`{"tasks":true}`))
	}
}
func (a *App) taskNote(chat, note string) {
	q := &a.tasks
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.Items {
		if q.Items[i].Chat == chat {
			q.Items[i].State, q.Items[i].Note = "needs_you", note
		}
	}
	if err := q.save(); err != nil {
		log.Print(err)
	}
}
