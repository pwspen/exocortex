package app

// `exo restart` presses the project page's restart buttons from a terminal. It
// asks the running exo, so the build, its lock and the log stay in one place,
// and then waits to say how a backend restart went.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const restartCLIPoll = time.Second

func (a *App) restartCommand(args []string) error {
	kind := "backend"
	if len(args) > 0 {
		kind = args[0]
	}
	if kind != "backend" && kind != "frontend" || len(args) > 1 {
		return errors.New("usage: exo restart [backend|frontend]")
	}
	slug := ""
	for _, p := range a.projects {
		if isExoRepo(p) {
			slug = p.Slug
			break
		}
	}
	if slug == "" {
		return errors.New("exo's own repo isn't a project; exo add it first")
	}
	api := restartAPI{base: "http://" + a.cfg.Listen, client: &http.Client{Timeout: statusTimeout}}
	if b, err := os.ReadFile(tokenPath()); err == nil {
		api.token = strings.TrimSpace(string(b))
	}
	before, err := api.state()
	if err != nil {
		return fmt.Errorf("exo isn't answering at %s: %w", a.cfg.Listen, err)
	}
	if err := api.post("/api/projects/" + slug + "/restart/" + kind); err != nil {
		return err
	}
	if kind == "frontend" {
		fmt.Println("exo: frontend rebuilt; open pages reload")
		return nil
	}
	fmt.Println("exo: rebuilding and restarting the backend")
	// The script builds first, so the old process answers until launchd stops it.
	for deadline := time.Now().Add(restartRecent); time.Now().Before(deadline); time.Sleep(restartCLIPoll) {
		st, err := api.state()
		if err != nil {
			continue
		}
		switch r := st.Restart; {
		case r.Failed:
			return fmt.Errorf("restart failed:\n%s", indent(r.Log))
		case st.Boot != before.Boot:
			fmt.Println("exo: restarted")
			return nil
		}
	}
	return fmt.Errorf("exo didn't come back within %s; see %s", restartRecent, restartLog())
}

// restartAPI calls the running exo the way a signed-in page does.
type restartAPI struct {
	base, token string
	client      *http.Client
}

type restartSnapshot struct {
	Boot    int64         `json:"boot"`
	Restart RestartStatus `json:"restart"`
}

func (c restartAPI) do(method, path string, v any) error {
	req, _ := http.NewRequest(method, c.base+path, nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if v == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func (c restartAPI) post(path string) error { return c.do("POST", path, nil) }

func (c restartAPI) state() (restartSnapshot, error) {
	var st restartSnapshot
	return st, c.do("GET", "/api/state", &st)
}
