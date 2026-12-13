package app

// A project's services are its long-lived processes: the tasks exo.json names
// under "services", which exo runs on Home from the merged checkout as systemd
// user units, on fixed ports saved with the project, and restarts after a
// merge. They outlive chats and exo itself. See docs/services.md.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxServices = 8
	// serviceLogLines is how much of the journal a status carries.
	serviceLogLines = 40
	// serviceProbeEvery is how often a starting service's port is asked whether
	// it answers; serviceWatchEvery how often a live one is checked after.
	serviceProbeEvery = 500 * time.Millisecond
	serviceWatchEvery = 5 * time.Second
	// serviceIdleWait is how long exo polls a stale service's idle URL before
	// it gives up and leaves the restart to the person.
	serviceIdleWait = 15 * time.Minute
	// serviceToolWait bounds how long the agent's tool waits for a start.
	serviceToolWait = 2 * time.Minute
)

// serviceIdlePoll is how often a stale service's idle URL is asked whether a
// restart is safe; tests shorten it.
var serviceIdlePoll = 5 * time.Second

var serviceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ServiceSpec is one entry under "services" in a project's exo.json.
type ServiceSpec struct {
	Name string `json:"name"`
	// Task is the mise task to run; the name when empty. It serves on
	// $HOST:$PORT like a preview task, plus the extra port variables in Ports.
	Task  string   `json:"task,omitempty"`
	Ports []string `json:"ports,omitempty"`
	// Idle is a URL that answers 2xx when a restart is safe, with $PORT and the
	// extra variables expanded. Without one, a merge restarts the service at once.
	Idle string `json:"idle,omitempty"`
}

func (s ServiceSpec) task() string {
	if s.Task == "" {
		return s.Name
	}
	return s.Task
}

// serviceSpecs validates what exo.json declares: unique names fit for a unit
// name, legal extra ports, at most maxServices.
func serviceSpecs(specs []ServiceSpec) ([]ServiceSpec, error) {
	if len(specs) > maxServices {
		return nil, fmt.Errorf("exo.json: \"services\" may name at most %d services", maxServices)
	}
	out := make([]ServiceSpec, 0, len(specs))
	for _, s := range specs {
		s.Name = strings.TrimSpace(s.Name)
		s.Task = strings.TrimSpace(s.Task)
		switch {
		case !serviceNameRe.MatchString(s.Name):
			return nil, fmt.Errorf("exo.json: a service needs a lowercase name like \"dashboard\", not %q", s.Name)
		case slices.ContainsFunc(out, func(o ServiceSpec) bool { return o.Name == s.Name }):
			return nil, fmt.Errorf("exo.json: two services are named %q", s.Name)
		}
		ports, err := previewPortNames(s.Ports)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", s.Name, err)
		}
		s.Ports = ports
		out = append(out, s)
	}
	return out, nil
}

// serviceUnit is the systemd unit a service runs as. Slugs and names are
// lowercase letters, digits and dashes, so the unit name needs no escaping.
func serviceUnit(slug, name string) string { return "exo-" + slug + "-" + name }

// ServiceState is where a service is in its life.
type ServiceState string

const (
	// ServiceUnavailable means this machine can't run services; Error says why.
	ServiceUnavailable ServiceState = "unavailable"
	ServiceStopped     ServiceState = "stopped"
	ServiceStarting    ServiceState = "starting"
	ServiceUp          ServiceState = "up"
	ServiceFailed      ServiceState = "failed"
)

// Service is one declared service as the project page and the agent see it.
type Service struct {
	Name  string       `json:"name"`
	Task  string       `json:"task"`
	State ServiceState `json:"state"`
	// Stale means a merge changed the project since it started. Waiting means
	// exo is polling its idle URL before restarting it.
	Stale   bool `json:"stale,omitempty"`
	Waiting bool `json:"waiting,omitempty"`
	// URL is where the person opens it and Ports the extra ports' URLs by
	// variable; Warn is why they reach only Home's machine.
	URL   string            `json:"url,omitempty"`
	Ports map[string]string `json:"ports,omitempty"`
	Warn  string            `json:"warn,omitempty"`
	Since int64             `json:"since,omitempty"`
	// Restarts is how often systemd brought it back after a crash.
	Restarts int `json:"restarts,omitempty"`
	// Error is why it is unavailable, failed, or couldn't be started.
	Error string `json:"error,omitempty"`
	Log   string `json:"log,omitempty"`
}

// unitStatus is what the service manager knows about a unit.
type unitStatus struct {
	Loaded   bool // false when the manager has no such unit
	Active   string
	Sub      string
	Result   string
	Since    time.Time
	Restarts int
}

func (u unitStatus) running() bool {
	return u.Active == "active" || u.Active == "activating" || u.Active == "reloading"
}
func (u unitStatus) failed() bool {
	return u.Active == "failed" || (u.Result != "" && u.Result != "success")
}
func (u unitStatus) stopping() bool { return u.Active == "deactivating" }

// serviceManager runs units: systemd on Home, a fake in tests.
type serviceManager interface {
	available() error
	start(unit, dir string, env, argv []string) error
	stop(unit string) error
	status(unit string) (unitStatus, error)
	logs(unit string, lines int) string
}

// serviceRun is exo's own side of a service: what systemd doesn't know.
type serviceRun struct {
	mu      sync.Mutex
	stale   bool
	waiting bool
	// note is the last thing that went wrong on exo's side: a start that was
	// refused, an idle wait that ran out.
	note string
	// served are the ports mapped on the tailnet; up whether the port answers.
	served []int
	up     bool
	// watch is the generation of the goroutine watching the unit, so a restart
	// retires the old one.
	watch int
}

// serviceProbe asks whether a service answers on its port; tests swap it.
var serviceProbe = probePreview

// manager is what runs units here; an App built without one has no services.
func (a *App) manager() serviceManager {
	if a.serviceManager == nil {
		return noManager{}
	}
	return a.serviceManager
}

// noManager is the service manager of an App that has none.
type noManager struct{}

func (noManager) available() error { return errors.New("this exo runs no services") }
func (noManager) start(string, string, []string, []string) error {
	return errors.New("this exo runs no services")
}
func (noManager) stop(string) error                 { return errors.New("this exo runs no services") }
func (noManager) status(string) (unitStatus, error) { return unitStatus{}, nil }
func (noManager) logs(string, int) string           { return "" }

func (a *App) serviceRun(slug, name string) *serviceRun {
	v, _ := a.services.LoadOrStore(slug+"/"+name, &serviceRun{})
	return v.(*serviceRun)
}

// projectServiceSpecs are the project's declared services, from the merged
// checkout's exo.json.
func projectServiceSpecs(p Project) ([]ServiceSpec, error) {
	return serviceSpecs(loadRepoConfig(p.Dir()).Services)
}

// servicePorts are the service's fixed ports by variable, PORT and the extras,
// picked from the project range on first use and saved with the project.
func (a *App) servicePorts(slug string, spec ServiceSpec) (map[string]int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 {
		return nil, fmt.Errorf("no project %q", slug)
	}
	have := a.projects[i].ServicePorts[spec.Name]
	ports := map[string]int{}
	changed := false
	for _, name := range append([]string{"PORT"}, spec.Ports...) {
		if port := have[name]; port > 0 {
			ports[name] = port
			continue
		}
		used := map[int]bool{}
		for _, p := range a.projects {
			used[p.PreviewPort] = true
			for _, sp := range p.ServicePorts {
				for _, port := range sp {
					used[port] = true
				}
			}
		}
		for _, port := range ports {
			used[port] = true
		}
		port, err := pickProjectPort(used)
		if err != nil {
			return nil, err
		}
		ports[name], changed = port, true
	}
	if changed {
		if a.projects[i].ServicePorts == nil {
			a.projects[i].ServicePorts = map[string]map[string]int{}
		}
		a.projects[i].ServicePorts[spec.Name] = ports
		return ports, saveProjects(a.projects)
	}
	return ports, nil
}

// serviceEnv is the environment a service's task gets: its ports, Home's
// loopback as HOST, and what mise needs to run the merged checkout's config.
func serviceEnv(ports map[string]int, dir string) []string {
	env := []string{"HOST=127.0.0.1", "MISE_YES=1",
		"MISE_TRUSTED_CONFIG_PATHS=" + strings.Join(trustedPaths(dir), string(os.PathListSeparator))}
	if path := os.Getenv("PATH"); path != "" {
		env = append(env, "PATH="+path)
	}
	for _, name := range slices.Sorted(maps.Keys(ports)) {
		env = append(env, fmt.Sprintf("%s=%d", name, ports[name]))
	}
	return env
}

// idleURL is the spec's idle URL with the port variables filled in.
func idleURL(spec ServiceSpec, ports map[string]int) string {
	if spec.Idle == "" {
		return ""
	}
	return os.Expand(spec.Idle, func(name string) string {
		if port, ok := ports[name]; ok {
			return strconv.Itoa(port)
		}
		return ""
	})
}

// serviceSpec finds the named service, or the only one when name is empty.
func serviceSpec(specs []ServiceSpec, name string) (ServiceSpec, error) {
	if name == "" && len(specs) == 1 {
		return specs[0], nil
	}
	i := slices.IndexFunc(specs, func(s ServiceSpec) bool { return s.Name == name })
	if i < 0 {
		names := make([]string, len(specs))
		for i, s := range specs {
			names[i] = s.Name
		}
		if len(specs) == 0 {
			return ServiceSpec{}, errors.New("the project's exo.json declares no services")
		}
		return ServiceSpec{}, fmt.Errorf("no service %q; the project declares %s", name, strings.Join(names, ", "))
	}
	return specs[i], nil
}

// StartService runs the service from the merged checkout, replacing a running
// one, and returns at once; its state follows on the project page.
func (a *App) StartService(slug, name string) error {
	p, ok := a.project(slug)
	if !ok {
		return errors.New("no such project")
	}
	specs, err := projectServiceSpecs(p)
	if err != nil {
		return err
	}
	spec, err := serviceSpec(specs, name)
	if err != nil {
		return err
	}
	run := a.serviceRun(slug, spec.Name)
	err = a.startService(p, spec, run)
	run.mu.Lock()
	run.stale, run.waiting = false, false
	if err != nil {
		run.note = err.Error()
	} else {
		run.note = ""
	}
	run.mu.Unlock()
	a.servicesChanged()
	return err
}

func (a *App) startService(p Project, spec ServiceSpec, run *serviceRun) error {
	if err := a.manager().available(); err != nil {
		return err
	}
	if cur, _ := gitLine(p.Repo, "symbolic-ref", "--short", "HEAD"); cur != p.Base {
		return fmt.Errorf("the main checkout is on %q, not %s; services run from the merged %s", cur, p.Base, p.Base)
	}
	dir := p.Dir()
	set := projectCommands(dir, projectRoot(dir, p))
	if !set.has(spec.task()) {
		return fmt.Errorf("the project's mise config has no %s task", spec.task())
	}
	mise, err := miseBinary(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	ports, err := a.servicePorts(p.Slug, spec)
	if err != nil {
		return err
	}
	a.unserveService(run)
	unit := serviceUnit(p.Slug, spec.Name)
	if err := a.manager().start(unit, dir, serviceEnv(ports, dir), []string{mise, "run", spec.task()}); err != nil {
		return err
	}
	a.watchService(p.Slug, spec, run, ports)
	return nil
}

// StopService ends the service's unit.
func (a *App) StopService(slug, name string) error {
	p, ok := a.project(slug)
	if !ok {
		return errors.New("no such project")
	}
	specs, err := projectServiceSpecs(p)
	if err != nil {
		return err
	}
	spec, err := serviceSpec(specs, name)
	if err != nil {
		return err
	}
	if err := a.manager().available(); err != nil {
		return err
	}
	run := a.serviceRun(slug, spec.Name)
	run.mu.Lock()
	run.watch++
	run.stale, run.waiting, run.note = false, false, ""
	run.mu.Unlock()
	err = a.manager().stop(serviceUnit(slug, spec.Name))
	a.unserveService(run)
	a.servicesChanged()
	return err
}

// unserveService withdraws the service's tailnet mappings.
func (a *App) unserveService(run *serviceRun) {
	run.mu.Lock()
	served := run.served
	run.served, run.up = nil, false
	run.mu.Unlock()
	for _, port := range served {
		previewUnserve(port)
	}
}

// watchService follows the unit from exo's side: once the port answers it
// maps the ports on the tailnet, and when the unit stops it withdraws them.
func (a *App) watchService(slug string, spec ServiceSpec, run *serviceRun, ports map[string]int) {
	run.mu.Lock()
	run.watch++
	gen := run.watch
	run.mu.Unlock()
	unit := serviceUnit(slug, spec.Name)
	go func() {
		every := serviceProbeEvery
		for {
			time.Sleep(every)
			run.mu.Lock()
			retired := run.watch != gen
			up := run.up
			run.mu.Unlock()
			if retired {
				return
			}
			st, err := a.manager().status(unit)
			if err != nil || !st.running() {
				a.unserveService(run)
				a.servicesChanged()
				return
			}
			answers := serviceProbe(ports["PORT"])
			if answers == up {
				continue
			}
			if answers {
				a.serveService(run, ports)
				every = serviceWatchEvery
			} else {
				a.unserveService(run)
				every = serviceProbeEvery
			}
			a.servicesChanged()
		}
	}()
}

// serveService maps the service's ports on the tailnet, each to itself.
func (a *App) serveService(run *serviceRun, ports map[string]int) {
	var served []int
	if a.publicHost() != "" {
		for _, port := range ports {
			if err := previewServe(port, port); err != nil {
				log.Printf("service: %v", err)
				break
			}
			served = append(served, port)
		}
	}
	run.mu.Lock()
	run.served, run.up = served, true
	run.mu.Unlock()
}

// servicesChanged tells open project pages to read services again.
func (a *App) servicesChanged() { a.hub.send([]byte(`{"projects":true}`)) }

// adoptServices picks up services that outlived the last exo: a running unit
// is watched again so its ports are mapped on the tailnet.
func (a *App) adoptServices() {
	if a.manager().available() != nil {
		return
	}
	a.mu.RLock()
	projects := slices.Clone(a.projects)
	a.mu.RUnlock()
	for _, p := range projects {
		specs, err := projectServiceSpecs(p)
		if err != nil {
			continue
		}
		for _, spec := range specs {
			st, err := a.manager().status(serviceUnit(p.Slug, spec.Name))
			if err != nil || !st.running() {
				continue
			}
			ports, err := a.servicePorts(p.Slug, spec)
			if err != nil {
				continue
			}
			a.watchService(p.Slug, spec, a.serviceRun(p.Slug, spec.Name), ports)
		}
	}
}

// ProjectServices is the state of every declared service, and why exo.json's
// declaration was refused, if it was.
func (a *App) ProjectServices(p Project, withLogs bool) ([]Service, error) {
	specs, err := projectServiceSpecs(p)
	if err != nil {
		return nil, err
	}
	out := make([]Service, 0, len(specs))
	for _, spec := range specs {
		out = append(out, a.serviceStatus(p, spec, withLogs))
	}
	return out, nil
}

func (a *App) serviceStatus(p Project, spec ServiceSpec, withLogs bool) Service {
	s := Service{Name: spec.Name, Task: spec.task(), State: ServiceStopped}
	run := a.serviceRun(p.Slug, spec.Name)
	run.mu.Lock()
	s.Stale, s.Waiting, s.Error = run.stale, run.waiting, run.note
	served := len(run.served) > 0
	up := run.up
	run.mu.Unlock()
	if err := a.manager().available(); err != nil {
		s.State, s.Error = ServiceUnavailable, err.Error()
		return s
	}
	unit := serviceUnit(p.Slug, spec.Name)
	st, err := a.manager().status(unit)
	switch {
	case err != nil:
		s.State, s.Error = ServiceFailed, err.Error()
	case st.running() && up:
		s.State = ServiceUp
	case st.running() || st.stopping():
		s.State = ServiceStarting
	case st.failed():
		s.State = ServiceFailed
		if s.Error == "" {
			s.Error = "The unit failed: " + st.Result + "."
		}
	}
	if !st.Since.IsZero() && st.running() {
		s.Since = st.Since.UnixMilli()
	}
	s.Restarts = st.Restarts
	if s.State == ServiceUp {
		ports := p.ServicePorts[spec.Name]
		var serveErr error
		if !served {
			serveErr = errors.New("the ports aren't mapped on the tailnet")
		}
		s.URL, s.Warn = previewURL(a.publicHost(), ports["PORT"], serveErr)
		for _, name := range spec.Ports {
			if s.Ports == nil {
				s.Ports = map[string]string{}
			}
			s.Ports[name], _ = previewURL(a.publicHost(), ports[name], serveErr)
		}
	}
	if withLogs && st.Loaded {
		s.Log = a.manager().logs(unit, serviceLogLines)
	}
	return s
}

// servicesOnMerge marks the project's running services stale when a merge
// changed its files, and restarts each: at once, or once its idle URL says a
// restart is safe.
func (a *App) servicesOnMerge(p Project, from, to string) {
	if len(loadRepoConfig(p.Dir()).Services) == 0 {
		return
	}
	files, err := git(p.Repo, "diff", "--name-only", from, to)
	if err != nil {
		log.Printf("services on merge: %v", err)
		return
	}
	if !touchesProject(p, strings.Split(strings.TrimSpace(files), "\n")) {
		return
	}
	specs, err := projectServiceSpecs(p)
	if err != nil || a.manager().available() != nil {
		return
	}
	for _, spec := range specs {
		st, err := a.manager().status(serviceUnit(p.Slug, spec.Name))
		if err != nil || !st.running() {
			continue
		}
		run := a.serviceRun(p.Slug, spec.Name)
		ports, err := a.servicePorts(p.Slug, spec)
		if err != nil {
			continue
		}
		run.mu.Lock()
		run.stale = true
		idle := idleURL(spec, ports)
		run.waiting = idle != ""
		run.mu.Unlock()
		if idle == "" {
			a.restartStale(p, spec, run)
			continue
		}
		go a.restartWhenServiceIdle(p, spec, run, idle)
	}
	a.servicesChanged()
}

// touchesProject is whether any changed file is in the project's folder.
func touchesProject(p Project, files []string) bool {
	if p.Path == "." || p.Path == "" {
		return slices.ContainsFunc(files, func(f string) bool { return f != "" })
	}
	prefix := strings.TrimSuffix(p.Path, "/") + "/"
	return slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f, prefix) })
}

// serviceIdle is whether the idle URL says a restart is safe now.
func serviceIdle(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// restartWhenServiceIdle polls the idle URL until it answers OK, then
// restarts; past serviceIdleWait it leaves the service stale for the person.
func (a *App) restartWhenServiceIdle(p Project, spec ServiceSpec, run *serviceRun, idle string) {
	deadline := time.Now().Add(serviceIdleWait)
	for time.Now().Before(deadline) {
		run.mu.Lock()
		waiting := run.waiting
		run.mu.Unlock()
		if !waiting {
			return // started or stopped by hand meanwhile
		}
		ctx, cancel := context.WithTimeout(context.Background(), serviceIdlePoll)
		ok := serviceIdle(ctx, idle)
		cancel()
		if ok {
			a.restartStale(p, spec, run)
			a.servicesChanged()
			return
		}
		time.Sleep(serviceIdlePoll)
	}
	run.mu.Lock()
	if run.waiting {
		run.waiting = false
		run.note = fmt.Sprintf("Stale since a merge: %s didn't say it was idle within %s, so restart it when it is.", idle, serviceIdleWait)
	}
	run.mu.Unlock()
	a.servicesChanged()
}

// restartStale restarts a service a merge left stale.
func (a *App) restartStale(p Project, spec ServiceSpec, run *serviceRun) {
	err := a.startService(p, spec, run)
	run.mu.Lock()
	run.waiting = false
	if err != nil {
		run.note = "Stale since a merge; the restart failed: " + err.Error()
	} else {
		run.stale, run.note = false, ""
	}
	run.mu.Unlock()
	if err != nil {
		log.Printf("service %s/%s: %v", p.Slug, spec.Name, err)
	}
}

// awaitService waits until the service answers, fails or the tool's patience
// runs out.
func (a *App) awaitService(p Project, spec ServiceSpec) Service {
	deadline := time.Now().Add(serviceToolWait)
	for {
		s := a.serviceStatus(p, spec, false)
		if s.State != ServiceStarting || time.Now().After(deadline) {
			return s
		}
		time.Sleep(serviceProbeEvery)
	}
}
