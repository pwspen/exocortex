package app

// Restarting exo from its own project page, which only exo's own repo offers.
//
// Restart frontend rebuilds the UI from the main checkout and serves a copy of it
// from ~/.exo/ui without stopping the process, so running chats carry on and open
// pages just reload.
//
// Restart backend runs setup-service.sh, which rebuilds the binary and has launchd
// or systemd restart exo. That stops every running agent, so after a merge it waits
// until no chat is mid-turn. The script runs apart from exo: the service manager
// stopping exo must not take the script with it. If the build fails, the running
// exo is never touched.

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const restartScript = "setup-service.sh"

const (
	// restartRecent is how old a restart log can be and still describe this start.
	restartRecent = 5 * time.Minute
	// restartPoll is how often a waiting restart checks for running chats.
	restartPoll = 2 * time.Second
)

type restartState struct {
	mu      sync.Mutex
	running bool // setup-service.sh is building or restarting
	pending bool // a backend restart is waiting for running chats
	failed  bool
	// ui serves the rebuilt frontend from uiDir, or is nil for the embedded one.
	ui        http.Handler
	uiDir     string
	uiVersion int64
	// build keeps two frontend builds from writing web/dist at once.
	build sync.Mutex
}

// RestartInfo says which restarts the project page offers.
type RestartInfo struct {
	Backend bool `json:"backend"` // only when exo runs as a login service
}

// serviceLabel is the launchd job or systemd user unit running this process,
// if any. launchd names the job itself; the systemd unit setup-service.sh
// writes names itself in EXO_SERVICE_LABEL, and INVOCATION_ID says systemd
// started this process rather than a shell with that variable set.
func serviceLabel() string {
	if label := os.Getenv("XPC_SERVICE_NAME"); label != "" && label != "0" {
		return label
	}
	if label := os.Getenv("EXO_SERVICE_LABEL"); label != "" && os.Getenv("INVOCATION_ID") != "" {
		return label
	}
	return ""
}

// ownScope runs a command so that stopping exo doesn't stop it or what it
// leaves running. Its own session is enough for launchd; systemd kills the
// unit's whole cgroup, so there the command moves into a transient scope.
func ownScope(name string, args ...string) *exec.Cmd {
	run, _ := exec.LookPath("systemd-run")
	argv := scopeArgv(runtime.GOOS, os.Getenv("INVOCATION_ID"), run, append([]string{name}, args...))
	return exec.Command(argv[0], argv[1:]...)
}

// scopeArgv is ownScope's command line: argv itself unless systemd started exo
// on Linux and systemd-run is at run.
func scopeArgv(goos, invocation, run string, argv []string) []string {
	if goos != "linux" || invocation == "" || run == "" {
		return argv
	}
	return append([]string{run, "--user", "--scope", "--quiet", "--collect"}, argv...)
}

func isExoRepo(p Project) bool {
	if p.Path != "." {
		return false
	}
	if st, err := os.Stat(filepath.Join(p.Repo, restartScript)); err != nil || st.Mode()&0o111 == 0 {
		return false
	}
	mod, err := os.ReadFile(filepath.Join(p.Repo, "go.mod"))
	return err == nil && bytes.HasPrefix(mod, []byte("module exocortex\n"))
}

func restartInfo(p Project) *RestartInfo {
	if !isExoRepo(p) {
		return nil
	}
	return &RestartInfo{Backend: serviceLabel() != ""}
}

func restartLog() string { return filepath.Join(exoHome(), "restart.log") }
func uiRoot() string     { return filepath.Join(exoHome(), "ui") }

// startRestarts runs when exo starts serving. Rebuilt frontends belong to the
// process that built them, and this binary embeds one at least as new.
func (a *App) startRestarts() {
	_ = os.RemoveAll(uiRoot())
	// A rollback means this process is the old build, started by the script.
	if st, err := os.Stat(restartLog()); err == nil && time.Since(st.ModTime()) < restartRecent {
		b, _ := os.ReadFile(restartLog())
		a.restart.failed = bytes.Contains(b, []byte("Rolled back"))
	}
}

func (a *App) exoProject(slug string) (Project, error) {
	p, ok := a.project(slug)
	if !ok || !isExoRepo(p) {
		return p, errors.New("only exo's own repo can restart exo")
	}
	return p, nil
}

// announceRestart tells open pages to reload state, which is how they notice a
// new frontend or a change in restart status.
func (a *App) announceRestart() { a.hub.send([]byte(`{"restart":true}`)) }

func (a *App) RestartFrontend(slug string) error {
	p, err := a.exoProject(slug)
	if err != nil {
		return err
	}
	return a.restartFrontend(p)
}

func (a *App) restartFrontend(p Project) error {
	a.restart.build.Lock()
	defer a.restart.build.Unlock()
	// The repo's ui task, run with the mise exo itself uses (see commands.go).
	mise, err := miseBinary(runtime.GOOS, runtime.GOARCH)
	var out []byte
	if err == nil {
		cmd := exec.Command(mise, "run", "ui")
		cmd.Dir = p.Repo
		cmd.Env = append(os.Environ(), "MISE_YES=1", "MISE_TRUSTED_CONFIG_PATHS="+p.Repo)
		out, err = cmd.CombinedOutput()
	} else {
		out = []byte(err.Error())
	}
	if err == nil {
		version := nowMs()
		dir := filepath.Join(uiRoot(), strconv.FormatInt(version, 10))
		if err = os.CopyFS(dir, os.DirFS(filepath.Join(p.Repo, "web", "dist"))); err == nil {
			a.restart.mu.Lock()
			old := a.restart.uiDir
			a.restart.ui, a.restart.uiDir, a.restart.uiVersion = http.FileServer(http.Dir(dir)), dir, version
			a.restart.failed = false
			a.restart.mu.Unlock()
			if old != "" {
				_ = os.RemoveAll(old)
			}
			a.announceRestart()
			return nil
		}
		out = append(out, err.Error()...)
	}
	_ = os.WriteFile(restartLog(), out, 0o644)
	a.restart.mu.Lock()
	a.restart.failed = true
	a.restart.mu.Unlock()
	a.announceRestart()
	return errors.New("the frontend didn't build, so nothing changed. See ~/.exo/restart.log")
}

func (a *App) RestartBackend(slug string) error {
	p, err := a.exoProject(slug)
	if err != nil {
		return err
	}
	return a.restartBackend(p)
}

func (a *App) restartBackend(p Project) error {
	label := serviceLabel()
	if label == "" {
		return errors.New("exo isn't running as a service; run ./setup-service.sh once first")
	}
	a.restart.mu.Lock()
	defer a.restart.mu.Unlock()
	if a.restart.running {
		return errors.New("exo is already restarting")
	}
	out, err := os.Create(restartLog())
	if err != nil {
		return err
	}
	cmd := ownScope(filepath.Join(p.Repo, restartScript))
	cmd.Dir, cmd.Stdout, cmd.Stderr = p.Repo, out, out
	cmd.Env = append(os.Environ(), "EXO_SERVICE_LABEL="+label, "EXO_HOME="+exoHome())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = out.Close()
		return fmt.Errorf("start %s: %w", restartScript, err)
	}
	a.restart.running, a.restart.pending, a.restart.failed = true, false, false
	go func() {
		// On success this process is stopped before the script finishes, so this
		// only reports a script that failed while exo stayed up.
		err := cmd.Wait()
		_ = out.Close()
		a.restart.mu.Lock()
		a.restart.running, a.restart.failed = false, err != nil
		a.restart.mu.Unlock()
		a.announceRestart()
	}()
	a.announceRestart()
	return nil
}

// busyChats counts chats with an agent mid-turn, which a backend restart stops.
func (a *App) busyChats() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	n := 0
	for _, c := range a.chats {
		if c.Status == StatusWorking || c.Status == StatusBlocked {
			n++
		}
	}
	return n
}

// restartWhenIdle restarts the backend once no chat is mid-turn. Merges that
// land meanwhile share the one restart.
func (a *App) restartWhenIdle(p Project) {
	a.restart.mu.Lock()
	if a.restart.pending || a.restart.running {
		a.restart.mu.Unlock()
		return
	}
	a.restart.pending = true
	a.restart.mu.Unlock()
	a.announceRestart()
	go func() {
		for a.busyChats() > 0 {
			time.Sleep(restartPoll)
		}
		a.restart.mu.Lock()
		still := a.restart.pending
		a.restart.mu.Unlock()
		if !still {
			return // restarted by hand meanwhile
		}
		if err := a.restartBackend(p); err != nil {
			log.Printf("restart backend: %v", err)
			a.restart.mu.Lock()
			a.restart.pending = false
			a.restart.mu.Unlock()
			a.announceRestart()
		}
	}()
}

// restartNeeded is the restart a merge changing these files calls for. Docs and
// the LOC chart need none, and a backend restart rebuilds the frontend too.
func restartNeeded(files []string) string {
	need := ""
	for _, f := range files {
		switch {
		case f == "" || f == "loc.svg" || strings.HasSuffix(f, ".md"):
		case strings.HasPrefix(f, "web/") && !strings.HasSuffix(f, ".go"):
			need = "frontend"
		default:
			return "backend"
		}
	}
	return need
}

// restartOnMerge restarts what a merge changed when the project asks for it. It
// skips a main checkout on another branch, since that build wouldn't have the merge.
func (a *App) restartOnMerge(p Project, from, to string) {
	if !p.AutoRestart || !isExoRepo(p) {
		return
	}
	if cur, _ := gitLine(p.Repo, "symbolic-ref", "--short", "HEAD"); cur != p.Base {
		log.Printf("restart on merge: main checkout is on %q, not %s", cur, p.Base)
		return
	}
	files, err := git(p.Repo, "diff", "--name-only", from, to)
	if err != nil {
		log.Printf("restart on merge: %v", err)
		return
	}
	switch need := restartNeeded(strings.Split(strings.TrimSpace(files), "\n")); {
	case need == "backend" && serviceLabel() != "":
		a.restartWhenIdle(p)
	case need != "":
		if err := a.restartFrontend(p); err != nil {
			log.Printf("restart on merge: %v", err)
		}
	}
}

// RestartStatus is what open pages show about a restart.
type RestartStatus struct {
	Running bool   `json:"running"`
	Pending bool   `json:"pending"`
	Waiting int    `json:"waiting"` // chats a pending restart waits for
	Failed  bool   `json:"failed"`
	Log     string `json:"log,omitempty"`
	UI      int64  `json:"ui"` // changes when a rebuilt frontend is swapped in
}

func (a *App) restartStatus() RestartStatus {
	busy := a.busyChats()
	a.restart.mu.Lock()
	defer a.restart.mu.Unlock()
	s := RestartStatus{Running: a.restart.running, Pending: a.restart.pending, Failed: a.restart.failed, UI: a.restart.uiVersion}
	if s.Pending {
		s.Waiting = busy
	}
	if s.Failed {
		b, _ := os.ReadFile(restartLog())
		s.Log = tail(strings.TrimSpace(string(b)), restartTail)
	}
	return s
}

// serveUI serves the rebuilt frontend if there is one. Pages revalidate, so a
// reload after a swap never runs an old app.js. Chunks are named by hash, so
// those cache for good. The page is cross-origin isolated, so it can only load
// same-origin or CORS resources.
func (a *App) serveUI(embedded http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.restart.mu.Lock()
		h := a.restart.ui
		a.restart.mu.Unlock()
		if h == nil {
			h = embedded
		}
		if strings.HasPrefix(r.URL.Path, "/chunks/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		h.ServeHTTP(w, r)
	})
}
