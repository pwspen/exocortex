package app

// What runs where. exo has one Home: this process, which owns history,
// config, secrets, approvals, merges and the UI, and is all the browser ever
// talks to. Runners are where a chat executes, picked when it starts and kept
// for its life: this machine, or a container on it. Devices are where the
// person is; the only one exo knows today is this machine, which runs approved
// host_run scripts. Rentals are resources a chat uses but doesn't run on.
// See docs/machines.md for the model and what each role holds.

import (
	"cmp"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"

	"exocortex/agent"
)

// HomeView is this exo, as the Machines page shows it.
type HomeView struct {
	Hostname   string `json:"hostname"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Listen     string `json:"listen"`
	PublicHost string `json:"public_host,omitempty"`
	// Service is the launchd job or systemd unit running exo, if any.
	Service string `json:"service,omitempty"`
	Home    string `json:"home"`
	// Pages is how many browser pages hold the event stream open now.
	Pages int `json:"pages"`
	// ServeWarn is why this exo isn't reachable on the tailnet, if it isn't.
	ServeWarn string `json:"serve_warn,omitempty"`
}

// RunnerView is a place chats can run, with what runs there now.
type RunnerView struct {
	SandboxInfo
	// Default is the runner new chats get unless their project or the person says otherwise.
	Default bool   `json:"default"`
	Ready   bool   `json:"ready"`
	Status  string `json:"status"`
	// Chats is how many open chats run here.
	Chats int `json:"chats"`
	// Projects default to this runner explicitly.
	Projects []string `json:"projects,omitempty"`
}

// DeviceView is a machine the person uses exo from.
type DeviceView struct {
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

type MachinesView struct {
	Home    HomeView     `json:"home"`
	Runners []RunnerView `json:"runners"`
	Devices []DeviceView `json:"devices"`
	// Peers are the other machines on the tailnet and whether exo is on them.
	// Nil without Tailscale.
	Peers   []PeerView `json:"peers"`
	Rentals []PodView  `json:"rentals"`
	// TokenSet is whether contained chats can sign in to Claude.
	TokenSet bool `json:"token_set"`
	// Tools are what contained chats may ask a device to run.
	Tools []ToolView `json:"tools"`
}

// hostName is this machine's name as the person knows it, without a domain.
func hostName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "this machine"
	}
	name, _, _ := strings.Cut(h, ".")
	return name
}

// RunnerSummary labels a runner on chats and in pickers.
type RunnerSummary struct {
	ID    string `json:"id"`
	Short string `json:"short"`
}

func runnerSummaries() []RunnerSummary {
	out := make([]RunnerSummary, 0, len(sandboxCatalog))
	for _, s := range sandboxCatalog {
		out = append(out, RunnerSummary{ID: s.ID, Short: s.Short})
	}
	return out
}

func (a *App) MachinesView() MachinesView {
	a.mu.RLock()
	use := cmp.Or(a.cfg.Sandbox, SandboxHost)
	chats := map[string]int{}
	for _, c := range a.chats {
		if c.open() {
			chats[cmp.Or(c.Sandbox, SandboxHost)]++
		}
	}
	projects := map[string][]string{}
	for _, p := range a.projects {
		if p.Runner != "" && !p.Archived {
			projects[p.Runner] = append(projects[p.Runner], p.Name)
		}
	}
	home := HomeView{Hostname: hostName(), OS: runtime.GOOS, Arch: runtime.GOARCH, Listen: a.cfg.Listen,
		PublicHost: a.cfg.PublicHost, Service: serviceLabel(), Home: exoHome(), Pages: a.hub.count(), ServeWarn: a.serveWarn}
	a.mu.RUnlock()
	tokenSet := readSecrets()[claudeTokenSecret] != ""
	v := MachinesView{Home: home, Rentals: a.podViews(), TokenSet: tokenSet, Tools: a.ToolViews("host"),
		Devices: []DeviceView{{Name: hostName(), Roles: []string{"browser", "runs approved host_run scripts"}}}}
	if self, peers, err := tailnet(); err == nil {
		v.Peers = probePeers(peers)
		for i := range v.Peers {
			p := &v.Peers[i]
			p.CanMove = self.User != 0 && p.User == self.User && self.Host == home.PublicHost &&
				p.Role == roleIdle && p.answer.Receives && p.answer.Home == self.Host
		}
		sort.Slice(v.Peers, func(i, j int) bool { return v.Peers[i].Name < v.Peers[j].Name })
	}
	for _, s := range sandboxCatalog {
		r := RunnerView{SandboxInfo: s, Default: s.ID == use, Ready: true, Status: "Ready.", Chats: chats[s.ID], Projects: projects[s.ID]}
		sort.Strings(r.Projects)
		if o, ok := a.sandboxes[s.ID].(*ociSandbox); ok {
			r.Ready, r.Status = o.status()
			if r.Ready && !tokenSet {
				r.Ready, r.Status = false, "Add a Claude Code token below. Containers can't use your own sign-in. Codex chats sign in through your codex login here."
			}
		}
		v.Runners = append(v.Runners, r)
	}
	return v
}

// runnerFor is where a chat starting now runs: the runner asked for, else its
// project's default, else the setting. Agents exo doesn't know stay here.
func (a *App) runnerFor(agentName string, p Project, requested string) (string, error) {
	if requested != "" && !slices.ContainsFunc(sandboxCatalog, func(s SandboxInfo) bool { return s.ID == requested }) {
		return "", fmt.Errorf("no runner %q", requested)
	}
	if _, known := agent.Kinds[agentName]; !known {
		return SandboxHost, nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cmp.Or(requested, p.Runner, a.cfg.Sandbox, SandboxHost), nil
}

// SetProjectRunner makes new chats in the project run there; "" follows the setting.
func (a *App) SetProjectRunner(slug, id string) error {
	if id != "" && !slices.ContainsFunc(sandboxCatalog, func(s SandboxInfo) bool { return s.ID == id }) {
		return fmt.Errorf("no runner %q", id)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 {
		return fmt.Errorf("no such project")
	}
	ps := slices.Clone(a.projects)
	ps[i].Runner = id
	if err := saveProjects(ps); err != nil {
		return err
	}
	a.projects = ps
	return nil
}
