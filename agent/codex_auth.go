package agent

// A contained Codex chat signs in with an access token from the person's own
// Codex login on this machine, so the refresh token never enters a container.
// When the token runs out, the app-server asks exo for a new one, and exo
// refreshes the login here. The login type that takes a token,
// chatgptAuthTokens, is marked unstable and for OpenAI's internal use in CLI
// 0.167's schema, so a later CLI may change or drop it.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// codexTokens is what a contained app-server gets, in the shape both
// account/login/start and the refresh response take.
type codexTokens struct {
	Access  string  `json:"accessToken"`
	Account string  `json:"chatgptAccountId"`
	Plan    *string `json:"chatgptPlanType"`
}

// codexAuthMu serializes refreshes of the person's login, which rotate its
// refresh token.
var codexAuthMu sync.Mutex

func codexHostHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// readCodexTokens reads the login file. A login kept in the OS keyring, or an
// API key, can't be passed on.
func readCodexTokens() (codexTokens, error) {
	b, err := os.ReadFile(filepath.Join(codexHostHome(), "auth.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return codexTokens{}, errors.New("container Codex chats use your ChatGPT login on this machine: run codex login with file credential storage, then retry")
	}
	if err != nil {
		return codexTokens{}, err
	}
	var f struct {
		Tokens *struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return codexTokens{}, fmt.Errorf("reading your Codex login: %w", err)
	}
	if f.Tokens == nil || f.Tokens.Access == "" || f.Tokens.Account == "" {
		return codexTokens{}, errors.New("container Codex chats need a ChatGPT login on this machine; an API key login can't be passed into a container")
	}
	return codexTokens{Access: f.Tokens.Access, Account: f.Tokens.Account}, nil
}

// tokenExpiry is a JWT's exp claim, or zero when it can't be read.
func tokenExpiry(jwt string) time.Time {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

// hostTokens returns a current access token. It refreshes the login first when
// the token is the stale one a chat already has, or expires within minutes.
func (cx *Codex) hostTokens(stale string) (codexTokens, error) {
	codexAuthMu.Lock()
	defer codexAuthMu.Unlock()
	t, err := readCodexTokens()
	if err != nil {
		return t, err
	}
	if t.Access != stale && time.Until(tokenExpiry(t.Access)) > 5*time.Minute {
		return t, nil
	}
	if err := cx.refreshHostLogin(); err != nil {
		return t, fmt.Errorf("refreshing your Codex login: %w", err)
	}
	return readCodexTokens()
}

// refreshHostLogin has Codex refresh the login here, with a short-lived
// app-server of the person's own.
func (cx *Codex) refreshHostLogin() error {
	p, err := cx.launch(Chat{Dir: os.TempDir()})
	if err != nil {
		return err
	}
	defer p.close()
	return p.call("account/read", map[string]any{"refreshToken": true}, nil)
}

// signIn gives a contained app-server an access token, before anything that
// needs an account.
func (p *codexProc) signIn() error {
	t, err := p.owner.hostTokens("")
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.access = t.Access
	p.mu.Unlock()
	return p.call("account/login/start", map[string]any{"type": "chatgptAuthTokens", "accessToken": t.Access, "chatgptAccountId": t.Account, "chatgptPlanType": t.Plan}, nil)
}

// refreshAuth answers a contained app-server's request for a new token.
func (p *codexProc) refreshAuth(id json.RawMessage) {
	p.mu.Lock()
	stale := p.access
	p.mu.Unlock()
	t, err := p.owner.hostTokens(stale)
	if err != nil {
		_ = p.write(map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
		return
	}
	p.mu.Lock()
	p.access = t.Access
	p.mu.Unlock()
	_ = p.write(map[string]any{"id": id, "result": t})
}

// codexRollout is a thread's native rollout file in a chat's own Codex home.
func codexRollout(home, thread string) ([]byte, error) {
	var found string
	_ = filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), "-"+thread+".jsonl") {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if found == "" {
		return nil, fmt.Errorf("no Codex rollout for thread %s", thread)
	}
	return os.ReadFile(found)
}
