package app

import (
	"strings"
	"testing"
)

func TestHostLoopbackArgs(t *testing.T) {
	slirp := "--network slirp4netns:allow_host_loopback=true --add-host host.containers.internal:10.0.2.2"
	pasta := "--network pasta:--map-host-loopback=169.254.1.3 --add-host host.containers.internal:169.254.1.3"
	cases := []struct {
		goos, cmd, version string
		want               string
	}{
		{"darwin", "", "5.0.0", ""},
		{"linux", "slirp4netns", "4.9.4", slirp},
		{"linux", "pasta", "5.3.1", pasta},
		{"linux", "pasta", "5.6.0-dev", pasta},
		{"linux", "pasta", "5.2.5", pasta},
		{"linux", "", "", ""},
		{"linux", "", "4.9.3", slirp},
		{"linux", "", "5.4.0", ""},
		{"linux", "netavark", "5.0.0", ""},
	}
	for _, c := range cases {
		if got := strings.Join(hostLoopbackArgs(c.goos, c.cmd, c.version), " "); got != c.want {
			t.Errorf("%s %s %s: got %q, want %q", c.goos, c.cmd, c.version, got, c.want)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"5.3.0": true, "5.3": true, "v5.10.1": true, "6.0.0": true, "5.2.9": false, "4.9": false, "": false, "five": false} {
		if got := versionAtLeast(v, 5, 3); got != want {
			t.Errorf("%q: got %v", v, got)
		}
	}
}

func TestOrphanedNeedsALiveConmon(t *testing.T) {
	comms := map[string]string{"10": "conmon", "11": "bash"}
	comm := func(pid string) string { return comms[pid] }
	for _, c := range []struct {
		goos, pid string
		want      bool
	}{
		{"linux", "10", false},
		{"linux", "11", true}, // the pid went to another process
		{"linux", "12", true},
		{"linux", "0", false},
		{"linux", "", false},
		{"darwin", "12", false},
	} {
		if got := orphaned(c.goos, c.pid, comm); got != c.want {
			t.Errorf("%s pid %q: %v, want %v", c.goos, c.pid, got, c.want)
		}
	}
}
