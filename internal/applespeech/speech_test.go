package applespeech

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func script(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSupportedVersion(t *testing.T) {
	for _, version := range []string{"26.0", "26.1.2\n", "27.0"} {
		if !supportedVersion(version) {
			t.Errorf("unsupported %q", version)
		}
	}
	for _, version := range []string{"", "15.7", "not a version"} {
		if supportedVersion(version) {
			t.Errorf("supported %q", version)
		}
	}
}

func TestHelperCacheRetryAndConcurrentBuild(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	log := filepath.Join(t.TempDir(), "builds")
	fixture := script(t, "helper", "printf 'hello world'\n")
	t.Setenv("APPLE_TEST_LOG", log)
	t.Setenv("APPLE_TEST_HELPER", fixture)
	t.Setenv("APPLE_TEST_FAIL", "1")
	compiler := script(t, "compiler", `
test "$#" = 6
test "$1" = swiftc
test "$2" = -parse-as-library
test "$3" = -O
test "$4" = -o
test -s "$6"
echo build >> "$APPLE_TEST_LOG"
cp "$APPLE_TEST_HELPER" "$5"
if [ "$APPLE_TEST_FAIL" = 1 ]; then
  echo 'SDK too old' >&2
  exit 1
fi
`)
	if _, err := helper(context.Background(), cache, compiler); err == nil || !strings.Contains(err.Error(), "SDK too old") {
		t.Fatalf("failed build: %v", err)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed build left files: %v %v", entries, err)
	}
	t.Setenv("APPLE_TEST_FAIL", "0")
	var wg sync.WaitGroup
	paths := make(chan string, 6)
	for range 6 {
		wg.Go(func() {
			path, err := helper(context.Background(), cache, compiler)
			if err != nil {
				t.Error(err)
			}
			paths <- path
		})
	}
	wg.Wait()
	close(paths)
	path, err := helper(context.Background(), cache, "/no/compiler")
	if err != nil {
		t.Fatalf("cache needs compiler: %v", err)
	}
	for got := range paths {
		if got != path {
			t.Errorf("concurrent helper %q, want %q", got, path)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("cached executable: %v %v", info, err)
	}
	builds, err := os.ReadFile(log)
	if err != nil || string(builds) != "build\nbuild\n" {
		t.Fatalf("expected one failed build and one shared retry: %q %v", builds, err)
	}
}

func TestTranscribeAudioAndCleanup(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "audio-path")
	t.Setenv("APPLE_TEST_AUDIO", marker)
	for _, fail := range []bool{false, true} {
		body := `
echo "$1" > "$APPLE_TEST_AUDIO"
test "$(cat "$1")" = 'RIFF fake audio'
test "$2" = fr-FR
echo diagnostic >&2
`
		if fail {
			body += "echo 'model unavailable' >&2\nexit 1\n"
		} else {
			body += "printf '  Bonjour.  \\n'\n"
		}
		binary := script(t, "helper", body)
		text, err := transcribe(context.Background(), binary, "fr-FR", []byte("RIFF fake audio"))
		if fail {
			if err == nil || !strings.Contains(err.Error(), "model unavailable") || text != "" {
				t.Fatalf("helper failure: %q %v", text, err)
			}
		} else if err != nil || text != "Bonjour." {
			t.Fatalf("transcript: %q %v", text, err)
		}
		audioPath, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(strings.TrimSpace(string(audioPath))); !os.IsNotExist(err) {
			t.Fatalf("temporary audio not removed: %v", err)
		}
	}
}

func TestCanceledTranscriptionAndBuildWait(t *testing.T) {
	binary := script(t, "helper", "exec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := transcribe(ctx, binary, "", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled transcription: %v", err)
	}
	buildGate <- struct{}{}
	defer func() { <-buildGate }()
	if _, err := helper(ctx, t.TempDir(), "/no/compiler"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled build wait: %v", err)
	}
}
