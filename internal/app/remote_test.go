package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckPublicHost(t *testing.T) {
	for _, ok := range []string{"", "mac.tail1234.ts.net", "Mac.Tail1234.TS.net", "mac.ts.net:8443", "100.64.0.1"} {
		if err := checkPublicHost(ok); err != nil {
			t.Errorf("%q is a public host: %v", ok, err)
		}
	}
	for _, bad := range []string{"https://mac.ts.net", "mac.ts.net/", "mac ts", "localhost", "exo.localhost", "127.0.0.1", "host.containers.internal", "-mac.ts.net"} {
		if err := checkPublicHost(bad); err == nil {
			t.Errorf("%q is refused", bad)
		}
	}
}

func TestRemoteHostMatchesPorts(t *testing.T) {
	a := &App{}
	if a.remoteHost("mac.ts.net") {
		t.Fatal("nothing is remote until a host is set")
	}
	a.cfg.PublicHost = "mac.ts.net"
	for _, host := range []string{"mac.ts.net", "Mac.ts.net", "mac.ts.net:443"} {
		if !a.remoteHost(host) {
			t.Errorf("%q is the public host", host)
		}
	}
	if a.remoteHost("evil.ts.net") || a.remoteHost("mac.ts.net.evil") {
		t.Fatal("other names are not")
	}
	a.cfg.PublicHost = "mac.ts.net:8443"
	if !a.remoteHost("mac.ts.net:8443") || a.remoteHost("mac.ts.net") || a.remoteHost("mac.ts.net:443") {
		t.Fatal("a configured port is exact")
	}
}

func TestGuardLetsThePublicHostIn(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	tok, err := apiToken()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.cfg.PublicHost = "mac.ts.net"
	serve := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, r)
		return w
	}
	r := httptest.NewRequest("GET", "https://mac.ts.net/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Origin", "https://mac.ts.net")
	if w := serve(r); w.Code != http.StatusOK {
		t.Fatalf("the public host with its https origin gets in, got %d %s", w.Code, w.Body)
	}
	r = httptest.NewRequest("GET", "https://mac.ts.net/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Origin", "https://other.ts.net")
	if w := serve(r); w.Code != http.StatusForbidden {
		t.Fatalf("another origin on the public host is refused, got %d", w.Code)
	}
	if w := serve(httptest.NewRequest("GET", "https://mac.ts.net/api/state", nil)); w.Code != http.StatusUnauthorized {
		t.Fatalf("the public host still needs the token, got %d", w.Code)
	}
	r = httptest.NewRequest("GET", "https://other.ts.net/api/state", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	if w := serve(r); w.Code != http.StatusForbidden {
		t.Fatalf("any other host is refused even with the token, got %d", w.Code)
	}
	r = httptest.NewRequest("GET", "http://mac.ts.net/?token="+tok, nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	w := serve(r)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Fatalf("signing in through the HTTPS proxy sets a Secure cookie: %d %v", w.Code, w.Header())
	}
	w = serve(httptest.NewRequest("GET", "http://127.0.0.1:7777/?token="+tok, nil))
	if strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Fatalf("a plain loopback sign-in can't set a Secure cookie, which the browser would drop: %v", w.Header())
	}
}

func TestSignInQR(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	tok, err := apiToken()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{hub: &Hub{}}
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		a.routes().ServeHTTP(w, r)
		return w
	}
	if w := get("/api/remote/signin.png"); w.Code != http.StatusNotFound {
		t.Fatalf("no QR without a public host, got %d", w.Code)
	}
	if w := get("/api/remote"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"host":""`) {
		t.Fatalf("the view reports no host: %d %s", w.Code, w.Body)
	}
	if err := a.SetPublicHost(" Mac.ts.net "); err != nil {
		t.Fatal(err)
	}
	if c, err := readConfig(); err != nil || c.PublicHost != "mac.ts.net" {
		t.Fatalf("the host is saved lowercase and trimmed: %q %v", c.PublicHost, err)
	}
	if err := a.SetPublicHost("https://mac.ts.net"); err == nil {
		t.Fatal("a URL is refused")
	}
	w := get("/api/remote/signin.png")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Fatalf("the QR is a PNG: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if strings.Contains(w.Body.String(), tok) {
		t.Fatal("the token only appears encoded")
	}
	if w := get("/api/remote"); !strings.Contains(w.Body.String(), `"host":"mac.ts.net"`) || strings.Contains(w.Body.String(), tok) {
		t.Fatalf("the view names the host, not the token: %s", w.Body)
	}
}
