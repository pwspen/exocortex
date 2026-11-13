// Package applespeech transcribes WAV clips with Apple's on-device Speech framework.
package applespeech

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed speech.swift
var source []byte

// Available reports whether the server's OS and architecture support SpeechTranscriber.
// The helper checks model availability itself; no compiler or model download runs here.
var Available = sync.OnceValue(func() bool {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
	return err == nil && supportedVersion(string(out))
})

func supportedVersion(version string) bool {
	major, err := strconv.Atoi(strings.Split(strings.TrimSpace(version), ".")[0])
	return err == nil && major >= 26
}

// Transcribe compiles and caches the bundled helper on first use, then transcribes
// a clip. An empty language uses the Mac's system locale. Assets may download on
// first use, but audio is always processed on the server's Mac.
func Transcribe(ctx context.Context, cacheDir, language string, wav []byte) (string, error) {
	if !Available() {
		return "", fmt.Errorf("Apple speech recognition requires macOS 26 or later on Apple silicon")
	}
	binary, err := helper(ctx, cacheDir, "/usr/bin/xcrun")
	if err != nil {
		return "", err
	}
	return transcribe(ctx, binary, language, wav)
}

var buildGate = make(chan struct{}, 1)

func helper(ctx context.Context, cacheDir, compiler string) (string, error) {
	// Concurrent first clips share a build. A failed or canceled build is retryable.
	select {
	case buildGate <- struct{}{}:
		defer func() { <-buildGate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	name := fmt.Sprintf("speech-%s-%x", runtime.GOARCH, sha256.Sum256(source))
	binary := filepath.Join(cacheDir, name)
	if info, err := os.Stat(binary); err == nil && info.Mode().IsRegular() && info.Mode()&0o100 != 0 {
		return binary, nil
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(cacheDir, "build-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	swift := filepath.Join(dir, "speech.swift")
	if err := os.WriteFile(swift, source, 0o600); err != nil {
		return "", err
	}
	built := filepath.Join(dir, "speech")
	cmd := exec.CommandContext(ctx, compiler, "swiftc", "-parse-as-library", "-O", "-o", built, swift)
	if _, err := output(ctx, cmd); err != nil {
		return "", fmt.Errorf("build Apple speech helper (install Xcode Command Line Tools with a macOS 26 SDK): %w", err)
	}
	if err := os.Chmod(built, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(built, binary); err != nil {
		return "", err
	}
	return binary, nil
}

func transcribe(ctx context.Context, binary, language string, wav []byte) (string, error) {
	f, err := os.CreateTemp("", "exo-speech-*.wav")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(wav)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	out, err := output(ctx, exec.CommandContext(ctx, binary, f.Name(), language))
	return strings.TrimSpace(string(out)), err
}

func output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 2000 {
			detail = detail[len(detail)-2000:]
		}
		return nil, fmt.Errorf("%w: %s", err, detail)
	}
	return out, nil
}
