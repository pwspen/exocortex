package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type historyRequest struct {
	Ref     string `json:"ref"`
	Commit  string `json:"commit"`
	Project string `json:"project"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
}

type historyPage struct {
	Chat     Chat  `json:"chat"`
	Messages []Msg `json:"messages"`
	Next     *int  `json:"next,omitempty"`
}

var commitHash = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
var publicRef = regexp.MustCompile(`^[0-9a-f]{32}$`)

func commitChatRef(message string) string {
	for _, line := range strings.Split(message, "\n") {
		if ref, ok := strings.CutPrefix(line, "Exo-Chat: "); ok && publicRef.MatchString(strings.TrimSpace(ref)) {
			return strings.TrimSpace(ref)
		}
	}
	return ""
}

func (a *App) resolveHistory(in historyRequest) (Chat, error) {
	if in.Commit != "" {
		p, ok := a.project(in.Project)
		if !ok {
			return Chat{}, errors.New("choose a project for commit lookup")
		}
		if !commitHash.MatchString(in.Commit) {
			return Chat{}, errors.New("use a commit hash")
		}
		message, err := git(p.Repo, "show", "-s", "--format=%B", in.Commit+"^{commit}")
		if err != nil {
			return Chat{}, err
		}
		in.Ref = commitChatRef(message)
		if in.Ref == "" {
			// Existing commits retain their original hashes; use recorded associations.
			a.mu.RLock()
			defer a.mu.RUnlock()
			for _, c := range a.chats {
				if c.Project != p.Slug {
					continue
				}
				for _, v := range c.Commits {
					if strings.HasPrefix(v.SHA, in.Commit) {
						return *c, nil
					}
				}
			}
			return Chat{}, errors.New("this commit has no local chat reference")
		}
	}
	db, err := a.historyDB()
	if err != nil {
		return Chat{}, err
	}
	b, err := db.Resolve(in.Ref)
	if err != nil {
		return Chat{}, errors.New("no local chat matches this reference")
	}
	var c Chat
	if err = json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if _, ok := a.project(c.Project); !ok {
		return Chat{}, errors.New("chat project is not registered")
	}
	return c, nil
}

func (a *App) readHistory(in historyRequest) (historyPage, error) {
	if in.Offset < 0 {
		return historyPage{}, errors.New("offset must be nonnegative")
	}
	if in.Limit <= 0 {
		in.Limit = 50
	}
	in.Limit = min(in.Limit, 100)
	c, err := a.resolveHistory(in)
	if err != nil {
		return historyPage{}, err
	}
	db, err := a.historyDB()
	if err != nil {
		return historyPage{}, err
	}
	records, err := db.Records(c.ID, "messages", in.Offset, in.Limit+1)
	if err != nil {
		return historyPage{}, err
	}
	out := historyPage{Chat: c}
	if len(records) > in.Limit {
		n := in.Offset + in.Limit
		out.Next = &n
		records = records[:in.Limit]
	}
	out.Messages, err = decodeRecords[Msg](records)
	return out, err
}

const toolReadChat = "read_chat"

var readChatTool = map[string]any{
	"name":        toolReadChat,
	"description": "Read a private exo conversation by search result ID/ref or source commit hash. Returns ordered messages and a next offset; use it to continue reading.",
	"inputSchema": map[string]any{
		"type": "object", "required": []string{"dir"},
		"properties": map[string]any{
			"dir":     map[string]any{"type": "string", "description": "Your working directory, as an absolute path."},
			"ref":     map[string]any{"type": "string", "description": "Chat ID or opaque Exo-Chat reference."},
			"commit":  map[string]any{"type": "string", "description": "Commit hash in this project; use instead of ref."},
			"project": map[string]any{"type": "string", "description": "Project for commit lookup; defaults to your project."},
			"offset":  map[string]any{"type": "integer", "minimum": 0},
			"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
		},
	},
	"annotations": map[string]any{"readOnlyHint": true},
}

func (a *App) readChatCall(chat string, args json.RawMessage) (string, error) {
	var in struct {
		Dir string `json:"dir"`
		historyRequest
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	c, _, ok := a.chatAt(in.Dir)
	if !ok || (chat != "" && chat != c.ID) {
		return "", errors.New("dir isn't your chat's worktree; pass your working directory")
	}
	if in.Project == "" {
		in.Project = c.Project
	}
	page, err := a.readHistory(in.historyRequest)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(page)
	return string(b), err
}

func historyInput(r *http.Request) (historyRequest, error) {
	q := r.URL.Query()
	in := historyRequest{Ref: q.Get("ref"), Commit: q.Get("commit"), Project: q.Get("project")}
	for key, target := range map[string]*int{"offset": &in.Offset, "limit": &in.Limit} {
		if s := q.Get(key); s != "" {
			n, e := strconv.Atoi(s)
			if e != nil {
				return in, fmt.Errorf("invalid %s", key)
			}
			*target = n
		}
	}
	return in, nil
}

// Export deliberately excludes tool payloads, attachments, context and raw sessions.
func (a *App) exportHistory(ref, format string) ([]byte, error) {
	if format != "markdown" && format != "jsonl" {
		return nil, errors.New("choose markdown or jsonl")
	}
	c, err := a.resolveHistory(historyRequest{Ref: ref})
	if err != nil {
		return nil, err
	}
	db, err := a.historyDB()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if format == "markdown" {
		fmt.Fprintf(&out, "# %s\n\n", c.Title)
	} else {
		if err = json.NewEncoder(&out).Encode(map[string]string{"title": c.Title, "ref": c.Ref}); err != nil {
			return nil, err
		}
	}
	for offset := 0; ; offset += 100 {
		rows, e := db.Records(c.ID, "messages", offset, 100)
		if e != nil {
			return nil, e
		}
		msgs, e := decodeRecords[Msg](rows)
		if e != nil {
			return nil, e
		}
		for _, m := range msgs {
			text := searchable(m)
			if text == "" {
				continue
			}
			text = exportImage.ReplaceAllString(text, "[image omitted]")
			if format == "markdown" {
				fmt.Fprintf(&out, "## %s · %s\n\n%s\n\n", m.Role, time.UnixMilli(m.Time).UTC().Format(time.RFC3339), text)
			} else {
				if e = json.NewEncoder(&out).Encode(struct {
					Role string `json:"role"`
					Text string `json:"text"`
					Time int64  `json:"time"`
				}{m.Role, text, m.Time}); e != nil {
					return nil, e
				}
			}
		}
		if len(rows) < 100 {
			break
		}
	}
	return out.Bytes(), nil
}

var exportImage = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)

func (a *App) historyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		in, err := historyInput(r)
		if err != nil {
			reply(w, nil, err)
			return
		}
		page, err := a.readHistory(in)
		reply(w, page, err)
	})
	mux.HandleFunc("GET /api/chats/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		format := r.URL.Query().Get("format")
		data, err := a.exportHistory(r.PathValue("id"), format)
		if err != nil {
			reply(w, nil, err)
			return
		}
		ext, mime := "md", "text/markdown"
		if format == "jsonl" {
			ext, mime = "jsonl", "application/x-ndjson"
		}
		w.Header().Set("Content-Type", mime+"; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="chat.`+ext+`"`)
		_, _ = w.Write(data)
	})
}
