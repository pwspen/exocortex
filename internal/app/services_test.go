package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeManager stands in for systemd: it records what exo asked and lets a test
// decide what each unit is doing.
type fakeManager struct {
	mu       sync.Mutex
	err      error
	units    map[string]unitStatus
	started  []string // unit names, in order, with repeats for restarts
	dirs     map[string]string
	envs     map[string][]string
	argvs    map[string][]string
	stopped  []string
	logLines string
}

func newFakeManager() *fakeManager {
	return &fakeManager{units: map[string]unitStatus{}, dirs: map[string]string{}, envs: map[string][]string{}, argvs: map[string][]string{}}
}

func (m *fakeManager) available() error { return m.err }

func (m *fakeManager) start(unit, dir string, env, argv []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started = append(m.started, unit)
	m.dirs[unit], m.envs[unit], m.argvs[unit] = dir, env, argv
	m.units[unit] = unitStatus{Loaded: true, Active: "active", Sub: "running", Since: time.Now()}
	return nil
}

func (m *fakeManager) stop(unit string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = append(m.stopped, unit)
	delete(m.units, unit)
	return nil
}

func (m *fakeManager) status(unit string) (unitStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.units[unit], nil
}

func (m *fakeManager) logs(string, int) string { return m.logLines }

func (m *fakeManager) starts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.started...)
}

// serviceApp is an app with one project whose exo.json declares services and
// whose merged checkout is on its base branch.
func serviceApp(t *testing.T, exoJSON string) (*App, *fakeManager, Project) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	fakeMise(t)
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "exo.json"), []byte(exoJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMise(t, repo, "exec sleep 60")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	p := Project{Slug: "robot", Repo: repo, Path: ".", Base: "main"}
	m := newFakeManager()
	a := &App{cfg: Config{Listen: "127.0.0.1:7777"}, projects: []Project{p}, chats: map[string]*Chat{}, hub: &Hub{}, serviceManager: m}
	return a, m, p
}

// answering makes the probe say every service port answers, or none does.
func probeAnswers(t *testing.T, up *atomic.Bool) {
	t.Helper()
	prev := serviceProbe
	serviceProbe = func(int) bool { return up.Load() }
	t.Cleanup(func() { serviceProbe = prev })
}

func TestServiceSpecsAreValidated(t *testing.T) {
	specs, err := serviceSpecs([]ServiceSpec{{Name: " dashboard "}, {Name: "bridge", Task: "serve-bridge", Ports: []string{"GRPC_PORT"}}})
	if err != nil {
		t.Fatal(err)
	}
	if specs[0].task() != "dashboard" || specs[1].task() != "serve-bridge" || specs[1].Ports[0] != "GRPC_PORT" {
		t.Errorf("specs = %+v", specs)
	}
	for _, bad := range [][]ServiceSpec{
		{{Name: "Dashboard"}},
		{{Name: ""}},
		{{Name: "a"}, {Name: "a"}},
		{{Name: "a", Ports: []string{"PORT"}}},
	} {
		if _, err := serviceSpecs(bad); err == nil {
			t.Errorf("serviceSpecs(%+v) passed", bad)
		}
	}
	if serviceUnit("robot", "dashboard") != "exo-robot-dashboard" {
		t.Error("unit name")
	}
}

func TestServicePortsAreFixedAndApart(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{projects: []Project{{Slug: "robot", PreviewPort: 7801}}}
	ports, err := a.servicePorts("robot", ServiceSpec{Name: "dashboard", Ports: []string{"GRPC_PORT"}})
	if err != nil {
		t.Fatal(err)
	}
	if ports["PORT"] == 7801 || ports["GRPC_PORT"] == 7801 || ports["PORT"] == ports["GRPC_PORT"] || ports["PORT"] == 0 {
		t.Fatalf("ports = %v", ports)
	}
	again, err := a.servicePorts("robot", ServiceSpec{Name: "dashboard", Ports: []string{"GRPC_PORT"}})
	if err != nil || again["PORT"] != ports["PORT"] || again["GRPC_PORT"] != ports["GRPC_PORT"] {
		t.Fatalf("second pick = %v, %v; want %v", again, err, ports)
	}
	other, err := a.servicePorts("robot", ServiceSpec{Name: "bridge"})
	if err != nil || other["PORT"] == ports["PORT"] || other["PORT"] == ports["GRPC_PORT"] {
		t.Fatalf("another service got %v, %v", other, err)
	}
	// The address picks around the services' ports too.
	addr, err := a.projectPreviewPort("robot")
	if err != nil || addr != 7801 {
		t.Fatalf("address = %d, %v", addr, err)
	}
	saved, err := loadProjects()
	if err != nil || saved[0].ServicePorts["dashboard"]["PORT"] != ports["PORT"] {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	if got := idleURL(ServiceSpec{Idle: "http://127.0.0.1:$PORT/idle?g=${GRPC_PORT}"}, ports); !strings.Contains(got, ":"+strconv.Itoa(ports["PORT"])+"/idle?g="+strconv.Itoa(ports["GRPC_PORT"])) {
		t.Errorf("idleURL = %q", got)
	}
}

func TestServiceLifecycle(t *testing.T) {
	a, m, p := serviceApp(t, `{"services":[{"name":"dashboard","task":"preview","ports":["GRPC_PORT"]}]}`)
	a.cfg.PublicHost = "home.tail.ts.net"
	var up atomic.Bool
	probeAnswers(t, &up)
	var served []int
	previewServe = func(port, target int) error { served = append(served, port); return nil }
	previewUnserve = func(int) { served = nil }
	t.Cleanup(func() { previewServe, previewUnserve = servePreview, unservePreview })

	if err := a.StartService("robot", ""); err != nil {
		t.Fatal(err)
	}
	if got := m.starts(); len(got) != 1 || got[0] != "exo-robot-dashboard" {
		t.Fatalf("started %v", got)
	}
	if m.dirs["exo-robot-dashboard"] != p.Repo || m.argvs["exo-robot-dashboard"][1] != "run" || m.argvs["exo-robot-dashboard"][2] != "preview" {
		t.Errorf("ran %v in %s", m.argvs["exo-robot-dashboard"], m.dirs["exo-robot-dashboard"])
	}
	env := strings.Join(m.envs["exo-robot-dashboard"], " ")
	if !strings.Contains(env, "HOST=127.0.0.1") || !strings.Contains(env, "PORT=") || !strings.Contains(env, "GRPC_PORT=") || !strings.Contains(env, "MISE_TRUSTED_CONFIG_PATHS="+p.Repo) {
		t.Errorf("env %s", env)
	}
	p, _ = a.project("robot")
	services, err := a.ProjectServices(p, false)
	if err != nil || len(services) != 1 || services[0].State != ServiceStarting {
		t.Fatalf("services = %+v, %v", services, err)
	}
	up.Store(true)
	waitFor(t, "the service to come up", func() bool {
		p, _ := a.project("robot")
		s, _ := a.ProjectServices(p, false)
		return len(s) == 1 && s[0].State == ServiceUp
	})
	s, _ := a.ProjectServices(p, false)
	port := p.ServicePorts["dashboard"]["PORT"]
	if s[0].URL != "https://home.tail.ts.net:"+strconv.Itoa(port)+"/" || s[0].Ports["GRPC_PORT"] == "" || s[0].Warn != "" {
		t.Errorf("service = %+v", s[0])
	}
	if len(served) != 2 {
		t.Errorf("served %v", served)
	}
	if report := serviceReport(s[0]); !strings.HasPrefix(report, "dashboard is up. The person opens https://home.tail.ts.net:") {
		t.Errorf("report %q", report)
	}
	if err := a.StopService("robot", "dashboard"); err != nil {
		t.Fatal(err)
	}
	s, _ = a.ProjectServices(p, false)
	if s[0].State != ServiceStopped || len(served) != 0 || len(m.stopped) != 1 {
		t.Errorf("after stop: %+v served %v stopped %v", s[0], served, m.stopped)
	}
}

func TestServiceStartRefusesOtherBranchesAndMissingTasks(t *testing.T) {
	a, m, p := serviceApp(t, `{"services":[{"name":"dashboard","task":"serve"}]}`)
	err := a.StartService("robot", "dashboard")
	if err == nil || !strings.Contains(err.Error(), "no serve task") {
		t.Fatalf("err = %v", err)
	}
	cmd := exec.Command("git", "checkout", "-q", "-b", "other")
	cmd.Dir = p.Repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	err = a.StartService("robot", "dashboard")
	if err == nil || !strings.Contains(err.Error(), `on "other", not main`) {
		t.Fatalf("err = %v", err)
	}
	if len(m.starts()) != 0 {
		t.Error("started anyway")
	}
	s, _ := a.ProjectServices(p, false)
	if s[0].State != ServiceStopped || !strings.Contains(s[0].Error, "other") {
		t.Errorf("row = %+v", s[0])
	}
	if err := a.StopService("robot", "nope"); err == nil || !strings.Contains(err.Error(), "no service") {
		t.Errorf("unknown name: %v", err)
	}
}

func TestServicesUnavailableWithoutSystemd(t *testing.T) {
	a, m, p := serviceApp(t, `{"services":[{"name":"dashboard","task":"preview"}]}`)
	m.err = os.ErrNotExist
	s, err := a.ProjectServices(p, false)
	if err != nil || s[0].State != ServiceUnavailable || s[0].Error == "" {
		t.Fatalf("services = %+v, %v", s, err)
	}
	if err := a.StartService("robot", "dashboard"); err == nil {
		t.Error("started without systemd")
	}
}

func TestMergeRestartsRunningServicesAtOnce(t *testing.T) {
	a, m, p := serviceApp(t, `{"services":[{"name":"dashboard","task":"preview"},{"name":"idle","task":"preview"}]}`)
	var up atomic.Bool
	probeAnswers(t, &up)
	if err := a.StartService("robot", "dashboard"); err != nil {
		t.Fatal(err)
	}
	from, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(p.Repo, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-q", "-m", "change"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = p.Repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	to, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	a.servicesOnMerge(p, from, to)
	if got := m.starts(); len(got) != 2 {
		t.Fatalf("starts = %v; the running service restarts once, the stopped one stays stopped", got)
	}
	s, _ := a.ProjectServices(p, false)
	if s[0].Stale || s[1].State != ServiceStopped {
		t.Errorf("after merge: %+v", s)
	}
	// A merge that touches nothing in the project leaves services alone.
	a.servicesOnMerge(p, to, to)
	if got := m.starts(); len(got) != 2 {
		t.Errorf("starts = %v after an empty merge", got)
	}
}

func TestMergeWaitsForAnIdleService(t *testing.T) {
	var idle atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !idle.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	a, m, p := serviceApp(t, `{"services":[{"name":"arm","task":"preview","idle":"`+srv.URL+`/idle"}]}`)
	var up atomic.Bool
	probeAnswers(t, &up)
	prevPoll := serviceIdlePoll
	serviceIdlePoll = 20 * time.Millisecond
	t.Cleanup(func() { serviceIdlePoll = prevPoll })
	if err := a.StartService("robot", "arm"); err != nil {
		t.Fatal(err)
	}
	from, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(p.Repo, "x.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-q", "-m", "change"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = p.Repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	to, _ := gitLine(p.Repo, "rev-parse", "HEAD")
	a.servicesOnMerge(p, from, to)
	s, _ := a.ProjectServices(p, false)
	if !s[0].Stale || !s[0].Waiting || len(m.starts()) != 1 {
		t.Fatalf("while busy: %+v starts %v", s[0], m.starts())
	}
	if report := serviceReport(s[0]); !strings.Contains(report, "idle URL") {
		t.Errorf("report %q", report)
	}
	idle.Store(true)
	waitFor(t, "the restart", func() bool { return len(m.starts()) == 2 })
	waitFor(t, "stale to clear", func() bool {
		s, _ := a.ProjectServices(p, false)
		return !s[0].Stale && !s[0].Waiting
	})
}

func TestTouchesProject(t *testing.T) {
	if touchesProject(Project{Path: "."}, []string{""}) {
		t.Error("an empty diff touches nothing")
	}
	if !touchesProject(Project{Path: "."}, []string{"docs/a.md"}) {
		t.Error("a whole-repo project is touched by any file")
	}
	if touchesProject(Project{Path: "apps/web"}, []string{"apps/webx/a.go", "README.md"}) {
		t.Error("a sibling folder isn't the project")
	}
	if !touchesProject(Project{Path: "apps/web/"}, []string{"apps/web/a.go"}) {
		t.Error("a file under the project path touches it")
	}
}

func TestSystemdArgsAndStatus(t *testing.T) {
	args := strings.Join(systemdRunArgs("exo-robot-dashboard", "/srv/robot", []string{"PORT=7802", "HOST=127.0.0.1"}, []string{"/bin/mise", "run", "serve"}), " ")
	for _, want := range []string{"--user", "--unit=exo-robot-dashboard", "--property=WorkingDirectory=/srv/robot", "--property=Restart=on-failure",
		"--setenv=PORT=7802", "--setenv=HOST=127.0.0.1", "-- /bin/mise run serve"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	st := parseUnitStatus("LoadState=loaded\nActiveState=active\nSubState=running\nResult=success\nNRestarts=3\nExecMainStartTimestamp=Sat 2026-12-13 10:20:30 UTC\n", time.UTC)
	if !st.Loaded || !st.running() || st.failed() || st.Restarts != 3 || st.Since.Format(time.DateTime) != "2026-12-13 10:20:30" {
		t.Errorf("status = %+v", st)
	}
	st = parseUnitStatus("LoadState=not-found\nActiveState=inactive\nSubState=dead\nResult=success\nNRestarts=0\nExecMainStartTimestamp=\n", time.UTC)
	if st.Loaded || st.running() || st.failed() {
		t.Errorf("status = %+v", st)
	}
	st = parseUnitStatus("LoadState=loaded\nActiveState=failed\nSubState=failed\nResult=exit-code\n", time.UTC)
	if !st.failed() || st.running() {
		t.Errorf("status = %+v", st)
	}
}
