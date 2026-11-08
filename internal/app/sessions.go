package app

// Imports past Claude Code chats as read-only history. Session files are an
// internal format, so unknown entries are skipped rather than trusted, and only
// normalized messages reach the logs branch. Images stay out, because redaction
// can't scan them. Continuing a chat forks the session, so the original survives.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
	"exocortex/internal/redact"
)

// SessionInfo is one row of the import preview.
// maxSessionLine is the longest line read from a Claude Code session file.
const maxSessionLine = 128 << 20

type SessionInfo struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Messages   int    `json:"messages"`
	Time       int64  `json:"time"`
	Branch     string `json:"branch,omitempty"`
	Images     int    `json:"images"`
	Redactions int    `json:"redactions"`
	Imported   bool   `json:"imported"`
}

type parsedSession struct {
	id, cwd, branch, model string
	msgs                   []Msg
	images                 int
}

var (
	systemTagRe = regexp.MustCompile(`(?s)<(system-reminder|local-command-[a-z]+|command-[a-z]+)>.*?</(system-reminder|local-command-[a-z]+|command-[a-z]+)>`)
	wrappedRe   = regexp.MustCompile(`(?s)^<([a-z-]+)>.*</([a-z-]+)>$`)
)

func parseTime(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// parseSession reads a transcript. A line it can't read is skipped, so a change
// in Claude Code's format loses detail instead of failing the import.
func parseSession(path string) (*parsedSession, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &parsedSession{id: strings.TrimSuffix(filepath.Base(path), ".jsonl")}
	byTool := map[string]*Tool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), maxSessionLine)
	for sc.Scan() {
		var e struct {
			Type        string `json:"type"`
			Cwd         string `json:"cwd"`
			GitBranch   string `json:"gitBranch"`
			Timestamp   string `json:"timestamp"`
			IsSidechain bool   `json:"isSidechain"`
			IsMeta      bool   `json:"isMeta"`
			IsCompact   bool   `json:"isCompactSummary"`
			Hidden      bool   `json:"isVisibleInTranscriptOnly"`
			Message     struct {
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || (e.Type != "user" && e.Type != "assistant") {
			continue
		}
		if s.cwd == "" {
			s.cwd = e.Cwd
		}
		if s.branch == "" && e.GitBranch != "" && e.GitBranch != "HEAD" {
			s.branch = e.GitBranch
		}
		if e.IsSidechain || e.IsMeta || e.IsCompact || e.Hidden {
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		var plain string
		if json.Unmarshal(e.Message.Content, &plain) == nil {
			if plain != "" {
				blocks = append(blocks, struct {
					Type      string          `json:"type"`
					Text      string          `json:"text"`
					ID        string          `json:"id"`
					Name      string          `json:"name"`
					Input     json.RawMessage `json:"input"`
					ToolUseID string          `json:"tool_use_id"`
					IsError   bool            `json:"is_error"`
					Content   json.RawMessage `json:"content"`
				}{Type: "text", Text: plain})
			}
		} else if json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		when := parseTime(e.Timestamp)
		if e.Type == "user" {
			var text []string
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if t := cleanUserText(b.Text); t != "" {
						text = append(text, t)
					}
				case "image":
					s.images++
				case "tool_result":
					if t := byTool[b.ToolUseID]; t != nil {
						t.Output, t.Error, t.End = agent.ToolText(b.Content), b.IsError, when
					}
				}
			}
			if len(text) > 0 {
				s.msgs = append(s.msgs, Msg{Role: "user", Text: strings.Join(text, "\n\n"), Time: when})
			}
			continue
		}
		if e.Message.Model != "" {
			s.model = e.Message.Model
		}
		n := len(s.msgs)
		if n == 0 || s.msgs[n-1].Role != "assistant" {
			s.msgs = append(s.msgs, Msg{Role: "assistant", Time: when, Model: e.Message.Model})
			n++
		}
		last := &s.msgs[n-1]
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if last.Text != "" {
					last.Text += "\n\n"
				}
				last.Text += b.Text
			case "tool_use":
				last.Tools = append(last.Tools, Tool{ID: b.ID, Name: b.Name, Input: agent.Summarize(b.Input), Start: when})
			}
		}
		// Results arrive in later entries, and Tools can still grow and move.
		clear(byTool)
		for i := range last.Tools {
			byTool[last.Tools[i].ID] = &last.Tools[i]
		}
	}
	return s, sc.Err()
}

// cleanUserText drops harness text that was never typed by the person.
func cleanUserText(t string) string {
	t = strings.TrimSpace(systemTagRe.ReplaceAllString(t, ""))
	if wrappedRe.MatchString(t) {
		return ""
	}
	return t
}

// sessionsFor finds transcripts that ran inside a project, including in worktrees
// that have since been deleted, which is why it can't ask git about the folder.
// nonAlnum is what Claude Code replaces with dashes in a project folder's name.
var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

func sessionsFor(p Project) ([]*parsedSession, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dirs, err := filepath.Glob(filepath.Join(home, ".claude", "projects", nonAlnum.ReplaceAllString(p.Repo, "-")+"*"))
	if err != nil {
		return nil, err
	}
	// Sessions under exo's own worktrees are its live chats and their copies of
	// imported ones, which are already logged.
	own := nonAlnum.ReplaceAllString(filepath.Join(p.Repo, ".exo", "wt"), "-")
	var out []*parsedSession
	for _, dir := range dirs {
		if strings.HasPrefix(filepath.Base(dir), own) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		for _, file := range files {
			s, err := parseSession(file)
			if err != nil || len(s.msgs) == 0 || !sessionInProject(s.cwd, p) {
				continue
			}
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(x, y *parsedSession) int { return int(y.msgs[0].Time - x.msgs[0].Time) })
	return out, nil
}

// sessionInProject matches a session's folder to a project. A chat worktree of a
// repo counts as the repo. exo's own chats are excluded: they're already logged.
func sessionInProject(cwd string, p Project) bool {
	rel, err := filepath.Rel(p.Repo, cwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, ".exo/") {
		return false
	}
	return p.Path == "." || rel == p.Path || strings.HasPrefix(rel, p.Path+"/")
}

func (a *App) importedSources(slug string) map[string]bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	have := map[string]bool{}
	for _, c := range a.chats {
		if c.Project == slug && c.Source != "" {
			have[c.Source] = true
		}
	}
	return have
}

func redactionCount(s *parsedSession, r *redact.Redactor) int {
	n := 0
	count := func(t string) { n += strings.Count(r.Clean(t), redact.Marker) - strings.Count(t, redact.Marker) }
	for _, m := range s.msgs {
		count(m.Text)
		for _, t := range m.Tools {
			count(t.Input)
			count(t.Output)
		}
	}
	return n
}

// ClaudeSessions is the import preview, including how much redaction would do,
// so a person sees what's about to enter git history.
func (a *App) ClaudeSessions(slug string) ([]SessionInfo, error) {
	p, ok := a.project(slug)
	if !ok {
		return nil, errors.New("no such project")
	}
	sessions, err := sessionsFor(p)
	if err != nil {
		return nil, err
	}
	have := a.importedSources(slug)
	r := redact.New(readSecrets(), p.Dir())
	out := []SessionInfo{}
	for _, s := range sessions {
		out = append(out, SessionInfo{ID: s.id, Title: title(r.Clean(s.msgs[0].Text)), Messages: len(s.msgs), Time: s.msgs[0].Time,
			Branch: s.branch, Images: s.images, Redactions: redactionCount(s, r), Imported: have[s.id]})
	}
	return out, nil
}

// ImportSessions writes the chosen sessions to the logs branch. Running it twice
// is safe, because a session already imported is skipped.
func (a *App) ImportSessions(slug string, ids []string) (int, error) {
	p, ok := a.project(slug)
	if !ok {
		return 0, errors.New("no such project")
	}
	sessions, err := sessionsFor(p)
	if err != nil {
		return 0, err
	}
	have := a.importedSources(slug)
	r := redact.New(readSecrets(), p.Dir())
	n := 0
	for _, s := range sessions {
		if !slices.Contains(ids, s.id) || have[s.id] {
			continue
		}
		first, last := s.msgs[0], s.msgs[len(s.msgs)-1]
		c := Chat{ID: "imp-" + strings.ReplaceAll(s.id, "-", "")[:16], Title: title(r.Clean(first.Text)), Project: p.Slug, Slot: "imported",
			Agent: "claude", Model: s.model, Session: s.id, Status: StatusImported, Source: s.id, Origin: s.branch,
			Created: first.Time, Updated: last.Time}
		if err := writeChat(p, c, s.msgs, r); err != nil {
			return n, err
		}
		// What's kept in memory is the redacted copy, same as after a restart.
		msgs, err := readMessages(chatLogDir(p, c.ID))
		if err != nil {
			return n, err
		}
		a.mu.Lock()
		a.chats[c.ID], a.msgs[c.ID] = &c, msgs
		a.mu.Unlock()
		n++
	}
	if n > 0 {
		if err := commitLogs(p.Repo, fmt.Sprintf("import %d Claude Code chats", n)); err != nil {
			return n, err
		}
	}
	return n, nil
}

// Continue turns an imported chat into a live one. Its worktree starts from the
// branch the session was on, if that still exists. Files the session left
// uncommitted back then aren't part of it.
func (a *App) Continue(id string) (Chat, error) {
	c, ok := a.chat(id)
	if !ok {
		return c, errors.New("no such chat")
	}
	if c.Status != StatusImported {
		return c, errors.New("only imported chats can be continued")
	}
	if agent.ClaudeTranscript(claudeHomes(), c.Session) == "" {
		return c, errors.New("Claude Code no longer has this session, so it can only be read")
	}
	p, ok := a.project(c.Project)
	if !ok {
		return c, errors.New("no such project")
	}
	a.mu.RLock()
	slot := Slot{Name: "imported", Agent: c.Agent, Model: c.Model}
	for _, s := range a.cfg.Roster {
		if s.Agent == c.Agent {
			slot = s
			break
		}
	}
	a.mu.RUnlock()
	start := p.Base
	if c.Origin != "" && branchExists(p.Repo, c.Origin) {
		start = c.Origin
	}
	branch, dir, err := createWorktree(p, id, start)
	if err != nil {
		return c, err
	}
	a.mu.Lock()
	live := a.chats[id]
	live.Branch, live.Worktree, live.Fork = branch, dir, true
	live.Sandbox = a.newChatSandboxLocked(live.Agent)
	live.set(StatusIdle)
	live.Slot, live.Model = slot.Name, slot.Model
	live.Updated = nowMs()
	snap := *live
	a.mu.Unlock()
	a.startSetup(id, p, filepath.Join(dir, p.Path))
	a.publish(id)
	return snap, nil
}
