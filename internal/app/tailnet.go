package app

// The tailnet is the set of the person's machines, and Tailscale gives each a
// name, a certificate and reachability. exo leans on that instead of keeping
// its own device registry: a machine with exo installed on the tailnet is a
// device, and there may be one Home among them. Before serving, exo asks
// Tailscale for its peers and probes each for a Home; finding one, it stays
// idle and sends its browser there. A Home that moved away leaves a retired
// marker so it never serves again. See docs/machines.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"exocortex/internal/jsonfile"
)

const (
	roleHome   = "home"
	roleIdle   = "idle"
	probeLimit = 3 * time.Second
)

// peerScheme is what probes use; tests point it at plain HTTP servers.
var peerScheme = "https"

// tailPeer is one machine on the tailnet.
type tailPeer struct {
	Name   string `json:"name"`
	Host   string `json:"host"`
	OS     string `json:"os"`
	Online bool   `json:"online"`
	User   uint64 `json:"-"`
}

// tailscaleCmd finds the CLI, which the macOS app keeps inside its bundle.
func tailscaleCmd(args ...string) *exec.Cmd {
	bin := "tailscale"
	if _, err := exec.LookPath(bin); err != nil && runtime.GOOS == "darwin" {
		bin = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
	}
	return exec.Command(bin, args...)
}

// tailnet lists this machine and its peers. Without Tailscale it returns an
// error and exo is a single machine.
func tailnet() (self tailPeer, peers []tailPeer, err error) {
	out, err := tailscaleCmd("status", "--json").Output()
	if err != nil {
		return self, nil, fmt.Errorf("tailscale: %w", err)
	}
	var st struct {
		Self struct {
			HostName, DNSName, OS string
			UserID                uint64
		}
		Peer map[string]struct {
			HostName, DNSName, OS string
			Online                bool
			UserID                uint64
		}
	}
	if err = json.Unmarshal(out, &st); err != nil {
		return self, nil, fmt.Errorf("tailscale status: %w", err)
	}
	self = tailPeer{Name: st.Self.HostName, Host: strings.TrimSuffix(st.Self.DNSName, "."), OS: st.Self.OS, Online: true, User: st.Self.UserID}
	for _, p := range st.Peer {
		peers = append(peers, tailPeer{Name: p.HostName, Host: strings.TrimSuffix(p.DNSName, "."), OS: p.OS, Online: p.Online, User: p.UserID})
	}
	return self, peers, nil
}

// homeAnswer is what /api/home says: the one thing any machine on the tailnet
// may read from an exo, so peers can tell a Home from an idle install.
type homeAnswer struct {
	Role string `json:"role"`
	Name string `json:"name"`
	ID   string `json:"id"`
	// Home is where this exo sends its browser when idle.
	Home     string `json:"home,omitempty"`
	Receives bool   `json:"receives,omitempty"`
	// Blocked is why an idle exo can't receive a move, for Home's Machines page.
	Blocked string `json:"blocked,omitempty"`
	// ServeWarn is why Tailscale Serve isn't set up, told only to callers on
	// this machine: the installer prints it. See setup-service.sh.
	ServeWarn string `json:"serve_warn,omitempty"`
}

// probeHome asks the exo behind a tailnet name what it is.
func probeHome(host string) (homeAnswer, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), probeLimit)
	defer cancel()
	if host == "" {
		return homeAnswer{}, false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", peerScheme+"://"+host+"/api/home", nil)
	if err != nil {
		return homeAnswer{}, false
	}
	res, err := moveClient.Do(req)
	if err != nil {
		return homeAnswer{}, false
	}
	defer res.Body.Close()
	var ans homeAnswer
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&ans) != nil || ans.Role == "" {
		return homeAnswer{}, false
	}
	return ans, true
}

// PeerView is a tailnet peer with what exo found there.
type PeerView struct {
	tailPeer
	// Role is home or idle when exo answered, else empty.
	Role    string `json:"role,omitempty"`
	CanMove bool   `json:"can_move,omitempty"`
	// Note says why an idle peer can't become Home, when it can't.
	Note   string `json:"note,omitempty"`
	answer homeAnswer
}

// moveNote is why an idle peer gets no Make Home button: the first failing
// condition of the move rule, in the order a person can act on it.
func moveNote(self tailPeer, publicHost string, p PeerView) string {
	switch {
	case p.Role != roleIdle:
		return ""
	case self.User == 0 || p.User != self.User:
		return "a shared or tagged device can't receive a move"
	case self.Host != publicHost:
		return "Home's public host must be its tailnet name to move"
	case p.answer.Home == "":
		return "hasn't found a Home yet"
	case p.answer.Home != self.Host:
		return "linked to " + p.answer.Home + ", not this Home"
	case p.answer.Blocked != "":
		return p.answer.Blocked
	case !p.answer.Receives:
		return "can't receive a move"
	}
	return ""
}

// probePeers asks every online peer at once.
func probePeers(peers []tailPeer) []PeerView {
	views := make([]PeerView, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		views[i] = PeerView{tailPeer: p}
		if !p.Online {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ans, ok := probeHome(p.Host); ok {
				views[i].Role, views[i].answer = ans.Role, ans
			}
		}()
	}
	wg.Wait()
	return views
}

// findHome returns the tailnet peer serving as Home, if one is.
func findHome(peers []tailPeer) (string, bool) {
	for _, v := range probePeers(peers) {
		if v.Role == roleHome {
			return v.Host, true
		}
	}
	return "", false
}

func homeIDPath() string  { return filepath.Join(exoHome(), "home.json") }
func retiredPath() string { return filepath.Join(exoHome(), "retired.json") }

// homeID names this Home across moves; a restore carries it along.
func homeID() string {
	var h struct {
		ID string `json:"id"`
	}
	if err := jsonfile.Read(homeIDPath(), &h); err == nil && h.ID != "" {
		return h.ID
	}
	h.ID = newChatRef()
	_ = jsonfile.Write(homeIDPath(), h)
	return h.ID
}

// retired is where Home went, when it moved away from this machine.
type retired struct {
	Home       string    `json:"home"`
	When       time.Time `json:"when"`
	Nonce      string    `json:"nonce,omitempty"`
	Clean      bool      `json:"clean,omitempty"`
	Listen     string    `json:"listen,omitempty"`
	PublicHost string    `json:"public_host,omitempty"`
	ScanDirs   []string  `json:"scan_dirs,omitempty"`
}

func readRetired() (retired, bool) {
	var r retired
	err := jsonfile.Read(retiredPath(), &r)
	return r, err == nil && r.Home != ""
}

func devicePath() string { return filepath.Join(exoHome(), "device.json") }

func linkedDevice() bool {
	for _, marker := range []string{retiredPath(), devicePath(), pendingHomePath()} {
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// decideRole is the one-Home rule: this exo is Home unless it moved away or
// a tailnet peer already is. It returns the role and where Home is when idle.
func decideRole() (string, string) {
	r, wasRetired := readRetired()
	_, peers, err := tailnet()
	if err == nil {
		if host, ok := findHome(peers); ok {
			return roleIdle, host
		}
	}
	if wasRetired {
		return roleIdle, r.Home
	}
	if _, err := os.Stat(retiredPath()); !errors.Is(err, os.ErrNotExist) {
		return roleIdle, ""
	}
	var device handoff
	if err := jsonfile.Read(devicePath(), &device); err == nil {
		return roleIdle, device.Host
	}
	if _, err := os.Stat(pendingHomePath()); !errors.Is(err, os.ErrNotExist) {
		return roleIdle, ""
	}
	return roleHome, ""
}

// homeAnswerFor is this exo's /api/home. A request straight from loopback,
// not forwarded by Serve, also learns why Serve isn't set up.
func (a *App) homeAnswerFor(r *http.Request) homeAnswer {
	a.mu.RLock()
	defer a.mu.RUnlock()
	ans := homeAnswer{Role: a.role, Name: hostName(), Home: a.homeAt}
	if remote, _, _ := net.SplitHostPort(r.RemoteAddr); net.ParseIP(remote).IsLoopback() && !forwardedHTTPS(r) {
		ans.ServeWarn = a.serveWarn
	}
	if a.role == roleHome {
		ans.ID = homeID()
	} else {
		_, pending := os.Stat(pendingHomePath())
		switch {
		case !errors.Is(pending, os.ErrNotExist):
			ans.Blocked = "a move to it is already under way"
		case hasState():
			ans.Blocked = "holds exo state from an earlier run; empty its ~/.exo to receive a move"
		case a.homeAt != "":
			ans.Receives = true
		}
	}
	return ans
}

// serveIdle exposes discovery, the handoff protocol and the MCP servers this
// device runs for Home (mcp_device.go), and sends browsers to Home.
func (a *App) serveIdle(l net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) { reply(w, a.homeAnswerFor(r), nil) })
	mux.HandleFunc("POST /api/home/receive", a.receiveHome)
	mux.HandleFunc("GET /api/home/outcome/{nonce}", a.moveOutcome)
	mux.HandleFunc("GET /api/device/mcp", a.serveDeviceOffers)
	mux.HandleFunc("POST /api/device/mcp/{name}", a.serveDeviceMCP)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if _, err := os.Stat(pendingHomePath()); !errors.Is(err, os.ErrNotExist) {
			w.Header().Set("Refresh", "3")
			http.Error(w, "Waiting for Home to finish moving. This page refreshes automatically.", http.StatusServiceUnavailable)
			return
		}
		a.mu.RLock()
		home := a.homeAt
		a.mu.RUnlock()
		if home == "" {
			http.Error(w, "Home is unavailable", http.StatusServiceUnavailable)
			return
		}
		// A local or previous Home's sign-in link must never be replayed by a device.
		query := r.URL.Query()
		query.Del("token")
		dest := url.URL{Scheme: "https", Host: home, Path: r.URL.Path, RawQuery: query.Encode()}
		http.Redirect(w, r, dest.String(), http.StatusTemporaryRedirect)
	})
	go func() {
		ticks := 0
		for range time.Tick(2 * time.Second) {
			if promoted, err := a.resolveHandoff(); err != nil {
				log.Printf("exo: finishing Home transfer: %v", err)
			} else if promoted {
				restartSelf()
			}
			ticks++
			if ticks%8 != 0 {
				continue
			}
			_, peers, err := tailnet()
			if err != nil {
				continue
			}
			if host, ok := findHome(peers); ok {
				a.mu.Lock()
				a.homeAt = host
				a.mu.Unlock()
				if err := rememberHome(host); err != nil {
					log.Printf("exo: remembering Home: %v", err)
				}
			}
		}
	}()
	log.Printf("exo: idle at http://%s; Home is https://%s", a.cfg.Listen, a.homeAt)
	srv := &http.Server{Handler: a.guardIdle(mux)}
	return srv.Serve(l)
}

func rememberHome(host string) error {
	var device handoff
	if jsonfile.Read(devicePath(), &device) == nil && device.Host == host {
		return nil
	}
	return jsonfile.Write(devicePath(), handoff{Host: host})
}

// guardIdle keeps the host check that stops DNS rebinding; an idle exo has
// nothing to sign in to.
func (a *App) guardIdle(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && !a.remoteHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hasState says whether this home holds anything worth serving.
func hasState() bool {
	for _, name := range []string{"projects.json", "history", "chats", "secrets.json", "voice.json", "quota.json", "runpod.json"} {
		if _, err := os.Stat(filepath.Join(exoHome(), name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// clearFirstRun removes what a Home that nobody used leaves behind. A fresh
// install that starts before it can see Home begins as a Home of its own and
// writes a history database; found by the real Home later, that leftover
// state would block a move onto it. Anything a person made, a project, a
// chat or a secret, keeps the state. It returns whether it cleared anything.
func clearFirstRun() (bool, error) {
	if !hasState() {
		return false, nil
	}
	home := exoHome()
	for _, name := range []string{"secrets.json", "voice.json", "runpod.json"} {
		if _, err := os.Stat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
	}
	if ps, err := loadProjects(); err != nil || len(ps) > 0 {
		return false, nil
	}
	if entries, err := os.ReadDir(filepath.Join(home, "chats")); err == nil && len(entries) > 0 {
		return false, nil
	}
	for _, name := range []string{"projects.json", "history", "chats", "quota.json"} {
		if err := os.RemoveAll(filepath.Join(home, name)); err != nil {
			return false, err
		}
	}
	return true, nil
}

// restartSelf replaces this process with a fresh `exo serve`, which decides
// its role again. The service, if any, sees nothing.
func restartSelf() {
	exe, err := os.Executable()
	if err == nil {
		err = syscall.Exec(exe, os.Args, os.Environ())
	}
	log.Fatal("exo: restart: ", err)
}

// ensureServe exposes this exo on the tailnet through Tailscale Serve when
// nothing is served yet, so peers and the phone can reach it. It returns what
// stopped it, for the Machines page.
func ensureServe(port string) error {
	out, err := tailscaleCmd("serve", "status").CombinedOutput()
	if err != nil {
		return fmt.Errorf("tailscale serve status: %s", strings.TrimSpace(string(out)))
	}
	if strings.Contains(string(out), "127.0.0.1:"+port) || strings.Contains(string(out), "localhost:"+port) {
		return nil
	}
	if strings.TrimSpace(string(out)) != "" && !strings.Contains(string(out), "No serve config") {
		return errors.New("tailscale serve already serves something else; run tailscale serve --bg " + port + " to add exo")
	}
	if out, err := tailscaleCmd("serve", "--bg", port).CombinedOutput(); err != nil {
		return serveFailure(port, out, os.Getenv("USER"))
	}
	return nil
}

// serveFailure says why tailscale serve --bg failed. On Linux, tailscaled
// only lets root or its operator change Serve, and the service runs as
// neither, so the error names the one-time command that fixes it; the
// installer runs it where sudo can prompt.
func serveFailure(port string, out []byte, user string) error {
	msg := strings.TrimSpace(string(out))
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "access denied") || strings.Contains(lower, "permission denied") || strings.Contains(lower, "--operator") {
		return fmt.Errorf("tailscale serve needs permission for %s: run sudo tailscale set --operator=%s, then restart exo (%s)", user, user, msg)
	}
	return fmt.Errorf("tailscale serve --bg %s: %s", port, msg)
}

// joinTailnet decides this exo's role and, with Tailscale here, takes its
// tailnet name as the public host and exposes itself through Tailscale Serve,
// so the phone and peers reach it without setup.
func (a *App) joinTailnet() {
	a.role, a.homeAt = decideRole()
	if a.role == roleIdle && a.homeAt != "" {
		if err := rememberHome(a.homeAt); err != nil {
			log.Fatalf("exo: remembering Home: %v", err)
		}
		if cleared, err := clearFirstRun(); err != nil {
			log.Printf("exo: clearing first-run state: %v", err)
		} else if cleared {
			log.Print("exo: cleared the state of an unused first run, so this device can receive Home")
		}
	}
	self, _, err := tailnet()
	if err != nil {
		return
	}
	if a.cfg.PublicHost == "" && self.Host != "" && checkPublicHost(self.Host) == nil {
		if err := a.SetPublicHost(self.Host); err != nil {
			log.Printf("exo: %v", err)
		}
	}
	_, port, _ := net.SplitHostPort(a.cfg.Listen)
	clearPreviewServes()
	if err := ensureServe(port); err != nil {
		a.serveWarn = err.Error()
		log.Printf("exo: not reachable on the tailnet: %v", err)
	}
	// Services outlived the last exo; map their ports again.
	a.adoptServices()
}
