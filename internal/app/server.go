package app

// The HTTP surface. The app and each repo's hosted pages are different
// origins, and that boundary is a security feature: pages an agent wrote run
// at <slug>.localhost and must never reach the API that approves its actions.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"exocortex/agent"
	"exocortex/web"
)

const (
	// maxBody caps a request to the API, attachments included.
	maxBody = 64 << 20
	// maxMCPBody caps one call to exo's MCP server.
	maxMCPBody = 1 << 20
	// maxResponse caps an outside service's reply, and an audio clip sent to a flow.
	maxResponse = 8 << 20
	// hubBuffer is how many events a slow page may fall behind before it's dropped.
	hubBuffer = 256
	// pingEvery keeps the event stream open through idle proxies.
	pingEvery = 25 * time.Second
)

type Hub struct {
	mu   sync.Mutex
	subs map[chan []byte]bool
}

func (h *Hub) add() chan []byte {
	ch := make(chan []byte, hubBuffer)
	h.mu.Lock()
	h.subs[ch] = true
	h.mu.Unlock()
	return ch
}

func (h *Hub) drop(ch chan []byte) {
	h.mu.Lock()
	delete(h.subs, ch)
	h.mu.Unlock()
}

// send drops messages for a client that fell behind. Clients treat events as
// hints and reload state, so a gap can't leave them wrong for long.
func (h *Hub) send(b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- b:
		default:
		}
	}
}

func (a *App) publish(id string) {
	a.mu.RLock()
	c, ok := a.chats[id]
	if !ok {
		a.mu.RUnlock()
		return
	}
	ev := map[string]any{"chat": *c}
	if ms := a.msgs[id]; len(ms) > 0 {
		ev["last"] = ms[len(ms)-1]
	}
	b, err := json.Marshal(ev)
	a.mu.RUnlock()
	if err == nil {
		a.hub.send(b)
	}
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func readBody(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody)).Decode(v)
}

type projectView struct {
	Project
	Open      int    `json:"open"`
	Working   int    `json:"working"`
	Attention int    `json:"attention"`
	Top       int    `json:"top"` // lowest attention rank, or -1
	Site      string `json:"site,omitempty"`
}

func (a *App) siteURL(r *http.Request, p Project) string {
	root, err := openSite(p)
	if err != nil {
		return ""
	}
	_ = root.Close()
	_, port, _ := net.SplitHostPort(r.Host)
	return fmt.Sprintf("http://%s.localhost:%s/", p.Slug, port)
}

func (a *App) state(r *http.Request) map[string]any {
	a.mu.RLock()
	ps := slices.Clone(a.projects)
	views := make([]projectView, 0, len(ps))
	for _, p := range ps {
		v := projectView{Project: p, Top: -1}
		for _, c := range a.chats {
			if c.Project != p.Slug || !c.open() {
				continue
			}
			v.Open++
			if c.Status == StatusWorking {
				v.Working++
			}
			if rank, _ := attention(c); rank >= 0 {
				v.Attention++
				if v.Top < 0 || rank < v.Top {
					v.Top = rank
				}
			}
		}
		views = append(views, v)
	}
	roster := slices.Clone(a.cfg.Roster)
	a.mu.RUnlock()
	for i := range views {
		views[i].Site = a.siteURL(r, views[i].Project)
	}
	return map[string]any{"projects": views, "chats": a.OpenChats(), "roster": roster, "agents": agentViews(), "meter": a.meter(time.Now()),
		"runpod": a.runpodMeter(), "boot": a.boot, "restart": a.restartStatus()}
}

func (a *App) chatsFor(slug string) []Chat {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []Chat{}
	for _, c := range a.chats {
		if c.Project == slug {
			out = append(out, *c)
		}
	}
	// Open chats keep the order they started in, like the sidebar. Ended ones
	// show the latest first.
	slices.SortFunc(out, func(x, y Chat) int {
		if x.open() != y.open() {
			if x.open() {
				return -1
			}
			return 1
		}
		if x.open() {
			return cmp.Compare(x.Created, y.Created)
		}
		return cmp.Compare(y.Updated, x.Updated)
	})
	return out
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/machines", func(w http.ResponseWriter, r *http.Request) { reply(w, a.machineView(), nil) })
	mux.HandleFunc("POST /api/chats/{id}/handoff", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Project string `json:"project"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := a.Handoff(r.PathValue("id"), b.Project)
		reply(w, c, err)
	})
	mux.HandleFunc("GET /api/tasks", func(w http.ResponseWriter, r *http.Request) { reply(w, a.taskView(), nil) })
	mux.HandleFunc("POST /api/tasks", func(w http.ResponseWriter, r *http.Request) {
		var e taskEdit
		if err := readBody(r, &e); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.editTask(e))
	})
	// The token comes from ~/.exo/token or `exo open`; see auth.go.
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Token string `json:"token"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		tok, err := apiToken()
		if err == nil && !sameToken(strings.TrimSpace(b.Token), tok) {
			err = errors.New("that isn't exo's token")
		}
		if err == nil {
			setTokenCookie(w, tok)
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.state(r), nil) })
	mux.HandleFunc("GET /api/events", a.events)
	mux.HandleFunc("/mcp", a.serveMCP)
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) { reply(w, a.models(), nil) })
	mux.HandleFunc("GET /api/effort", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		levels, err := a.EffortLevels(q.Get("project"), q.Get("slot"), q.Get("chat"))
		reply(w, levels, err)
	})
	mux.HandleFunc("PUT /api/models", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Roster []Slot `json:"roster"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetModels(b.Roster))
	})
	mux.HandleFunc("GET /api/usage", func(w http.ResponseWriter, r *http.Request) {
		report, err := a.usageReport(r.URL.Query().Get("period"), time.Now())
		reply(w, report, err)
	})
	mux.HandleFunc("PUT /api/usage/budget", func(w http.ResponseWriter, r *http.Request) {
		var b Budget
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetBudget(b))
	})
	mux.HandleFunc("GET /api/settings/{id}", func(w http.ResponseWriter, r *http.Request) {
		view, err := a.Settings(r.PathValue("id"))
		reply(w, view, err)
	})
	mux.HandleFunc("PUT /api/settings/{id}", func(w http.ResponseWriter, r *http.Request) {
		var values map[string]any
		if err := readBody(r, &values); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SaveSettings(r.PathValue("id"), values))
	})
	mux.HandleFunc("GET /api/allowlist", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"bash": a.allowed(), "defaults": defaultAllowlist}, nil)
	})
	mux.HandleFunc("PUT /api/allowlist", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Bash []string `json:"bash"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetAllowlist(b.Bash))
	})
	mux.HandleFunc("PUT /api/tools/{name}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Policy string `json:"policy"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetToolPolicy(r.PathValue("name"), b.Policy))
	})
	mux.HandleFunc("GET /api/runpod", func(w http.ResponseWriter, r *http.Request) { reply(w, a.runpodSettings(), nil) })
	mux.HandleFunc("PUT /api/runpod/key", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Key string `json:"key"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetRunPodKey(b.Key))
	})
	mux.HandleFunc("PUT /api/runpod/config", func(w http.ResponseWriter, r *http.Request) {
		var b RunPodConfig
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetRunPodConfig(b))
	})
	mux.HandleFunc("POST /api/runpod/pods/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.StopPod(r.PathValue("id")))
	})
	// pod-proxy asks here where a pod is. It sends no Origin, like any non-browser client.
	mux.HandleFunc("GET /api/runpod/pods/{id}/ssh", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.podSSH(r.PathValue("id"))
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/flows", func(w http.ResponseWriter, r *http.Request) { reply(w, a.FlowViews(), nil) })
	mux.HandleFunc("PUT /api/flows/{flow}/use", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Provider string `json:"provider"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetFlowProvider(r.PathValue("flow"), b.Provider))
	})
	mux.HandleFunc("PUT /api/flows/{flow}/providers/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b ProviderOverride
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetProviderOverride(r.PathValue("flow"), r.PathValue("id"), b))
	})
	mux.HandleFunc("PUT /api/keys/{name}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Key string `json:"key"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, SetFlowKey(r.PathValue("name"), b.Key))
	})
	mux.HandleFunc("POST /api/flows/{flow}/run", a.runFlow)
	mux.HandleFunc("GET /api/sandbox", func(w http.ResponseWriter, r *http.Request) { reply(w, a.SandboxView(), nil) })
	mux.HandleFunc("PUT /api/sandbox", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Use string `json:"use"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetSandbox(b.Use))
	})
	mux.HandleFunc("PUT /api/sandbox/token", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Token string `json:"token"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, SetClaudeToken(strings.TrimSpace(b.Token)))
	})
	mux.HandleFunc("GET /api/scan", func(w http.ResponseWriter, r *http.Request) { reply(w, a.scan(), nil) })
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Path string `json:"path"`
			AddOptions
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		ps, err := a.AddProject(b.Path, b.AddOptions)
		reply(w, ps, err)
	})
	mux.HandleFunc("POST /api/projects/new", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name string `json:"name"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		ps, err := a.CreateProject(b.Name)
		reply(w, ps, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/settings", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Base        string `json:"base"`
			Grace       bool   `json:"grace"`
			AutoRestart bool   `json:"auto_restart"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.UpdateProject(r.PathValue("slug"), b.Base, b.Grace, b.AutoRestart))
	})
	mux.HandleFunc("POST /api/projects/{slug}/restart/frontend", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.RestartFrontend(r.PathValue("slug")))
	})
	mux.HandleFunc("POST /api/projects/{slug}/restart/backend", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.RestartBackend(r.PathValue("slug")))
	})
	mux.HandleFunc("POST /api/import/inspect", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Source string `json:"source"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		report, err := a.Inspect(b.Source)
		reply(w, report, err)
	})
	mux.HandleFunc("GET /api/import/github", func(w http.ResponseWriter, r *http.Request) {
		repos, err := githubRepos()
		reply(w, repos, err)
	})
	mux.HandleFunc("POST /api/projects/reorder", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Slug   string
			Before string
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		err := a.ReorderProject(b.Slug, b.Before)
		if err == nil {
			a.hub.send([]byte(`{"projects":true}`))
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/archive", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Archived bool }
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		err := a.SetProjectArchived(r.PathValue("slug"), b.Archived)
		if err == nil {
			a.hub.send([]byte(`{"projects":true}`))
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("DELETE /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.RemoveProject(r.PathValue("slug")))
	})
	mux.HandleFunc("GET /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.project(r.PathValue("slug"))
		if !ok {
			reply(w, nil, errors.New("no such project"))
			return
		}
		// A LOC failure shouldn't take the rest of the project page with it.
		chats := a.chatsFor(p.Slug)
		out := map[string]any{"project": p, "chats": chats, "site": a.siteURL(r, p), "branches": localBranches(p.Repo)}
		loc, err := a.loc.Series(p)
		if err != nil {
			loc = []LOCPoint{}
			out["loc_error"] = err.Error()
		}
		out["lanes"] = lanes(p, loc, chats)
		a.mu.RLock()
		out["loc"], out["checks"] = loc, a.checks[p.Slug]
		a.mu.RUnlock()
		if info := restartInfo(p); info != nil {
			out["restart"] = info
		}
		reply(w, out, nil)
	})
	mux.HandleFunc("GET /api/projects/{slug}/history", func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.project(r.PathValue("slug"))
		if !ok {
			reply(w, nil, errors.New("no such project"))
			return
		}
		skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
		if skip < 0 {
			skip = 0
		}
		commits, err := projectHistory(p, skip)
		reply(w, commits, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/check", func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.project(r.PathValue("slug"))
		if !ok {
			reply(w, nil, errors.New("no such project"))
			return
		}
		res := a.runChecks(p, p.Dir(), false)
		a.mu.Lock()
		a.checks[p.Slug] = &res
		a.mu.Unlock()
		if res.OK {
			a.endGrace(p.Slug)
		}
		reply(w, res, nil)
	})
	mux.HandleFunc("GET /api/projects/{slug}/sessions", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.ClaudeSessions(r.PathValue("slug"))
		reply(w, list, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/sessions", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Sessions []string `json:"sessions"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		n, err := a.ImportSessions(r.PathValue("slug"), b.Sessions)
		reply(w, map[string]int{"imported": n}, err)
	})
	mux.HandleFunc("POST /api/chats", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Project string `json:"project"`
			Slot    string `json:"slot"`
			Effort  string `json:"effort"`
			Reply
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := a.NewChat(b.Project, b.Slot, b.Effort, b.Reply)
		reply(w, c, err)
	})
	mux.HandleFunc("POST /api/context/preview", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Project string        `json:"project"`
			Chat    string        `json:"chat"`
			Items   []ContextItem `json:"items"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		v, err := a.ContextPreview(b.Project, b.Chat, b.Items)
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/context/files", func(w http.ResponseWriter, r *http.Request) {
		top, _, err := a.contextDir(r.URL.Query().Get("project"), r.URL.Query().Get("chat"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		files, err := listFiles(top)
		reply(w, map[string]any{"top": top, "files": files}, err)
	})
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		hits, err := a.Search(q.Get("q"), q.Get("project"), 0)
		reply(w, hits, err)
	})
	mux.HandleFunc("GET /api/chats/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		c, ok := a.chat(id)
		if !ok {
			reply(w, nil, errors.New("no such chat"))
			return
		}
		a.mu.RLock()
		msgs := slices.Clone(a.msgs[id])
		a.mu.RUnlock()
		if msgs == nil {
			msgs = []Msg{}
		}
		if p, ok := a.project(c.Project); ok {
			for i := range msgs {
				if msgs[i].Role == "assistant" {
					msgs[i].Text = captureMessageImages(c, chatLogDir(p, c.ID), msgs[i].Text)
				}
			}
		}
		reply(w, map[string]any{"chat": c, "messages": msgs}, nil)
	})
	mux.HandleFunc("GET /api/chats/{id}/diff", func(w http.ResponseWriter, r *http.Request) {
		c, ok := a.chat(r.PathValue("id"))
		if !ok || !c.open() {
			reply(w, map[string]string{"diff": ""}, nil)
			return
		}
		p, _ := a.project(c.Project)
		d, err := diffAgainstBase(c.Worktree, p.Base)
		reply(w, map[string]string{"diff": d}, err)
	})
	mux.HandleFunc("GET /api/chats/{id}/local-image", func(w http.ResponseWriter, r *http.Request) {
		c, ok := a.chat(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		p, ok := a.project(c.Project)
		if !ok {
			http.NotFound(w, r)
			return
		}
		name, err := captureImage(c.Worktree, chatLogDir(p, c.ID), r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/api/chats/"+c.ID+"/images/"+name, http.StatusFound)
	})
	mux.HandleFunc("GET /api/chats/{id}/images/{name}", func(w http.ResponseWriter, r *http.Request) {
		c, ok := a.chat(r.PathValue("id"))
		p, ok2 := a.project(c.Project)
		if !ok || !ok2 {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(filepath.Join(chatLogDir(p, c.ID), "images"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer root.Close()
		http.ServeFileFS(w, r, root.FS(), r.PathValue("name"))
	})
	act := func(path string, f func(id string, r *http.Request) (any, error)) {
		mux.HandleFunc("POST /api/chats/{id}/"+path, func(w http.ResponseWriter, r *http.Request) {
			v, err := f(r.PathValue("id"), r)
			reply(w, v, err)
		})
	}
	act("send", func(id string, r *http.Request) (any, error) {
		var b Reply
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.Send(id, b)
	})
	act("followup", func(id string, r *http.Request) (any, error) {
		var b struct {
			Idea   string `json:"idea"`
			Action string `json:"action"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.openFollowup(id, b.Idea, b.Action)
	})
	act("retry-followups", func(id string, _ *http.Request) (any, error) {
		a.mu.Lock()
		c := a.chats[id]
		if c == nil || c.Status != StatusMerged || c.FollowupState != "failed" {
			a.mu.Unlock()
			return nil, errors.New("no failed follow-up scan")
		}
		c.FollowupState = "pending"
		a.mu.Unlock()
		a.persist(id, "retry follow-up suggestions")
		go a.suggestFollowups(id)
		return nil, nil
	})
	act("answer", func(id string, r *http.Request) (any, error) {
		var b struct {
			Ask string `json:"ask"`
			Answer
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.Answer(id, b.Ask, b.Answer)
	})
	act("auto-approve", func(id string, r *http.Request) (any, error) {
		var b struct {
			On bool `json:"on"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.SetAutoApprove(id, b.On)
	})
	act("effort", func(id string, r *http.Request) (any, error) {
		var b struct {
			Effort string `json:"effort"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.SetEffort(id, b.Effort)
	})
	act("decide", func(id string, r *http.Request) (any, error) {
		var b struct {
			Call    string `json:"call"`
			Approve bool   `json:"approve"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return nil, a.Decide(id, b.Call, b.Approve)
	})
	act("continue", func(id string, _ *http.Request) (any, error) { return a.Continue(id) })
	act("reopen", func(id string, _ *http.Request) (any, error) { return a.Reopen(id) })
	act("stop", func(id string, _ *http.Request) (any, error) { return nil, a.Stop(id) })
	act("merge", func(id string, _ *http.Request) (any, error) { return a.Merge(id) })
	act("close", func(id string, _ *http.Request) (any, error) { return nil, a.Close(id) })
	act("seen", func(id string, _ *http.Request) (any, error) { a.MarkSeen(id); return nil, nil })

	sub, err := fs.Sub(web.Files, "dist")
	if err != nil {
		log.Fatal(err)
	}
	var ui http.Handler = http.FileServerFS(sub)
	if dir := os.Getenv("EXO_UI_DIR"); dir != "" {
		ui = http.FileServer(http.Dir(dir))
	}
	mux.Handle("/", a.serveUI(ui))
	return a.guard(mux)
}

// guard is the origin boundary described at the top of this file.
func (a *App) guard(app http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if slug, ok := strings.CutSuffix(host, ".localhost"); ok {
			a.serveSite(w, r, slug)
			return
		}
		// Agents in containers reach exo by their gateway's name, and only for MCP.
		if containerHosts[host] && r.URL.Path != "/mcp" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// Refusing other hostnames stops DNS rebinding from reaching the API.
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && !containerHosts[host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// No other page may frame the app, which would let it trick a click on Approve.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		// Agents' MCP clients send no Origin and browsers always do, so no web
		// page can call the gateway, whose tools spend money.
		if r.URL.Path == "/mcp" && r.Header.Get("Origin") != "" {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); strings.HasPrefix(r.URL.Path, "/api/") && o != "" && o != "http://"+r.Host {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/login" && !signedIn(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"signed out","signed_out":true}` + "\n"))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/mcp" && signIn(w, r) {
			return
		}
		if a.previewMode && (r.URL.Path == "/mcp" || (r.Method != "GET" && r.Method != "HEAD")) {
			http.Error(w, "snapshot preview is read-only", http.StatusForbidden)
			return
		}
		app.ServeHTTP(w, r)
	})
}

// containerHosts are the names containers use for the machine they run on.
var containerHosts = map[string]bool{"host.containers.internal": true, "host.docker.internal": true}

// serveSite hosts a project's static pages. os.Root stops symlinks and ..
// escaping the project, then the site folder, so neither exo.json nor a link
// in the folder can publish a file from outside it.
func (a *App) serveSite(w http.ResponseWriter, r *http.Request, slug string) {
	p, ok := a.project(slug)
	if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	root, err := openSite(p)
	if err != nil {
		http.Error(w, "This project has no site folder yet.", http.StatusNotFound)
		return
	}
	defer root.Close()
	http.FileServerFS(root.FS()).ServeHTTP(w, r)
}

func openSite(p Project) (*os.Root, error) {
	proj, err := os.OpenRoot(p.Dir())
	if err != nil {
		return nil, err
	}
	defer proj.Close()
	return proj.OpenRoot(cmp.Or(filepath.Clean(loadRepoConfig(p.Dir()).Site), "."))
}

func (a *App) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()
	ch := a.hub.add()
	defer a.hub.drop(ch)
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

var hiddenDirRe = regexp.MustCompile(`^[._]`)

// scan suggests repos to add, since a browser can't hand over a folder path.
func (a *App) scan() []string {
	out := []string{}
	have := map[string]bool{}
	a.mu.RLock()
	for _, p := range a.projects {
		have[p.Repo] = true
	}
	a.mu.RUnlock()
	for _, dir := range a.cfg.ScanDirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if _, err := os.Stat(filepath.Join(path, ".git")); e.IsDir() && err == nil && !have[path] {
				out = append(out, path)
			}
		}
	}
	return out
}

// AgentView is one agent for the UI. Models and Error are only on the
// settings page: suggestions for a roster slot, or why listing them failed.
type AgentView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hint string `json:"hint"`
	Help string `json:"help"`
	// Settings means the agent has fields of its own, at agent-<id>.
	Settings bool     `json:"settings"`
	Models   []string `json:"models,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// agentViews are sorted by name, so the page doesn't reshuffle.
func agentViews() []AgentView {
	var out []AgentView
	for id, k := range agent.Kinds {
		out = append(out, AgentView{ID: id, Name: k.Name, Hint: k.ModelHint, Help: k.ModelHelp, Settings: len(k.Fields) > 0})
	}
	slices.SortFunc(out, func(x, y AgentView) int { return strings.Compare(x.Name, y.Name) })
	return out
}

func (a *App) models() map[string]any {
	a.mu.RLock()
	out := map[string]any{"roster": slices.Clone(a.cfg.Roster)}
	a.mu.RUnlock()
	agents := agentViews()
	for i, v := range agents {
		list, err := a.runners[v.ID].Models()
		agents[i].Models = append([]string{}, list...)
		if err != nil {
			agents[i].Error = err.Error()
		}
	}
	out["agents"] = agents
	return out
}

// SetModels saves the roster and applies it at once. Chats keep the agent and
// model they started with, so removing a slot can't break one.
func (a *App) SetModels(roster []Slot) error {
	for i := range roster {
		roster[i].Name = strings.TrimSpace(roster[i].Name)
		roster[i].Model = strings.TrimSpace(roster[i].Model)
	}
	if err := saveModels(roster); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Roster = roster
	a.mu.Unlock()
	return nil
}

func (a *App) allowed() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.allowed()
}

// SetAllowlist saves the list for agents started from now on. Claude Code reads
// it when a chat's process starts; pi checks it on every tool call.
func (a *App) SetAllowlist(list []string) error {
	list, err := normalizeAllowlist(list)
	if err != nil {
		return err
	}
	if slices.Equal(list, defaultAllowlist) {
		list = nil
	}
	if err := updateConfig(func(c *Config) { c.Allowlist = list }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Allowlist = list
	a.mu.Unlock()
	return nil
}

// SetLifetime saves how long a read, unanswered chat stays open, and applies it
// at once.
func (a *App) SetLifetime(minutes int) error {
	if err := saveLifetime(minutes); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.ChatLifetimeMinutes = minutes
	a.mu.Unlock()
	return nil
}

// AddOptions choose how a repo joins. An empty Base means its default branch.
type AddOptions struct {
	Monorepo bool   `json:"monorepo"`
	Base     string `json:"base"`
	Grace    bool   `json:"grace"`
}

// resolveRepo turns a pasted path into the repo root and the absolute folder.
func resolveRepo(path string) (repo, abs string, err error) {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, rest)
	}
	if repo, err = repoRoot(path); err != nil {
		return "", "", err
	}
	if !hasCommits(repo) {
		return "", "", fmt.Errorf("%s has no commits yet; make one first", repo)
	}
	if abs, err = filepath.EvalSymlinks(path); err != nil {
		return "", "", err
	}
	abs, err = filepath.Abs(abs)
	return repo, abs, err
}

// projectFolders lists the top-level folders that count as monorepo projects.
func projectFolders(abs string) []string {
	var out []string
	entries, _ := os.ReadDir(abs)
	for _, e := range entries {
		if !e.IsDir() || hiddenDirRe.MatchString(e.Name()) || hasDir(e.Name()+"/x", vendoredDirs) {
			continue
		}
		if tracked, _ := git(abs, "ls-files", e.Name()); tracked != "" {
			out = append(out, e.Name())
		}
	}
	return out
}

// AddProject registers a repo, or with Monorepo set, each top-level folder of
// it. A subfolder path on its own also works: a project is a repo plus a path.
func (a *App) AddProject(path string, opt AddOptions) ([]Project, error) {
	repo, abs, err := resolveRepo(path)
	if err != nil {
		return nil, err
	}
	base := opt.Base
	if base == "" {
		base = baseBranch(repo)
	} else if !branchExists(repo, base) {
		return nil, fmt.Errorf("no branch %q in %s", base, repo)
	}
	rel, err := filepath.Rel(repo, abs)
	if err != nil {
		return nil, err
	}
	paths := []string{rel}
	if opt.Monorepo {
		paths = nil
		for _, name := range projectFolders(abs) {
			paths = append(paths, filepath.Join(rel, name))
		}
		if len(paths) == 0 {
			return nil, errors.New("no tracked folders to add")
		}
	}
	if err := prepareRepo(repo); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var added []Project
	for _, rp := range paths {
		name := filepath.Base(repo)
		if rp != "." {
			name = rp
			if opt.Monorepo {
				name = filepath.Base(rp)
			}
		}
		if i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Repo == repo && p.Path == rp }); i >= 0 {
			added = append(added, a.projects[i])
			continue
		}
		slug := slugify(name)
		for n := 2; slices.ContainsFunc(a.projects, func(p Project) bool { return p.Slug == slug }); n++ {
			slug = fmt.Sprintf("%s-%d", slugify(name), n)
		}
		p := Project{Slug: slug, Name: name, Repo: repo, Path: rp, Base: base, Grace: opt.Grace}
		a.projects = append(a.projects, p)
		added = append(added, p)
		// The import report already ran these, so the project page can show them.
		if r, ok := a.reports[p.Dir()]; ok {
			a.checks[slug] = r
		}
	}
	return added, saveProjects(a.projects)
}

// endGrace turns enforcement on after a project first passes every check. The
// server owns this, because the commit hook runs in a separate process.
func (a *App) endGrace(slug string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug }); i >= 0 && a.projects[i].Grace {
		a.projects[i].Grace = false
		if err := saveProjects(a.projects); err != nil {
			log.Print(err)
		}
	}
}

// UpdateProject changes a project's base branch, grace period or restart on merge.
func (a *App) UpdateProject(slug, base string, grace, autoRestart bool) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	p, ok := a.project(slug)
	if !ok {
		return errors.New("no such project")
	}
	if base != p.Base {
		if !branchExists(p.Repo, base) {
			return fmt.Errorf("no branch %q", base)
		}
		// Open chats branched from the old base and would land somewhere else.
		for _, c := range a.chatsFor(slug) {
			if c.open() {
				return errors.New("close this project's open chats before changing its base branch")
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(q Project) bool { return q.Slug == slug })
	if i < 0 {
		return errors.New("no such project")
	}
	a.projects[i].Base, a.projects[i].Grace = base, grace
	a.projects[i].AutoRestart = autoRestart && isExoRepo(a.projects[i])
	return saveProjects(a.projects)
}

// ReorderProject moves a project before another, or last when before is empty.
func (a *App) ReorderProject(slug, before string) error {
	if slug == chatsProject || before == chatsProject {
		return errors.New("the Chats workspace has a fixed position")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	from := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if from < 0 {
		return errors.New("no such project")
	}
	if before != "" && !slices.ContainsFunc(a.projects, func(p Project) bool { return p.Slug == before }) {
		return errors.New("no such destination project")
	}
	if slug == before {
		return nil
	}
	ps := slices.Clone(a.projects)
	p := ps[from]
	ps = slices.Delete(ps, from, from+1)
	to := len(ps)
	if before != "" {
		to = slices.IndexFunc(ps, func(p Project) bool { return p.Slug == before })
	}
	ps = slices.Insert(ps, to, p)
	if err := saveProjects(ps); err != nil {
		return err
	}
	a.projects = ps
	return nil
}

// RemoveProject only forgets the registration. The repo and its logs stay.
func (a *App) RemoveProject(slug string) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.chats {
		if c.Project == slug && c.open() {
			return errors.New("this project still has open chats")
		}
	}
	a.projects = slices.DeleteFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	for id, c := range a.chats {
		if c.Project == slug {
			delete(a.chats, id)
			delete(a.msgs, id)
			delete(a.turns, id)
		}
	}
	return saveProjects(a.projects)
}

// listen claims exo's address. Serving claims it before any other startup work,
// because that work assumes this is the only exo: a second one would clear the
// running one's rebuilt frontend and pick up its queue before finding the port taken.
func (a *App) listen() (net.Listener, error) {
	host, _, err := net.SplitHostPort(a.cfg.Listen)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("listen must be a loopback address until multi-machine support exists, got %s", a.cfg.Listen)
	}
	l, err := net.Listen("tcp", a.cfg.Listen)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return nil, fmt.Errorf("%s is taken, probably by exo already running (the login service, if you installed it), so this one won't start", a.cfg.Listen)
		}
		return nil, err
	}
	return l, nil
}

func (a *App) serve(l net.Listener) error {
	srv := &http.Server{Handler: a.routes(), BaseContext: func(net.Listener) context.Context { return context.Background() }}
	log.Printf("exo: http://%s", a.cfg.Listen)
	return srv.Serve(l)
}

// SetProjectArchived preserves all state and the registration position.
func (a *App) SetProjectArchived(slug string, archived bool) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 {
		return errors.New("no such project")
	}
	ps := slices.Clone(a.projects)
	ps[i].Archived = archived
	if err := saveProjects(ps); err != nil {
		return err
	}
	a.projects = ps
	return nil
}
