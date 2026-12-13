package app

// What a merge does to a project's running services: marks them stale and
// restarts each at once, or once its idle URL says a restart is safe. See
// docs/services.md.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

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
