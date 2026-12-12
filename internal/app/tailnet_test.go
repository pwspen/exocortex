package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"exocortex/internal/jsonfile"
)

// fakeTailnet puts a tailscale on PATH whose status lists these peers, and
// points probes at plain HTTP so httptest servers can stand in for them.
func fakeTailnet(t *testing.T, peers ...string) {
	t.Helper()
	bin := t.TempDir()
	var list []string
	for i, host := range peers {
		list = append(list, `"k`+string(rune('a'+i))+`":{"HostName":"peer","DNSName":"`+host+`.","OS":"linux","Online":true}`)
	}
	status := `{"Self":{"HostName":"mac","DNSName":"mac.ts.net.","OS":"macOS"},"Peer":{` + strings.Join(list, ",") + `}}`
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"status --json\") echo '" + status + "' ;;\n\"serve status\") echo 'No serve config' ;;\n*) exit 0 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := peerScheme
	peerScheme = "http"
	t.Cleanup(func() { peerScheme = old })
}

// peerServer is an exo on the tailnet answering /api/home with that role.
func peerServer(t *testing.T, role string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/home" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(homeAnswer{Role: role, Name: "peer", ID: "x"})
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestDecideRoleFollowsTheOneHomeRule(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	idle := peerServer(t, roleIdle)
	fakeTailnet(t, idle, "127.0.0.1:1")
	if role, _ := decideRole(); role != roleHome {
		t.Fatal("idle peers and an unreachable one leave this exo Home, got", role)
	}
	home := peerServer(t, roleHome)
	fakeTailnet(t, idle, home)
	if role, at := decideRole(); role != roleIdle || at != home {
		t.Fatalf("a Home on the tailnet makes this exo idle: %s at %s", role, at)
	}
	fakeTailnet(t, idle)
	if err := jsonfile.Write(retiredPath(), retired{Home: "desk.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if role, at := decideRole(); role != roleIdle || at != "desk.ts.net" {
		t.Fatalf("a retired Home stays idle even alone: %s at %s", role, at)
	}
}

func TestIdleServerSendsBrowsersHome(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", PublicHost: "mac.ts.net"}, role: roleIdle, homeAt: "desk.ts.net"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) { reply(w, a.homeAnswerFor(r), nil) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+a.homeAt+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	})
	h := a.guardIdle(mux)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost:7777/?x=1", nil))
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "https://desk.ts.net/?x=1" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Location"))
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://mac.ts.net/api/home", nil))
	var ans homeAnswer
	if err := json.NewDecoder(w.Body).Decode(&ans); err != nil || ans.Role != roleIdle || ans.Home != "desk.ts.net" {
		t.Fatalf("%d %+v %v", w.Code, ans, err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://evil.example/api/home", nil))
	if w.Code != http.StatusForbidden {
		t.Fatal("other hosts are refused, got", w.Code)
	}
}

func TestHomeAnswersPeersWithoutSignIn(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Listen: "127.0.0.1:7777", PublicHost: "mac.ts.net"}, role: roleHome, hub: &Hub{}}
	h := a.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reply(w, a.homeAnswerFor(r), nil) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://mac.ts.net/api/home", nil))
	var ans homeAnswer
	if w.Code != http.StatusOK || json.NewDecoder(w.Body).Decode(&ans) != nil || ans.Role != roleHome || ans.ID == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if homeID() != ans.ID {
		t.Fatal("the id isn't kept")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://mac.ts.net/api/state", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal("the rest still needs a sign-in, got", w.Code)
	}
}

func TestServeFailureNamesTheOperatorFix(t *testing.T) {
	err := serveFailure("7777", []byte("Access denied: serve config denied\n"), "synapso")
	if !strings.Contains(err.Error(), "sudo tailscale set --operator=synapso") {
		t.Fatal("a denied Serve change names the operator command, got", err)
	}
	err = serveFailure("7777", []byte("HTTPS is not enabled: https://login.tailscale.com/f/https"), "synapso")
	if strings.Contains(err.Error(), "--operator") || !strings.Contains(err.Error(), "HTTPS is not enabled") {
		t.Fatal("other failures pass tailscale's message through, got", err)
	}
}

func TestServeWarningStaysOnThisMachine(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Listen: "127.0.0.1:7777"}, role: roleIdle, homeAt: "desk.ts.net", serveWarn: "denied"}
	local := httptest.NewRequest("GET", "http://127.0.0.1:7777/api/home", nil)
	local.RemoteAddr = "127.0.0.1:5000"
	if ans := a.homeAnswerFor(local); ans.ServeWarn != "denied" {
		t.Fatal("a loopback caller such as the installer learns the warning, got", ans)
	}
	viaServe := httptest.NewRequest("GET", "https://mac.ts.net/api/home", nil)
	viaServe.RemoteAddr = "127.0.0.1:5001"
	viaServe.Header.Set("X-Forwarded-Proto", "https")
	if ans := a.homeAnswerFor(viaServe); ans.ServeWarn != "" {
		t.Fatal("peers through Serve don't, got", ans)
	}
}

func TestMoveNoteSaysWhyAPeerCantBecomeHome(t *testing.T) {
	self := tailPeer{Host: "mac.ts.net", User: 7}
	idle := func(ans homeAnswer, user uint64) PeerView {
		return PeerView{tailPeer: tailPeer{Host: "box.ts.net", User: user}, Role: roleIdle, answer: ans}
	}
	ready := homeAnswer{Role: roleIdle, Home: "mac.ts.net", Receives: true}
	cases := []struct {
		name, want string
		host       string
		p          PeerView
	}{
		{"ready", "", "mac.ts.net", idle(ready, 7)},
		{"home peer", "", "mac.ts.net", PeerView{Role: roleHome}},
		{"other account", "a shared or tagged device can't receive a move", "mac.ts.net", idle(ready, 8)},
		{"public host", "Home's public host must be its tailnet name to move", "other.example", idle(ready, 7)},
		{"unlinked", "hasn't found a Home yet", "mac.ts.net", idle(homeAnswer{Role: roleIdle}, 7)},
		{"other home", "linked to desk.ts.net, not this Home", "mac.ts.net", idle(homeAnswer{Role: roleIdle, Home: "desk.ts.net"}, 7)},
		{"blocked", "holds state", "mac.ts.net", idle(homeAnswer{Role: roleIdle, Home: "mac.ts.net", Blocked: "holds state"}, 7)},
	}
	for _, c := range cases {
		if got := moveNote(self, c.host, c.p); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestIdleAnswerSaysWhatBlocksAMove(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{cfg: Config{Listen: "127.0.0.1:7777"}, role: roleIdle, homeAt: "desk.ts.net"}
	r := httptest.NewRequest("GET", "https://box.ts.net/api/home", nil)
	if ans := a.homeAnswerFor(r); !ans.Receives || ans.Blocked != "" {
		t.Fatal("an empty linked idle exo receives, got", ans)
	}
	if err := os.WriteFile(filepath.Join(exoHome(), "projects.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ans := a.homeAnswerFor(r); ans.Receives || !strings.Contains(ans.Blocked, "earlier run") {
		t.Fatal("leftover state blocks and says so, got", ans)
	}
	if err := os.WriteFile(pendingHomePath(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ans := a.homeAnswerFor(r); ans.Receives || !strings.Contains(ans.Blocked, "under way") {
		t.Fatal("a pending move blocks first, got", ans)
	}
}

func TestClearFirstRunKeepsAnythingAPersonMade(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	home := exoHome()
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if cleared, err := clearFirstRun(); err != nil || cleared {
		t.Fatal("an empty home has nothing to clear", cleared, err)
	}
	write("projects.json", "[]")
	write("history/history.sqlite", "")
	write("quota.json", "{}")
	write("token", "t")
	if cleared, err := clearFirstRun(); err != nil || !cleared || hasState() {
		t.Fatalf("an unused first run is cleared: %v %v state=%v", cleared, err, hasState())
	}
	if _, err := os.Stat(filepath.Join(home, "token")); err != nil {
		t.Fatal("the token stays")
	}
	for _, keep := range []string{"secrets.json", "chats/c1/chat.json"} {
		write("history/history.sqlite", "")
		write(keep, "{}")
		if cleared, _ := clearFirstRun(); cleared || !hasState() {
			t.Fatalf("%s keeps the state", keep)
		}
		if err := os.RemoveAll(filepath.Join(home, strings.SplitN(keep, "/", 2)[0])); err != nil {
			t.Fatal(err)
		}
	}
	write("history/history.sqlite", "")
	write("projects.json", `[{"name":"x","repo":"/r"}]`)
	if cleared, _ := clearFirstRun(); cleared || !hasState() {
		t.Fatal("a project keeps the state")
	}
}
