package app

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"exocortex/agent"
)

type dispatchJob struct {
	batch int
	slot  Slot
	work  WorkItem
	chat  Chat // an existing guide or paused worker
}

func (a *App) harnessBusyLocked(name, except string) bool {
	for _, c := range a.chats {
		if c.Agent != name || c.ID == except {
			continue
		}
		_, finishing := a.finishing.Load(c.ID)
		if c.Status == StatusWorking || c.Status == StatusBlocked || finishing || c.open() && c.Scheduled && (len(c.Calls) > 0 || len(c.reviewingCalls) > 0) {
			return true
		}
	}
	return false
}

func (a *App) workerSlotsLocked() []Slot {
	if len(a.cfg.ModelRoles.Worker) == 0 {
		return a.cfg.Roster
	}
	slots := make([]Slot, 0, len(a.cfg.ModelRoles.Worker))
	for _, name := range a.cfg.ModelRoles.Worker {
		if s, ok := namedSlot(a.cfg.Roster, name); ok {
			slots = append(slots, s)
		}
	}
	return slots
}

// workSlotLocked is the slot work runs on from this harness: its pinned slot,
// or else the first Worker slot here. A pin to a removed slot is no pin.
func (a *App) workSlotLocked(w WorkItem, name string) (Slot, bool) {
	if s, ok := namedSlot(a.cfg.Roster, w.Slot); ok {
		return s, s.Agent == name
	}
	for _, s := range a.workerSlotsLocked() {
		if s.Agent == name {
			return s, true
		}
	}
	return Slot{}, false
}

func canResume(c Chat, w WorkItem) bool {
	paused := c.Scheduled && c.QuotaPause != "" && c.Status == StatusInterrupted
	worker := c.Role == roleWorker && c.Task && c.approved() && c.Proposal == nil && len(c.Calls) == 0
	return paused && worker && w.State == "active" && w.Chat == c.ID && w.ID == c.QueueTask &&
		w.approvedScope() && w.Approval.ID == c.Approval.ID && w.Abstract == c.Approval.Scope
}

// The scheduler and Overview use the same decision, including the Ready lane's
// staleness rule. Callers take a new snapshot before claiming a versioned item.
func (a *App) nextDispatch(p Project, name string, items []WorkItem, now time.Time) (dispatchQuota, dispatchJob) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	d := a.quotaForLocked(p, name, now)
	var job dispatchJob
	if d.Reason != "" {
		return d, job
	}
	if !slices.ContainsFunc(a.cfg.Roster, func(s Slot) bool { return s.Agent == name }) {
		d.Reason = "Harness is no longer in the roster"
		return d, job
	}
	if a.harnessBusyLocked(name, "") {
		d.Reason = "Harness is busy"
		return d, job
	}
	var ready WorkItem
	var slot Slot
	queued, elsewhere := 0, false
	for _, w := range items {
		if w.Project != p.Slug {
			continue
		}
		if w.State == "active" {
			if c := a.chats[w.Chat]; c != nil && c.Agent == name && canResume(*c, w) {
				d.Reason = "Resuming paused worker"
				job.chat = *c
				job.work = w
				return d, job
			}
		}
		if !a.inBacklogLocked(w, now.UnixMilli()) {
			continue
		}
		queued++
		if w.State == "pending" {
			continue
		}
		if w.Chat != "" || !w.approvedScope() {
			continue
		}
		s, here := a.workSlotLocked(w, name)
		elsewhere = elsewhere || !here
		if here && (ready.ID == "" || w.Created < ready.Created) {
			ready, slot = w, s
		}
	}
	switch {
	case ready.ID != "":
		job.slot = slot
		job.work = ready
		d.Reason = "Approved work is ready"
		return d, job
	case elsewhere:
		d.Reason = "Ready work uses another harness"
	case queued > 0:
		d.Reason = "Waiting for scope approval"
	default:
		d.Reason = "Waiting for approved Ready work"
	}
	missing := p.queueTarget() - queued
	if missing <= 0 {
		return d, job
	}
	for _, c := range a.chats {
		if c.Project != p.Slug || c.Role != roleGuide || c.Agent != name || !c.open() {
			continue
		}
		// Use an established conversation with human priorities. A question or held
		// request always belongs to the person.
		idle := c.Status == StatusIdle || c.Status == StatusInterrupted && c.QuotaPause != ""
		waiting := c.Proposal != nil || len(c.Calls) > 0 || len(c.reviewingCalls) > 0
		held := guideHolding(*c, items, a.msgs[c.ID], now)
		if held {
			d.Reason = "Guide waits for your next message or the next UTC day"
		}
		if idle && !waiting && !held && len(a.msgs[c.ID]) > 0 {
			job.chat = *c
			job.batch = min(3, missing)
			d.Reason = "Guide can replenish the queue"
		}
	}
	return d, job
}

func (a *App) checkDispatchSend(c Chat, r Reply) error {
	p, ok := a.project(c.Project)
	if !ok {
		return errors.New("project removed")
	}
	if c.Role == roleGuide {
		items, err := a.workItems()
		if err != nil {
			return err
		}
		_, job := a.nextDispatch(p, c.Agent, items, time.Now())
		if job.chat.ID != c.ID || job.batch != r.batch {
			return errors.New("queue changed before guide dispatch")
		}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if reason := a.quotaForLocked(p, c.Agent, time.Now()).Reason; reason != "" {
		return errors.New(reason)
	}
	if a.harnessBusyLocked(c.Agent, c.ID) {
		return errors.New("harness is busy")
	}
	if r.expectedUpdated != 0 && (c.Updated != r.expectedUpdated || c.Proposal != nil || len(c.Calls) > 0 || len(c.reviewingCalls) > 0) {
		return errors.New("chat changed before dispatch")
	}
	if c.Role == roleWorker && (!c.approved() || r.authorization == nil || c.Approval.ID != r.authorization.ID || !c.Task || r.expectedUpdated != 0 && c.QuotaPause == "") {
		return errors.New("worker scope changed before dispatch")
	}
	return nil
}

func (a *App) dispatchLoop() {
	go a.refreshQuotaLoop()
	go func() {
		for range time.Tick(5 * time.Second) {
			a.monitorQuota(time.Now())
		}
	}()
	for range time.Tick(15 * time.Second) {
		a.dispatchOnce(time.Now())
	}
}

// Only harnesses with a read-only account query can refresh while idle. Other
// harnesses wait for the next interactive subscription reading.
func (a *App) refreshQuotaLoop() {
	for {
		a.mu.RLock()
		names := map[string]int64{}
		for _, p := range a.projects {
			if !p.Archived {
				for n, share := range p.DailyShare {
					if share > 0 && !a.harnessBusyLocked(n, "") {
						names[n] = a.pacing.ReadAt[n]
					}
				}
			}
		}
		a.mu.RUnlock()
		for n, at := range names {
			reader, ok := a.runners[n].(interface{ ReadQuota() (Quota, error) })
			if !ok {
				continue
			}
			q, err := reader.ReadQuota()
			if errors.Is(err, agent.ErrSubscriptionRequired) {
				q = Quota{Status: "subscription_required"}
			} else if err != nil {
				log.Printf("refresh %s quota: %v", n, err)
				continue
			}
			a.mu.Lock()
			if a.pacing.ReadAt[n] == at && !a.harnessBusyLocked(n, "") {
				a.saveQuotaLocked(n, "", q)
			}
			a.mu.Unlock()
		}
		time.Sleep(5 * time.Minute)
	}
}

func (a *App) dispatchOnce(now time.Time) {
	if !a.move.operations.TryRLock() {
		return
	}
	defer a.move.operations.RUnlock()
	a.mu.RLock()
	ps := slices.Clone(a.projects)
	slots := slices.Clone(a.workerSlotsLocked())
	slots = append(slots, a.cfg.Roster...)
	a.mu.RUnlock()
	if !slices.ContainsFunc(ps, func(p Project) bool { return !p.Archived && len(p.DailyShare) > 0 }) {
		return
	}
	items, err := a.workItems()
	if err != nil {
		log.Print(err)
		return
	}
	seen := map[string]bool{}
	// Across projects, give execution first choice of each harness.
	for _, guide := range []bool{false, true} {
		for _, s := range slots {
			if seen[s.Agent] {
				continue
			}
			for _, p := range ps {
				_, j := a.nextDispatch(p, s.Agent, items, now)
				if j.work.ID == "" && j.chat.ID == "" || (j.chat.Role == roleGuide) != guide {
					continue
				}
				seen[s.Agent] = true
				err = a.launchDispatch(j)
				if err != nil {
					log.Printf("dispatch %s/%s: %v", p.Slug, s.Agent, err)
				}
				// Refresh reservations before considering the next harness.
				items, err = a.workItems()
				if err != nil {
					log.Print(err)
					return
				}
				break
			}
		}
	}
}

func (a *App) launchDispatch(j dispatchJob) error {
	if j.chat.ID == "" {
		_, err := a.startWork(taskEdit{Action: "start", ID: j.work.ID, Updated: j.work.Updated, dispatchSlot: &j.slot})
		return err
	}
	r := Reply{dispatch: true, expectedUpdated: j.chat.Updated}
	p, _ := a.project(j.chat.Project)
	if j.chat.Role == roleGuide {
		r.batch = j.batch
		r.Text = refillMessage(a.rolePrompt(p, promptGuideRefill), j.batch)
	} else {
		r.authorization = j.work.Approval
		r.Text = a.rolePrompt(p, promptWorkerResume)
		if j.chat.Session == "" {
			images, err := a.approvalImages(Chat{ID: j.work.ImagesChat, Approval: j.work.Approval})
			if err != nil {
				return err
			}
			r.Images = images
		}
	}
	_, err := a.send(j.chat.ID, r, whyDispatch)
	return err
}

func (a *App) monitorQuota(now time.Time) {
	a.mu.Lock()
	var pauses []Chat
	for _, c := range a.chats {
		if !c.Scheduled || c.Status != StatusWorking && c.Status != StatusBlocked {
			continue
		}
		i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == c.Project })
		if i < 0 {
			continue
		}
		d := a.quotaForLocked(a.projects[i], c.Agent, now)
		_, _, exhausted := shortQuota(a.quota.ByAgent[c.Agent], now.UnixMilli())
		if d.Reason == "" && !c.Limited {
			c.graceSince = 0
			continue
		}
		if c.graceSince == 0 {
			c.graceSince = now.UnixMilli()
		}
		if now.UnixMilli()-c.graceSince >= finishGrace.Milliseconds() || c.Limited || exhausted || d.Target > 0 && d.Used >= d.Target*1.05 {
			pauses = append(pauses, *c)
		}
	}
	a.mu.Unlock()
	for _, c := range pauses {
		a.pauseScheduled(c)
	}
}
func (a *App) pauseScheduled(c Chat) {
	lock := repoLock("chat:" + c.ID)
	lock.Lock()
	defer lock.Unlock()
	a.mu.Lock()
	live := a.chats[c.ID]
	if live == nil || !live.Scheduled || live.Since != c.Since || live.Status != c.Status {
		a.mu.Unlock()
		return
	}
	first := live.QuotaPause == ""
	live.QuotaPause = "Paused for quota"
	a.mu.Unlock()
	if err := a.runners[c.Agent].Stop(a.agentChat(c)); err != nil {
		log.Printf("pause %s: %v", c.ID, err)
	}
	if first {
		a.publish(c.ID)
		a.persist(c.ID, "quota pause")
	}
}

func (a *App) dispatchReport(slug string) ([]dispatchQuota, error) {
	p, ok := a.project(slug)
	if !ok {
		return nil, fmt.Errorf("no project %q", slug)
	}
	items, err := a.workItems()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	usage, err := db.RoleTokens(slug, now.UTC().Truncate(24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for name := range p.DailyShare {
		names[name] = true
	}
	a.mu.RLock()
	for _, s := range a.cfg.Roster {
		names[s.Agent] = true
	}
	a.mu.RUnlock()
	rows := []dispatchQuota{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		d, _ := a.nextDispatch(p, name, items, now)
		d.OtherTokens = usage[name][""]
		d.GuideTokens = usage[name][roleGuide]
		d.WorkerTokens = usage[name][roleWorker]
		rows = append(rows, d)
	}
	return rows, nil
}
