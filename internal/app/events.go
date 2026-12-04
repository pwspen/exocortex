package app

// The live event stream to open pages. See events.md.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// hubBuffer is how many events a slow page may fall behind before it's cut off.
	hubBuffer = 256
	// pingEvery keeps the event stream open through idle proxies.
	pingEvery = 25 * time.Second
	// streamEvery batches an agent's output, so a page renders a few times a
	// second rather than once per token.
	streamEvery = 100 * time.Millisecond
)

type subscriber struct {
	ch   chan []byte
	gone chan struct{}
}

type Hub struct {
	mu   sync.Mutex
	subs map[*subscriber]bool
}

func (h *Hub) add() *subscriber {
	s := &subscriber{ch: make(chan []byte, hubBuffer), gone: make(chan struct{})}
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[*subscriber]bool{}
	}
	h.subs[s] = true
	h.mu.Unlock()
	return s
}

// count is how many pages hold the stream open.
func (h *Hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *Hub) drop(s *subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// send never blocks. A page that fell behind is cut off rather than skipped
// past: it reconnects and reloads, so nothing it shows stays stale.
func (h *Hub) send(b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		select {
		case s.ch <- b:
		default:
			delete(h.subs, s)
			close(s.gone)
		}
	}
}

func (a *App) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, "retry: 1000\n: connected\n\n")
	fl.Flush()
	s := a.hub.add()
	defer a.hub.drop(s)
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.gone:
			return
		case b := <-s.ch:
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// chatEvent is one change to a chat. Seq counts a chat's events, so a page
// that misses one notices at the next and refetches the chat.
type chatEvent struct {
	ID  string `json:"id"`
	Seq int64  `json:"seq"`
	// Chat is only sent when it changed, Phase only when what the model is
	// producing did. A phase with no kind means it has none.
	Chat  *Chat  `json:"chat,omitempty"`
	Phase *Phase `json:"phase,omitempty"`
	// Count is how many messages the chat has after Msgs apply.
	Count int         `json:"count"`
	Msgs  []msgChange `json:"msgs,omitempty"`
}

// msgChange is either a whole message or what a message the page has gained:
// text on its end, and tools that started or finished.
type msgChange struct {
	Index  int          `json:"index"`
	Msg    *Msg         `json:"msg,omitempty"`
	Append string       `json:"append,omitempty"`
	Tools  []toolChange `json:"tools,omitempty"`
}

type toolChange struct {
	At int `json:"at"`
	Tool
}

// sent is what pages were last sent about a chat, so the next event carries
// only what changed. Only the last message is kept: earlier ones don't change.
type sent struct {
	seq        int64
	countKnown bool
	count      int
	last       Msg
	phase      Phase
	timer      *time.Timer
}

type sentChats struct {
	mu    sync.Mutex
	chats map[string]*sent
}

// chatSync is a chat as of an event, for a page to apply later events to.
type chatSync struct {
	Chat     Chat   `json:"chat"`
	Messages []Msg  `json:"messages"`
	Seq      int64  `json:"seq"`
	Phase    *Phase `json:"phase,omitempty"`
}

// publish sends a chat's change to every open page now.
func (a *App) publish(id string) { a.flush(id, true, nil) }

// streamed sends a chat's new output within streamEvery, with whatever else
// arrives meanwhile.
func (a *App) streamed(id string) {
	a.sent.mu.Lock()
	defer a.sent.mu.Unlock()
	a.mu.RLock()
	s := a.sentFor(id, a.msgs[id], true)
	a.mu.RUnlock()
	if s.timer == nil {
		s.timer = time.AfterFunc(streamEvery, func() { a.flush(id, false, nil) })
	}
}

// syncChat sends what's pending for a chat and returns the chat as pages now
// have it.
func (a *App) syncChat(id string) (chatSync, bool) {
	var out chatSync
	return out, a.flush(id, false, &out)
}

// sentFor holds a.sent.mu. A chat starts from its messages now: a page only
// shows a chat after fetching it through syncChat, which comes here first, so
// no page has an older copy to bring up to date.
func (a *App) sentFor(id string, ms []Msg, loaded bool) *sent {
	if a.sent.chats == nil {
		a.sent.chats = map[string]*sent{}
	}
	s := a.sent.chats[id]
	if s == nil {
		s = &sent{}
		if loaded {
			s.record(ms)
		}
		a.sent.chats[id] = s
	}
	return s
}

// flush sends one event with everything that changed since the last. The
// sent lock spans building and sending, so pages get a chat's events in seq
// order.
func (a *App) flush(id string, withChat bool, out *chatSync) bool {
	a.sent.mu.Lock()
	defer a.sent.mu.Unlock()
	a.mu.RLock()
	defer a.mu.RUnlock()
	c, ok := a.chats[id]
	if !ok {
		delete(a.sent.chats, id)
		return false
	}
	ms, loaded := a.msgs[id]
	s := a.sentFor(id, ms, loaded)
	if !loaded && !s.countKnown {
		db, err := a.historyDB()
		if err != nil {
			log.Printf("history event %s: %v", id, err)
			return false
		}
		n, err := db.MessageCount(id)
		if err != nil {
			log.Printf("history event %s: %v", id, err)
			return false
		}
		s.count, s.countKnown = n, true
	}
	viewMsgs := ms
	if out != nil && !loaded {
		var err error
		viewMsgs, err = a.storedMessages(id)
		if err != nil {
			log.Printf("read history %s: %v", id, err)
			return false
		}
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	counted := s.count
	ev := chatEvent{ID: id, Count: s.count}
	if loaded {
		ev.Count = len(ms)
		ev.Msgs = s.changes(ms)
	}
	if withChat {
		ev.Chat = c
	}
	if c.phase != s.phase {
		s.phase = c.phase
		ev.Phase = &s.phase
	}
	if ev.Chat != nil || ev.Phase != nil || len(ev.Msgs) > 0 || ev.Count != counted {
		s.seq++
		ev.Seq = s.seq
		if b, err := json.Marshal(ev); err == nil {
			a.hub.send(b)
		}
	}
	if out != nil {
		*out = chatSync{Chat: *c, Messages: slices.Clone(viewMsgs), Seq: s.seq, Phase: phaseView(c)}
		if out.Messages == nil {
			out.Messages = []Msg{}
		}
	}
	return true
}

// changes are ms against what was sent, and records ms as sent. Only the
// end of a chat changes: its last message grows, or messages follow it.
func (s *sent) changes(ms []Msg) []msgChange {
	var out []msgChange
	from := min(s.count, len(ms))
	if from > 0 {
		last := ms[from-1]
		if s.count > len(ms) {
			// Messages were taken back, so the one now last may differ.
			out = append(out, msgChange{Index: from - 1, Msg: &last})
		} else if ch, changed := msgDelta(from-1, s.last, last); changed {
			out = append(out, ch)
		}
	}
	for i := from; i < len(ms); i++ {
		out = append(out, msgChange{Index: i, Msg: &ms[i]})
	}
	s.record(ms)
	return out
}

func (s *sent) record(ms []Msg) {
	s.countKnown = true
	s.count, s.last = len(ms), Msg{}
	if n := len(ms); n > 0 {
		s.last = ms[n-1]
		s.last.Tools = slices.Clone(s.last.Tools)
	}
}

// msgDelta is how cur grew from was. Anything other than appended text and
// tools sends the message whole.
func msgDelta(i int, was, cur Msg) (msgChange, bool) {
	rest := func(m Msg) Msg {
		m.Text, m.Tools = "", nil
		return m
	}
	if !strings.HasPrefix(cur.Text, was.Text) || len(cur.Tools) < len(was.Tools) || !reflect.DeepEqual(rest(was), rest(cur)) {
		return msgChange{Index: i, Msg: &cur}, true
	}
	ch := msgChange{Index: i, Append: cur.Text[len(was.Text):]}
	for k, t := range cur.Tools {
		if k >= len(was.Tools) || !reflect.DeepEqual(t, was.Tools[k]) {
			ch.Tools = append(ch.Tools, toolChange{At: k, Tool: t})
		}
	}
	return ch, ch.Append != "" || len(ch.Tools) > 0
}
