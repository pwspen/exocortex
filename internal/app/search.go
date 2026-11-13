package app

// Shared SQL filtering and ranked full-text search for people and agents.

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"exocortex/internal/history"
)

const (
	chunkWords   = 150
	snippetBytes = 220
	// snippetSlack is how far a snippet's start moves on to reach a word.
	snippetSlack = 20
)

// SearchPart is a piece of a snippet. Hit marks the words that matched.
type SearchPart struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit,omitempty"`
}

type SearchHit struct {
	Ref     string       `json:"ref,omitempty"`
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

func (a *App) searchHistory(q string, filter history.Filter, limit int) ([]SearchHit, error) {
	if publicRef.MatchString(strings.TrimSpace(q)) || (commitHash.MatchString(strings.TrimSpace(q)) && (filter.Project != "" || len(strings.TrimSpace(q)) >= 40)) {
		if c, ok := a.lookupSearch(strings.TrimSpace(q), filter.Project); ok {
			if (filter.Project != "" && c.Project != filter.Project) || (filter.Agent != "" && c.Agent != filter.Agent) ||
				(filter.Model != "" && c.Model != filter.Model) || (filter.Status != "" && c.Status != filter.Status) ||
				(filter.Status == "" && c.open()) || (filter.After != 0 && c.Updated < filter.After) || (filter.Before != 0 && c.Updated >= filter.Before) {
				return []SearchHit{}, nil
			}
			return []SearchHit{{Chat: c.ID, Ref: c.Ref, Project: c.Project, Title: cmp.Or(c.Short, c.Title), Status: c.Status, Updated: c.Updated, Parts: []SearchPart{{Text: c.Title}}}}, nil
		}
	}
	a.mu.RLock()
	most := a.cfg.Search.MaxResults
	a.mu.RUnlock()
	if most <= 0 {
		most = 30
	}
	if limit <= 0 || limit > most {
		limit = most
	}
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	var expression []string
	match := map[string]bool{}
	ts := tokens(q)
	for i, t := range ts {
		term := `"` + t.term + `"`
		if i == len(ts)-1 && t.end == len(q) {
			term += "*"
		}
		expression = append(expression, term)
		match[t.term] = true
	}
	if strings.TrimSpace(q) != "" && len(expression) == 0 {
		return []SearchHit{}, nil
	}
	rows, err := db.Search(strings.Join(expression, " OR "), filter, limit)
	if err != nil {
		return nil, err
	}
	hits := make([]SearchHit, 0, len(rows))
	for _, r := range rows {
		var c Chat
		if err = json.Unmarshal(r.Chat, &c); err != nil {
			return nil, err
		}
		a.mu.RLock()
		_, exists := a.chats[c.ID]
		a.mu.RUnlock()
		if !exists {
			continue
		}
		// Expand highlighted terms for a still-typing prefix.
		local := map[string]bool{}
		for k, v := range match {
			local[k] = v
		}
		if len(ts) > 0 && ts[len(ts)-1].end == len(q) {
			prefix := ts[len(ts)-1].term
			for _, t := range tokens(r.Text) {
				if strings.HasPrefix(t.term, prefix) {
					local[t.term] = true
				}
			}
		}
		hits = append(hits, SearchHit{Chat: c.ID, Ref: c.Ref, Project: c.Project, Title: cmp.Or(c.Short, c.Title), Status: c.Status, Updated: c.Updated, Msg: r.Time, Role: r.Role, Parts: snippet(r.Text, local), Score: r.Score})
	}
	return hits, nil
}

func (a *App) lookupSearch(q, project string) (Chat, bool) {
	if publicRef.MatchString(q) {
		if c, err := a.resolveHistory(historyRequest{Ref: q}); err == nil {
			return c, true
		}
	}
	if !commitHash.MatchString(q) {
		return Chat{}, false
	}
	a.mu.RLock()
	projects := slices.Clone(a.projects)
	a.mu.RUnlock()
	for _, p := range projects {
		if project != "" && p.Slug != project {
			continue
		}
		if c, err := a.resolveHistory(historyRequest{Commit: q, Project: p.Slug}); err == nil {
			return c, true
		}
	}
	return Chat{}, false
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
		"Returns chats with snippets and references for read_chat. Filters also work without keywords.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"dir"},
		"properties": map[string]any{
			"dir":    map[string]any{"type": "string", "description": "Your working directory, as an absolute path."},
			"query":  map[string]any{"type": "string", "description": "Keywords. Every chat matching any of them ranks, best first."},
			"status": map[string]any{"type": "string", "description": "Chat status; defaults to ended chats."},
			"agent":  map[string]any{"type": "string"},
			"model":  map[string]any{"type": "string"},
			"after":  map[string]any{"type": "integer", "description": "Updated at or after this Unix time in milliseconds."},
			"before": map[string]any{"type": "integer", "description": "Updated before this Unix time in milliseconds."},
			"all":    map[string]any{"type": "boolean", "description": "Search every project's chats, not just this one's."},
			"limit":  map[string]any{"type": "integer", "description": "At most this many chats. Defaults to the number set in exo's settings."},
		},
	},
	"annotations": map[string]any{"readOnlyHint": true},
}

// searchCall and the user API use the same filter and query implementation.
func (a *App) searchCall(chat string, args json.RawMessage) (string, error) {
	var in struct {
		Dir   string `json:"dir"`
		Query string `json:"query"`
		All   bool   `json:"all"`
		Limit int    `json:"limit"`
		history.Filter
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	c, _, ok := a.chatAt(in.Dir)
	if !ok || (chat != "" && c.ID != chat) {
		return "", errors.New("dir isn't your chat's worktree; pass your working directory")
	}
	in.Project = c.Project
	if in.All {
		in.Project = ""
	}
	a.mu.RLock()
	limit := cmp.Or(in.Limit, a.cfg.Search.AgentResults)
	a.mu.RUnlock()
	hits, err := a.searchHistory(in.Query, in.Filter, limit)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(hits)
	return string(b), err
}
