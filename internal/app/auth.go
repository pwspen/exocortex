package app

// Who may use exo's HTTP surface. Loopback alone isn't a boundary: an agent in
// a container reaches it through the container host's gateway, and any
// process here can forge a Host header. So the API needs the token in
// ~/.exo/token, which a browser holds as a cookie after signing in once, and
// /mcp needs a token per chat, which also tells exo which chat is calling.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const tokenCookie = "exo_token"

func tokenPath() string { return filepath.Join(exoHome(), "token") }

var tokenOnce = struct {
	sync.Mutex
	home, value string
}{}

// apiToken is made on first use and kept, so a browser signs in once.
func apiToken() (string, error) {
	tokenOnce.Lock()
	defer tokenOnce.Unlock()
	if tokenOnce.home == exoHome() && tokenOnce.value != "" {
		return tokenOnce.value, nil
	}
	b, err := os.ReadFile(tokenPath())
	tok := strings.TrimSpace(string(b))
	if errors.Is(err, os.ErrNotExist) || (err == nil && tok == "") {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw)
		tok = hex.EncodeToString(raw)
		if err := os.MkdirAll(exoHome(), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(tokenPath(), []byte(tok+"\n"), 0o600); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	tokenOnce.home, tokenOnce.value = exoHome(), tok
	return tok, nil
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func bearerToken(r *http.Request) string {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return tok
}

// noAuth is for a preview of exo, which serves with a throwaway EXO_HOME
// and no projects, so a screenshot shows the app rather than its sign-in.
func noAuth() bool { return os.Getenv("EXO_NO_AUTH") == "1" }

// signedIn accepts the browser cookie or an API bearer token.
func signedIn(r *http.Request) bool {
	if noAuth() {
		return true
	}
	tok, err := apiToken()
	if err != nil {
		return false
	}
	if c, err := r.Cookie(tokenCookie); err == nil && sameToken(c.Value, tok) {
		return true
	}
	return sameToken(bearerToken(r), tok)
}

// setTokenCookie marks the cookie Secure when the browser came over HTTPS, as
// a phone through Tailscale Serve does, so it never travels in the clear.
func setTokenCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{Name: tokenCookie, Value: tok, Path: "/", MaxAge: 10 * 365 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: forwardedHTTPS(r)})
}

// signIn takes the token from the link `exo open` prints, sets the cookie and
// drops the token from the address bar. It reports whether it answered.
func signIn(w http.ResponseWriter, r *http.Request) bool {
	given := r.URL.Query().Get("token")
	if given == "" || r.Method != http.MethodGet {
		return false
	}
	tok, err := apiToken()
	if err != nil || !sameToken(given, tok) {
		http.Error(w, "That sign-in link is out of date. Run exo open for a new one.", http.StatusForbidden)
		return true
	}
	setTokenCookie(w, r, tok)
	q := r.URL.Query()
	q.Del("token")
	u := *r.URL
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
	return true
}

// openCommand prints the sign-in link and opens it in the default browser.
func openCommand(listen string) error {
	link := "http://" + listen + "/"
	if !linkedDevice() {
		tok, err := apiToken()
		if err != nil {
			return err
		}
		link += "?token=" + tok
	}
	fmt.Println(link)
	opener := map[string][]string{"darwin": {"open"}, "windows": {"rundll32", "url.dll,FileProtocolHandler"}}[runtime.GOOS]
	if opener == nil {
		opener = []string{"xdg-open"}
	}
	if err := exec.Command(opener[0], append(opener[1:], link)...).Start(); err != nil {
		fmt.Println("Open that link in your browser to sign in.")
	}
	return nil
}

// mcpToken names a chat and proves exo issued it. It is derived from the API
// token, so it survives a restart without being stored anywhere an agent could
// read the others.
func mcpToken(chat string) string {
	tok, err := apiToken()
	if err != nil {
		return ""
	}
	m := hmac.New(sha256.New, []byte(tok))
	m.Write([]byte("mcp:" + chat))
	return chat + "." + hex.EncodeToString(m.Sum(nil))
}

// mcpChat checks a request's MCP token and returns the chat it was issued to.
func mcpChat(r *http.Request) (string, bool) {
	tok := bearerToken(r)
	chat, _, ok := strings.Cut(tok, ".")
	if !ok {
		return "", false
	}
	want := mcpToken(chat)
	return chat, want != "" && hmac.Equal([]byte(tok), []byte(want))
}
