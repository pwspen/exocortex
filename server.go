package main

// One `exo serve` per machine. It serves the UI, the tree API, a proxy to its
// local OpenCode (/oc/*), and a proxy to every peer machine (/m/<name>/*), so
// one browser tab can drive agents on the laptop, the desktop and a GPU box.
// Peers are plain URLs (use Tailscale); non-loopback calls need the token.

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var uiFS embed.FS

type App struct {
	cfg    *Config
	oc     *OC
	mu     sync.Mutex
	files  map[string]*fileStat
	hists  map[string]*History
	tree   *Node
	treeAt time.Time
	live   map[string]*Live
	h      http.Handler
}

func newApp(cfg *Config) *App {
	return &App{cfg: cfg, files: map[string]*fileStat{}, hists: map[string]*History{}, live: map[string]*Live{}}
}

func (a *App) invalidate() {
	a.mu.Lock()
	a.tree = nil
	a.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(v)
}

func readBody(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<20)).Decode(v)
}

// safeJoin resolves name inside the node directory of key, refusing escapes.
func (a *App) safeJoin(key, name string) (string, error) {
	base := a.keyDir(key)
	p := filepath.Join(base, filepath.FromSlash(path.Clean("/"+name)))
	if !strings.HasPrefix(p, a.cfg.Root) {
		return "", errors.New("path escapes root")
	}
	return p, nil
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	j := func(pattern string, h func(r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := h(r)
			writeJSON(w, v, err)
		})
	}
	q := func(r *http.Request, k string) string { return r.URL.Query().Get(k) }

	j("GET /api/ping", func(r *http.Request) (any, error) { return map[string]string{"machine": a.cfg.Machine}, nil })
	j("GET /api/config", func(r *http.Request) (any, error) { return a.cfg, nil })
	j("GET /api/machines", func(r *http.Request) (any, error) { return a.machines(), nil })
	j("GET /api/tree", func(r *http.Request) (any, error) { return a.Tree(), nil })
	j("GET /api/activity", func(r *http.Request) (any, error) { return a.ActivityTimes(), nil })
	j("GET /api/series", func(r *http.Request) (any, error) { return a.Series(q(r, "key")), nil })
	j("GET /api/state", func(r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		live := []*Live{}
		for _, l := range a.live {
			live = append(live, l)
		}
		sort.Slice(live, func(i, j int) bool { return live[i].Since < live[j].Since })
		return map[string]any{"machine": a.cfg.Machine, "now": time.Now().UnixMilli(), "live": live}, nil
	})

	j("GET /api/forks", func(r *http.Request) (any, error) { return a.ForkStatuses(), nil })
	j("POST /api/forks", func(r *http.Request) (any, error) {
		var b struct{ Key, Leaf, Kind, Note string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		ws, p := parseKey(b.Key)
		f, err := a.CreateFork(p, ws, nonEmpty(b.Leaf, slug(b.Note)), b.Kind, b.Note)
		a.invalidate()
		return f, err
	})
	j("POST /api/forks/merge", func(r *http.Request) (any, error) {
		var b struct {
			Name  string
			Force bool
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		f, err := a.Merge(b.Name, b.Force)
		if err != nil {
			return map[string]any{"fork": f, "error": err.Error()}, nil
		}
		return map[string]any{"fork": f}, nil
	})
	j("POST /api/forks/reject", func(r *http.Request) (any, error) {
		var b struct{ Name, Reason string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.Reject(b.Name, b.Reason)
	})
	j("POST /api/forks/drop", func(r *http.Request) (any, error) {
		var b struct{ Name string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.Drop(b.Name)
	})

	j("GET /api/diff", func(r *http.Request) (any, error) {
		ta, tb, e, err := a.Diff(nonEmpty(q(r, "a"), "HEAD"), nonEmpty(q(r, "b"), "@"))
		return map[string]any{"ta": ta, "tb": tb, "entries": e}, err
	})
	j("GET /api/filediff", func(r *http.Request) (any, error) {
		d, err := a.FileDiff(q(r, "ta"), q(r, "tb"), q(r, "path"), q(r, "old"))
		return map[string]string{"diff": d}, err
	})
	j("POST /api/nway", func(r *http.Request) (any, error) {
		var b struct {
			Base  string
			Sides []string
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.NWay(b.Base, b.Sides)
	})
	j("GET /api/refs", func(r *http.Request) (any, error) {
		out, _ := git(a.cfg.Root, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/tags")
		refs := []string{"@", "HEAD"}
		for _, f := range a.Forks() {
			if _, err := os.Stat(a.wsDir(f.Name)); err == nil {
				refs = append(refs, "@"+f.Name)
			}
		}
		return append(refs, strings.Fields(out)...), nil
	})

	j("GET /api/chats", func(r *http.Request) (any, error) { return a.Chats(q(r, "key")), nil })
	j("POST /api/chat", func(r *http.Request) (any, error) {
		var b struct {
			Key       string
			Pos       int
			Text      string
			Files     []File
			Ephemeral bool
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.NewChat(b.Key, b.Pos, b.Text, b.Files, b.Ephemeral)
	})
	j("POST /api/chat/prompt", func(r *http.Request) (any, error) {
		var b struct {
			Session, Text string
			Files         []File
			Pos           int
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.Prompt(b.Session, b.Text, b.Files, b.Pos)
	})
	j("POST /api/chat/fork", func(r *http.Request) (any, error) {
		var b ForkReq
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		s, f, err := a.ForkChat(b)
		a.invalidate()
		return map[string]any{"session": s, "fork": f}, err
	})
	j("GET /api/chat/log", func(r *http.Request) (any, error) {
		// Exported transcript, for chats whose OpenCode session is gone or remote.
		p, err := a.safeJoin(q(r, "key"), ".chats/"+q(r, "file"))
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(p)
		var rows []map[string]any
		for _, l := range strings.Split(string(b), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil {
				rows = append(rows, m)
			}
		}
		return rows, err
	})
	j("POST /api/classify", func(r *http.Request) (any, error) {
		var b struct{ Key, Text string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		k, why, err := a.Classify(b.Key, b.Text)
		return map[string]string{"key": k, "reason": why}, err
	})

	j("POST /api/metric", func(r *http.Request) (any, error) {
		var b struct {
			Key, Name, Note string
			Value           float64
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		a.invalidate()
		return nil, recordMetric(a.keyDir(b.Key), a.cfg.Machine, Metric{Name: b.Name, Value: b.Value, Note: b.Note, By: "ui"})
	})
	j("POST /api/measure", func(r *http.Request) (any, error) {
		var b struct{ Key string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.Measure(a.keyDir(b.Key)), nil
	})
	j("GET /api/file", func(r *http.Request) (any, error) {
		p, err := a.safeJoin(q(r, "key"), q(r, "name"))
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(p)
		return map[string]string{"text": string(b)}, err
	})
	j("GET /api/ideas", func(r *http.Request) (any, error) { return a.Ideas(q(r, "key")), nil })
	j("POST /api/node", func(r *http.Request) (any, error) {
		var b struct{ Key, Name, Description string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		k, err := a.NewNode(b.Key, b.Name, b.Description)
		return map[string]string{"key": k}, err
	})
	j("POST /api/move", func(r *http.Request) (any, error) {
		var b struct{ Key, Into string }
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		k, err := a.MoveNode(b.Key, b.Into)
		return map[string]string{"key": k}, err
	})

	// OpenCode passthrough: the chat view reads messages and streams events here.
	ocURL, _ := url.Parse(a.oc.url)
	oc := httputil.NewSingleHostReverseProxy(ocURL)
	oc.FlushInterval = -1
	baseDirector := oc.Director
	oc.Director = func(r *http.Request) {
		baseDirector(r)
		r.URL.Path = "/api/" + strings.TrimPrefix(r.URL.Path, "/oc/")
		r.Host = ocURL.Host
		a.oc.auth(r)
	}
	mux.Handle("/oc/", oc)

	mux.HandleFunc("/m/", a.peerProxy)
	sub, _ := fs.Sub(uiFS, "ui")
	if dev := os.Getenv("EXO_UI_DIR"); dev != "" {
		sub = os.DirFS(dev) // edit the UI without rebuilding
	}
	mux.Handle("/", http.FileServerFS(sub))
	a.h = a.guard(mux)
	return a.h
}

// guard lets loopback through and requires the shared token from anywhere
// else (peers send it as a header; a browser over Tailscale can use ?token=
// once, which sets a cookie).
func (a *App) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			h.ServeHTTP(w, r)
			return
		}
		tok := r.Header.Get("X-Exo-Token")
		if tok == "" {
			if c, err := r.Cookie("exo_token"); err == nil {
				tok = c.Value
			}
		}
		if t := r.URL.Query().Get("token"); t != "" {
			tok = t
			http.SetCookie(w, &http.Cookie{Name: "exo_token", Value: t, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/"})
		}
		if a.cfg.Token == "" || tok != a.cfg.Token {
			http.Error(w, "exo: token required for non-local access", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (a *App) peerProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/m/")
	name, sub, _ := strings.Cut(rest, "/")
	if name == a.cfg.Machine {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + sub
		a.h.ServeHTTP(w, r2)
		return
	}
	peer, ok := a.cfg.Peers[name]
	if !ok {
		http.Error(w, "unknown machine "+name, 404)
		return
	}
	u, err := url.Parse(peer)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	p := httputil.NewSingleHostReverseProxy(u)
	p.FlushInterval = -1
	d := p.Director
	p.Director = func(r *http.Request) {
		d(r)
		r.URL.Path = "/" + sub
		r.Host = u.Host
		r.Header.Set("X-Exo-Token", a.cfg.Token)
	}
	p.ServeHTTP(w, r)
}

func (a *App) machines() []map[string]any {
	out := []map[string]any{{"name": a.cfg.Machine, "self": true, "ok": true}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for name, u := range a.cfg.Peers {
		if name == a.cfg.Machine {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &http.Client{Timeout: 1500 * time.Millisecond}
			req, _ := http.NewRequest("GET", strings.TrimRight(u, "/")+"/api/ping", nil)
			req.Header.Set("X-Exo-Token", a.cfg.Token)
			resp, err := c.Do(req)
			ok := err == nil && resp.StatusCode == 200
			if resp != nil {
				resp.Body.Close()
			}
			mu.Lock()
			out = append(out, map[string]any{"name": name, "ok": ok})
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// Chats lists a node's chats: exported logs on disk (from every machine,
// once synced via git) plus this machine's OpenCode sessions in that dir.
func (a *App) Chats(key string) []map[string]any {
	dir := a.keyDir(key)
	seen := map[string]bool{}
	out := []map[string]any{}
	files, _ := filepath.Glob(filepath.Join(dir, ".chats", "*", "*.jsonl"))
	for _, f := range files {
		ci := readChatInfo(f)
		if ci == nil {
			continue
		}
		rel, _ := filepath.Rel(filepath.Join(dir, ".chats"), f)
		seen[ci.Session] = true
		out = append(out, map[string]any{"session": ci.Session, "title": ci.Title, "machine": ci.Machine,
			"created": ci.Created, "updated": ci.Updated, "model": ci.Model, "msgs": ci.Msgs,
			"parent": ci.Parent, "fork_at": ci.ForkAt, "file": filepath.ToSlash(rel)})
	}
	var r struct{ Data []ocSession }
	if a.oc.do("GET", "/api/session?limit=50&directory="+url.QueryEscape(dir), nil, &r) == nil {
		for _, s := range r.Data {
			if seen[s.ID] || s.Location.Directory != dir {
				continue
			}
			row := map[string]any{"session": s.ID, "title": s.Title, "machine": a.cfg.Machine,
				"created": s.Time.Created, "updated": s.Time.Updated, "model": modelStr(s.Model), "unexported": true}
			if s.Fork != nil {
				row["parent"], row["fork_at"] = s.Fork.SessionID, s.Fork.Boundary.MessageID
			}
			out = append(out, row)
		}
	}
	a.mu.Lock()
	for _, row := range out {
		if _, ok := a.live[row["session"].(string)]; ok {
			row["live"] = true
		}
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		ui, _ := out[i]["updated"].(int64)
		uj, _ := out[j]["updated"].(int64)
		return ui > uj
	})
	return out
}

// Ideas are bullet lines from IDEAS.md in the node and its ancestors.
func (a *App) Ideas(key string) []string {
	var out []string
	ws, p := parseKey(key)
	for _, d := range append([]string{p}, ancestors(p + "/x")[1:]...) {
		b, _ := os.ReadFile(filepath.Join(a.keyDir(nodeKey(ws, d)), "IDEAS.md"))
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if s, ok := strings.CutPrefix(l, "- "); ok && !strings.HasPrefix(s, "[x]") {
				out = append(out, strings.TrimPrefix(s, "[ ] "))
			}
			if len(out) >= a.cfg.Ideas {
				return out
			}
		}
	}
	return out
}
