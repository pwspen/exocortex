package app

// systemd runs project services as transient user units, so they outlive exo,
// restart after a crash and keep their logs in the journal. exo only asks for
// them: systemd-run to start, systemctl to stop and read, journalctl for logs.

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// systemdManager drives the user instance of systemd on this machine.
type systemdManager struct{}

// systemdStatusProps are the unit properties exo reads.
var systemdStatusProps = "LoadState,ActiveState,SubState,Result,NRestarts,ExecMainStartTimestamp"

// systemdTimestamp is how systemctl prints a time: in the machine's zone.
const systemdTimestamp = "Mon 2006-01-02 15:04:05 MST"

func (systemdManager) available() error {
	if runtime.GOOS != "linux" {
		return errors.New("project services need systemd, so they run only on Linux")
	}
	out, err := exec.Command("systemctl", "--user", "is-system-running").CombinedOutput()
	state := strings.TrimSpace(string(out))
	if err != nil && state != "degraded" {
		if state == "" {
			state = err.Error()
		}
		return fmt.Errorf("the user instance of systemd isn't reachable (%s); services need a login session with systemd --user", state)
	}
	return nil
}

// systemdRunArgs is the systemd-run command for a unit: the task in its
// folder, brought back after a crash, with the environment exo passes.
func systemdRunArgs(unit, dir string, env, argv []string) []string {
	args := []string{"--user", "--unit=" + unit, "--description=exo service " + strings.TrimPrefix(unit, "exo-"),
		"--property=WorkingDirectory=" + dir, "--property=Restart=on-failure", "--property=RestartSec=2",
		"--property=KillMode=control-group", "--quiet"}
	for _, e := range env {
		args = append(args, "--setenv="+e)
	}
	return append(append(args, "--"), argv...)
}

func (systemdManager) start(unit, dir string, env, argv []string) error {
	// A unit that failed stays loaded, and one that is stopping is still there;
	// systemd-run refuses a name in use, so clear both first.
	_ = exec.Command("systemctl", "--user", "reset-failed", unit).Run()
	_ = exec.Command("systemctl", "--user", "stop", unit).Run()
	out, err := exec.Command("systemd-run", systemdRunArgs(unit, dir, env, argv)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemd-run: %s", tail(string(out), cmdTail))
	}
	return nil
}

func (systemdManager) stop(unit string) error {
	out, err := exec.Command("systemctl", "--user", "stop", unit).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "not loaded") {
		return fmt.Errorf("systemctl stop: %s", tail(string(out), cmdTail))
	}
	return nil
}

func (systemdManager) status(unit string) (unitStatus, error) {
	out, err := exec.Command("systemctl", "--user", "show", unit, "--property="+systemdStatusProps).CombinedOutput()
	if err != nil {
		return unitStatus{}, fmt.Errorf("systemctl show: %s", tail(string(out), cmdTail))
	}
	return parseUnitStatus(string(out), time.Local), nil
}

// parseUnitStatus reads systemctl show's key=value lines.
func parseUnitStatus(out string, loc *time.Location) unitStatus {
	var st unitStatus
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "LoadState":
			st.Loaded = value != "not-found" && value != ""
		case "ActiveState":
			st.Active = value
		case "SubState":
			st.Sub = value
		case "Result":
			st.Result = value
		case "NRestarts":
			st.Restarts, _ = strconv.Atoi(value)
		case "ExecMainStartTimestamp":
			if t, err := time.ParseInLocation(systemdTimestamp, value, loc); err == nil {
				st.Since = t
			}
		}
	}
	return st
}

func (systemdManager) logs(unit string, lines int) string {
	out, _ := exec.Command("journalctl", "--user", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager", "-o", "cat").CombinedOutput()
	return strings.TrimSpace(string(out))
}
