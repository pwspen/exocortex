package main

// Search is keyword ranking (BM25) over ended chats: merged, closed and
// imported. The index lives only in memory and is rebuilt from the messages
// exo already holds, so there is no state to keep in step. Each search first
// catches it up: chats that ended or changed since are indexed again, and
// reopened ones are dropped. A chat is chunks of its title, the person's
// messages and the agent's replies; tool output is left out as noise.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	chunkWords   = 150
	snippetBytes = 220
	// snippetSlack is how far a snippet's start moves on to reach a word.
	snippetSlack = 20
	bm25K1       = 1.2
	bm25B        = 0.75
	// titleBoost favours a match in the title over one in the body.
	titleBoost = 2.0
)

type searchDoc struct {
	chat string
	// msg is the message's time, which the UI uses to find it, or 0 for the title.
	msg   int64
	role  string
	text  string
	terms int
	dead  bool
}

type posting struct{ doc, tf int }

type searchIndex struct {
	mu       sync.Mutex
	docs     []searchDoc
	postings map[string][]posting
	byChat   map[string][]int
	// stamp is each indexed chat's Updated when it was indexed.
	stamp    map[string]int64
	live     int
	liveLen  int
	deadDocs int
}

// SearchPart is a piece of a snippet. Hit marks the words that matched.
type SearchPart struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit,omitempty"`
}

type SearchHit struct {
	Chat    string       `json:"chat"`
	Project string       `json:"project"`
	Title   string       `json:"title"`
	Status  string       `json:"status"`
	Updated int64        `json:"updated"`
	Msg     int64        `json:"msg,omitempty"`
	Role    string       `json:"role,omitempty"`
	Parts   []SearchPart `json:"parts"`
	Score   float64      `json:"score"`
}

type token struct {
	term       string
	start, end int
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// tokens splits text into words with their byte offsets. A term is the word
// lowercased with a plural s dropped, so "chats" finds "chat".
func tokens(s string) []token {
	var out []token
	start := -1
	for i, r := range s {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = appendToken(out, s, start, i)
			start = -1
		}
	}
	if start >= 0 {
		out = appendToken(out, s, start, len(s))
	}
	return out
}

func appendToken(out []token, s string, start, end int) []token {
	if t := fold(s[start:end]); t != "" {
		out = append(out, token{t, start, end})
	}
	return out
}

func fold(word string) string {
	w := strings.ToLower(word)
	if utf8.RuneCountInString(w) < 2 {
		return ""
	}
	if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		w = w[:len(w)-1]
	}
	return w
}

// chunks splits a message into runs of about chunkWords words, cut at word
// starts so each chunk is a substring of the text.
func chunks(text string) []string {
	toks := tokens(text)
	if len(toks) == 0 {
		return nil
	}
	var out []string
	for i := 0; i < len(toks); i += chunkWords {
		start := toks[i].start
		if i == 0 {
			start = 0
		}
		end := len(text)
		if i+chunkWords < len(toks) {
			end = toks[i+chunkWords].start
		}
		out = append(out, text[start:end])
	}
	return out
}

// searchable is the text a message is indexed under, or "" for one to skip.
func searchable(m Msg) string {
	switch {
	case m.Auto:
		return ""
	case m.Role == "user" && len(m.Picked) > 0:
		return strings.Join(m.Picked, "\n") + "\n" + m.Text
	case m.Role == "user" || m.Role == "assistant":
		return m.Text
	}
	return ""
}

func (x *searchIndex) add(d searchDoc) {
	toks := tokens(d.text)
	if len(toks) == 0 {
		return
	}
	id := len(x.docs)
	d.terms = len(toks)
	x.docs = append(x.docs, d)
	x.byChat[d.chat] = append(x.byChat[d.chat], id)
	x.live++
	x.liveLen += d.terms
	tf := map[string]int{}
	for _, t := range toks {
		tf[t.term]++
	}
	for term, n := range tf {
		x.postings[term] = append(x.postings[term], posting{id, n})
	}
}

func (x *searchIndex) drop(chat string) {
	for _, id := range x.byChat[chat] {
		x.docs[id].dead = true
		x.live--
		x.liveLen -= x.docs[id].terms
		x.deadDocs++
	}
	delete(x.byChat, chat)
	delete(x.stamp, chat)
}

func (x *searchIndex) put(c Chat, msgs []Msg) {
	x.drop(c.ID)
	x.stamp[c.ID] = c.Updated
	x.add(searchDoc{chat: c.ID, text: c.Title + "\n" + c.Short})
	for _, m := range msgs {
		for _, part := range chunks(searchable(m)) {
			x.add(searchDoc{chat: c.ID, msg: m.Time, role: m.Role, text: part})
		}
	}
}

// compact rebuilds the postings once dropped chunks outnumber live ones, so
// chats reopened and ended again don't grow it forever.
func (x *searchIndex) compact() {
	if x.deadDocs <= x.live {
		return
	}
	old := x.docs
	x.docs, x.postings, x.byChat = nil, map[string][]posting{}, map[string][]int{}
	x.live, x.liveLen, x.deadDocs = 0, 0, 0
	for _, d := range old {
		if !d.dead {
			x.add(d)
		}
	}
}

// syncSearch catches the index up with the chats.
func (a *App) syncSearch() {
	type ended struct {
		chat Chat
		msgs []Msg
	}
	x := &a.search
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.postings == nil {
		x.postings, x.byChat, x.stamp = map[string][]posting{}, map[string][]int{}, map[string]int64{}
	}
	var changed []ended
	var gone []string
	a.mu.RLock()
	for id, c := range a.chats {
		at, indexed := x.stamp[id]
		if c.open() {
			if indexed {
				gone = append(gone, id)
			}
		} else if !indexed || at != c.Updated {
			changed = append(changed, ended{*c, a.msgs[id]})
		}
	}
	for id := range x.stamp {
		if a.chats[id] == nil {
			gone = append(gone, id)
		}
	}
	a.mu.RUnlock()
	for _, id := range gone {
		x.drop(id)
	}
	for _, e := range changed {
		x.put(e.chat, e.msgs)
	}
	x.compact()
}

// queryTerms is the query's terms. Unless the query ends in a space, its last
// word is still being typed and stands for every indexed term it begins.
func (x *searchIndex) queryTerms(q string) [][]string {
	toks := tokens(q)
	var out [][]string
	seen := map[string]bool{}
	for i, t := range toks {
		if seen[t.term] {
			continue
		}
		seen[t.term] = true
		group := []string{t.term}
		if i == len(toks)-1 && t.end == len(q) {
			prefix := strings.ToLower(q[t.start:t.end])
			for term := range x.postings {
				if term != t.term && strings.HasPrefix(term, prefix) {
					group = append(group, term)
				}
			}
		}
		out = append(out, group)
	}
	return out
}

// Search ranks ended chats for a query, in one project or, with project
// empty, in all of them. Each chat shows once, at its best chunk. A limit of 0
// or over the configured maximum means the maximum.
func (a *App) Search(q, project string, limit int) ([]SearchHit, error) {
	if strings.TrimSpace(q) == "" {
		return nil, errors.New("search for something")
	}
	a.syncSearch()
	a.mu.RLock()
	if most := a.cfg.Search.MaxResults; limit <= 0 || limit > most {
		limit = most
	}
	inProject := map[string]bool{}
	for id, c := range a.chats {
		if project == "" || c.Project == project {
			inProject[id] = true
		}
	}
	a.mu.RUnlock()

	x := &a.search
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.live == 0 {
		return []SearchHit{}, nil
	}
	groups := x.queryTerms(q)
	avg := float64(x.liveLen) / float64(x.live)
	scores := map[int]float64{}
	for _, group := range groups {
		// A group counts as one term: its words' counts add up in a chunk.
		tf := map[int]int{}
		for _, term := range group {
			for _, p := range x.postings[term] {
				if d := x.docs[p.doc]; !d.dead && inProject[d.chat] {
					tf[p.doc] += p.tf
				}
			}
		}
		n := float64(len(tf))
		idf := math.Log(1 + (float64(x.live)-n+0.5)/(n+0.5))
		for id, f := range tf {
			d := x.docs[id]
			norm := float64(f) * (bm25K1 + 1) / (float64(f) + bm25K1*(1-bm25B+bm25B*float64(d.terms)/avg))
			scores[id] += idf * norm
		}
	}
	best := map[string]int{}
	for id, s := range scores {
		d := x.docs[id]
		if d.msg == 0 {
			s *= titleBoost
			scores[id] = s
		}
		if b, ok := best[d.chat]; !ok || s > scores[b] {
			best[d.chat] = id
		}
	}
	match := map[string]bool{}
	for _, g := range groups {
		for _, t := range g {
			match[t] = true
		}
	}
	hits := []SearchHit{}
	a.mu.RLock()
	for chat, id := range best {
		c := a.chats[chat]
		if c == nil {
			continue
		}
		d := x.docs[id]
		h := SearchHit{Chat: chat, Project: c.Project, Title: cmp.Or(c.Short, c.Title), Status: c.Status, Updated: c.Updated,
			Msg: d.msg, Role: d.role, Parts: snippet(d.text, match), Score: scores[id]}
		if d.msg == 0 {
			h.Parts = snippet(c.Title, match)
		}
		hits = append(hits, h)
	}
	a.mu.RUnlock()
	slices.SortFunc(hits, func(p, q SearchHit) int {
		return cmp.Or(cmp.Compare(q.Score, p.Score), cmp.Compare(q.Updated, p.Updated))
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// snippet is about snippetBytes of text around the first match, split into
// parts at the matching words.
func snippet(text string, match map[string]bool) []SearchPart {
	toks := tokens(text)
	first := slices.IndexFunc(toks, func(t token) bool { return match[t.term] })
	start := 0
	if first >= 0 {
		start = max(0, toks[first].start-snippetBytes/4)
	}
	// Start and end on word or rune boundaries.
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	if i := strings.IndexAny(text[start:], " \n"); start > 0 && i >= 0 && i < snippetSlack {
		start += i + 1
	}
	end := min(len(text), start+snippetBytes)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	if i := strings.LastIndexAny(text[start:end], " \n"); end < len(text) && i > snippetBytes/2 {
		end = start + i
	}
	var parts []SearchPart
	at := start
	plain := func(s string) {
		if s != "" {
			parts = append(parts, SearchPart{Text: s})
		}
	}
	if start > 0 {
		parts = append(parts, SearchPart{Text: "…"})
	}
	for _, t := range toks {
		if t.start < start || t.end > end || !match[t.term] {
			continue
		}
		plain(spaced(text[at:t.start]))
		parts = append(parts, SearchPart{Text: text[t.start:t.end], Hit: true})
		at = t.end
	}
	plain(spaced(text[at:end]))
	if end < len(text) {
		parts = append(parts, SearchPart{Text: "…"})
	}
	return parts
}

// spaced collapses whitespace runs to one space but keeps a space at either
// end, so parts still join into words.
func spaced(s string) string {
	inner := strings.Join(strings.Fields(s), " ")
	if inner == "" {
		if s != "" {
			return " "
		}
		return ""
	}
	if unicode.IsSpace(rune(s[0])) {
		inner = " " + inner
	}
	if unicode.IsSpace(rune(s[len(s)-1])) {
		inner += " "
	}
	return inner
}

const toolSearch = "search"

// SetSearchConfig saves how many chats searches return, and applies it at once.
func (a *App) SetSearchConfig(s SearchConfig) error {
	if err := saveSearch(s); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Search = s
	a.mu.Unlock()
	return nil
}

var searchTool = map[string]any{
	"name": toolSearch,
	"description": "Search this project's past exo chats by keyword, to find earlier decisions, fixes and discussions. " +
		"Returns the best-matching chats with a snippet and the path of each chat's full transcript.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"dir", "query"},
		"properties": map[string]any{
			"dir":   map[string]any{"type": "string", "description": "Your working directory, as an absolute path."},
			"query": map[string]any{"type": "string", "description": "Keywords. Every chat matching any of them ranks, best first."},
			"all":   map[string]any{"type": "boolean", "description": "Search every project's chats, not just this one's."},
			"limit": map[string]any{"type": "integer", "description": "At most this many chats. Defaults to the number set in exo's settings."},
		},
	},
	"annotations": map[string]any{"readOnlyHint": true},
}

// searchCall answers the agent in chat, or OpenCode's shared server when chat
// is "", which dir alone places.
func (a *App) searchCall(chat string, args json.RawMessage) (string, error) {
	var in struct {
		Dir   string `json:"dir"`
		Query string `json:"query"`
		All   bool   `json:"all"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	c, p, ok := a.chatAt(in.Dir)
	if !ok || (chat != "" && c.ID != chat) {
		return "", errors.New("dir isn't your chat's worktree; pass your working directory")
	}
	project := c.Project
	if in.All {
		project = ""
	}
	a.mu.RLock()
	limit := cmp.Or(in.Limit, a.cfg.Search.AgentResults)
	a.mu.RUnlock()
	hits, err := a.Search(in.Query, project, limit)
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "No ended chats match.", nil
	}
	var b strings.Builder
	for _, h := range hits {
		hp, ok := a.project(h.Project)
		if !ok {
			hp = p
		}
		var text strings.Builder
		for _, part := range h.Parts {
			text.WriteString(part.Text)
		}
		fmt.Fprintf(&b, "- %s (%s, %s, %s)\n  %s\n  %s\n", h.Title, h.Project, h.Status,
			time.UnixMilli(h.Updated).Format("2006-01-02"), text.String(),
			filepath.Join(chatLogDir(hp, h.Chat), "messages.jsonl"))
	}
	return b.String(), nil
}
