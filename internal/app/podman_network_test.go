package app

import (
	"strings"
	"testing"
)

func TestHostLoopbackArgs(t *testing.T) {
	cases := []struct {
		goos, cmd, version string
		want               string
		err                bool
	}{
		{"darwin", "", "5.0.0", "", false},
		{"linux", "slirp4netns", "4.9.4", "--network slirp4netns:allow_host_loopback=true --add-host host.containers.internal:10.0.2.2", false},
		{"linux", "pasta", "5.3.1", "", false},
		{"linux", "pasta", "5.6.0-dev", "", false},
		{"linux", "pasta", "5.2.5", "", true},
		{"linux", "", "", "", false},
		{"linux", "", "4.9.3", "--network slirp4netns:allow_host_loopback=true --add-host host.containers.internal:10.0.2.2", false},
		{"linux", "", "5.4.0", "", false},
		{"linux", "netavark", "5.0.0", "", false},
	}
	for _, c := range cases {
		got, err := hostLoopbackArgs(c.goos, c.cmd, c.version)
		if (err != nil) != c.err {
			t.Errorf("%s %s %s: err %v", c.goos, c.cmd, c.version, err)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s %s %s: got %q, want %q", c.goos, c.cmd, c.version, got, c.want)
		}
	}
	if _, err := hostLoopbackArgs("linux", "pasta", "5.2.5"); err == nil || !strings.Contains(err.Error(), "5.3") {
		t.Errorf("the error should say what to upgrade to: %v", err)
	}
}

func TestVersionAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"5.3.0": true, "5.3": true, "v5.10.1": true, "6.0.0": true, "5.2.9": false, "4.9": false, "": false, "five": false} {
		if got := versionAtLeast(v, 5, 3); got != want {
			t.Errorf("%q: got %v", v, got)
		}
	}
}
