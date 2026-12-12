package app

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"exocortex/agent"
	"exocortex/internal/history"
)

func newChatRef() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func chatAssetsDir(id string) string {
	return filepath.Join(exoHome(), "history", "assets", id)
}

func (a *App) historyDB() (*history.Store, error) {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	if a.history == nil {
		if a.historyHome == "" {
			a.historyHome = exoHome()
		}
		s, err := history.Open(filepath.Join(a.historyHome, "history", "history.sqlite"))
		if err != nil {
			return nil, err
		}
		a.history = s
	}
	return a.history, nil
}

func (a *App) closeHistory() {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	if a.history != nil {
		_ = a.history.Close()
		a.history = nil
	}
}

func historyRecord(c Chat, msgs []Msg, turns []Turn) (history.Record, error) {
	var r history.Record
	if turns != nil {
		c.Counts = Counts{}
		for _, t := range turns {
			c.Counts.add(t)
		}
	}
	var err error
	r.Chat, err = json.Marshal(c)
	if err != nil {
		return r, err
	}
	if msgs != nil {
		r.Messages = make([]json.RawMessage, 0, len(msgs))
	}
	for _, m := range msgs {
		b, e := json.Marshal(m)
		if e != nil {
			return r, e
		}
		r.Messages = append(r.Messages, b)
	}
	if turns != nil {
		r.Usage = make([]json.RawMessage, 0, len(turns))
	}
	for _, t := range turns {
		if t.Agent == "" {
			t.Agent = c.Agent
		}
		b, e := json.Marshal(t)
		if e != nil {
			return r, e
		}
		r.Usage = append(r.Usage, b)
	}
	add := func(text, role string, at int64) {
		for _, chunk := range chunks(text) {
			var terms []string
			for _, t := range tokens(chunk) {
				terms = append(terms, t.term)
			}
			r.Documents = append(r.Documents, history.Document{Time: at, Role: role, Text: chunk, Terms: strings.Join(terms, " ")})
		}
	}
	add(c.Title, "", 0)
	for _, m := range msgs {
		add(searchable(m), m.Role, m.Time)
	}
	return r, nil
}

func (a *App) storeChat(c Chat, msgs []Msg, turns []Turn) error {
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	r, err := historyRecord(c, msgs, turns)
	if err != nil {
		return err
	}
	return db.Save(c.ID, r)
}

func decodeRecords[T any](records []json.RawMessage) ([]T, error) {
	out := make([]T, 0, len(records))
	for _, b := range records {
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// loadChats reconstructs live caches from the sole durable history store.
func (a *App) loadChats() error {
	if err := a.loadHistory(false, true); err != nil {
		return err
	}
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	return db.ExpireCalls(nowMs())
}

func (a *App) loadHistory(missingOnly, repair bool) error {
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	rows, err := db.Chats()
	if err != nil {
		return err
	}
	for _, b := range rows {
		var saved struct {
			Chat
			Parked bool `json:"deferred"`
		}
		if err = json.Unmarshal(b, &saved); err != nil {
			return err
		}
		c := saved.Chat
		// No preview server outlives the exo that ran it.
		c.Preview = nil
		a.mu.RLock()
		_, loaded := a.chats[c.ID]
		a.mu.RUnlock()
		if missingOnly && loaded {
			continue
		}
		if _, ok := a.project(c.Project); !ok {
			continue
		}
		// A retired queue entry never authorized running in its parked chat.
		if saved.Parked {
			c.set(StatusClosed)
			c.Mode, c.Task, c.QueueTask, c.MergeRetry = "", false, "", false
			c.Proposal, c.Asks, c.Calls = nil, nil, nil
			if c.approved() {
				c.Approval.Revoked = nowMs()
			}
		}
		var msgs []Msg
		if c.open() {
			msgs, err = a.storedMessages(c.ID)
			if err != nil {
				return err
			}
		}
		if c.Status == StatusWorking || c.Status == StatusBlocked {
			c.Unseen = true
			// The stored turn was interrupted. Its last update bounds the time
			// we observed it working, so a server outage never counts as runtime.
			if c.Status == StatusWorking && c.Since > 0 {
				c.ActiveMS += max(0, c.Updated-c.Since)
			}
			c.Since = 0
			c.set(StatusInterrupted)
		}
		// Legacy cards have no action kind. An interrupted execution may have
		// already had effects, so expire it instead of offering to replay it.
		if repair {
			// The ledger owns execution state even if the chat snapshot predates
			// a decision. Keep a batch only while it still has a waiting review.
			calls := c.Calls[:0]
			for _, call := range c.Calls {
				row, err := db.LoadCall(call.ID)
				if err == nil && row.Started == 0 && row.Decision != "expired" {
					call.Decision, call.Running = row.Decision, false
					calls = append(calls, call)
				}
			}
			c.Calls = nil
			if slices.ContainsFunc(calls, func(call Call) bool { return call.Decision == "" }) {
				c.Calls = calls
			}
		}
		if c.Ref == "" {
			c.Ref = newChatRef()
		}
		c.Notice = agent.Kinds[c.Agent].Notice
		if c.open() {
			// Chats from before seats get one here, saved by the repair below.
			a.mu.Lock()
			a.seat(&c)
			a.mu.Unlock()
		}
		if data, e := json.Marshal(c); e != nil {
			return e
		} else if repair && !bytes.Equal(data, b) {
			if err := a.storeChat(c, msgs, nil); err != nil {
				return err
			}
		}
		a.mu.Lock()
		a.chats[c.ID] = &c
		if c.open() {
			a.msgs[c.ID] = msgs
		} else {
			delete(a.msgs, c.ID)
		}
		a.mu.Unlock()
		if _, e := os.Stat(filepath.Join(c.Worktree, ".git")); repair && c.open() && c.Worktree != "" && e == nil {
			if err := writeChatRef(c.Worktree, c.Ref); err != nil {
				return fmt.Errorf("chat %s reference: %w", c.ID, err)
			}
			if p, ok := a.project(c.Project); ok {
				if err := writeIdentity(c.Worktree, p.Commits); err != nil {
					return fmt.Errorf("chat %s identity: %w", c.ID, err)
				}
			}
		}
	}
	return nil
}

// storedMessages never populates the live cache. Callers must already know the
// chat exists; an empty conversation is a valid result.
func (a *App) storedMessages(id string) ([]Msg, error) {
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Records(id, "messages", 0, -1)
	if err != nil {
		return nil, err
	}
	return decodeRecords[Msg](rows)
}

func (a *App) chatMessages(id string) ([]Msg, error) {
	a.mu.RLock()
	msgs, loaded := a.msgs[id]
	copy := slices.Clone(msgs)
	a.mu.RUnlock()
	if loaded {
		return copy, nil
	}
	return a.storedMessages(id)
}

// Cleanup may release messages only after their snapshot is durable. Keep the
// event count, but drop the last streamed message along with the live cache.
func (a *App) evictEndedMessages(id string) {
	lock := repoLock("history:" + id)
	lock.Lock()
	defer lock.Unlock()
	a.sent.mu.Lock()
	defer a.sent.mu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.chats[id]
	if c == nil || c.open() || len(a.usagePending[id]) > 0 {
		return
	}
	if msgs, loaded := a.msgs[id]; loaded {
		if s := a.sent.chats[id]; s != nil {
			s.count = len(msgs)
			s.countKnown = true
			s.last = Msg{}
		}
		delete(a.msgs, id)
	}
}
