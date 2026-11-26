package app

// A chat runs in its own worktree, always inside one project. Agents report
// through Events; everything else (attention, checks, logs) hangs off those,
// so the adapters in agent/ stay small and interchangeable.

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/agent"
	"exocortex/internal/deps"
	"exocortex/internal/history"
	"exocortex/internal/redact"
)

type Option struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// Reply is a message from the person. Picks index the chat's Proposal.
type Reply struct {
	batch           int
	dispatch        bool // an opt-in scheduler start or resume
	expectedUpdated int64
	origin          string
	authorization   *Approval
	Action          string        `json:"action,omitempty"`
	Text            string        `json:"text"`
	Images          []Image       `json:"images"`
	Context         []ContextItem `json:"context"`
	Picks           []int         `json:"picks"`
	// Codeword is set when the send codeword sent the message.
	Codeword bool `json:"codeword,omitempty"`
	// Voice is set when the message was spoken through the voice route, so
	// the reply will be read aloud. See voice.go.
	Voice bool `json:"voice,omitempty"`
}

// codewordNote tells the agent a message may have been dictated.
const codewordNote = "<note>Sent with the send codeword, so it may have been dictated: read past typos, " +
	"words that sound alike, and words that seem out of place, and go with the most likely meaning.</note>\n\n"

// Chat statuses. "idle" with Unseen set is the "finished, not looked at" state.
const (
	StatusWorking     = "working"
	StatusBlocked     = "blocked"
	StatusIdle        = "idle"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
	StatusMerged      = "merged"
	StatusClosed      = "closed"
	StatusImported    = "imported" // read-only history from the retired importer
)

type Chat struct {
	Scheduled       bool   `json:"scheduled,omitempty"`
	QuotaPause      string `json:"quota_pause,omitempty"`
	GuideBatchSize  int    `json:"guide_batch_size,omitempty"`
	GuideBatchAt    int64  `json:"guide_batch_at,omitempty"`
	graceSince      int64
	Parent          string     `json:"parent,omitempty"`
	Approval        *Approval  `json:"approval,omitempty"`
	ApprovalHistory []Approval `json:"approval_history,omitempty"`
	QueueTask       string     `json:"queue_task,omitempty"`
	Role            string     `json:"role,omitempty"`
	Ref             string     `json:"ref,omitempty"`
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	// Short is a few-word name for the sidebar, generated after the chat starts.
	Short   string `json:"short,omitempty"`
	Project string `json:"project"`
	// Seat is the chat's fixed place on its project's Overview, from 1.
	// It holds while the chat is open; a freed seat goes to the next chat.
	Seat     int    `json:"seat,omitempty"`
	Slot     string `json:"slot"`
	Agent    string `json:"agent"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
	Session  string `json:"session"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	// PolicyFingerprint identifies the check guidance delivered by the last successful send.
	PolicyFingerprint string `json:"policy_fingerprint,omitempty"`
	// Sandbox is where the chat runs, fixed when it starts. See sandbox.go.
	Sandbox string `json:"sandbox,omitempty"`
	Status  string `json:"status"`
	Unseen  bool   `json:"unseen"`
	// SeenAt is when the person read the agent's latest reply, and 0 until then.
	// The chat closes a lifetime after it if no one answers. See expireChats.
	SeenAt int64        `json:"seen_at,omitempty"`
	Error  string       `json:"error,omitempty"`
	Checks *CheckResult `json:"checks,omitempty"`
	// AutoFixes counts failed-check rounds since the person last wrote.
	AutoFixes int `json:"auto_fixes,omitempty"`
	// MergeRetry means a merge failed and the agent is fixing it, so the merge
	// runs again once its turn ends clean. See mergeFix.
	MergeRetry  bool    `json:"merge_retry,omitempty"`
	Commit      string  `json:"commit,omitempty"`
	Cost        float64 `json:"cost"`
	CostUnknown bool    `json:"cost_unknown,omitempty"`
	Recovery    string  `json:"recovery,omitempty"`
	Notice      string  `json:"notice,omitempty"`
	// Billing says whether Cost is real money. See usage.go.
	Billing string `json:"billing,omitempty"`
	Tokens  int64  `json:"tokens,omitempty"`
	// Counts splits the chat's tokens by kind, cache reads included.
	Counts Counts `json:"counts"`
	// Totals is the last reading of Claude Code's per-model counters, which keep
	// running across resumes.
	Totals map[string]Turn `json:"totals,omitempty"`
	// Limited means the agent stopped on a subscription limit.
	Limited bool `json:"limited,omitempty"`
	// QuotaFallback means the chat moved agents since the person last wrote.
	QuotaFallback bool `json:"quota_fallback,omitempty"`
	// Replay pastes the conversation in ahead of the next message, for an
	// agent with none of the chat's session. See switchSlot.
	Replay bool `json:"replay,omitempty"`
	// Context is the prompt size after the last turn and ContextAt when that
	// turn ended. The prompt cache expires an hour later, so a reply after that
	// pays to write the whole history again.
	Context   int64 `json:"context,omitempty"`
	ContextAt int64 `json:"context_at,omitempty"`
	Created   int64 `json:"created"`
	Updated   int64 `json:"updated"`
	// Since is when Status last changed. Updated moves on every event.
	Since int64 `json:"since,omitempty"`
	// ActiveMS sums time spent working, excluding time blocked on the person.
	ActiveMS int64 `json:"active_ms,omitempty"`
	Asks     []Ask `json:"asks,omitempty"`
	// reviewing are asks the review stages have yet to answer, and
	// reviewingCalls held gateway calls. See review.go.
	reviewing      []Ask
	reviewingCalls []Call
	modelApprovals map[string]agent.Reviews
	// Proposal is the options the last turn ended on, until the person replies.
	Proposal *Proposal `json:"proposal,omitempty"`
	// Calls are gateway tool calls held for the person to approve. See gateway.go.
	Calls []Call `json:"calls,omitempty"`
	held  []Call // gateway calls made during the current turn
	// phase is what the model is producing while it works. It isn't saved:
	// pages get it from chat events and syncChat.
	phase Phase
	// Source and Origin preserve the session ID and Git branch of legacy imports.
	Source string `json:"source,omitempty"`
	Origin string `json:"origin,omitempty"`
	// Fork makes the next run a copy of the agent session.
	Fork bool `json:"fork,omitempty"`
	// Mode is empty while ideating. Task means a picked proposal or queued work
	// is in progress; it ends with the turn that commits it, and the chat stays
	// implementing. Stray means an ideating turn left uncommitted changes. See
	// mode.go.
	Mode  string `json:"mode,omitempty"`
	Task  bool   `json:"task,omitempty"`
	Stray bool   `json:"stray,omitempty"`
	// Commits are what the branch made, kept after the worktree goes. The first
	// Landed of them are already on the base, since merging keeps the chat open.
	Commits []Commit `json:"commits,omitempty"`
	Landed  int      `json:"landed,omitempty"`
}

// set changes the status, and Since with it.
func (c *Chat) set(status string) {
	if c.Status != status {
		now := nowMs()
		if c.Status == StatusWorking && c.Since > 0 {
			c.ActiveMS += max(0, now-c.Since)
		}
		c.Status, c.Since = status, now
	}
	if status != StatusWorking && status != StatusBlocked {
		c.phase = Phase{}
	}
}

// seat gives c the lowest seat no other open chat in its project holds, unless
// its own is still free. A guide has its own tile, so it holds no seat. Hold a.mu.
func (a *App) seat(c *Chat) {
	if c.Role == roleGuide {
		c.Seat = 0
		return
	}
	taken := map[int]bool{}
	for _, o := range a.chats {
		if o.ID != c.ID && o.Project == c.Project && o.open() && o.Role != roleGuide {
			taken[o.Seat] = true
		}
	}
	if c.Seat > 0 && !taken[c.Seat] {
		return
	}
	c.Seat = 1
	for taken[c.Seat] {
		c.Seat++
	}
}

// open reports whether the chat still has a live worktree.
func (c *Chat) open() bool {
	return c.Status != StatusMerged && c.Status != StatusClosed && c.Status != StatusImported
}

type App struct {
	tasks        sync.Mutex // guards work edits and startingWork
	startingWork map[string]bool

	previewMode bool
	finishing   sync.Map // chats whose end-of-turn checks are still running
	cleanups    sync.Map // chat id -> completion channel for asynchronous teardown
	cfg         Config
	mu          sync.RWMutex
	projects    []Project
	chats       map[string]*Chat
	msgs        map[string][]Msg
	// usagePending contains only unwritten turns, retained for persistence retries.
	usagePending map[string][]Turn
	pacing       quotaPacing
	quota        Quota
	runners      map[string]Runner
	// sandboxes are where chats run, by catalog id. See sandbox.go.
	sandboxes   map[string]Sandbox
	sandboxUses sync.Map // chat id -> *sandboxUse; see sandbox_idle.go
	hub         *Hub
	// sent is what open pages were last sent of each chat. See events.go.
	sent    sentChats
	loc     *LOCIndex
	deps    *deps.Index
	checks  map[string]*CheckResult
	reports map[string]*CheckResult // import reports by folder
	setups  sync.Map                // chat id -> *worktreeSetup
	// turnStart holds worktreeState at the start of an ideating turn.
	turnStart sync.Map
	// proposed holds options from exo's tools until their turn ends.
	proposed  pending[Proposal]
	runpod    runpodState
	restart   restartState
	syncs     sync.Map // syncKey -> SyncState; see sync.go
	visible   sync.Map // repo -> repoVisibility; see sync.go
	historyMu sync.Mutex
	history   *history.Store
	boot      int64

	localDecisions managedDecisions
	flowConfigMu   sync.Mutex
	// voice is each voice client's cursor. See voice.go.
	voice voiceStore
}

// worktreeSetup tracks dependency installs, so checks don't run halfway through.
type worktreeSetup struct {
	done chan struct{}
	err  string
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return time.Now().Format("0601021504") + "-" + hex.EncodeToString(b)
}

func nowMs() int64 { return time.Now().UnixMilli() }

func (a *App) project(slug string) (Project, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, p := range a.projects {
		if p.Slug == slug {
			return p, true
		}
	}
	return Project{}, false
}

func (a *App) chat(id string) (Chat, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	c, ok := a.chats[id]
	if !ok {
		return Chat{}, false
	}
	snap := *c
	snap.Notice = agent.Kinds[c.Agent].Notice
	return snap, true
}

func (a *App) slot(name string) (Slot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if name == "auto" {
		return autoSlot(a.cfg.Roster, a.quota, nowMs())
	}
	if s, ok := namedSlot(a.cfg.Roster, name); ok {
		return s, nil
	}
	if len(a.cfg.Roster) > 0 && name == "" {
		return a.cfg.Roster[0], nil
	}
	return Slot{}, fmt.Errorf("no roster slot %q", name)
}

// Lengths in characters of what exo shows of a chat.
const (
	titleRunes = 72   // a chat's title, from its first line
	shortRunes = 28   // the generated name, one line on an overview tile
	nameInput  = 2000 // how much of the first message naming a chat reads
)

func title(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > titleRunes {
		return string(r[:titleRunes]) + "…"
	}
	if line == "" {
		return "Image"
	}
	return line
}

func (a *App) NewChat(project, slotName, effort string, r Reply) (Chat, error) {
	s, err := a.slot(slotName)
	if err != nil {
		return Chat{}, err
	}
	return a.newChat(project, s, effort, r, chatStart{auto: slotName == "auto"})
}

type chatStart struct {
	role, taskID, chatID string
	auto                 bool
}

func (a *App) newChat(project string, s Slot, effort string, r Reply, start chatStart) (Chat, error) {
	role, taskID := start.role, start.taskID
	if taskID != "" && r.authorization == nil {
		return Chat{}, errors.New("work needs human approval")
	}
	timing := timeLifecycle(project, "create")
	defer timing.done()
	p, ok := a.project(project)
	if !ok {
		return Chat{}, fmt.Errorf("chats start inside a project: no project %q", project)
	}
	if err := a.validateEffort(Chat{Agent: s.Agent, Model: s.Model}, p.Dir(), effort); err != nil {
		return Chat{}, err
	}

	timing.phase("select-agent-and-effort")
	id := newID()
	if start.chatID != "" {
		id = start.chatID
	}
	timing.id = id
	if p.Sync {
		a.syncProject(p, syncStartTimeout, false)
		timing.phase("sync")
	}
	var branch, dir string
	var err error
	if taskID != "" {
		branch, dir, err = prepareWorktree(p, id)
	} else {
		branch, dir, err = createWorktree(p, id, p.Base)
	}
	if err != nil {
		return Chat{}, err
	}

	timing.phase("worktree")
	now := nowMs()
	notice := agent.Kinds[s.Agent].Notice
	if start.auto {
		notice = "Auto selected " + s.Name + ": " + autoReason(s, a.quotaSnapshot(), now) + ". " + notice
	}
	c := &Chat{Parent: r.origin, Role: role, Notice: notice, ID: id, Ref: newChatRef(), Title: title(r.Text), Project: p.Slug, Slot: s.Name, Agent: s.Agent, Model: s.Model,
		Effort: effort, Branch: branch, Worktree: dir, Sandbox: a.newChatSandbox(s.Agent), Status: StatusIdle,
		Created: now, Updated: now, Since: now}
	if role == roleGuide {
		c.Title = "Project guide"
	}
	if taskID != "" {
		c.QueueTask, c.Mode, c.Task = taskID, ModeImplement, true
		c.Approval = r.authorization
	}
	a.mu.Lock()
	a.seat(c)
	a.chats[id] = c
	a.mu.Unlock()
	kind := agent.Kinds[s.Agent]
	if kind.AgentsFile {
		if err := linkAgentsFiles(p.Repo, dir); err != nil {
			log.Printf("link AGENTS.md for %s: %v", id, err)
		}
	}

	timing.phase("register-and-guidance")
	// Worktrees start without node_modules or a venv.
	a.startSetup(id, p, filepath.Join(dir, p.Path))
	if role == roleGuide {
		// Opening the guide selects a composer. The person supplies its first turn.
		if !a.persist(id, "guide") {
			return Chat{}, errors.New("could not save the project guide")
		}
		a.publish(id)
		snap, _ := a.chat(id)
		return snap, nil
	}
	if taskID != "" {
		// Persist identity before dispatch so recovery never launches a duplicate task.
		if !a.persist(id, "queued task") {
			return Chat{}, errors.New("could not save execution identity before starting")
		}
	}
	if !r.dispatch && strings.TrimSpace(r.Text) != "" {
		go a.nameChat(id, r.Text)
	}

	timing.phase("schedule-setup")
	result, err := a.Send(id, r)
	timing.phase("first-send")
	return result, err
}

// nameChat asks the small-tasks flow for a few-word name for a chat's task.
func (a *App) nameChat(id, text string) {
	var short string
	var err error
	c, _ := a.chat(id)
	ctx := context.WithValue(context.Background(), flowProjectKey{}, c.Project)
	for range 2 {
		short, _, err = a.taskName(ctx, "", text)
		if err == nil && short != "" {
			break
		}
		if err == nil {
			err = errors.New("empty chat name")
		}
	}
	if err != nil {
		log.Printf("name %s: %v", id, err)
		return
	}
	a.mu.Lock()
	if c := a.chats[id]; c != nil && c.Short == "" {
		c.Short = short
	}
	a.mu.Unlock()
	a.publish(id)
	a.persist(id, "named")
}

func (a *App) taskName(ctx context.Context, provider, text string) (string, Turn, error) {
	if r := []rune(text); len(r) > nameInput {
		text = string(r[:nameInput])
	}
	out, t, err := a.Write(ctx, provider, "You name coding tasks.", "Label what the person asked for in 2 to 4 words, at most 28 characters, sentence case, no punctuation at the end. "+
		"Reply with the label only.\n\nTask:\n"+text)
	if err != nil {
		return "", t, fmt.Errorf("name chat: %w", err)
	}
	line, _, _ := strings.Cut(out, "\n")
	line = strings.TrimRight(strings.Trim(strings.TrimSpace(line), `"'*`), ".")
	if r := []rune(line); len(r) > shortRunes {
		line = string(r[:shortRunes])
	}
	return line, t, nil
}

// Send is a message from the person.
func (a *App) Send(id string, r Reply) (Chat, error) {
	return a.send(id, r, false)
}

func (a *App) send(id string, r Reply, auto bool) (Chat, error) {
	chatLock := repoLock("chat:" + id)
	chatLock.Lock()
	defer chatLock.Unlock()
	timing := timeLifecycle(id, "send")
	defer timing.done()
	c, ok := a.chat(id)
	if !ok {
		return c, errors.New("no such chat")
	}
	if !c.open() {
		return c, errors.New("this chat has ended")
	}
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		return c, errors.New("the agent is still working")
	}
	if slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Running }) {
		return c, errors.New("exo is still running what was approved; the agent hears back when it's done")
	}
	if len(c.reviewingCalls) > 0 {
		return c, errors.New("exo is still reviewing what the agent held; it reaches you in a moment")
	}
	if auto && c.QuotaPause != "" && !r.dispatch {
		return c, errors.New(c.QuotaPause)
	}
	if r.dispatch {
		if err := a.checkDispatchSend(c, r); err != nil {
			// Preparation can outlast a reading. Keep the reservation eligible to
			// resume, including its approved images, when capacity returns.
			if r.expectedUpdated == 0 && r.authorization != nil && c.approved() && c.Approval.ID == r.authorization.ID && c.Status == StatusIdle && c.Session == "" {
				a.mu.Lock()
				live := a.chats[id]
				live.Scheduled = true
				live.QuotaPause = err.Error()
				live.set(StatusInterrupted)
				c = *live
				a.mu.Unlock()
				a.persist(id, "dispatch paused")
				a.publish(id)
				return c, nil
			}
			return c, err
		}
	}
	if len(r.Picks) > 0 && c.Proposal == nil {
		return c, errors.New("there are no options to pick from")
	}
	if r.Action != "" && r.Action != "propose" && r.Action != "now" && r.Action != "later" {
		return c, errors.New("unknown chat action")
	}
	if c.Role == roleGuide && (r.Action != "" || (c.Proposal != nil && c.Proposal.Plan && len(r.Picks) > 0)) {
		return c, errors.New("the project guide files tasks in the queue for a separate worker")
	}
	for _, i := range r.Picks {
		if i < 0 || i >= len(c.Proposal.Options) {
			return c, errors.New("invalid proposal selection")
		}
	}
	if (r.Action == "now" || r.Action == "later") && (c.Proposal == nil || !c.Proposal.Plan || len(r.Picks) == 0) {
		return c, errors.New("choose a plan to approve")
	}
	if r.Action == "propose" && len(r.Picks) > 0 {
		return c, errors.New("choose either a proposal or a chat action")
	}
	deferWork := r.Action == "later"
	if !auto && (c.Proposal != nil && c.Proposal.Plan && len(r.Picks) > 0) {
		_, _, blocked := shortQuota(a.quotaSnapshot().ByAgent[c.Agent], nowMs())
		deferWork = deferWork || blocked
	}
	if r.Action == "propose" {
		r.Text = "Propose 1–3 concrete plans now. Order them from a focused short-term change to progressively broader structural improvements; later options should subsume earlier ones where useful. Explain edit cost and tradeoffs, and identify your recommendation. Call exo propose and end the turn.\n\n" + r.Text
	}
	p, _ := a.project(c.Project)
	m := Msg{Role: "user", Text: r.Text, Time: nowMs(), Auto: auto, Codeword: r.Codeword, Voice: r.Voice}
	attached := ""
	if len(r.Context) > 0 {
		attached, m.Context = renderContext(c.Worktree, p.Path, r.Context)
	}
	approvedContext := attached
	if c.Role == roleGuide {
		attached += a.guideContext(p, c.Worktree)
	}

	timing.phase("validate-and-context")
	if c.Task && c.approved() && len(r.Picks) == 0 {
		attached += "Approved abstract (continue within this scope):\n" + c.Approval.Scope + "\n\n"
	}
	attached += unansweredCalls(c.Calls)
	if r.Codeword {
		attached += codewordNote
	}
	if r.Voice {
		attached += voiceNote
	}
	if len(r.Picks) > 0 {
		attached += pickedText(*c.Proposal, r.Picks)
		for _, i := range r.Picks {
			if i >= 0 && i < len(c.Proposal.Options) {
				m.Picked = append(m.Picked, c.Proposal.Options[i].Label)
			}
		}
	}
	dir := chatAssetsDir(id)
	for _, img := range r.Images {
		name, err := saveImage(dir, img)
		if err != nil {
			return c, err
		}
		m.Images = append(m.Images, name)
	}
	var work *WorkItem
	if !auto && c.Proposal != nil && c.Proposal.Plan && len(r.Picks) > 0 {
		// Keep attached context with the approved abstract rather than depending on
		// mutable tray entries when a future chat starts.
		scope := approvedContext + pickedText(*c.Proposal, r.Picks) + r.Text
		item, err := a.approvePlan(c, scope, strings.Join(m.Picked, "; "), m.Images, deferWork)
		if err != nil {
			return c, err
		}
		work = &item
	}
	a.mu.Lock()
	if a.chats[id].Status != c.Status || a.chats[id].Proposal != c.Proposal {
		a.mu.Unlock()
		return c, errors.New("chat changed; refresh before sending")
	}
	prior := append([]Msg(nil), a.msgs[id]...)
	a.msgs[id] = append(a.msgs[id], m)
	live := a.chats[id]
	if r.dispatch || !auto {
		live.Scheduled, live.QuotaPause, live.graceSince = r.dispatch, "", 0
	}
	if r.dispatch && c.Role == roleGuide {
		live.GuideBatchAt, live.GuideBatchSize = max(nowMs(), live.GuideBatchAt+1), r.batch
	}
	if r.Action == "propose" {
		live.Mode, live.Task = "", false
		if live.approved() {
			done := *live.Approval
			done.Revoked = nowMs()
			live.Approval = &done
		}
	}
	live.Error, live.Unseen, live.Limited, live.Updated = "", false, false, nowMs()
	live.SeenAt = 0
	if work != nil && !deferWork {
		live.recordApproval(work.Approval)
		live.QueueTask = work.ID
		live.Mode, live.Task, live.Stray = ModeImplement, true, false
	}
	abandoned := live.Calls
	live.Proposal, live.Calls = nil, nil
	live.set(StatusWorking)
	live.phase = Phase{Kind: agent.PhaseWaiting}
	if deferWork {
		live.set(StatusIdle)
	}
	if !auto {
		live.AutoFixes, live.MergeRetry, live.QuotaFallback = 0, false, false
	}
	snap := *live
	a.mu.Unlock()
	a.expireHeld(id, abandoned)
	a.publish(id)
	if deferWork {
		if !a.persist(id, "saved approved work") {
			return snap, errors.New("work saved, but could not save source conversation")
		}
		return snap, nil
	}

	timing.phase("record-and-publish")
	if snap.ideating() && snap.Worktree != "" {
		a.turnStart.Store(id, worktreeState(snap.Worktree))
	}

	timing.phase("worktree-state")
	defer a.useSandbox(id)()
	turn := a.agentChat(snap)
	turn.CheckPolicy = checkPolicyGuide(p, turn.Dir, a.limits().CommitMagnitude)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(turn.CheckPolicy)))
	if (snap.Session != "" || len(prior) > 0) && snap.PolicyFingerprint != fingerprint {
		attached = turn.CheckPolicy + attached
	}
	msgs := prior
	if snap.Replay {
		attached, msgs = agent.TranscriptPreamble(prior)+attached, nil
	}
	session, err := a.runners[c.Agent].Send(turn, msgs, attached+r.Text, r.Images)

	timing.phase("agent-start")
	if err != nil {
		if errors.Is(err, agent.ErrSubscriptionRequired) && snap.Scheduled {
			a.setQuota(id, Quota{Status: "subscription_required"})
		}
		a.event(id, Event{Kind: "end", Err: err.Error()})
		return snap, err
	}
	a.mu.Lock()
	live.PolicyFingerprint, live.Replay = fingerprint, false
	// A forked run reports its new session id once it starts.
	if session != "" {
		live.Session = session
	}
	snap = *live
	a.mu.Unlock()
	// Recorded now, not at the end of the turn, so a crash keeps the session id
	// that resuming needs.
	go a.persist(id, "prompt")
	return snap, nil
}

// event is the single entry point for agent activity.
func (a *App) event(id string, e Event) {
	if e.Kind == "ask" {
		if e.Decision != "" {
			// The MCP gateway logs exo tools at execution.
			if e.Ask.Server != mcpServer {
				a.recordTool(id, *e.Ask, "policy")
				a.decideTool(id, *e.Ask, e.Decision, "policy")
			}
			return
		}
		a.toolContext(id, e.Ask)
		a.recordTool(id, *e.Ask, "review")
		if a.startAskReview(id, *e.Ask) {
			return
		}
		a.mu.Lock()
		c, ok := a.chats[id]
		if ok {
			c.deliverAsk(*e.Ask)
		}
		a.mu.Unlock()
		a.publish(id)
		return
	}
	var previous []Tool
	var resolved []Ask
	var abandoned, ready []Call
	a.mu.Lock()
	c, ok := a.chats[id]
	if !ok {
		a.mu.Unlock()
		return
	}
	c.Updated = nowMs()
	switch e.Kind {
	case "recovery":
		c.PolicyFingerprint = ""
		c.Recovery = e.Notice
	case "session":
		c.Session, c.Fork = e.Session, false
	case "phase":
		if c.Status == StatusWorking || c.Status == StatusBlocked {
			c.phase = e.Phase
		}
	case "update":
		ms := a.msgs[id]
		msg := *e.Msg
		msg.Tools = reviewedTools(msg.Tools, c.modelApprovals)
		if n := len(ms); n > 0 && ms[n-1].Role == "assistant" {
			previous = ms[n-1].Tools
			ms[n-1] = msg
		} else {
			a.msgs[id] = append(ms, msg)
		}
	case "ask_done":
		for _, q := range append(slices.Clone(c.Asks), c.reviewing...) {
			if q.ID == e.AskID {
				resolved = append(resolved, q)
				if q.CallID != "" && q.ModelReviews.Approval() != nil && e.Decision == "allow" {
					if c.modelApprovals == nil {
						c.modelApprovals = map[string]agent.Reviews{}
					}
					c.modelApprovals[q.CallID] = q.ModelReviews
					if ms := a.msgs[id]; len(ms) > 0 && ms[len(ms)-1].Role == "assistant" {
						last := &ms[len(ms)-1]
						last.Tools = reviewedTools(last.Tools, c.modelApprovals)
					}
				}
				break
			}
		}
		done := func(q Ask) bool { return q.ID == e.AskID }
		c.Asks = slices.DeleteFunc(slices.Clone(c.Asks), done)
		c.reviewing = slices.DeleteFunc(slices.Clone(c.reviewing), done)
		if len(c.Asks) == 0 && c.Status == StatusBlocked {
			c.set(StatusWorking)
		}
	case "end":
		resolved, abandoned = append(slices.Clone(c.Asks), c.reviewing...), c.held
		c.held, c.reviewing, c.modelApprovals = nil, nil, nil
		// Calls still under review join the cards when their review ends,
		// unless the turn failed.
		if e.Err != "" || e.Stopped || c.Scheduled && (c.Limited || c.QuotaPause != "") {
			abandoned = append(abandoned, c.reviewingCalls...)
			c.reviewingCalls = nil
		}
		a.finishing.Store(id, true)
		c.Asks, c.Unseen, c.SeenAt = nil, true, 0
		for _, t := range e.Turns {
			t.Time, t.Agent = c.Updated, c.Agent
			if a.usagePending == nil {
				a.usagePending = map[string][]Turn{}
			}
			a.usagePending[id] = append(a.usagePending[id], t)
			c.Cost += t.Cost
			c.CostUnknown = c.CostUnknown || t.CostUnknown
			c.Tokens += t.Tokens()
			c.Counts.add(t)
			c.Billing = t.Billing
		}
		if e.Totals != nil {
			c.Totals = e.Totals
		}
		if e.Context > 0 {
			c.Context, c.ContextAt = e.Context, nowMs()
		}
		switch {
		case c.Scheduled && (c.QuotaPause != "" || c.Limited):
			if c.QuotaPause == "" {
				c.QuotaPause = "Provider quota rejected"
			}
			c.set(StatusInterrupted)
		case e.Err != "":
			c.Error = e.Err
			c.set(StatusFailed)
		case e.Stopped:
			c.set(StatusInterrupted)
		default:
			c.set(StatusIdle)
			c.Calls = append(c.Calls, abandoned...)
			abandoned = nil
			ready = c.readyCalls()
			if ms := a.msgs[id]; len(ms) > 0 && ms[len(ms)-1].Role == "assistant" {
				c.Proposal = turnProposal(&a.proposed, ms[len(ms)-1])
			}
		}
	}
	a.mu.Unlock()
	a.expireHeld(id, abandoned)
	for _, q := range resolved {
		decision, source := e.Decision, "human"
		if decision == "" {
			decision, source = "expired", "lifecycle"
		} else if decision == "allow" && q.ModelReviews.Approval() != nil {
			source = "model"
		}
		a.resolveTool(id, q, decision, source)
	}
	if e.Kind == "update" {
		for i, tool := range e.Msg.Tools {
			started := i >= len(previous) || tool.ID != previous[i].ID
			if started || tool.End != 0 && previous[i].End == 0 {
				a.observeTool(id, tool, started)
			}
		}
		a.streamed(id)
	} else if e.Kind == "phase" {
		a.streamed(id)
	} else {
		a.publish(id)
	}
	if e.Kind == "end" {
		// Persistence also calls Runner.Raw, which may need this adapter's
		// protocol reader. Let its Event callback return before waiting on RPC.
		// afterTurn saves the pending usage together with the chat snapshot.
		go a.afterTurn(id)
	}
	if ready != nil {
		go a.finishCalls(id, ready)
	}
}

// afterTurn formats and checks what the agent changed, then records the turn.
func (a *App) afterTurn(id string) {
	defer a.workChanged()
	defer a.finishing.Delete(id)
	defer a.useSandbox(id)()
	c, _ := a.chat(id)
	p, ok := a.project(c.Project)
	if !ok {
		return
	}
	if c.Worktree != "" && c.open() {
		a.noteCommits(id, c.Worktree, p.Base)
	}
	a.persist(id, "turn")
	start, ideated := a.turnStart.LoadAndDelete(id)
	if a.quotaFallback(id) {
		return
	}
	if c.Worktree == "" || !c.open() || c.QuotaPause != "" {
		return
	}
	// An ideating turn has nothing to check or fix unless it committed anyway,
	// in which case its commits land like an implementing turn's.
	if ideated && !ideaCommitted(c.Worktree, start.(string)) {
		a.checkIdea(id, c.Worktree, start.(string))
		return
	}
	// Formatters would race the agent's commit, and the commit runs the checks.
	if dirty(c.Worktree) && a.nudgeCommit(id) {
		return
	}
	if changed(c.Worktree, p.Base) {
		dir := filepath.Join(c.Worktree, p.Path)
		setupErr := a.waitSetup(id)
		result := a.chatChecks(c, p, dir, true)
		a.addCommitSize(&result, p, c.Worktree)
		a.addCommitRules(&result, p, c.Worktree)
		if setupErr != "" {
			result.OK = false
			result.Steps = append(result.Steps, CheckStep{Step: "setup", Output: setupErr})
		}
		result.Warnings = append(result.Warnings, commitDescriptionWarnings(c.Worktree, p.Base)...)
		a.mu.Lock()
		if live := a.chats[id]; live != nil {
			live.Checks = &result
		}
		a.mu.Unlock()
		a.publish(id)
		a.persist(id, "checks")
		if !result.OK {
			a.autoFix(id, result)
			return
		}
	}
	a.finishTask(id, c.Worktree)
	a.autoMerge(id, p)
}

// autoMerge merges after a turn that fixed a failed merge, or that committed
// in a project that merges every turn, once that turn left nothing for the
// person: no question, no uncommitted work.
func (a *App) autoMerge(id string, p Project) {
	c, ok := a.chat(id)
	if !ok || c.Role == roleGuide || !c.MergeRetry && (!p.MergeTurns || c.Project == chatsProject || !changed(c.Worktree, p.Base)) || dirty(c.Worktree) {
		return
	}
	a.mu.Lock()
	live := a.chats[id]
	merge := live != nil && (live.MergeRetry || p.MergeTurns) && live.Status == StatusIdle && live.Proposal == nil && len(live.Asks) == 0
	if merge {
		live.MergeRetry = false
	}
	a.mu.Unlock()
	if merge {
		if _, err := a.merge(id, true); err != nil {
			log.Printf("auto-merge %s: %v", id, err)
			return
		}
		a.closeMerged(id)
	}
}

// closeMerged ends a chat whose turn just merged everything, in a project that
// closes chats once merged, unless something there still waits on the person.
// Reopen brings it back to follow up.
func (a *App) closeMerged(id string) {
	err := a.closeWhen(id, func(c Chat) bool {
		p, _ := a.project(c.Project)
		return p.AutoClose && c.Status == StatusIdle && c.Proposal == nil && len(c.Asks) == 0 &&
			len(c.Commits) > 0 && c.Landed == len(c.Commits) && !dirty(c.Worktree)
	})
	if err != nil {
		log.Printf("auto-close %s: %v", id, err)
	}
}

// autoFix hands failed checks back to the agent, a limited number of times so
// two agents' worth of disagreement can't loop forever.
func (a *App) autoFix(id string, result CheckResult) {
	a.mu.Lock()
	live := a.chats[id]
	if live == nil || live.Status != StatusIdle || live.AutoFixes >= a.cfg.AutoFixRounds {
		a.mu.Unlock()
		return
	}
	live.AutoFixes++
	a.mu.Unlock()
	if _, err := a.send(id, Reply{Text: checkFailures("exo's checks failed after your last turn.", result)}, true); err != nil {
		log.Printf("auto-fix %s: %v", id, err)
	}
}

// mergeFix hands a failed merge to the agent, under auto-fix's limit, and
// marks the chat to merge again when the fix is done. An ideating chat
// switches to implementing for the fix.
func (a *App) mergeFix(id, text string) {
	a.mu.Lock()
	live := a.chats[id]
	if live == nil || !live.open() || live.Status == StatusWorking || live.Status == StatusBlocked || live.AutoFixes >= a.cfg.AutoFixRounds {
		a.mu.Unlock()
		return
	}
	live.AutoFixes++
	live.MergeRetry = true
	if live.ideating() {
		live.Mode, live.Task, live.Stray = ModeImplement, true, false
		live.recordApproval(approval("merge-repair", text))
	}
	a.mu.Unlock()
	if _, err := a.send(id, Reply{Text: text}, true); err != nil {
		log.Printf("merge fix %s: %v", id, err)
	}
}

func conflictFix(base string, files []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Merging this chat into %[1]s failed: your branch conflicts with %[1]s", base)
	if len(files) > 0 {
		fmt.Fprintf(&b, " in %s", strings.Join(files, ", "))
	}
	fmt.Fprintf(&b, ". Run `git rebase %[1]s` in your worktree. At each stop, resolve the conflicts keeping what both sides meant, "+
		"`git add` the files and run `GIT_EDITOR=true git rebase --continue`. "+
		"If it stops on commit after commit, run `git rebase --abort`, squash your commits into one with "+
		"`git reset --soft $(git merge-base %[1]s HEAD)` and a commit, then rebase that. "+
		"exo merges again when your turn ends.", base)
	return b.String()
}

func checkFailures(header string, result CheckResult) string {
	var b strings.Builder
	b.WriteString(header + " Fix these, keeping behavior the same.\n")
	for _, s := range result.Steps {
		if !s.OK {
			fmt.Fprintf(&b, "\n%s:\n%s\n", strings.TrimSpace(s.Lang+" "+s.Step), tail(s.Output, outputTail))
		}
	}
	return b.String()
}

func changed(dir, base string) bool {
	return dirty(dir) || ahead(dir, base)
}

// ahead reports commits on the branch that the base doesn't have.
func ahead(dir, base string) bool {
	n, err := gitLine(dir, "rev-list", "--count", base+"..HEAD", "--")
	return err == nil && n != "0"
}

func (a *App) redactor(p Project, worktree string) *redact.Redactor {
	return redact.New(readSecrets(), p.Dir(), worktree)
}

func (a *App) persist(id, why string) bool {
	l := repoLock("history:" + id)
	l.Lock()
	defer l.Unlock()
	a.mu.Lock()
	live := a.chats[id]
	if live == nil {
		a.mu.Unlock()
		return false
	}
	if live.Ref == "" {
		live.Ref = newChatRef()
	}
	c := *live
	var msgs []Msg
	if cached, loaded := a.msgs[id]; loaded {
		msgs = append([]Msg{}, cached...)
	}
	pending := append([]Turn(nil), a.usagePending[id]...)
	a.mu.Unlock()
	p, ok := a.project(c.Project)
	if !ok {
		return false
	}
	r := a.redactor(p, c.Worktree)
	dir := chatAssetsDir(id)
	for i := range msgs {
		if msgs[i].Role != "assistant" {
			continue
		}
		original := msgs[i].Text
		msgs[i].Text = captureMessageImages(c, dir, original)
		a.mu.Lock()
		if i < len(a.msgs[id]) && a.msgs[id][i].Text == original {
			a.msgs[id][i].Text = msgs[i].Text
		}
		a.mu.Unlock()
	}
	c, msgs, err := redactChat(c, msgs, r, dir)
	if err != nil {
		log.Printf("redact history %s: %v", id, err)
		return false
	}
	rdata, err := historyRecord(c, msgs, nil)
	if err == nil {
		for _, t := range pending {
			b, e := json.Marshal(t)
			if e != nil {
				err = e
				break
			}
			rdata.AppendUsage = append(rdata.AppendUsage, b)
		}
	}
	if err == nil {
		var db *history.Store
		db, err = a.historyDB()
		if err == nil {
			err = db.Save(id, rdata)
		}
	}
	if err != nil {
		log.Printf("log %s: %v", id, err)
		return false
	}
	if len(pending) > 0 {
		a.mu.Lock()
		a.usagePending[id] = a.usagePending[id][len(pending):]
		if len(a.usagePending[id]) == 0 {
			delete(a.usagePending, id)
		}
		a.mu.Unlock()
	}
	if run := a.runners[c.Agent]; run != nil && c.Session != "" {
		if name, data, err := run.Raw(a.agentChat(c)); err == nil && len(data) > 0 {
			path := filepath.Join(dir, "raw", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
				if err := os.WriteFile(path, cleanRaw(data, dir, r), 0o600); err != nil {
					log.Printf("raw log %s: %v", id, err)
				}
			}
		}
	}
	return true
}

func (a *App) Answer(id, call string, ans Answer) error {
	if !ans.Valid() {
		return errors.New("invalid approval decision")
	}
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	if slices.ContainsFunc(c.Asks, func(q Ask) bool { return q.ID == call }) {
		return a.runners[c.Agent].Answer(a.agentChat(c), call, ans)
	}
	return a.Decide(id, call, ans.Decision == "allow")
}

func (a *App) Stop(id string) error {
	lock := repoLock("chat:" + id)
	lock.Lock()
	defer lock.Unlock()
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	// A person taking over also cancels a pending automatic resume.
	a.mu.Lock()
	live := a.chats[id]
	live.MergeRetry = false
	live.Scheduled, live.QuotaPause = false, ""
	a.mu.Unlock()
	err := a.runners[c.Agent].Stop(a.agentChat(c))
	if c.Scheduled {
		a.publish(id)
		a.persist(id, "manual stop")
	}
	return err
}

func (a *App) MarkSeen(id string) {
	a.mu.Lock()
	c, ok := a.chats[id]
	changed := ok && c.Unseen
	if changed {
		c.Unseen, c.SeenAt = false, nowMs()
	}
	a.mu.Unlock()
	if changed {
		a.publish(id)
		go a.persist(id, "seen")
	}
}

// startExpiry closes read, unanswered chats once a minute. See expireChats.
// expiryEvery is how often exo closes chats whose lifetime has run out.
const expiryEvery = time.Minute

func (a *App) startExpiry() {
	go func() {
		for range time.Tick(expiryEvery) {
			a.expireChats(nowMs())
			a.stopIdleSandboxes(time.Now())
		}
	}()
}

// expireChats shelves chats whose last reply the person read over a lifetime
// ago without answering. Shelving keeps the branch and lands nothing, so
// nothing is lost or merged unseen, and the chat can be reopened.
func (a *App) expireChats(now int64) {
	for _, id := range a.staleChats(now) {
		if err := a.Shelve(id); err != nil {
			log.Printf("expire %s: %v", id, err)
		}
	}
}

func (a *App) staleChats(now int64) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	lifetime := int64(a.cfg.ChatLifetimeMinutes) * time.Minute.Milliseconds()
	if lifetime <= 0 {
		return nil
	}
	var stale []string
	for id, c := range a.chats {
		if c.QueueTask != "" || c.Role == roleGuide {
			continue
		}
		if slices.ContainsFunc(a.projects, func(p Project) bool { return p.Slug == c.Project && p.Archived }) {
			continue
		}
		waiting := c.Status == StatusIdle || c.Status == StatusInterrupted
		// A chat stays open while a pod it rented runs, so the pod keeps an owner.
		if c.open() && waiting && !c.Unseen && len(c.Asks) == 0 && c.SeenAt > 0 && now-c.SeenAt > lifetime && !a.runpod.renting(id) {
			stale = append(stale, id)
		}
	}
	return stale
}

// Merge lands a chat on its project's base branch: format, snapshot, rebase,
// check, fast-forward. If anything fails, the base is never touched, and a
// conflict or failed checks go to the agent to fix. See mergeFix.
func (a *App) Merge(id string) (Chat, error) {
	return a.merge(id, false)
}

// merge is Merge, or exo retrying it after a fix when auto is set. Only the
// person's own click restarts the auto-fix count.
func (a *App) merge(id string, auto bool) (Chat, error) {
	timing := timeLifecycle(id, "merge")
	defer timing.done()
	// Serialize operations on this chat, without blocking other chats' checks.
	chatLock := repoLock("chat:" + id)
	chatLock.Lock()
	defer chatLock.Unlock()
	if !auto {
		a.mu.Lock()
		if live := a.chats[id]; live != nil {
			live.AutoFixes, live.MergeRetry = 0, false
		}
		a.mu.Unlock()
	}
	c, ok := a.chat(id)
	if !ok {
		return c, errors.New("no such chat")
	}
	if !c.open() {
		return c, errors.New("this chat has ended")
	}
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		return c, errors.New("stop the agent before merging")
	}
	if c.Project == chatsProject {
		return c, errors.New("add this conversation to a project instead of merging the Chats workspace")
	}
	if c.Role == roleGuide {
		return c, errors.New("the project guide cannot merge")
	}
	p, _ := a.project(c.Project)
	if !changed(c.Worktree, p.Base) {
		return c, errors.New("nothing to merge")
	}
	l := repoLock(p.Repo)
	dir := filepath.Join(c.Worktree, p.Path)
	failFix := func(err error, fix string) (Chat, error) {
		a.mu.Lock()
		if live := a.chats[id]; live != nil {
			live.Error, live.Updated = err.Error(), nowMs()
		}
		a.mu.Unlock()
		a.publish(id)
		a.persist(id, "merge failed")
		if fix != "" {
			go a.mergeFix(id, fix)
		}
		c, _ = a.chat(id)
		return c, err
	}
	fail := func(err error) (Chat, error) { return failFix(err, "") }
	if setupErr := a.waitSetup(id); setupErr != "" {
		return fail(errors.New(setupErr))
	}
	timing.phase("wait-setup")
	formatted := a.chatCheckSteps(c, p, dir, true, true)
	timing.phase("format")
	if !formatted.OK {
		a.mu.Lock()
		a.chats[id].Checks = &formatted
		a.mu.Unlock()
		return failFix(errors.New("autoformat failed, so nothing was merged"),
			checkFailures("Merging this chat failed during autoformat. exo merges again when your turn ends.", formatted))
	}
	if err := snapshot(c.Worktree, clip(a.redactor(p, c.Worktree).Clean(c.Title), p.Commits.titleMax()), p.Commits); err != nil {
		return fail(err)
	}
	timing.phase("snapshot")
	// Land on GitHub's latest, so the push afterwards is a fast-forward.
	if p.Sync {
		a.syncProject(p, syncTimeout, false)
		timing.phase("sync")
	}
	// Checks run on a pinned base outside the repo lock. If another chat lands
	// meanwhile, rebase and validate again rather than publishing stale checks.
	for attempt := 0; attempt < 3; attempt++ {
		l.Lock()
		from, err := gitLine(p.Repo, "rev-parse", p.Base)
		l.Unlock()
		if err != nil {
			return fail(err)
		}
		sha, err := land(from, c.Worktree, p.Commits)
		timing.phase("rebase")
		if conflict := (*conflictError)(nil); errors.As(err, &conflict) {
			return failFix(err, conflictFix(p.Base, conflict.files))
		}
		if err != nil {
			return fail(err)
		}
		result := a.chatChecks(c, p, dir, false)
		a.addCommitSize(&result, p, c.Worktree)
		a.addCommitRules(&result, p, c.Worktree)
		timing.phase("validate")
		a.mu.Lock()
		a.chats[id].Checks = &result
		a.mu.Unlock()
		if !result.OK {
			return failFix(errors.New("checks failed after rebasing, so nothing was merged"),
				checkFailures("Merging this chat failed: exo's checks failed on your branch rebased onto "+p.Base+
					". exo merges again when your turn ends.", result))
		}
		sha = a.plotOnMerge(p, c.Worktree, sha)
		timing.phase("plot")
		l.Lock()
		current, err := gitLine(p.Repo, "rev-parse", p.Base)
		if err == nil && current != from {
			l.Unlock()
			timing.phase("base-changed-retry")
			continue
		}
		if err == nil {
			err = advanceFrom(p.Repo, p.Base, sha, from)
		}
		l.Unlock()
		timing.phase("advance")
		if err != nil {
			return fail(err)
		}
		a.noteCommits(id, c.Worktree, from)
		a.landed(id, sha)
		timing.phase("publish-and-persist")
		a.restartOnMerge(p, from, sha)
		if p.Sync {
			go a.syncProject(p, syncTimeout, false)
		}
		c, _ = a.chat(id)
		return c, nil
	}
	return fail(errors.New("the base changed during merge checks three times; retry Merge"))
}

// Close ends a chat and lands what it committed. The merge is the same one the
// Merge button runs, so a failure leaves the chat open with the error and the
// agent fixing it. A chat whose branch has no commits past the base is shelved
// instead: uncommitted edits alone never land, and the branch stays.
func (a *App) Close(id string) error {
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	p, _ := a.project(c.Project)
	if !c.open() || c.Role == roleGuide || c.Project == chatsProject || !ahead(c.Worktree, p.Base) {
		return a.Shelve(id)
	}
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		return errors.New("stop the agent before closing, or shelve the chat to keep its branch unmerged")
	}
	if _, err := a.merge(id, false); err != nil {
		return err
	}
	chatLock := repoLock("chat:" + id)
	chatLock.Lock()
	defer chatLock.Unlock()
	c, ok = a.chat(id)
	if !ok || !c.open() {
		return errors.New("this chat has ended")
	}
	_ = a.runners[c.Agent].Stop(a.agentChat(c))
	a.finish(id, StatusMerged, c.Commit)
	return nil
}

// Shelve ends a chat without merging. The branch stays, so the work is
// recoverable and Reopen can bring it back; only the worktree goes.
func (a *App) Shelve(id string) error { return a.closeWhen(id, nil) }

// closeWhen is Shelve, skipped unless accept takes the chat as it is once the
// chat's operations are serialized.
func (a *App) closeWhen(id string, accept func(Chat) bool) error {
	chatLock := repoLock("chat:" + id)
	chatLock.Lock()
	defer chatLock.Unlock()
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	if !c.open() {
		return errors.New("this chat has ended")
	}
	if accept != nil && !accept(c) {
		return nil
	}
	p, _ := a.project(c.Project)
	_ = a.runners[c.Agent].Stop(a.agentChat(c))
	if err := snapshot(c.Worktree, "exo: closed with uncommitted work", p.Commits); err != nil {
		return err
	}
	a.noteCommits(id, c.Worktree, p.Base)
	a.finish(id, StatusClosed, "")
	return nil
}

// Reopen brings a closed chat back on the branch Close kept. The worktree
// returns to the same path, so the agent resumes its session there.
func (a *App) Reopen(id string) (Chat, error) {
	chatLock := repoLock("chat:" + id)
	chatLock.Lock()
	defer chatLock.Unlock()
	a.waitCleanup(id)
	c, ok := a.chat(id)
	if !ok {
		return c, errors.New("no such chat")
	}
	if c.Status != StatusClosed && c.Status != StatusMerged {
		return c, errors.New("only ended chats can be reopened")
	}
	p, ok := a.project(c.Project)
	if !ok {
		return c, errors.New("no such project")
	}
	msgs, err := a.chatMessages(id)
	if err != nil {
		return c, err
	}
	if c.Status == StatusMerged {
		if _, err := git(p.Repo, "branch", c.Branch, p.Base); err != nil {
			return c, err
		}
	}
	if !branchExists(p.Repo, c.Branch) {
		return c, fmt.Errorf("branch %s is gone, so this chat can only be read", c.Branch)
	}
	dir, err := reopenWorktree(p, id, c.Branch)
	if err != nil {
		return c, err
	}
	if agent.Kinds[c.Agent].AgentsFile {
		if err := linkAgentsFiles(p.Repo, dir); err != nil {
			log.Printf("link AGENTS.md for %s: %v", id, err)
		}
	}
	a.mu.Lock()
	live := a.chats[id]
	a.msgs[id] = msgs
	live.Worktree = dir
	live.QuotaPause, live.Scheduled = "", false
	if live.Status == StatusMerged {
		live.Commit, live.Commits, live.Landed = "", nil, 0
	}
	live.set(StatusIdle)
	a.seat(live)
	// A stale SeenAt would let expiry close it again within the minute.
	live.SeenAt, live.Updated = 0, nowMs()
	snap := *live
	a.mu.Unlock()
	a.startSetup(id, p, filepath.Join(dir, p.Path))
	a.publish(id)
	a.persist(id, "reopened")
	return snap, nil
}

// noteCommits records the branch's commits on the chat, after those it
// already landed. finish and persist save them along with the rest of the chat.
func (a *App) noteCommits(id, dir, base string) {
	commits := chatCommits(dir, base)
	a.mu.Lock()
	if live := a.chats[id]; live != nil {
		live.Commits = append(slices.Clone(live.Commits[:live.Landed]), commits...)
	}
	a.mu.Unlock()
	a.publish(id)
}

// landed records a merge. The chat stays open on its worktree, which is now at
// the base, so later turns can commit and merge again.
func (a *App) landed(id, commit string) {
	defer a.workChanged()
	a.mu.Lock()
	c := a.chats[id]
	now := nowMs()
	c.Commits = slices.Clone(c.Commits)
	for i := c.Landed; i < len(c.Commits); i++ {
		c.Commits[i].LandedAt = now
	}
	c.Commit, c.Landed, c.Error, c.Updated = commit, len(c.Commits), "", now
	c.Task = false
	if c.approved() {
		done := *c.Approval
		done.Completed = now
		c.Approval = &done
	}
	task := c.QueueTask
	a.mu.Unlock()
	if task != "" {
		a.completeWork(task)
	}
	a.publish(id)
	a.persist(id, StatusMerged)
}

func (a *App) finish(id, status, commit string) {
	defer a.workChanged()
	done := make(chan struct{})
	a.cleanups.Store(id, done)
	a.mu.Lock()
	c := a.chats[id]
	c.Commit, c.Unseen, c.Error, c.Updated = commit, false, "", nowMs()
	c.set(status)
	c.Mode, c.Task = "", false
	if c.approved() {
		done := *c.Approval
		if status == StatusMerged {
			done.Completed = nowMs()
		} else {
			done.Revoked = nowMs()
		}
		c.Approval = &done
	}
	asks, held := append(slices.Clone(c.Asks), c.reviewing...), slices.Concat(c.Calls, c.held, c.reviewingCalls)
	c.held, c.reviewing, c.reviewingCalls, c.modelApprovals = nil, nil, nil, nil
	c.Asks, c.Proposal, c.Calls = nil, nil, nil
	snap := *c
	run, sb := a.runners[c.Agent], a.sandbox(snap)
	a.mu.Unlock()
	for _, q := range asks {
		a.decideTool(id, q, "expired", "lifecycle")
	}
	a.expireHeld(id, held)
	a.publish(id)
	// Capture images and raw transcripts before teardown removes their source.
	saved := a.persist(id, status)
	go func() {
		defer close(done)
		timing := timeLifecycle(id, "cleanup")
		defer timing.done()
		// Dependency setup can still be using the workspace when a chat closes.
		a.waitSetup(id)
		run.Forget(id)
		sb.Remove(id)
		timing.phase("agent-sandbox")
		if p, ok := a.project(snap.Project); ok && snap.Worktree != "" {
			if status == StatusMerged {
				removeWorktree(p.Repo, snap.Worktree, snap.Branch)
			} else if _, err := git(p.Repo, "worktree", "remove", "--force", snap.Worktree); err != nil {
				log.Printf("cleanup chat=%s: %v", id, err)
			}
		}
		timing.phase("worktree")
		if saved {
			a.evictEndedMessages(id)
		}
	}()
}

// ChatView is an open chat as the sidebar and overview show it. Rank is its
// attention rank, or -1 when it needs no one.
type ChatView struct {
	Chat
	Rank   int    `json:"rank"`
	Reason string `json:"reason,omitempty"`
	Phase  *Phase `json:"phase,omitempty"`
}

// phaseView is a chat's phase as pages get it, or nil when it has none.
func phaseView(c *Chat) *Phase {
	if c.phase.Kind == "" {
		return nil
	}
	p := c.phase
	return &p
}

// OpenChats lists open chats in the order they started, so rows stay put while
// agents report and a new chat goes last.
func (a *App) OpenChats() []ChatView {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []ChatView{}
	for _, c := range a.chats {
		if !c.open() {
			continue
		}
		rank, why := attention(c)
		out = append(out, ChatView{*c, rank, why, phaseView(c)})
	}
	slices.SortFunc(out, func(x, y ChatView) int {
		return cmp.Or(cmp.Compare(x.Created, y.Created), strings.Compare(x.ID, y.ID))
	})
	return out
}

// attention ranks what needs a person: blocked first, then anything broken,
// then finished work nobody has looked at. Working chats need no one.
func attention(c *Chat) (int, string) {
	if !c.open() {
		return -1, ""
	}
	switch {
	case c.Status == StatusBlocked:
		return 0, "Needs an answer"
	case c.Status == StatusIdle && slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Decision == "" }):
		return 0, "Waiting on your approval"
	case c.Status == StatusIdle && c.Proposal != nil:
		return 0, "Waiting on your pick"
	case c.QuotaPause != "":
		return 0, c.QuotaPause
	case c.Status == StatusFailed && c.Limited:
		return 1, "Out of quota"
	case c.Status == StatusFailed:
		return 1, "Agent failed"
	case c.Error != "":
		return 1, "Merge failed"
	case c.Status == StatusInterrupted && c.Unseen:
		return 1, "Interrupted"
	case c.Status == StatusIdle && c.Checks != nil && !c.Checks.OK:
		return 2, "Checks failed"
	case c.Status == StatusIdle && c.Unseen && c.Checks != nil && len(c.Checks.Warnings) > 0:
		return 3, "Finished, README may be stale"
	case c.Status == StatusIdle && c.Unseen:
		return 3, "Finished"
	}
	return -1, ""
}

// chatAt finds the open chat whose worktree holds dir.
func (a *App) chatAt(dir string) (Chat, Project, bool) {
	if !filepath.IsAbs(dir) {
		return Chat{}, Project{}, false
	}
	dir = filepath.Clean(dir)
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, c := range a.chats {
		if c.open() && c.Worktree != "" && (dir == c.Worktree || strings.HasPrefix(dir, c.Worktree+string(filepath.Separator))) {
			for _, p := range a.projects {
				if p.Slug == c.Project {
					return *c, p, true
				}
			}
		}
	}
	return Chat{}, Project{}, false
}

const browserGuide = "To check a page, start the repo's preview command from exo.json yourself with PORT set to a free loopback port. Use the Playwright MCP browser in this chat to inspect the page, its console and network, or take screenshots. Stop the preview when done. Never open or ask for the person's browser."

const plotGuide = `To show the person a plot, write a JSON spec to a file ending in .plot.json in the worktree and embed it like an image, ![caption](path/name.plot.json); exo saves a copy in the chat and draws it with zoom, log/linear toggles and series you can hide. Spec: {"title":"…","kind":"line|points|bars","x":{"label":"…","log":false,"time":false,"values":[…]},"y":{"label":"…","log":false},"series":[{"name":"…","y":[…],"x":[…],"kind":"…"}]}. Series use their own x, else x.values, else indices; null y leaves a gap; time x is Unix seconds. Write it from any language; don't install a plotting library for this.`

const folderGuidance = "When working in a folder, consult the applicable README and AGENTS.md guidance from the repository root down to that folder."

// agentGuide is the short briefing every agent gets about how exo works.
func agentGuide(checkPolicy string) string {
	return "Earlier chats are available through exo search and read_chat tools. Use them to find and read conversations; history is private SQLite storage, not repository files. " + checkPolicy +
		"Chats start out ideating, where you read and discuss but don't edit, and only the person switches to implementing. While implementing, commit your work before you end a turn. " +
		commitDescriptionGuidance + " " +
		"Keep READMEs limited to durable purpose, boundaries and rules; edit them only when those change, not because code changed. Put feature behavior in separate topic documents linked from the nearest README, and read only the topics relevant to your task. Use the generated file map rather than handwritten inventories. Group files by cohesive responsibility, keep implementation, tests and topic docs close, and extract folders or packages when they have clear ownership and dependency boundaries; avoid catch-all files and unrelated features sharing one document. " + folderGuidance + " " +
		"Everything you read stays in context and is paid for again on every later step, so grep first and read large files in sections. " +
		"Don't start a subagent for a lookup a few searches can answer, since it starts with no context and re-reads what you already have. " +
		browserGuide + " " + plotGuide + " " +
		"In a container, exo's host_run tool asks the person to run a script on their own machine, for what only it can do, such as macOS-only tools or the microphone. Each call waits for their approval, so use it rarely and put everything in one script.\n\n" +
		"To offer the person a choice, use exo's tools: propose for plans to implement, where picking one switches the chat to implementing it, and ask for clarifying questions. " +
		"Don't use your harness's own question or plan-approval tools. Give 1-3 plans or 1-5 clarification options, only as many as are really distinct. Order multiple plans along the short-term fix to long-term structural improvement spectrum, with broader options building on earlier ones; explain edit cost and mark the recommendation. " +
		"Keep the total writing about the same whatever the count: a single option gets about three paragraphs, five get a couple of sentences each. " +
		"Use exo queue to propose self-contained future work when a prerequisite displaces the original goal or the person explicitly defers it. Queue requests require human approval; they never authorize a new scope. Unlike ask/propose, queue does not end the turn: continue only within your existing approved scope. " +
		"End your turn right after ask or propose. The person's picks arrive as your next message, maybe with a note; where the note and an option disagree, follow the note."
}
