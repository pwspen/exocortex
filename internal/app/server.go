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
	"syscall"
	"time"

	"exocortex/agent"
	"exocortex/internal/history"
	"exocortex/web"
)

const (
	// maxBody caps a request to the API, attachments included.
	maxBody = 64 << 20
	// maxMCPBody caps one call to exo's MCP server.
	maxMCPBody = 1 << 20
	// maxResponse caps an outside service's reply.
	maxResponse = 8 << 20
)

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
	Working int `json:"working"`
	Top     int `json:"top"` // lowest attention rank, or -1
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

func (a *App) state() map[string]any {
	a.mu.RLock()
	ps := slices.Clone(a.projects)
	views := make([]projectView, 0, len(ps))
	for _, p := range ps {
		p.Toolchains, p.LanguageChoices = nil, nil
		v := projectView{Project: p, Top: -1}
		for _, c := range a.chats {
			if c.Project != p.Slug || !c.open() {
				continue
			}
			if c.Status == StatusWorking {
				v.Working++
			}
			if rank, _ := attention(c); rank >= 0 && (v.Top < 0 || rank < v.Top) {
				v.Top = rank
			}
		}
		views = append(views, v)
	}
	roster := slices.Clone(a.cfg.Roster)
	a.mu.RUnlock()
	l := a.limits()
	return map[string]any{"projects": views, "chats": a.OpenChats(), "roster": roster, "agents": agentViews(), "runners": runnerSummaries(), "host": hostName(), "meter": a.meter(time.Now()),
		"runpod": a.runpodMeter(), "boot": a.boot, "restart": a.restartStatus(), "commit_magnitude": l.CommitMagnitude,
		"token_blocks": [2]int{l.TokenBlocksFrom, l.TokenBlocksTo},
		"line_blocks":  [2]int{l.LineBlocksFrom, l.LineBlocksTo}}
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
	a.historyRoutes(mux)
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
	mux.HandleFunc("GET /api/tasks", func(w http.ResponseWriter, r *http.Request) { v, err := a.taskView(); reply(w, v, err) })
	mux.HandleFunc("POST /api/tasks", func(w http.ResponseWriter, r *http.Request) {
		var e taskEdit
		if err := readBody(r, &e); err != nil {
			reply(w, nil, err)
			return
		}
		v, err := a.editTask(e)
		reply(w, v, err)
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
			setTokenCookie(w, r, tok)
		}
		reply(w, nil, err)
	})
	// A phone's way in; see remote.go.
	mux.HandleFunc("GET /api/remote", func(w http.ResponseWriter, _ *http.Request) { reply(w, a.remoteView(), nil) })
	mux.HandleFunc("GET /api/remote/signin.png", a.signInQR)
	mux.HandleFunc("GET /api/remote/voice.png", a.voiceQR)
	mux.HandleFunc("POST /api/remote/voice/reset", func(w http.ResponseWriter, _ *http.Request) {
		a.ResetVoiceToken()
		reply(w, a.remoteView(), nil)
	})
	// Screenless use through a Siri Shortcut; see voice.go. These answer 200
	// with a spoken text even when something went wrong.
	mux.HandleFunc("POST /api/voice/say", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Text   string `json:"text"`
			Client string `json:"client"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, voiceErr(err), nil)
			return
		}
		reply(w, a.voiceSay(voiceClientName(r, b.Client), b.Text), nil)
	})
	mux.HandleFunc("GET /api/voice/next", func(w http.ResponseWriter, r *http.Request) {
		secs, _ := strconv.Atoi(r.URL.Query().Get("wait"))
		reply(w, a.voiceNext(r.Context(), voiceClientName(r, ""), time.Duration(secs)*time.Second), nil)
	})
	mux.HandleFunc("GET /api/voice/brief", func(w http.ResponseWriter, _ *http.Request) { reply(w, a.voiceBrief(), nil) })
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.state(), nil) })
	mux.HandleFunc("GET /api/events", a.events)
	mux.HandleFunc("/mcp", a.serveMCP)
	mux.HandleFunc("POST /mcp/servers/{name}", a.serveRelay)
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) { reply(w, a.models(), nil) })
	mux.HandleFunc("GET /api/effort", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		levels, err := a.EffortLevels(q.Get("project"), q.Get("slot"), q.Get("chat"))
		reply(w, levels, err)
	})
	mux.HandleFunc("PUT /api/models", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Roster []Slot      `json:"roster"`
			Roles  *ModelRoles `json:"roles"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetModels(b.Roster, b.Roles))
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
	mux.HandleFunc("GET /api/toolchains", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"catalog": a.toolchainDefaults(), "builtins": builtinToolchains}, nil)
	})
	mux.HandleFunc("PUT /api/toolchains", func(w http.ResponseWriter, r *http.Request) {
		var catalog []Toolchain
		if err := readBody(r, &catalog); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.saveToolchainDefaults(catalog))
	})
	mux.HandleFunc("POST /api/toolchains/apply", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.applyToolchainDefaults(""))
	})
	mux.HandleFunc("POST /api/projects/{slug}/toolchains/apply", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.applyToolchainDefaults(r.PathValue("slug")))
	})
	mux.HandleFunc("PUT /api/projects/{slug}/toolchains/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Enabled *bool `json:"enabled"`
		}
		err := readBody(r, &b)
		if err == nil && b.Enabled == nil {
			err = errors.New("enabled is required")
		}
		if err == nil {
			err = a.setProjectLanguage(r.PathValue("slug"), r.PathValue("id"), *b.Enabled)
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("GET /api/mcp-servers", func(w http.ResponseWriter, r *http.Request) {
		reply(w, a.serversView(), nil)
	})
	mux.HandleFunc("PUT /api/mcp-servers", func(w http.ResponseWriter, r *http.Request) {
		var list []MCPServer
		if err := readBody(r, &list); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.saveServers(list))
	})
	mux.HandleFunc("POST /api/mcp-servers/probe", func(w http.ResponseWriter, r *http.Request) {
		var s MCPServer
		if err := readBody(r, &s); err != nil {
			reply(w, nil, err)
			return
		}
		if err := validateServers([]MCPServer{s}); err != nil {
			reply(w, nil, err)
			return
		}
		probe, err := probeServer(r.Context(), s)
		reply(w, probe, err)
	})
	mux.HandleFunc("GET /api/mcp-servers/import", func(w http.ResponseWriter, r *http.Request) {
		home, err := os.UserHomeDir()
		if err != nil {
			reply(w, nil, err)
			return
		}
		have := a.serverList()
		found := importableServers(home, have)
		reply(w, append(found, deviceImports(r.Context(), linkedDevices(), append(have, importedConfigs(found)...))...), nil)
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
	mux.HandleFunc("GET /api/tools/{name}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, a.ToolViews(r.PathValue("name")), nil)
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
	mux.HandleFunc("GET /api/decisions/local", func(w http.ResponseWriter, r *http.Request) {
		reply(w, a.localDecisions.view(), nil)
	})
	mux.HandleFunc("POST /api/decisions/local", a.installLocalDecision)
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
	mux.HandleFunc("GET /api/machines", func(w http.ResponseWriter, r *http.Request) { reply(w, a.MachinesView(), nil) })
	mux.HandleFunc("POST /api/home/move", a.moveHomeRoute)
	mux.HandleFunc("GET /api/home/confirm/{nonce}", a.confirmMove)
	mux.HandleFunc("GET /api/home/outcome/{nonce}", a.moveOutcome)
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) { reply(w, a.homeAnswerFor(r), nil) })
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
		p, err := a.AddProject(b.Path, b.AddOptions)
		reply(w, p, err)
	})
	mux.HandleFunc("POST /api/projects/new", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name   string `json:"name"`
			Github bool   `json:"github"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		p, err := a.CreateProject(b.Name, b.Github)
		reply(w, p, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/sync", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			On bool `json:"on"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetSync(r.PathValue("slug"), b.On))
	})
	mux.HandleFunc("POST /api/projects/{slug}/publish", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name   string `json:"name"`
			Public bool   `json:"public"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		p, err := a.Publish(r.PathValue("slug"), b.Name, b.Public)
		if err == nil && !b.Public {
			go a.syncProject(p, syncTimeout, false)
		}
		reply(w, p, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/push", func(w http.ResponseWriter, r *http.Request) {
		st, err := a.Push(r.PathValue("slug"))
		reply(w, st, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/settings", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Base        string `json:"base"`
			AutoRestart bool   `json:"auto_restart"`
			MergeTurns  bool   `json:"merge_turns"`
			AutoClose   bool   `json:"auto_close"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.UpdateProject(r.PathValue("slug"), b.Base, b.AutoRestart, b.MergeTurns, b.AutoClose))
	})
	mux.HandleFunc("PUT /api/projects/{slug}/runner", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Runner string `json:"runner"`
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetProjectRunner(r.PathValue("slug"), b.Runner))
	})
	mux.HandleFunc("GET /api/projects/{slug}/prompts", func(w http.ResponseWriter, r *http.Request) {
		view, err := a.ProjectPrompts(r.PathValue("slug"))
		reply(w, view, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/prompts", func(w http.ResponseWriter, r *http.Request) {
		var values map[string]any
		if err := readBody(r, &values); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetProjectPrompts(r.PathValue("slug"), values))
	})
	mux.HandleFunc("GET /api/metrics", func(w http.ResponseWriter, r *http.Request) {
		days, err := a.metricsSeries(r.URL.Query(), time.Now())
		reply(w, days, err)
	})
	mux.HandleFunc("GET /api/projects/{slug}/goal", func(w http.ResponseWriter, r *http.Request) {
		view, err := a.ProjectGoalSettings(r.PathValue("slug"))
		reply(w, view, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/goal", func(w http.ResponseWriter, r *http.Request) {
		var values map[string]any
		if err := readBody(r, &values); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetProjectGoal(r.PathValue("slug"), values))
	})
	mux.HandleFunc("GET /api/projects/{slug}/container", func(w http.ResponseWriter, r *http.Request) {
		view, err := a.ProjectContainerSettings(r.PathValue("slug"))
		reply(w, view, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/container", func(w http.ResponseWriter, r *http.Request) {
		var values map[string]any
		if err := readBody(r, &values); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetProjectContainer(r.PathValue("slug"), values))
	})
	mux.HandleFunc("GET /api/projects/{slug}/commit-rules", func(w http.ResponseWriter, r *http.Request) {
		view, err := a.ProjectCommitRules(r.PathValue("slug"))
		reply(w, view, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/commit-rules", func(w http.ResponseWriter, r *http.Request) {
		var values map[string]any
		if err := readBody(r, &values); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetCommitRules(r.PathValue("slug"), values))
	})
	mux.HandleFunc("POST /api/projects/{slug}/check-policy", func(w http.ResponseWriter, r *http.Request) {
		var policy CheckPolicy
		if err := readBody(r, &policy); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.SetCheckPolicy(r.PathValue("slug"), policy))
	})
	mux.HandleFunc("POST /api/projects/{slug}/restart/frontend", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.RestartFrontend(r.PathValue("slug")))
	})
	mux.HandleFunc("POST /api/projects/{slug}/restart/backend", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.RestartBackend(r.PathValue("slug")))
	})
	mux.HandleFunc("GET /api/projects/{slug}/services", func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.project(r.PathValue("slug"))
		if !ok {
			reply(w, nil, errors.New("no such project"))
			return
		}
		services, err := a.ProjectServices(p, true)
		reply(w, services, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/services/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		slug, name := r.PathValue("slug"), r.PathValue("name")
		switch r.PathValue("action") {
		case "start", "restart":
			reply(w, nil, a.StartService(slug, name))
		case "stop":
			reply(w, nil, a.StopService(slug, name))
		default:
			reply(w, nil, errors.New("unknown action"))
		}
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
		p.Toolchains = effectiveToolchains(p.Toolchains)
		choices := make(map[string]bool, len(p.Toolchains))
		for _, chain := range p.Toolchains {
			choices[chain.ID] = p.languageEnabled(chain.ID)
		}
		p.LanguageChoices = choices
		out := map[string]any{"project": p, "chats": a.chatsFor(p.Slug), "site": a.siteURL(r, p)}
		if p.Slug != chatsProject {
			out["goal"] = projectGoal(p)
			if !hasOrigin(p.Repo) {
				out["no_origin"] = true
			}
		}
		if r.URL.Query().Get("loc") != "false" {
			// A LOC failure shouldn't take the rest of the project page with it.
			window, err := parseChartWindow(r.URL.Query(), time.Now())
			if err != nil {
				reply(w, nil, err)
				return
			}
			if window != nil {
				days, err := a.projectUsageDays(p.Slug, *window)
				if err != nil {
					out["usage_error"] = err.Error()
				} else {
					out["usage_days"] = days
					if window.start.IsZero() && len(days) > 0 {
						out["usage_start"] = days[0].Date
					}
				}
				if friction, err := a.projectFriction(p.Slug, *window); err != nil {
					out["friction_error"] = err.Error()
				} else {
					out["friction"] = friction
				}
			}
			h, err := a.loc.windowHistory(p, p.Base, window)
			out["loc"] = h.points
			if err != nil {
				out["loc"], out["loc_error"] = []LOCPoint{}, err.Error()
			} else {
				if window == nil {
					out["commits_per_day"] = h.daily
				} else {
					out["commits_per_day"] = h.activity
					out["loc_start"] = time.UnixMilli(h.start).UTC().Format(time.DateOnly)
				}
				out["loc_snapshot"] = a.loc.snapshot(p, h.tree)
				if a.coverage != nil {
					a.coverage.decorate(h.points)
					if s := a.coverage.snapshot(h.tree, h.points); s != nil {
						out["coverage"] = s
					}
				}
				if msg := a.locError(p); msg != "" {
					out["loc_error"] = msg
				}
				if len(h.missing) > 0 {
					out["loc_pending"] = len(h.missing)
				}
				a.fillLOC(p, h.missing, h.tree)
			}
		}
		a.mu.RLock()
		out["checks"] = a.checks[p.Slug]
		a.mu.RUnlock()
		if info := restartInfo(p); info != nil {
			out["restart"] = info
		}
		if len(loadRepoConfig(p.Dir()).Services) > 0 {
			services, err := a.ProjectServices(p, true)
			out["services"] = services
			if err != nil {
				out["services_error"] = err.Error()
			}
		}
		if st := a.syncState(p); st != nil {
			out["sync"] = st
		}
		reply(w, out, nil)
	})
	// Code frames replay the sampled commits of the same range as the history
	// charts, each as its file-count changes from the one before.
	mux.HandleFunc("GET /api/projects/{slug}/code-frames", func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.project(r.PathValue("slug"))
		if !ok {
			reply(w, nil, errors.New("no such project"))
			return
		}
		window, err := parseChartWindow(r.URL.Query(), time.Now())
		if err != nil {
			reply(w, nil, err)
			return
		}
		h, err := a.loc.windowHistory(p, p.Base, window)
		if err != nil {
			reply(w, nil, err)
			return
		}
		frames, skipped := a.loc.frames(h.points)
		a.fillLOC(p, h.missing, h.tree)
		reply(w, map[string]any{"frames": frames, "pending": len(h.missing) + skipped}, nil)
	})
	mux.HandleFunc("GET /api/projects/{slug}/dispatch", func(w http.ResponseWriter, r *http.Request) {
		rows, err := a.dispatchReport(r.PathValue("slug"))
		reply(w, rows, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/queue-target", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Target *int }
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		if b.Target == nil || *b.Target < 0 {
			reply(w, nil, errors.New("enter a nonnegative queue target"))
			return
		}
		slug := r.PathValue("slug")
		a.mu.Lock()
		ps := slices.Clone(a.projects)
		i := slices.IndexFunc(ps, func(p Project) bool { return p.Slug == slug && slug != chatsProject })
		if i < 0 {
			a.mu.Unlock()
			reply(w, nil, errors.New("no such project"))
			return
		}
		ps[i].QueueTarget = b.Target
		err := saveProjects(ps)
		if err == nil {
			a.projects = ps
		}
		a.mu.Unlock()
		if err == nil {
			a.hub.send([]byte(`{"projects":true}`))
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}/dispatch", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Harness string
			Share   int
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, nil, a.setDailyShare(r.PathValue("slug"), b.Harness, b.Share))
	})
	mux.HandleFunc("POST /api/projects/{slug}/guide", func(w http.ResponseWriter, r *http.Request) {
		c, err := a.openGuide(r.PathValue("slug"))
		reply(w, c, err)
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
		a.linkCommitChats(p, commits)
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
		reply(w, res, nil)
	})
	mux.HandleFunc("POST /api/chats", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Project string `json:"project"`
			Slot    string `json:"slot"`
			Effort  string `json:"effort"`
			Runner  string `json:"runner"`
			Reply
		}
		if err := readBody(r, &b); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := a.NewChat(b.Project, b.Slot, b.Effort, b.Runner, b.Reply)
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
	mux.HandleFunc("GET /api/briefing", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.Briefing(r.URL.Query().Get("project"))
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
		after, e1 := strconv.ParseInt(q.Get("after"), 10, 64)
		before, e2 := strconv.ParseInt(q.Get("before"), 10, 64)
		if (q.Get("after") != "" && e1 != nil) || (q.Get("before") != "" && e2 != nil) {
			reply(w, nil, errors.New("invalid time filter"))
			return
		}
		hits, err := a.searchHistory(q.Get("q"), history.Filter{Project: q.Get("project"), Status: q.Get("status"), Agent: q.Get("agent"), Model: q.Get("model"), After: after, Before: before}, 0)
		reply(w, hits, err)
	})
	mux.HandleFunc("GET /api/chats/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		view, ok := a.syncChat(id)
		if !ok {
			reply(w, nil, errors.New("no such chat"))
			return
		}
		c, msgs := view.Chat, view.Messages
		if _, ok := a.project(c.Project); ok {
			for i := range msgs {
				if msgs[i].Role == "assistant" {
					msgs[i].Text = captureMessageImages(c, chatAssetsDir(c.ID), msgs[i].Text)
				}
			}
		}
		reply(w, view, nil)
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
		_, ok = a.project(c.Project)
		if !ok {
			http.NotFound(w, r)
			return
		}
		name, err := captureImage(c.Worktree, chatAssetsDir(c.ID), r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/api/chats/"+c.ID+"/images/"+name, http.StatusFound)
	})
	mux.HandleFunc("GET /api/chats/{id}/images/{name}", func(w http.ResponseWriter, r *http.Request) {
		c, ok := a.chat(r.PathValue("id"))
		_, ok2 := a.project(c.Project)
		if !ok || !ok2 {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(filepath.Join(chatAssetsDir(c.ID), "images"))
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
	act("preview", func(id string, r *http.Request) (any, error) {
		var b struct {
			Action string `json:"action"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		switch b.Action {
		case "stop":
			a.stopPreview(id)
			return a.previewOf(id), nil
		case "show":
			return a.ShowPreview(id)
		}
		return a.StartPreview(id)
	})
	act("answer", func(id string, r *http.Request) (any, error) {
		var b struct {
			Call string `json:"call"`
			// Remember allows the command's prefix for the rest of the chat.
			Remember bool `json:"remember"`
			Answer
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		if b.Remember && b.Decision == "allow" {
			return nil, a.AllowForChat(id, b.Call)
		}
		return nil, a.Answer(id, b.Call, b.Answer)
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
	act("slot", func(id string, r *http.Request) (any, error) {
		var b struct {
			Slot string `json:"slot"`
		}
		if err := readBody(r, &b); err != nil {
			return nil, err
		}
		return a.SwitchChat(id, b.Slot)
	})
	act("reopen", func(id string, _ *http.Request) (any, error) { return a.Reopen(id) })
	act("stop", func(id string, _ *http.Request) (any, error) { return nil, a.Stop(id) })
	act("merge", func(id string, _ *http.Request) (any, error) { return a.Merge(id) })
	act("close", func(id string, _ *http.Request) (any, error) { return nil, a.Close(id) })
	act("shelve", func(id string, _ *http.Request) (any, error) { return nil, a.Shelve(id) })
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
		// Agents in containers reach exo by their gateway's name, and only for MCP:
		// exo's own server and the servers it relays from Home.
		mcp := r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/")
		if containerHosts[host] && !mcp {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// Refusing other hostnames stops DNS rebinding from reaching the API.
		// The one other name allowed is the public host a proxy forwards from.
		// A snapshot preview of exo is read-only display data that exo serves
		// on the tailnet under a chat's port, so it answers to any name.
		if !a.previewMode && host != "127.0.0.1" && host != "localhost" && host != "::1" && !containerHosts[host] && !a.remoteHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// No other page may frame the app, which would let it trick a click on Approve.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		// Agents' MCP clients send no Origin and browsers always do, so no web
		// page can call the gateway, whose tools spend money.
		if mcp && r.Header.Get("Origin") != "" {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		// Through the HTTPS proxy the browser's origin is https://<public host>.
		if o := r.Header.Get("Origin"); strings.HasPrefix(r.URL.Path, "/api/") && o != "" && o != "http://"+r.Host && o != "https://"+r.Host {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		// The voice token opens only the voice routes; see voice.go. /api/home
		// says only what this exo is, so tailnet peers can find Home; see tailnet.go.
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/login" && r.URL.Path != "/api/home" && !movePeerRoute(r) && !signedIn(r) && !a.voiceSignedIn(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"signed out","signed_out":true}` + "\n"))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") && !mcp && signIn(w, r) {
			return
		}
		if a.previewMode && (mcp || (r.Method != "GET" && r.Method != "HEAD")) {
			http.Error(w, "snapshot preview is read-only", http.StatusForbidden)
			return
		}
		if !movePeerRoute(r) && r.URL.Path != "/api/home" && !(r.Method == "POST" && r.URL.Path == "/api/home/move") {
			if !a.move.operations.TryRLock() {
				reply(w, nil, errors.New("Home is moving"))
				return
			}
			if r.Method == "GET" || r.Method == "HEAD" {
				a.move.operations.RUnlock()
			} else {
				defer a.move.operations.RUnlock()
			}
		}
		app.ServeHTTP(w, r)
	})
}

func movePeerRoute(r *http.Request) bool {
	return r.Method == "GET" && (strings.HasPrefix(r.URL.Path, "/api/home/confirm/") ||
		strings.HasPrefix(r.URL.Path, "/api/home/outcome/"))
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
	out := map[string]any{"roster": slices.Clone(a.cfg.Roster), "roles": a.cfg.ModelRoles}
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
func (a *App) SetModels(roster []Slot, roles *ModelRoles) error {
	a.flowConfigMu.Lock()
	defer a.flowConfigMu.Unlock()
	for i := range roster {
		roster[i].Name = strings.TrimSpace(roster[i].Name)
		roster[i].Model = strings.TrimSpace(roster[i].Model)
	}
	if err := saveModels(roster, roles); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Roster = roster
	if roles != nil {
		a.cfg.ModelRoles = *roles
	}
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

// SetContinueOnQuota saves whether chats move to another agent when theirs
// runs out of quota.
func (a *App) SetContinueOnQuota(on bool) error {
	if err := saveContinueOnQuota(on); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.ContinueOnQuota = on
	a.mu.Unlock()
	return nil
}

// AddOptions choose how a repo joins. An empty Base means its default branch.
type AddOptions struct {
	Base string `json:"base"`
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
	if err = ensureRootCommit(repo); err != nil {
		return "", "", err
	}
	if abs, err = filepath.EvalSymlinks(path); err != nil {
		return "", "", err
	}
	abs, err = filepath.Abs(abs)
	return repo, abs, err
}

// AddProject registers a repo, or a folder inside one: a project is a repo plus
// a path. Adding one that's already there returns it.
func (a *App) AddProject(path string, opt AddOptions) (Project, error) {
	repo, abs, err := resolveRepo(path)
	if err != nil {
		return Project{}, err
	}
	base := opt.Base
	if base == "" {
		base = baseBranch(repo)
	} else if !branchExists(repo, base) {
		return Project{}, fmt.Errorf("no branch %q in %s", base, repo)
	}
	rel, err := filepath.Rel(repo, abs)
	if err != nil {
		return Project{}, err
	}
	if err := prepareRepo(repo); err != nil {
		return Project{}, err
	}
	a.mu.Lock()
	if i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Repo == repo && p.Path == rel }); i >= 0 {
		p := a.projects[i]
		a.mu.Unlock()
		return p, nil
	}
	name := filepath.Base(repo)
	if rel != "." {
		name = rel
	}
	slug := slugify(name)
	for n := 2; slices.ContainsFunc(a.projects, func(p Project) bool { return p.Slug == slug }); n++ {
		slug = fmt.Sprintf("%s-%d", slugify(name), n)
	}
	p := Project{Slug: slug, Name: name, Repo: repo, Path: rel, Base: base, Toolchains: effectiveToolchains(a.cfg.Toolchains)}
	a.projects = append(a.projects, p)
	// The import report already ran these, so the project page can show them.
	if r, ok := a.reports[p.Dir()]; ok {
		a.checks[slug] = r
	}
	err = saveProjects(a.projects)
	a.mu.Unlock()
	if err != nil {
		return p, err
	}
	return p, a.loadHistory(true, true)
}

// UpdateProject changes a project's base branch, restart on merge, merge every
// turn or close once merged.
func (a *App) UpdateProject(slug, base string, autoRestart, mergeTurns, autoClose bool) error {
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
	a.projects[i].Base = base
	a.projects[i].AutoRestart = autoRestart && isExoRepo(a.projects[i])
	a.projects[i].MergeTurns = mergeTurns
	a.projects[i].AutoClose = autoClose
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
			delete(a.usagePending, id)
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
	// A snapshot preview in a container listens on every interface, since its
	// published port reaches the container's address, not its loopback.
	if ip := net.ParseIP(host); !a.previewMode && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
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
