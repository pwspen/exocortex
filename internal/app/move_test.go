package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestHomeTransferWaitsForRetirement(t *testing.T) {
	for _, outcome := range []int{http.StatusOK, http.StatusGone} {
		t.Run(http.StatusText(outcome), func(t *testing.T) {
			source, _ := bundleFixture(t)
			dir, err := source.backup(t.TempDir())
			source.closeHistory()
			if err != nil {
				t.Fatal(err)
			}
			var archive bytes.Buffer
			if err := tarDir(&archive, dir); err != nil {
				t.Fatal(err)
			}
			var status atomic.Int32
			status.Store(http.StatusServiceUnavailable)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/api/home/outcome/") {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(int(status.Load()))
			}))
			defer srv.Close()

			home := t.TempDir()
			t.Setenv("EXO_HOME", home)
			fakeTailnet(t)
			scan := t.TempDir()
			cfg := defaultConfig()
			cfg.ScanDirs = []string{scan}
			cfg.Listen = "127.0.0.1:9123"
			if err := jsonfile.Write(filepath.Join(home, "config.json"), cfg); err != nil {
				t.Fatal(err)
			}
			move := handoff{Host: strings.TrimPrefix(srv.URL, "http://"), Nonce: newChatRef()}
			a := &App{}
			if err := receiveBundle(&archive, move, "desk.ts.net"); err != nil {
				t.Fatal(err)
			}
			if hasState() {
				t.Fatal("received state is live before retirement")
			}
			if role, _ := decideRole(); role != roleIdle {
				t.Fatalf("pending receiver started as %s", role)
			}
			if promoted, err := a.resolveHandoff(); promoted || err != nil {
				t.Fatalf("unreachable sender promoted: %t, %v", promoted, err)
			}
			status.Store(int32(outcome))
			if promoted, err := a.resolveHandoff(); promoted != (outcome == http.StatusOK) || err != nil {
				t.Fatalf("outcome %d: promoted %t, %v", outcome, promoted, err)
			}
			if _, err := os.Stat(pendingHomePath()); !os.IsNotExist(err) {
				t.Fatalf("pending marker still present: %v", err)
			}
			repo := filepath.Join(scan, "exo-home-"+move.Nonce, "proj")
			if outcome == http.StatusGone {
				if hasState() {
					t.Fatal("aborted transfer left live state")
				}
				if _, err := os.Stat(repo); !os.IsNotExist(err) {
					t.Fatalf("aborted transfer left a checkout: %v", err)
				}
				return
			}
			if !branchExists(repo, "exo/chat/c1") {
				t.Fatal("chat branch was not restored")
			}
			got, err := readConfig()
			if err != nil || got.Listen != cfg.Listen || got.PublicHost != "desk.ts.net" {
				t.Fatalf("receiver address: %s %s %v", got.Listen, got.PublicHost, err)
			}
			if got := restoredWorktree(t); got != filepath.Join(repo, ".exo", "wt", "c1") {
				t.Fatalf("restored worktree: %s", got)
			}
		})
	}
}

func TestRestoreRefusesLiveHome(t *testing.T) {
	source, _ := bundleFixture(t)
	defer source.closeHistory()
	active := peerServer(t, roleHome)
	fakeTailnet(t, active)
	dir, err := source.backup(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", t.TempDir())
	if err := restore(dir, t.TempDir()); err == nil || !strings.Contains(err.Error(), "Home is still running") {
		t.Fatalf("restore with live Home: %v", err)
	}
	if hasState() {
		t.Fatal("restore wrote live state before checking Home")
	}
}

func TestMovePeerRequiresWhoisAccount(t *testing.T) {
	fakeTailnet(t)
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	script := `#!/bin/sh
case "$1" in
status) echo '{"Self":{"DNSName":"desk.ts.net.","UserID":7}}' ;;
whois)
  case "$3" in
  100.64.0.1) echo '{"Node":{"Name":"laptop.ts.net."},"UserProfile":{"ID":7,"LoginName":"me@example.com"}}' ;;
  100.64.0.2) echo '{"Node":{"Name":"other.ts.net."},"UserProfile":{"ID":8,"LoginName":"other@example.com"}}' ;;
  esac ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "http://desk.ts.net/api/home/receive", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "100.64.0.1")
	req.Header.Set("Tailscale-User-Login", "me@example.com")
	if _, host, ok := movePeer(req); !ok || host != "laptop.ts.net" {
		t.Fatalf("same-account peer rejected: %s %t", host, ok)
	}
	req.Header.Set("X-Forwarded-For", "100.64.0.2")
	req.Header.Set("Tailscale-User-Login", "other@example.com")
	if _, _, ok := movePeer(req); ok {
		t.Fatal("accepted another Tailscale account")
	}
	req.Header.Set("X-Forwarded-For", "100.64.0.1")
	req.Header.Set("Tailscale-User-Login", "me@example.com")
	req.RemoteAddr = "100.64.0.1:1234"
	if _, _, ok := movePeer(req); ok {
		t.Fatal("accepted forwarding headers from a non-loopback sender")
	}
}
