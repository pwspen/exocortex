package main

// A chat runs in its own worktree, always inside one project. Agents report
// through Events; everything else (attention, checks, logs) hangs off those,
// so the adapters stay small and interchangeable.

import (
	"crypto/rand"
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
)

type Tool struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
	Error  bool   `json:"error,omitempty"`
}

type Msg struct {
	Role   string   `json:"role"`
	Text   string   `json:"text"`
	Time   int64    `json:"time"`
	Model  string   `json:"model,omitempty"`
	Images []string `json:"images,omitempty"`
	Tools  []Tool   `json:"tools,omitempty"`
	// Auto marks a message exo sent, not the person.
	Auto bool `json:"auto,omitempty"`
}

type Image struct {
	Mime string `json:"mime"`
	Data string `json:"data"`
}

type Option struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

type Question struct {
	Key     string   `json:"key"`
	Text    string   `json:"text"`
	Options []Option `json:"options,omitempty"`
}

// Ask is something an agent is blocked on: a tool approval or a question.
type Ask struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"` // permission | question
	Tool      string     `json:"tool,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	Questions []Question `json:"questions,omitempty"`
}

type Answer struct {
	Decision string            `json:"decision"` // allow | always | deny
	Answers  map[string]string `json:"answers"`
}

// Chat statuses. "idle" with Unseen set is the "finished, not looked at" state.
const (
	StatusWorking     = "working"
	StatusBlocked     = "blocked"
	StatusIdle        = "idle"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
	StatusMerged      = "merged"
	StatusClosed      = "closed"
	StatusImported    = "imported" // read-only history until continued
)

type Chat struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	Project  string       `json:"project"`
	Slot     string       `json:"slot"`
	Agent    string       `json:"agent"`
	Model    string       `json:"model"`
	Session  string       `json:"session"`
	Branch   string       `json:"branch"`
	Worktree string       `json:"worktree"`
	Status   string       `json:"status"`
	Unseen   bool         `json:"unseen"`
	Error    string       `json:"error,omitempty"`
	Checks   *CheckResult `json:"checks,omitempty"`
	// AutoFixes counts failed-check rounds since the person last wrote.
	AutoFixes int     `json:"auto_fixes,omitempty"`
	Commit    string  `json:"commit,omitempty"`
	Cost      float64 `json:"cost"`
	// Billing says whether Cost is real money. See usage.go.
	Billing string `json:"billing,omitempty"`
	Tokens  int64  `json:"tokens,omitempty"`
	// Totals is the last reading of Claude Code's per-model counters, which keep
	// running across resumes.
	Totals map[string]Turn `json:"totals,omitempty"`
	// Limited means the agent stopped on a subscription limit.
	Limited bool  `json:"limited,omitempty"`
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
	Asks    []Ask `json:"asks,omitempty"`
	// Source is the Claude Code session an imported chat came from, and Origin
	// its git branch. Fork makes the next run a copy, leaving that session alone.
	Source string `json:"source,omitempty"`
	Origin string `json:"origin,omitempty"`
	Fork   bool   `json:"fork,omitempty"`
}

// agentBusy reports whether a chat other than except is mid-turn on this agent.
func (a *App) agentBusy(agent, except string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for id, c := range a.chats {
		if id != except && c.Agent == agent && (c.Status == StatusWorking || c.Status == StatusBlocked) {
			return true
		}
	}
	return false
}

// open reports whether the chat still has a live worktree.
func (c *Chat) open() bool {
	return c.Status != StatusMerged && c.Status != StatusClosed && c.Status != StatusImported
}

// Event is how an adapter reports. Msg replaces the current assistant message.
type Event struct {
	Kind    string // session | update | ask | ask_done | end
	Session string
	Msg     *Msg
	Ask     *Ask
	AskID   string
	Turns   []Turn
	Totals  map[string]Turn
	Err     string
	Stopped bool
}

// Runner is the agent backend. Nothing outside the adapters knows which one a
// chat uses, so adding Pi or Codex means adding one file.
type Runner interface {
	Send(c Chat, msgs []Msg, text string, images []Image) (session string, err error)
	Answer(c Chat, ask string, a Answer) error
	Stop(c Chat) error
	Forget(chatID string)
	Raw(c Chat) (name string, data []byte, err error)
}

type App struct {
	cfg      Config
	mu       sync.RWMutex
	projects []Project
	chats    map[string]*Chat
	msgs     map[string][]Msg
	turns    map[string][]Turn
	quota    Quota
	runners  map[string]Runner
	hub      *Hub
	loc      *LOCIndex
	deps     *DepIndex
	checking map[string]bool
	checks   map[string]*CheckResult
	reports  map[string]*CheckResult // import reports by folder
	setups   sync.Map                // chat id -> *worktreeSetup
	relaunch relaunchState
	boot     int64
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
	return *c, true
}

// loadChats rebuilds the chat list from the logs branch, which makes a logs
// checkout all a machine needs to see its history.
func (a *App) loadChats() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.projects {
		metas, _ := filepath.Glob(filepath.Join(logsDir(p.Repo), p.Slug, "*", "chat.json"))
		for _, path := range metas {
			var c Chat
			if err := readJSON(path, &c); err != nil {
				log.Print(err)
				continue
			}
			if c.Status == StatusWorking || c.Status == StatusBlocked {
				c.Status, c.Unseen = StatusInterrupted, true
			}
			msgs, err := readMessages(filepath.Dir(path))
			if err != nil {
				log.Print(err)
			}
			a.chats[c.ID], a.msgs[c.ID] = &c, msgs
			turns, err := readUsage(filepath.Dir(path))
			if errors.Is(err, os.ErrNotExist) {
				turns, err = pastTurns(&c), nil
			}
			if err != nil {
				log.Print(err)
			}
			a.turns[c.ID] = turns
		}
	}
}

func (a *App) slot(name string) (Slot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, s := range a.cfg.Roster {
		if s.Name == name {
			return s, nil
		}
	}
	if len(a.cfg.Roster) > 0 && name == "" {
		return a.cfg.Roster[0], nil
	}
	return Slot{}, fmt.Errorf("no roster slot %q", name)
}

func title(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > 72 {
		return string(r[:72]) + "…"
	}
	if line == "" {
		return "Image"
	}
	return line
}

func (a *App) NewChat(project, slotName, text string, images []Image) (Chat, error) {
	p, ok := a.project(project)
	if !ok {
		return Chat{}, fmt.Errorf("chats start inside a project: no project %q", project)
	}
	s, err := a.slot(slotName)
	if err != nil {
		return Chat{}, err
	}
	id := newID()
	branch, dir, err := createWorktree(p, id, p.Base)
	if err != nil {
		return Chat{}, err
	}
	now := nowMs()
	c := &Chat{ID: id, Title: title(text), Project: p.Slug, Slot: s.Name, Agent: s.Agent, Model: s.Model,
		Branch: branch, Worktree: dir, Status: StatusIdle, Created: now, Updated: now}
	a.mu.Lock()
	a.chats[id] = c
	a.mu.Unlock()
	if s.Agent == "opencode" {
		if err := linkAgentsFiles(p.Repo, dir); err != nil {
			log.Printf("link AGENTS.md for %s: %v", id, err)
		}
	}
	// Worktrees start without node_modules or a venv.
	setup := &worktreeSetup{done: make(chan struct{})}
	a.setups.Store(id, setup)
	go func() {
		defer close(setup.done)
		setup.err = setupWorktree(filepath.Join(dir, p.Path))
	}()
	return a.Send(id, text, images)
}

// Send is a message from the person.
func (a *App) Send(id, text string, images []Image) (Chat, error) {
	return a.send(id, text, images, false)
}

func (a *App) send(id, text string, images []Image, auto bool) (Chat, error) {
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
	p, _ := a.project(c.Project)
	m := Msg{Role: "user", Text: text, Time: nowMs(), Auto: auto}
	dir := chatLogDir(p, id)
	for _, img := range images {
		name, err := saveImage(dir, img)
		if err != nil {
			return c, err
		}
		m.Images = append(m.Images, name)
	}
	a.mu.Lock()
	prior := append([]Msg(nil), a.msgs[id]...)
	a.msgs[id] = append(a.msgs[id], m)
	live := a.chats[id]
	live.Status, live.Error, live.Unseen, live.Limited, live.Updated = StatusWorking, "", false, false, nowMs()
	if !auto {
		live.AutoFixes = 0
	}
	snap := *live
	a.mu.Unlock()
	a.publish(id)
	session, err := a.runners[c.Agent].Send(snap, prior, text, images)
	if err != nil {
		a.event(id, Event{Kind: "end", Err: err.Error()})
		return snap, err
	}
	a.mu.Lock()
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
	a.mu.Lock()
	c, ok := a.chats[id]
	if !ok {
		a.mu.Unlock()
		return
	}
	c.Updated = nowMs()
	switch e.Kind {
	case "session":
		c.Session, c.Fork = e.Session, false
	case "update":
		ms := a.msgs[id]
		if n := len(ms); n > 0 && ms[n-1].Role == "assistant" {
			ms[n-1] = *e.Msg
		} else {
			a.msgs[id] = append(ms, *e.Msg)
		}
	case "ask":
		c.Asks = append(c.Asks, *e.Ask)
		c.Status, c.Unseen = StatusBlocked, true
	case "ask_done":
		c.Asks = slices.DeleteFunc(c.Asks, func(q Ask) bool { return q.ID == e.AskID })
		if len(c.Asks) == 0 && c.Status == StatusBlocked {
			c.Status = StatusWorking
		}
	case "end":
		c.Asks, c.Unseen = nil, true
		for _, t := range e.Turns {
			t.Time = c.Updated
			a.turns[id] = append(a.turns[id], t)
			c.Cost += t.Cost
			c.Tokens += t.tokens()
			c.Billing = t.Billing
		}
		if e.Totals != nil {
			c.Totals = e.Totals
		}
		switch {
		case e.Err != "":
			c.Status, c.Error = StatusFailed, e.Err
		case e.Stopped:
			c.Status = StatusInterrupted
		default:
			c.Status = StatusIdle
		}
	}
	a.mu.Unlock()
	a.publish(id)
	if e.Kind == "end" {
		go a.afterTurn(id)
	}
}

// afterTurn formats and checks what the agent changed, then records the turn.
func (a *App) afterTurn(id string) {
	c, _ := a.chat(id)
	p, ok := a.project(c.Project)
	if !ok {
		return
	}
	a.persist(id, "turn")
	if c.Worktree == "" || !c.open() {
		return
	}
	if changed(c.Worktree, p.Base) {
		dir := filepath.Join(c.Worktree, p.Path)
		setupErr := a.waitSetup(id)
		result := a.runChecks(p, dir, true)
		if setupErr != "" {
			result.OK = false
			result.Steps = append(result.Steps, CheckStep{"", "setup", false, setupErr})
		}
		result.Warnings = staleReadmes(dir, p.Base)
		a.mu.Lock()
		if live := a.chats[id]; live != nil {
			live.Checks = &result
		}
		a.mu.Unlock()
		a.publish(id)
		a.persist(id, "checks")
		if !result.OK && !p.Grace {
			a.autoFix(id, result)
		}
	}
}

func (a *App) waitSetup(id string) string {
	if v, ok := a.setups.Load(id); ok {
		s := v.(*worktreeSetup)
		<-s.done
		return s.err
	}
	return ""
}

// autoFix hands failed checks back to the agent, a limited number of times so
// two agents' worth of disagreement can't loop forever. Grace-period projects
// skip this: their failures are older than the chat, and aren't its job.
func (a *App) autoFix(id string, result CheckResult) {
	a.mu.Lock()
	live := a.chats[id]
	if live == nil || live.Status != StatusIdle || live.AutoFixes >= a.cfg.AutoFixRounds {
		a.mu.Unlock()
		return
	}
	live.AutoFixes++
	a.mu.Unlock()
	if _, err := a.send(id, checkFailures(result), nil, true); err != nil {
		log.Printf("auto-fix %s: %v", id, err)
	}
}

func checkFailures(result CheckResult) string {
	var b strings.Builder
	b.WriteString("exo's checks failed after your last turn. Fix these, keeping behavior the same.\n")
	for _, s := range result.Steps {
		if !s.OK {
			fmt.Fprintf(&b, "\n%s:\n%s\n", strings.TrimSpace(s.Lang+" "+s.Step), tail(s.Output, 3000))
		}
	}
	return b.String()
}

func changed(dir, base string) bool {
	if dirty(dir) {
		return true
	}
	n, err := gitLine(dir, "rev-list", "--count", base+"..HEAD", "--")
	return err == nil && n != "0"
}

func (a *App) redactor(p Project, worktree string) *Redactor {
	return newRedactor(p.Dir(), worktree)
}

func (a *App) persist(id, why string) {
	c, ok := a.chat(id)
	if !ok {
		return
	}
	p, ok := a.project(c.Project)
	if !ok {
		return
	}
	a.mu.RLock()
	msgs := append([]Msg(nil), a.msgs[id]...)
	turns := append([]Turn(nil), a.turns[id]...)
	a.mu.RUnlock()
	r := a.redactor(p, c.Worktree)
	dir := chatLogDir(p, id)
	if err := writeChat(p, c, msgs, r); err != nil {
		log.Printf("log %s: %v", id, err)
		return
	}
	if err := writeUsage(dir, turns); err != nil {
		log.Printf("usage log %s: %v", id, err)
	}
	if run := a.runners[c.Agent]; run != nil && c.Session != "" {
		if name, data, err := run.Raw(c); err == nil && len(data) > 0 {
			path := filepath.Join(dir, "raw", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				if err := os.WriteFile(path, cleanRaw(data, dir, r), 0o644); err != nil {
					log.Printf("raw log %s: %v", id, err)
				}
			}
		}
	}
	if err := commitLogs(p.Repo, fmt.Sprintf("%s %s: %s", id, why, r.Clean(c.Title))); err != nil {
		log.Printf("commit logs %s: %v", id, err)
	}
}

func (a *App) Answer(id, ask string, ans Answer) error {
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	if err := a.runners[c.Agent].Answer(c, ask, ans); err != nil {
		return err
	}
	a.event(id, Event{Kind: "ask_done", AskID: ask})
	return nil
}

func (a *App) Stop(id string) error {
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	return a.runners[c.Agent].Stop(c)
}

func (a *App) MarkSeen(id string) {
	a.mu.Lock()
	c, ok := a.chats[id]
	changed := ok && c.Unseen
	if changed {
		c.Unseen = false
	}
	a.mu.Unlock()
	if changed {
		a.publish(id)
	}
}

// Merge lands a chat on its project's base branch: format, snapshot, rebase,
// check, fast-forward. If anything fails, the base is never touched.
func (a *App) Merge(id string) (Chat, error) {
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
	p, _ := a.project(c.Project)
	l := repoLock(p.Repo)
	l.Lock()
	defer l.Unlock()
	dir := filepath.Join(c.Worktree, p.Path)
	fail := func(err error) (Chat, error) {
		a.mu.Lock()
		if live := a.chats[id]; live != nil {
			live.Error, live.Updated = err.Error(), nowMs()
		}
		a.mu.Unlock()
		a.publish(id)
		a.persist(id, "merge failed")
		return c, err
	}
	a.waitSetup(id)
	a.runChecks(p, dir, true)
	if err := snapshot(c.Worktree, a.redactor(p, c.Worktree).Clean(c.Title)); err != nil {
		return fail(err)
	}
	sha, err := land(p.Repo, p.Base, c.Worktree, c.Branch)
	if err != nil {
		return fail(err)
	}
	result := a.runChecks(p, dir, false)
	a.mu.Lock()
	a.chats[id].Checks = &result
	a.mu.Unlock()
	if !result.OK && !p.Grace {
		return fail(errors.New("checks failed after rebasing, so nothing was merged"))
	}
	if result.OK {
		a.endGrace(p.Slug)
	}
	sha = a.plotOnMerge(p, c.Worktree, sha)
	if err := advance(p.Repo, p.Base, sha); err != nil {
		return fail(err)
	}
	a.finish(id, StatusMerged, sha)
	removeWorktree(p.Repo, c.Worktree, c.Branch)
	c, _ = a.chat(id)
	return c, nil
}

// Close ends a chat without merging. The branch stays, so the work is
// recoverable; only the worktree goes.
func (a *App) Close(id string) error {
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	if !c.open() {
		return errors.New("this chat has ended")
	}
	p, _ := a.project(c.Project)
	_ = a.runners[c.Agent].Stop(c)
	if err := snapshot(c.Worktree, "exo: closed with uncommitted work"); err != nil {
		return err
	}
	a.finish(id, StatusClosed, "")
	if _, err := git(p.Repo, "worktree", "remove", "--force", c.Worktree); err != nil {
		return err
	}
	return nil
}

func (a *App) finish(id, status, commit string) {
	a.mu.Lock()
	c := a.chats[id]
	c.Status, c.Commit, c.Unseen, c.Error, c.Updated = status, commit, false, "", nowMs()
	c.Asks = nil
	run := a.runners[c.Agent]
	a.mu.Unlock()
	run.Forget(id)
	a.publish(id)
	a.persist(id, status)
}

// AttentionItem is one entry in the cross-project queue.
type AttentionItem struct {
	Rank   int    `json:"rank"`
	Reason string `json:"reason"`
	Chat   Chat   `json:"chat"`
}

// Attention orders what needs a person: blocked first, then anything broken,
// then finished work nobody has looked at. Working chats need no one.
func (a *App) Attention() []AttentionItem {
	a.mu.RLock()
	defer a.mu.RUnlock()
	items := []AttentionItem{}
	for _, c := range a.chats {
		if rank, why := attention(c); rank >= 0 {
			items = append(items, AttentionItem{rank, why, *c})
		}
	}
	slices.SortFunc(items, func(x, y AttentionItem) int {
		if x.Rank != y.Rank {
			return x.Rank - y.Rank
		}
		return int(y.Chat.Updated - x.Chat.Updated)
	})
	return items
}

func attention(c *Chat) (int, string) {
	if !c.open() {
		return -1, ""
	}
	switch {
	case c.Status == StatusBlocked:
		return 0, "Needs an answer"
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

// agentGuide is the short briefing every agent gets about how exo works.
func agentGuide(p Project) string {
	return "Earlier chats for this project are in " + logsDir(p.Repo) + ". Formatting, linting and type checks run automatically after each turn. " +
		"Every folder with files needs a short README.md saying what it is and the rules that apply there. Keep them current, because agents receive them as context: the README of each folder from the repo root down to wherever they work."
}

// summarize renders tool input for an approval card or a transcript row.
func summarize(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) == nil {
		for _, k := range []string{"command", "file_path", "path", "url", "pattern", "query", "description"} {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return tail(string(input), 600)
}
