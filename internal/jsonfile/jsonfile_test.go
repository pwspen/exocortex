package jsonfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritePrivateStateAndKeepItOnFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "config.json")
	if err := Write(file, map[string]string{"value": "original"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{filepath.Dir(file): 0o700, file: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
	if err := Write(file, make(chan int)); err == nil {
		t.Fatal("unsupported state should fail")
	}
	var state map[string]string
	if err := Read(file, &state); err != nil || state["value"] != "original" {
		t.Fatalf("failed write damaged previous state: %v, %v", state, err)
	}
	if _, err := os.Stat(file + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temporary file left after failure: %v", err)
	}
}

func TestReadInvalidStateNamesItsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var state any
	if err := Read(file, &state); err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("missing file context: %v", err)
	}
}
