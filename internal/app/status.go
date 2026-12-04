package app

// `exo status` reports whether the running exo is healthy, for when the page
// stops working. It loads only the config, so it still runs when the app's own
// state is what broke, and it never writes anything.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	statusTimeout = 5 * time.Second
	statusLogTail = 20
)

func statusCommand() error {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Printf("config     %v (using defaults)\n", err)
		cfg = defaultConfig()
	}
	healthy := true
	fail := func(format string, args ...any) {
		healthy = false
		fmt.Printf(format+"\n", args...)
	}

	fmt.Printf("home       %s\n", exoHome())
	fmt.Printf("listen     %s\n", cfg.Listen)

	pid := 0
	switch runtime.GOOS {
	case "darwin":
		pid = statusService(fail)
	case "linux":
		pid = statusSystemd(fail)
	}
	statusBinary(pid)
	statusPort(cfg.Listen, fail)
	statusHTTP(cfg.Listen, fail)
	statusLogs()

	if !healthy {
		os.Exit(1)
	}
	return nil
}

// statusService prints the launchd job and returns its pid, or 0.
func statusService(fail func(string, ...any)) int {
	label := os.Getenv("EXO_SERVICE_LABEL")
	if label == "" {
		label = "dev.exo.serve"
	}
	out, err := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).CombinedOutput()
	if err != nil {
		fmt.Printf("service    %s not loaded (fine if you run exo serve by hand)\n", label)
		return 0
	}
	field := func(name string) string {
		m := regexp.MustCompile(`(?m)^\t` + regexp.QuoteMeta(name) + ` = (.*)$`).FindSubmatch(out)
		if m == nil {
			return ""
		}
		return string(m[1])
	}
	state, pidStr, exit, runs := field("state"), field("pid"), field("last exit code"), field("runs")
	line := fmt.Sprintf("service    %s %s", label, state)
	if pidStr != "" {
		line += " pid " + pidStr
	}
	if runs != "" {
		line += ", started " + runs + " times"
	}
	if exit != "" {
		line += ", last exit: " + exit
	}
	if state != "running" {
		fail("%s", line)
	} else {
		fmt.Println(line)
	}
	pid, _ := strconv.Atoi(pidStr)
	return pid
}

// statusSystemd prints the systemd user unit and returns its main pid, or 0.
func statusSystemd(fail func(string, ...any)) int {
	label := os.Getenv("EXO_SERVICE_LABEL")
	if label == "" {
		label = "dev.exo.serve"
	}
	out, err := exec.Command("systemctl", "--user", "show", label+".service",
		"-p", "LoadState,ActiveState,SubState,MainPID,NRestarts,ExecMainStatus").Output()
	props := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			props[k] = v
		}
	}
	if err != nil || props["LoadState"] != "loaded" {
		fmt.Printf("service    %s not installed (fine if you run exo serve by hand)\n", label)
		return 0
	}
	line := fmt.Sprintf("service    %s %s", label, props["ActiveState"])
	if pidStr := props["MainPID"]; pidStr != "" && pidStr != "0" {
		line += " pid " + pidStr
	}
	if n := props["NRestarts"]; n != "" && n != "0" {
		line += ", restarted " + n + " times"
	}
	if exit := props["ExecMainStatus"]; exit != "" && exit != "0" {
		line += ", last exit: " + exit
	}
	if props["ActiveState"] != "active" {
		fail("%s", line)
	} else {
		fmt.Println(line)
	}
	pid, _ := strconv.Atoi(props["MainPID"])
	return pid
}

func statusBinary(pid int) {
	if pid > 0 {
		if out, err := exec.Command("ps", "-o", "lstart=,etime=,rss=,%cpu=,command=", "-p", strconv.Itoa(pid)).Output(); err == nil {
			fmt.Printf("process    %s\n", strings.Join(strings.Fields(string(out)), " "))
		}
	}
	home, _ := os.UserHomeDir()
	for _, name := range []string{"exo", "exo.prev"} {
		p := filepath.Join(home, ".local", "bin", name)
		if fi, err := os.Stat(p); err == nil {
			fmt.Printf("binary     %s built %s (%s ago)\n", p, fi.ModTime().Format(time.DateTime), ago(fi.ModTime()))
		}
	}
}

// statusPort names whatever holds exo's port, which may not be exo.
func statusPort(listen string, fail func(string, ...any)) {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		fail("port       %v", err)
		return
	}
	out, _ := exec.Command("lsof", "-nP", "-iTCP:"+port, "-sTCP:LISTEN", "-Fpc").Output()
	var holders []string
	pid := ""
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "p"):
			pid = l[1:]
		case strings.HasPrefix(l, "c"):
			holders = append(holders, l[1:]+" (pid "+pid+")")
		}
	}
	if len(holders) == 0 {
		fail("port       nothing is listening on %s", port)
		return
	}
	fmt.Printf("port       %s held by %s\n", port, strings.Join(holders, ", "))
}

// statusHTTP checks the page and an authenticated API call, which takes the
// app's locks, so a deadlock shows up as a timeout here.
func statusHTTP(listen string, fail func(string, ...any)) {
	client := &http.Client{Timeout: statusTimeout}
	get := func(path string, auth bool) (*http.Response, time.Duration, error) {
		req, _ := http.NewRequest("GET", "http://"+listen+path, nil)
		if auth {
			if b, err := os.ReadFile(tokenPath()); err == nil {
				req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(b)))
			}
		}
		start := time.Now()
		resp, err := client.Do(req)
		return resp, time.Since(start).Round(time.Millisecond), err
	}

	resp, took, err := get("/", false)
	if err != nil {
		fail("page       %v", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		fail("page       %s in %s", resp.Status, took)
	} else {
		fmt.Printf("page       %s in %s\n", resp.Status, took)
	}

	resp, took, err = get("/api/state", true)
	if err != nil {
		fail("api        %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fail("api        /api/state %s in %s", resp.Status, took)
		return
	}
	var st struct {
		Boot  int64 `json:"boot"`
		Chats []struct {
			Status string `json:"status"`
		} `json:"chats"`
		Restart RestartStatus `json:"restart"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		fail("api        /api/state answered in %s but didn't decode: %v", took, err)
		return
	}
	working := 0
	for _, c := range st.Chats {
		if c.Status == string(StatusWorking) {
			working++
		}
	}
	fmt.Printf("api        ok in %s, up %s, %d open chats, %d working\n", took, ago(time.UnixMilli(st.Boot)), len(st.Chats), working)
	switch r := st.Restart; {
	case r.Failed:
		fail("restart    the last restart failed:\n%s", indent(r.Log))
	case r.Running:
		fmt.Println("restart    rebuilding now")
	case r.Pending:
		fmt.Printf("restart    waiting for %d running chats\n", r.Waiting)
	}
}

func statusLogs() {
	for _, name := range []string{"exo.log", "restart.log"} {
		p := filepath.Join(exoHome(), name)
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		// An old restart log describes some earlier restart.
		if name == "restart.log" && time.Since(fi.ModTime()) > time.Hour {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		lines = lines[max(0, len(lines)-statusLogTail):]
		fmt.Printf("\n%s, written %s ago, last %d lines:\n%s\n", p, ago(fi.ModTime()), len(lines), indent(strings.Join(lines, "\n")))
	}
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return d.Round(time.Second).String()
	case d < time.Hour:
		return d.Round(time.Minute).String()
	default:
		return d.Round(time.Hour).String()
	}
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}
