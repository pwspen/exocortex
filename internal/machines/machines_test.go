package machines

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPodmanReadings(t *testing.T) {
	run := func(_ context.Context, _ string, args ...string) (string, error) {
		switch args[0] {
		case "machine":
			return `[{"Name":"podman-machine-default","Running":true,"CPUs":4,"Memory":"8589934592","DiskSize":"107374182400"}]`, nil
		case "info":
			return `{"host":{"cpus":4,"memTotal":8589934592,"memFree":2147483648,"cpuUtilization":{"idlePercent":75}},"store":{"graphRootAllocated":100000,"graphRootUsed":90000}}`, nil
		case "ps":
			return `[{"Id":"abcdef0123456789","Names":["exo-chat1"],"State":"exited","Status":"Exited (137)","StartedAt":1700000000,"ExitedAt":-62135596800}]`, nil
		case "stats":
			return `[{"id":"abcdef012345","name":"exo-chat1","cpu_percent":"32.5%","mem_usage":"2GiB / 8GiB"}]`, nil
		case "inspect":
			return `[{"Id":"abcdef0123456789","State":{"OOMKilled":true,"ExitCode":137,"Error":"killed"}}]`, nil
		}
		return "", errors.New("unexpected command")
	}
	m := pod(context.Background(), "podman", run)
	if !m.Ready || len(m.Errors) > 0 || m.Success == 0 {
		t.Fatalf("health: %+v", m)
	}
	if m.CPU == nil || *m.CPU != 25 || m.Memory.Used != 6<<30 || m.Disk.Used != 90000 || len(m.VMs) != 1 || m.VMs[0].Memory != 8<<30 || m.VMs[0].CPUs != 4 || m.Native {
		t.Fatalf("metrics: %+v", m)
	}
	c := m.Containers[0]
	if !c.OOM || c.ExitCode == nil || *c.ExitCode != 137 || c.CPU == nil || *c.CPU != 32.5 || c.Memory == nil || c.Memory.Used != 2<<30 || c.Memory.Total != 8<<30 || c.Started != 1700000000000 || c.Exited != 0 {
		t.Fatalf("container: %+v", c)
	}
}
func TestPodmanFailures(t *testing.T) {
	for _, tc := range []struct {
		name, info string
		err        error
	}{
		{"offline", "", errors.New("connection refused")},
		{"malformed", "not json", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := pod(context.Background(), "podman", func(_ context.Context, _ string, args ...string) (string, error) {
				if args[0] == "machine" {
					return "[]", nil
				}
				return tc.info, tc.err
			})
			if m.Ready || m.Success != 0 || len(m.Errors) == 0 {
				t.Fatalf("failure hidden: %+v", m)
			}
		})
	}
	m := pod(context.Background(), "", nil)
	if m.Ready || len(m.Errors) == 0 {
		t.Fatal("missing runtime hidden")
	}
}
func TestProbeDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	result := Collect(ctx, "podman", func(ctx context.Context, _ string, _ ...string) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	if time.Since(start) > time.Second {
		t.Fatal("probes did not respect deadline")
	}
	for _, m := range result {
		if m.Ready || len(m.Errors) == 0 || !strings.Contains(strings.Join(m.Errors, " "), "deadline exceeded") {
			t.Fatalf("timeout hidden: %+v", m)
		}
	}
}
func TestCommandDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := Command(ctx, "sh", "-c", "while :; do :; done")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}
func TestHostParsers(t *testing.T) {
	var m Machine
	parseTop(&m, "CPU usage: 12.5% user, 7.5% sys, 80.0% idle\nPhysMem: 12G used (1G wired, 2G compressor), 4G unused.")
	if m.CPU == nil || *m.CPU != 20 || m.Memory == nil || m.Memory.Total != 16<<30 {
		t.Fatalf("mac readings: %+v", m)
	}
	parseLinuxMemory(&m, "MemTotal: 8192 kB\nMemAvailable: 2048 kB\n")
	if m.Memory.Used != 6144*1024 {
		t.Fatalf("linux memory: %+v", m.Memory)
	}
	d := parseDisk("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/disk1 10000 8000 2000 80% /\n")
	if d == nil || d.Used != 8000*1024 || d.Total != 10000*1024 {
		t.Fatalf("disk: %+v", d)
	}
	if parseDisk("unexpected output") != nil {
		t.Fatal("malformed disk fabricated readings")
	}
}
func TestPartialReadings(t *testing.T) {
	m := pod(context.Background(), "podman", func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "machine" {
			return "[]", nil
		}
		if args[0] == "info" {
			return `{"host":{"cpus":4}}`, nil
		}
		return "", errors.New("list failed")
	})
	if !m.Ready || len(m.Errors) == 0 || m.Memory != nil || m.CPU != nil {
		t.Fatalf("partial failure: %+v", m)
	}
}
func TestPodmanText(t *testing.T) {
	for in, want := range map[string]uint64{"0B": 0, "512kB": 512000, "1.5GB": 1500000000, "2GiB": 2 << 30, "3 MiB": 3 << 20} {
		if got, ok := humanBytes(in); !ok || got != want {
			t.Errorf("%q: got %d %t", in, got, ok)
		}
	}
	if _, ok := humanBytes("--"); ok {
		t.Error("placeholder parsed as a size")
	}
	if usage("0B / 0B") != nil || usage("--") != nil || percent("--") != nil {
		t.Error("stopped container fabricated readings")
	}
}
