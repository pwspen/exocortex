package deps

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"exocortex/internal/jsonfile"
	"testing"
)

func TestParseLock(t *testing.T) {
	npm := []byte(`{"packages":{"":{"name":"x"},"node_modules/a":{"version":"1.0.0"},"node_modules/a/node_modules/@s/b":{"version":"2.0.0"},"packages/l":{"version":"1.0.0"},"node_modules/l":{"resolved":"packages/l","link":true}}}`)
	got := parseLock("package-lock.json", npm)
	if len(got) != 2 || !slices.Contains(got, dep{"npm", "a", "1.0.0"}) || !slices.Contains(got, dep{"npm", "@s/b", "2.0.0"}) {
		t.Errorf("npm: %v", got)
	}
	gomod := []byte("module m\n\ngo 1.27\n\nrequire example.com/a v1.2.3\nrequire (\n\tgithub.com/b/c v0.1.0 // indirect\n)\n")
	if got := parseLock("go.mod", gomod); len(got) != 2 || got[1].name != "github.com/b/c" {
		t.Errorf("go: %v", got)
	}
	uv := []byte("[[package]]\nname = \"me\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\n\n[[package]]\nname = \"ruff\"\nversion = \"0.9.0\"\nsource = { registry = \"https://pypi.org/simple\" }\n")
	if got := parseLock("uv.lock", uv); len(got) != 1 || got[0] != (dep{"pypi", "ruff", "0.9.0"}) {
		t.Errorf("uv: %v", got)
	}
}

// TestCheckCachedPolicy exercises the extracted package with caller-owned storage and exceptions.
func TestCheckCachedPolicy(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "state", "publication.json")
	stamp := time.Now().Add(-time.Hour).UnixMilli()
	dates := map[string]int64{
		"npm:recent@1.0.0": stamp,
		"npm:old@2.0.0":    time.Now().AddDate(0, 0, -MinAgeDays-1).UnixMilli(),
	}
	if err := jsonfile.Write(cache, dates); err != nil {
		t.Fatal(err)
	}
	lock := []byte(`{"packages":{"node_modules/recent":{"version":"1.0.0"},"node_modules/old":{"version":"2.0.0"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), lock, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		allowed     []AllowDep
		wantWarning bool
	}{
		{"no exception", nil, true},
		{"blank reason", []AllowDep{{Name: "recent", Version: "1.0.0", Reason: "  "}}, true},
		{"other version", []AllowDep{{Name: "recent", Version: "1.0.1", Reason: "urgent fix"}}, true},
		{"explicit exception", []AllowDep{{Name: "recent", Version: "1.0.0", Reason: "urgent fix"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index := New(cache)
			warning := index.Check(dir, []string{"package-lock.json"}, tc.allowed)
			if (warning != "") != tc.wantWarning || strings.Contains(warning, "npm old") {
				t.Fatalf("warning = %q, want recent warning: %v", warning, tc.wantWarning)
			}
			var saved map[string]int64
			if err := jsonfile.Read(cache, &saved); err != nil || saved["npm:recent@1.0.0"] != stamp {
				t.Fatalf("cache was not preserved: %v, %v", saved, err)
			}
		})
	}
}

// TestCheckModule refuses a Go tool version until it is a week old, from the cache alone.
func TestCheckModule(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "publication.json")
	dates := map[string]int64{
		"go:example.com/new@v1.0.0": time.Now().Add(-time.Hour).UnixMilli(),
		"go:example.com/old@v1.0.0": time.Now().AddDate(0, 0, -MinAgeDays-1).UnixMilli(),
	}
	if err := jsonfile.Write(cache, dates); err != nil {
		t.Fatal(err)
	}
	index := New(cache)
	if err := index.CheckModule("example.com/old", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := index.CheckModule("example.com/new", "v1.0.0"); err == nil || !strings.Contains(err.Error(), "less than 7 days") {
		t.Fatalf("recent module allowed: %v", err)
	}
}

// TestCheckTag reads a runtime release's age from the cache like a module's.
func TestCheckTag(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "publication.json")
	dates := map[string]int64{
		"github:golang/go@go1.28.0": time.Now().Add(-time.Hour).UnixMilli(),
		"github:golang/go@go1.27.3": time.Now().AddDate(0, 0, -MinAgeDays-1).UnixMilli(),
	}
	if err := jsonfile.Write(cache, dates); err != nil {
		t.Fatal(err)
	}
	index := New(cache)
	if err := index.CheckTag("golang", "go", "go1.27.3"); err != nil {
		t.Fatal(err)
	}
	if err := index.CheckTag("golang", "go", "go1.28.0"); err == nil || !strings.Contains(err.Error(), "golang/go go1.28.0 was published") {
		t.Fatalf("a recent tag is refused by name: %v", err)
	}
}
