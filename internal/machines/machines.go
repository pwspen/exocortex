// Package machines collects read-only execution environment diagnostics.
package machines

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Resource struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}
type Container struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Status string `json:"status"`
	// Started and Exited are Unix milliseconds, zero when the runtime has none.
	Started  int64     `json:"started"`
	Exited   int64     `json:"exited"`
	CPU      *float64  `json:"cpu"`
	Memory   *Resource `json:"memory"`
	OOM      bool      `json:"oom"`
	ExitCode *int      `json:"exit_code"`
	Error    string    `json:"error,omitempty"`
	Chat     string    `json:"chat,omitempty"`
	Title    string    `json:"title,omitempty"`
}

// VM is a Podman machine's configured size.
type VM struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	CPUs    int    `json:"cpus"`
	Memory  uint64 `json:"memory"`
	Disk    uint64 `json:"disk"`
}
type Machine struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Ready   bool      `json:"ready"`
	Checked int64     `json:"checked"`
	Success int64     `json:"success"`
	Errors  []string  `json:"errors"`
	CPU     *float64  `json:"cpu"`
	CPUs    int       `json:"cpus"`
	Memory  *Resource `json:"memory"`
	Disk    *Resource `json:"disk"`
	VMs     []VM      `json:"vms"`
	// Native means containers run directly on the host, with no VM between.
	Native     bool        `json:"native"`
	Containers []Container `json:"containers"`
}

type Run func(context.Context, string, ...string) (string, error)

// Cap output so diagnostics cannot exhaust the server's memory.
type cappedOutput struct {
	bytes.Buffer
	overflow bool
}

func (b *cappedOutput) Write(p []byte) (int, error) {
	n := len(p)
	left := (4 << 20) - b.Len()
	if n > left {
		b.overflow = true
		p = p[:left]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

// Command bounds both execution and waiting for pipes inherited by subprocesses.
func Command(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 200 * time.Millisecond
	var stdout, stderr cappedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := stdout.Bytes()
	if stdout.overflow {
		return "", fmt.Errorf("%s: diagnostic output exceeded 4 MiB", bin)
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s: %w", bin, ctx.Err())
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w: %.1200s", bin, err, stderr.Bytes())
	}
	return string(out), nil
}

// Collect probes both environments concurrently. Each command shares a bounded deadline.
func Collect(ctx context.Context, podman string, run Run) []Machine {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result := make([]Machine, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); result[0] = host(ctx, run) }()
	go func() { defer wg.Done(); result[1] = pod(ctx, podman, run) }()
	wg.Wait()
	return result
}
func probe(ctx context.Context, run Run, m *Machine, bin string, args ...string) string {
	out, err := run(ctx, bin, args...)
	if err != nil {
		m.Errors = append(m.Errors, strings.Join(append([]string{bin}, args...), " ")+": "+err.Error())
		return ""
	}
	return out
}
func host(ctx context.Context, run Run) Machine {
	m := Machine{ID: "host", Name: "This Mac", CPUs: runtime.NumCPU()}
	if runtime.GOOS != "darwin" {
		m.Name = "This computer"
	}
	if runtime.GOOS == "darwin" {
		parseTop(&m, probe(ctx, run, &m, "top", "-l", "1", "-n", "0"))
	} else if runtime.GOOS == "linux" {
		parseLinuxMemory(&m, probe(ctx, run, &m, "cat", "/proc/meminfo"))
		out := probe(ctx, run, &m, "top", "-b", "-n", "1")
		if v := regexp.MustCompile(`([\d.]+)\s+id[, ]`).FindStringSubmatch(out); len(v) > 1 {
			n, _ := strconv.ParseFloat(v[1], 64)
			n = 100 - n
			m.CPU = &n
		}
	}
	m.Disk = parseDisk(probe(ctx, run, &m, "df", "-kP", "/"))
	m.Ready = len(m.Errors) == 0
	m.Checked = time.Now().UnixMilli()
	if m.Ready {
		m.Success = m.Checked
	}
	return m
}
func parseTop(m *Machine, out string) {
	if v := regexp.MustCompile(`([\d.]+)% idle`).FindStringSubmatch(out); len(v) > 1 {
		n, _ := strconv.ParseFloat(v[1], 64)
		n = 100 - n
		m.CPU = &n
	}
	if v := regexp.MustCompile(`PhysMem:\s*([\d.]+[KMGTP]) used[^\n]*?([\d.]+[KMGTP]) unused`).FindStringSubmatch(out); len(v) > 2 {
		used, free := size(v[1]), size(v[2])
		m.Memory = &Resource{used, used + free}
	}
}
func size(s string) uint64 {
	if len(s) == 0 {
		return 0
	}
	n, _ := strconv.ParseFloat(s[:len(s)-1], 64)
	for i := 0; i < strings.Index("BKMGTPE", s[len(s)-1:]); i++ {
		n *= 1024
	}
	return uint64(n)
}
func parseLinuxMemory(m *Machine, out string) {
	vals := map[string]uint64{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			vals[f[0]] = n * 1024
		}
	}
	if total := vals["MemTotal:"]; total > 0 {
		m.Memory = &Resource{total - vals["MemAvailable:"], total}
	}
}
func parseDisk(out string) *Resource {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return nil
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 4 {
		return nil
	}
	total, e := strconv.ParseUint(f[1], 10, 64)
	used, e2 := strconv.ParseUint(f[2], 10, 64)
	if e != nil || e2 != nil {
		return nil
	}
	return &Resource{used * 1024, total * 1024}
}
func decode(m *Machine, out string, into any, label string) bool {
	if out == "" {
		return false
	}
	if err := json.Unmarshal([]byte(out), into); err != nil {
		m.Errors = append(m.Errors, label+": "+err.Error())
		return false
	}
	return true
}

// percent reads Podman's "32.5%"; "--" and blanks mean no reading.
func percent(s string) *float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%")), 64)
	if err != nil {
		return nil
	}
	return &n
}

var humanSize = regexp.MustCompile(`^([\d.]+)\s*([kKMGTP]?)(i?)B?$`)

// humanBytes reads sizes like "512.3MB" (decimal) or "2GiB" (binary).
func humanBytes(s string) (uint64, bool) {
	v := humanSize.FindStringSubmatch(strings.TrimSpace(s))
	if v == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(v[1], 64)
	if err != nil {
		return 0, false
	}
	base := 1000.0
	if v[3] != "" {
		base = 1024
	}
	for i := 0; i < strings.Index("_KMGTP", strings.ToUpper(v[2])); i++ {
		n *= base
	}
	return uint64(n), true
}

// usage reads Podman's "used / limit" memory column.
func usage(s string) *Resource {
	used, limit, ok := strings.Cut(s, "/")
	u, ok1 := humanBytes(used)
	t, ok2 := humanBytes(limit)
	if !ok || !ok1 || !ok2 || t == 0 {
		return nil
	}
	return &Resource{u, t}
}

// unixMs drops the runtime's zero time, which is negative in Unix seconds.
func unixMs(sec int64) int64 {
	if sec <= 0 {
		return 0
	}
	return sec * 1000
}

func pod(ctx context.Context, bin string, run Run) Machine {
	m := Machine{ID: "podman", Name: "Podman VM", Native: runtime.GOOS == "linux"}
	if bin == "" {
		m.Errors = []string{"Podman is not installed or could not be found."}
		m.Checked = time.Now().UnixMilli()
		return m
	}
	var vm []struct {
		Name     string
		Running  bool
		CPUs     uint64
		Memory   string
		DiskSize string
	}
	if decode(&m, probe(ctx, run, &m, bin, "machine", "list", "--format", "json"), &vm, "VM configuration") {
		for _, v := range vm {
			mem, _ := strconv.ParseUint(v.Memory, 10, 64)
			disk, _ := strconv.ParseUint(v.DiskSize, 10, 64)
			m.VMs = append(m.VMs, VM{v.Name, v.Running, int(v.CPUs), mem, disk})
		}
		// Linux can run a Podman machine too, though it normally runs natively.
		m.Native = m.Native && len(m.VMs) == 0
	}
	var info struct {
		Host struct {
			CPUs              int
			MemTotal, MemFree uint64
			CPUUtilization    *struct{ IdlePercent float64 }
		}
		Store struct{ GraphRootAllocated, GraphRootUsed uint64 }
	}
	m.Ready = decode(&m, probe(ctx, run, &m, bin, "info", "--format", "json"), &info, "Podman connection")
	if m.Ready {
		m.CPUs = info.Host.CPUs
		if info.Host.MemTotal > 0 && info.Host.MemFree <= info.Host.MemTotal {
			m.Memory = &Resource{info.Host.MemTotal - info.Host.MemFree, info.Host.MemTotal}
		}
		if info.Host.CPUUtilization != nil {
			n := 100 - info.Host.CPUUtilization.IdlePercent
			m.CPU = &n
		}
		if info.Store.GraphRootAllocated > 0 {
			m.Disk = &Resource{info.Store.GraphRootUsed, info.Store.GraphRootAllocated}
		}
		var ps []struct {
			ID                  string
			Names               []string
			State, Status       string
			StartedAt, ExitedAt int64
		}
		if decode(&m, probe(ctx, run, &m, bin, "ps", "-a", "--format", "json"), &ps, "Containers") {
			for _, p := range ps {
				name := p.ID
				if len(p.Names) > 0 {
					name = p.Names[0]
				}
				m.Containers = append(m.Containers, Container{ID: p.ID, Name: name, State: p.State, Status: p.Status, Started: unixMs(p.StartedAt), Exited: unixMs(p.ExitedAt)})
			}
		}
		if len(m.Containers) > 0 {
			args := []string{"inspect", "--type", "container"}
			for _, c := range m.Containers {
				args = append(args, c.ID)
			}
			var inspected []struct {
				ID    string
				State struct {
					OOMKilled bool
					ExitCode  int
					Error     string
				}
			}
			if decode(&m, probe(ctx, run, &m, bin, args...), &inspected, "Container exit details") {
				for i := range m.Containers {
					c := &m.Containers[i]
					for _, s := range inspected {
						if s.ID == c.ID {
							c.OOM = s.State.OOMKilled
							exit := s.State.ExitCode
							c.ExitCode = &exit
							c.Error = s.State.Error
						}
					}
				}
			}
			var stats []struct {
				ContainerID string `json:"container_id"`
				ID, Name    string
				CPU         string `json:"cpu_percent"`
				MemUsage    string `json:"mem_usage"`
			}
			if decode(&m, probe(ctx, run, &m, bin, "stats", "--all", "--no-stream", "--interval", "1", "--format", "json"), &stats, "Container usage") {
				for i := range m.Containers {
					c := &m.Containers[i]
					for _, s := range stats {
						if s.Name == c.Name || s.ContainerID == c.ID || s.ID == c.ID || len(s.ID) >= 12 && strings.HasPrefix(c.ID, s.ID) || len(s.ContainerID) >= 12 && strings.HasPrefix(c.ID, s.ContainerID) {
							c.CPU = percent(s.CPU)
							c.Memory = usage(s.MemUsage)
						}
					}
				}
			}

		}
	}
	m.Checked = time.Now().UnixMilli()
	if m.Ready {
		m.Success = m.Checked
	}
	return m
}
