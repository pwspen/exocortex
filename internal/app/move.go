package app

import (
	"archive/tar"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

const moveLimit = 10 * time.Minute

var moveClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

type handoff struct {
	Host  string
	Nonce string
}

type incomingHome struct {
	handoff
	Released bool
}

type moveState struct {
	operations sync.RWMutex
	mu         sync.Mutex
	outgoing   handoff
	confirmed  bool
}

func pendingHomePath() string { return filepath.Join(exoHome(), "pending-home.json") }
func incomingPath() string    { return filepath.Join(exoHome(), "incoming-home") }

func (a *App) moveHomeRoute(w http.ResponseWriter, r *http.Request) {
	var body struct{ Host string }
	if err := readBody(r, &body); err != nil {
		reply(w, nil, err)
		return
	}
	link, err := a.moveHome(body.Host)
	w.Header().Set("Cache-Control", "no-store")
	reply(w, map[string]string{"link": link}, err)
}

func (a *App) moveHome(host string) (string, error) {
	self, peers, err := tailnet()
	if err != nil || self.User == 0 || self.Host == "" || self.Host != a.publicHost() {
		return "", errors.New("Home must be reachable at its Tailscale name")
	}
	if !slices.ContainsFunc(peers, func(p tailPeer) bool {
		return p.Host == host && p.User == self.User && p.Online
	}) || host == "" || checkPublicHost(host) != nil {
		return "", errors.New("the destination must be an online Tailscale device owned by your account")
	}
	if !a.move.operations.TryLock() {
		return "", errors.New("Home is busy; try again when its current operations finish")
	}
	committed := false
	defer func() {
		if !committed {
			a.move.operations.Unlock()
		}
	}()
	if ans, ok := probeHome(host); !ok || ans.Role != roleIdle || !ans.Receives || ans.Home != self.Host {
		return "", fmt.Errorf("%s is not idle and linked to this Home", host)
	}
	a.mu.RLock()
	var open []string
	for id, c := range a.chats {
		if c.open() {
			if c.Status == StatusWorking || c.Status == StatusBlocked || len(c.reviewingCalls) > 0 ||
				slices.ContainsFunc(c.Calls, func(call Call) bool { return call.Running }) {
				a.mu.RUnlock()
				return "", errors.New("wait for active chats and tools to finish before moving Home")
			}
			if _, busy := a.finishing.Load(id); busy {
				a.mu.RUnlock()
				return "", errors.New("wait for end-of-turn checks before moving Home")
			}
			open = append(open, id)
		}
	}
	a.mu.RUnlock()
	for _, id := range open {
		if err := a.Shelve(id); err != nil {
			return "", fmt.Errorf("shelving chats: %w", err)
		}
	}
	for _, id := range open {
		a.waitCleanup(id)
	}
	tok, err := apiToken()
	if err != nil {
		return "", err
	}
	homeID()
	dir, err := a.backup(filepath.Join(exoHome(), "backups"))
	if err != nil {
		return "", err
	}

	move := handoff{Host: host, Nonce: newChatRef()}
	a.move.mu.Lock()
	a.move.outgoing, a.move.confirmed = move, false
	a.move.mu.Unlock()
	defer func() {
		a.move.mu.Lock()
		a.move.outgoing = handoff{}
		a.move.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), moveLimit)
	defer cancel()
	if err := sendBundle(ctx, move, self.Host, dir); err != nil {
		return "", err
	}

	cfg, err := readConfig()
	if err != nil {
		return "", err
	}
	if err := jsonfile.Write(retiredPath(), retired{
		Home: host, When: time.Now().UTC(), Nonce: move.Nonce,
		Listen: cfg.Listen, PublicHost: self.Host, ScanDirs: cfg.ScanDirs,
	}); err != nil {
		return "", err
	}
	committed = true // Keep writes paused until the process has restarted in idle mode.
	log.Printf("exo: retiring Home for %s; backup kept at %s", host, dir)
	time.AfterFunc(time.Second, restartSelf)
	return remoteLink(host, tok), nil
}

func sendBundle(ctx context.Context, move handoff, from, dir string) error {
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { _ = pw.CloseWithError(tarDir(pw, dir)) }()
	req, err := http.NewRequestWithContext(ctx, "POST", peerScheme+"://"+move.Host+"/api/home/receive", pr)
	if err != nil {
		return err
	}
	req.Header.Set("X-Exo-From", from)
	req.Header.Set("X-Exo-Nonce", move.Nonce)
	req.Header.Set("Content-Type", "application/x-tar")
	res, err := moveClient.Do(req)
	if err != nil {
		return fmt.Errorf("sending to %s: %w", move.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("%s refused the move: %s", move.Host, strings.TrimSpace(string(b)))
	}
	return nil
}

// movePeer checks Tailscale Serve's client address against whois. Serve
// replaces the forwarding and identity headers. The loopback proxy is trusted
// on the same basis as the other local processes running under this account.
func movePeer(r *http.Request) (tailPeer, string, bool) {
	var empty tailPeer
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(r.Header.Get("X-Forwarded-For"))
	login := r.Header.Get("Tailscale-User-Login")
	if !net.ParseIP(remote).IsLoopback() || !forwardedHTTPS(r) || ip == nil || login == "" {
		return empty, "", false
	}
	self, _, err := tailnet()
	if err != nil || self.Host == "" || self.User == 0 {
		return empty, "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), probeLimit)
	defer cancel()
	cmd := tailscaleCmd("whois", "--json", ip.String())
	// tailscaleCmd also locates the bundled macOS executable.
	out, err := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...).Output()
	var peer struct {
		Node        struct{ Name string }
		UserProfile struct {
			ID        uint64
			LoginName string
		}
	}
	if err != nil || json.Unmarshal(out, &peer) != nil || peer.UserProfile.ID != self.User || peer.UserProfile.LoginName != login {
		return empty, "", false
	}
	host := strings.TrimSuffix(peer.Node.Name, ".")
	return self, host, host != "" && checkPublicHost(host) == nil
}

func validNonce(nonce string) bool {
	_, err := hex.DecodeString(nonce)
	return len(nonce) == 32 && err == nil
}

func (a *App) confirmMove(w http.ResponseWriter, r *http.Request) {
	_, host, ok := movePeer(r)
	if !ok {
		http.Error(w, "same-account Tailscale identity required", http.StatusForbidden)
		return
	}
	move := handoff{Host: host, Nonce: r.PathValue("nonce")}
	a.move.mu.Lock()
	confirmed := a.move.outgoing == move && !a.move.confirmed
	if confirmed {
		a.move.confirmed = true
	}
	a.move.mu.Unlock()
	if !confirmed {
		http.NotFound(w, r)
		return
	}
	reply(w, nil, nil)
}

func (a *App) moveOutcome(w http.ResponseWriter, r *http.Request) {
	_, host, ok := movePeer(r)
	nonce := r.PathValue("nonce")
	if !ok || !validNonce(nonce) {
		http.Error(w, "same-account Tailscale identity required", http.StatusForbidden)
		return
	}
	a.move.mu.Lock()
	defer a.move.mu.Unlock()
	if a.move.outgoing == (handoff{Host: host, Nonce: nonce}) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if retired, ok := readRetired(); ok {
		if retired.Clean && retired.Home == host && retired.Nonce == nonce {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusAccepted)
		}
		return
	}
	w.WriteHeader(http.StatusGone)
}

func checkHandoff(move handoff, action string) int {
	ctx, cancel := context.WithTimeout(context.Background(), probeLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", peerScheme+"://"+move.Host+"/api/home/"+action+"/"+move.Nonce, nil)
	if err != nil {
		return 0
	}
	res, err := moveClient.Do(req)
	if err != nil {
		return 0
	}
	res.Body.Close()
	return res.StatusCode
}

func (a *App) receiveHome(w http.ResponseWriter, r *http.Request) {
	self, from, ok := movePeer(r)
	nonce := r.Header.Get("X-Exo-Nonce")
	if !ok || from != r.Header.Get("X-Exo-From") || !validNonce(nonce) {
		http.Error(w, "same-account Tailscale identity required", http.StatusForbidden)
		return
	}
	if !a.move.mu.TryLock() {
		http.Error(w, "a move is already in progress", http.StatusConflict)
		return
	}
	defer a.move.mu.Unlock()
	_, pendingErr := os.Stat(pendingHomePath())
	a.mu.RLock()
	idle := a.role == roleIdle && a.homeAt == from
	a.mu.RUnlock()
	if !idle || hasState() || !errors.Is(pendingErr, os.ErrNotExist) {
		http.Error(w, "this exo is not an empty idle device linked to the sender", http.StatusConflict)
		return
	}
	move := handoff{Host: from, Nonce: nonce}
	if checkHandoff(move, "confirm") != http.StatusOK {
		http.Error(w, "the sender did not confirm the move", http.StatusForbidden)
		return
	}
	// Bound the upload even if the sending process drops out mid-transfer.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(moveLimit))
	if err := receiveBundle(r.Body, move, self.Host); err != nil {
		log.Printf("exo: receiving Home from %s: %v", from, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reply(w, nil, nil)
}

func receiveBundle(body io.Reader, move handoff, publicHost string) error {
	cfg, err := readConfig()
	if err != nil {
		return err
	}
	repos := defaultConfig().ScanDirs[0]
	if len(cfg.ScanDirs) > 0 {
		repos = cfg.ScanDirs[0]
	}
	// Keep restored branches together and leave existing checkouts alone.
	repos = filepath.Join(repos, "exo-home-"+move.Nonce)
	src, err := os.MkdirTemp(exoHome(), "receive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(src)
	if err := os.RemoveAll(incomingPath()); err != nil {
		return err
	}
	prepared, createdRepos := false, false
	defer func() {
		if !prepared {
			_ = os.RemoveAll(incomingPath())
			if createdRepos {
				_ = os.RemoveAll(repos)
			}
		}
	}()
	if err := untar(body, src); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(repos), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(repos, 0o700); err != nil {
		return err
	}
	createdRepos = true
	if err := restoreBundle(src, incomingPath(), repos, true); err != nil {
		return err
	}
	restored, err := readConfigAt(incomingPath())
	if err != nil {
		return err
	}
	restored.Listen, restored.PublicHost = cfg.Listen, publicHost
	restored.ScanDirs = append(slices.Clone(cfg.ScanDirs), repos)
	if err := jsonfile.Write(filepath.Join(incomingPath(), "config.json"), restored); err != nil {
		return err
	}
	if err := jsonfile.Write(pendingHomePath(), incomingHome{handoff: move}); err != nil {
		return err
	}
	prepared = true
	return nil
}

// resolveHandoff runs only on the idle receiver. Missing replies leave state
// staged across restarts. Only an explicit retirement proof permits promotion.
func (a *App) resolveHandoff() (bool, error) {
	if !a.move.mu.TryLock() {
		return false, nil
	}
	defer a.move.mu.Unlock()
	var incoming incomingHome
	if err := jsonfile.Read(pendingHomePath(), &incoming); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if incoming.Released {
		return activateHome()
	}
	switch checkHandoff(incoming.handoff, "outcome") {
	case http.StatusOK:
		incoming.Released = true
		if err := jsonfile.Write(pendingHomePath(), incoming); err != nil {
			return false, err
		}
		return activateHome()
	case http.StatusGone:
		cfg, err := readConfigAt(incomingPath())
		if err != nil {
			return false, err
		}
		if len(cfg.ScanDirs) > 0 && filepath.Base(cfg.ScanDirs[len(cfg.ScanDirs)-1]) == "exo-home-"+incoming.Nonce {
			if err := os.RemoveAll(cfg.ScanDirs[len(cfg.ScanDirs)-1]); err != nil {
				return false, err
			}
		}
		if err := os.Remove(pendingHomePath()); err != nil {
			return false, err
		}
		return false, os.RemoveAll(incomingPath())
	}
	return false, nil
}

// The pending marker keeps this device fenced until every rename is done.
// Each rename can be retried after a process restart.
func activateHome() (bool, error) {
	for _, name := range append([]string{"history", "chats"}, stateFiles...) {
		err := os.Rename(filepath.Join(incomingPath(), name), filepath.Join(exoHome(), name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	for _, name := range []string{"config.json", "projects.json", filepath.Join("history", "history.sqlite"), "token"} {
		if _, err := os.Stat(filepath.Join(exoHome(), name)); err != nil {
			return false, err
		}
	}
	for _, path := range []string{incomingPath(), retiredPath(), devicePath(), pendingHomePath()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

// cleanRetired runs before loading application state. The marker fences a
// retired Home even if a crash interrupts cleanup.
func cleanRetired() error {
	r, ok := readRetired()
	if !ok || r.Clean || r.Nonce == "" {
		return nil
	}
	for _, name := range append([]string{"history", "chats"}, stateFiles...) {
		if err := os.RemoveAll(filepath.Join(exoHome(), name)); err != nil {
			return err
		}
	}
	cfg := defaultConfig()
	cfg.Listen, cfg.PublicHost, cfg.ScanDirs = r.Listen, r.PublicHost, r.ScanDirs
	if err := jsonfile.Write(filepath.Join(exoHome(), "config.json"), cfg); err != nil {
		return err
	}
	r.Clean = true
	return jsonfile.Write(retiredPath(), r)
}

// tarDir writes a folder's files, with paths relative to it.
func tarDir(w io.Writer, dir string) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if err := tw.WriteHeader(&tar.Header{Name: filepath.ToSlash(rel), Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// untar unpacks files into dir, refusing paths that would leave it.
func untar(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		dest := filepath.Join(dir, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(dest, dir+string(filepath.Separator)) {
			return fmt.Errorf("bundle entry %q leaves the folder", h.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
}
