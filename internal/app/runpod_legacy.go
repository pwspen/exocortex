package app

// Only rentals made before SkyPilot use these RunPod REST and SSH paths.
// Keep their original alias, key and deadline until they are gone.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	runpodTimeout = 30 * time.Second
	sshPoll       = 5 * time.Second
)

var runpodAPI = "https://api.runpod.io"
var errRunPodMissing = errors.New("RunPod pod not found")

type rpPod struct {
	Status string  `json:"status"`
	Cost   float64 `json:"cost"`
	SSH    *struct {
		Direct *struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		} `json:"direct"`
	} `json:"ssh"`
}

func runpodDo(key, method, path string, out any) error {
	req, err := http.NewRequest(method, runpodAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: runpodTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("RunPod: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("RunPod: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return errRunPodMissing
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		return fmt.Errorf("RunPod: %s", tail(cmp.Or(e.Message, e.Error, strings.TrimSpace(string(data)), resp.Status), serviceTail))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// podSSH is where to reach a pod over SSH, or its status while it isn't up.
func (a *App) podSSH(id string) (map[string]any, error) {
	if p, ok := a.runpod.get(id); !ok || p.Sky {
		return nil, fmt.Errorf("exo hasn't rented a pod %q", id)
	}
	var pod rpPod
	if err := runpodDo(runpodKey(), "GET", "/v2/pods/"+url.PathEscape(id), &pod); err != nil {
		return nil, err
	}
	switch {
	case pod.Status == "RUNNING" && pod.SSH != nil && pod.SSH.Direct != nil:
		return map[string]any{"host": pod.SSH.Direct.Host, "port": pod.SSH.Direct.Port}, nil
	case pod.Status == "EXITED" || pod.Status == "ERROR" || pod.Status == "TERMINATED":
		return nil, fmt.Errorf("pod %s is %s", id, strings.ToLower(pod.Status))
	}
	return map[string]any{"status": cmp.Or(pod.Status, "STARTING")}, nil
}

func sshDir() string { return filepath.Join(exoHome(), "ssh") }

// Old aliases already point at pod-proxy. Retire their generated include
// once the last old rental is gone.
func retireLegacySSHConfig() error {
	err := os.Remove(filepath.Join(sshDir(), "config"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// podProxy is ssh's ProxyCommand for a pod. It asks the running exo where the
// pod is, waiting while it boots, then carries the connection.
func podProxy(id string) {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal("exo: ", err)
	}
	where := "http://" + cfg.Listen + "/api/runpod/pods/" + url.PathEscape(id) + "/ssh"
	deadline := time.Now().Add(time.Duration(cfg.RunPod.ReadyMinutes) * time.Minute)
	said := ""
	var ep struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	for {
		status := "not answering"
		req, _ := http.NewRequest("GET", where, nil)
		if tok, err := apiToken(); err == nil {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req); err == nil {
			err = json.NewDecoder(resp.Body).Decode(&ep)
			resp.Body.Close()
			if ep.Error != "" {
				log.Fatal("exo: ", ep.Error)
			}
			if err == nil && ep.Host != "" {
				break
			}
			status = strings.ToLower(cmp.Or(ep.Status, "starting"))
		}
		if status != said {
			fmt.Fprintf(os.Stderr, "exo: pod %s is %s, waiting\n", id, status)
			said = status
		}
		if time.Now().After(deadline) {
			log.Fatalf("exo: pod %s still isn't reachable", id)
		}
		time.Sleep(sshPoll)
	}
	conn, err := net.Dial("tcp", net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)))
	if err != nil {
		log.Fatal("exo: ", err)
	}
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(os.Stdout, conn)
}
