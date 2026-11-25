package app

// Reaching exo from a phone. The listener stays on loopback; a proxy on this
// machine, Tailscale Serve, terminates HTTPS on the tailnet hostname and
// forwards to it. That hostname is the one other Host the guard accepts, and
// the sign-in link for it is shown as a QR code, since a phone can't run
// `exo open`. See docs/guide.md, "From your phone".

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// hostnameRe is a DNS name, lowercase, with an optional port.
var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?$`)

// checkPublicHost accepts a hostname like mac.tail1234.ts.net, with a port if
// the proxy serves on one other than 443. Empty turns remote access off.
func checkPublicHost(s string) error {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return nil
	}
	if strings.Contains(s, "://") || strings.ContainsAny(s, "/?#@ ") {
		return errors.New("needs a hostname alone, without https:// or a path")
	}
	if !hostnameRe.MatchString(s) {
		return errors.New("isn't a hostname")
	}
	name, _, err := net.SplitHostPort(s)
	if err != nil {
		name = s
	}
	if name == "localhost" || strings.HasSuffix(name, ".localhost") || containerHosts[name] {
		return errors.New("is this machine's own name; use the name the phone reaches")
	}
	if ip := net.ParseIP(name); ip != nil && ip.IsLoopback() {
		return errors.New("is a loopback address, which a phone can't reach")
	}
	return nil
}

func (a *App) publicHost() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.PublicHost
}

// SetPublicHost saves the hostname and applies it to the running guard.
func (a *App) SetPublicHost(host string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if err := checkPublicHost(host); err != nil {
		return fmt.Errorf("public host %w", err)
	}
	if err := updateConfig(func(c *Config) { c.PublicHost = host }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.PublicHost = host
	a.mu.Unlock()
	return nil
}

// remoteHost reports whether a request's Host is the configured public one.
// A configured name without a port matches any port, since the proxy may
// forward the browser's :443 or none.
func (a *App) remoteHost(reqHost string) bool {
	want := a.publicHost()
	if want == "" {
		return false
	}
	got := strings.ToLower(reqHost)
	if got == want {
		return true
	}
	if _, _, err := net.SplitHostPort(want); err == nil {
		return false
	}
	name, _, err := net.SplitHostPort(got)
	return err == nil && name == want
}

// forwardedHTTPS reports whether the browser reached exo over HTTPS, through
// a proxy that says so or directly.
func forwardedHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func remoteLink(host, tok string) string { return "https://" + host + "/?token=" + tok }

// remoteView is what the settings page shows: the hostname, never the link,
// which holds the token. The voice token is shown: it is scoped to the voice
// routes and a shortcut needs it pasted in. See voice.go.
func (a *App) remoteView() map[string]any {
	return map[string]any{"host": a.publicHost(), "voice_token": a.voiceToken()}
}

// voiceQR draws the voice token as a PNG, for a phone's camera to copy.
func (a *App) voiceQR(w http.ResponseWriter, _ *http.Request) {
	tok := a.voiceToken()
	if tok == "" {
		http.Error(w, "exo has no token yet", http.StatusInternalServerError)
		return
	}
	png, err := qrcode.Encode(tok, qrcode.Medium, 320)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// signInQR draws the phone's sign-in link as a PNG. It is behind the API's
// sign-in like any other route, so only a signed-in browser gets it.
func (a *App) signInQR(w http.ResponseWriter, _ *http.Request) {
	host := a.publicHost()
	if host == "" {
		http.Error(w, "Set a public host under Settings, Rules, Remote access first.", http.StatusNotFound)
		return
	}
	tok, err := apiToken()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	png, err := qrcode.Encode(remoteLink(host, tok), qrcode.Medium, 320)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// openRemote prints the phone's sign-in link and a QR code of it for the
// terminal, since the phone's camera is the way to get it there.
func (a *App) openRemote(host string) error {
	if host == "" {
		return errors.New("set a public host under Settings, Rules, Remote access first, or public_host in config.json")
	}
	tok, err := apiToken()
	if err != nil {
		return err
	}
	link := remoteLink(host, tok)
	q, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		return err
	}
	fmt.Println(link)
	fmt.Println("Scan this with the phone, on the same tailnet:")
	fmt.Print(q.ToSmallString(false))
	fmt.Println("Voice token for a Siri Shortcut (see Settings, Rules, Remote access):")
	fmt.Println(a.voiceToken())
	return nil
}
