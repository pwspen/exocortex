package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCDIGPUArgs(t *testing.T) {
	empty := t.TempDir()
	withSpec := t.TempDir()
	if err := os.WriteFile(filepath.Join(withSpec, "nvidia.yaml"), []byte("cdiVersion: 0.6.0\nkind: nvidia.com/gpu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "vendor.yaml"), []byte("kind: example.com/thing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		goos string
		dirs []string
		want string
	}{
		{"linux", []string{empty, withSpec}, "--device nvidia.com/gpu=all"},
		{"linux", []string{filepath.Join(empty, "missing"), withSpec}, "--device nvidia.com/gpu=all"},
		{"linux", []string{empty, other}, ""},
		{"linux", nil, ""},
		{"darwin", []string{withSpec}, ""},
	}
	for _, c := range cases {
		if got := strings.Join(cdiGPUArgs(c.goos, c.dirs), " "); got != c.want {
			t.Errorf("%s %v: got %q, want %q", c.goos, c.dirs, got, c.want)
		}
	}
}

func TestGPUNote(t *testing.T) {
	spec := t.TempDir()
	if err := os.WriteFile(filepath.Join(spec, "nvidia.yaml"), []byte("kind: nvidia.com/gpu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(t.TempDir(), "version")
	if err := os.WriteFile(driver, []byte("NVRM version: 595\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gpuNote("linux", []string{spec}, driver+"-missing"); got != "" {
		t.Errorf("no driver: %q", got)
	}
	if got := gpuNote("darwin", []string{spec}, driver); got != "" {
		t.Errorf("macOS: %q", got)
	}
	if got := gpuNote("linux", []string{spec}, driver); !strings.Contains(got, "get the NVIDIA GPU") {
		t.Errorf("shared: %q", got)
	}
	if got := gpuNote("linux", []string{t.TempDir()}, driver); !strings.Contains(got, "nvidia-ctk cdi generate") {
		t.Errorf("missing spec should say how: %q", got)
	}
}
