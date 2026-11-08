package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureImages(t *testing.T) {
	work := t.TempDir()
	store := t.TempDir()
	data, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
	path := filepath.Join(work, "a space.png")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var saved string
	for _, source := range []string{"a%20space.png", path, "file://" + strings.ReplaceAll(path, " ", "%20")} {
		name, err := captureImage(work, store, source)
		if err != nil {
			t.Fatal(source, err)
		}
		saved = name
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "escape.png")); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{outside, "../outside.png", "escape.png", "https://example.com/a.png"} {
		if _, err := captureImage(work, store, source); err == nil {
			t.Fatalf("accepted %s", source)
		}
	}
	text := captureMessageImages(Chat{ID: "chat", Worktree: work}, store, "![plot](<a space.png>)")
	if !strings.Contains(text, "/api/chats/chat/images/"+saved) {
		t.Fatal(text)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(store, "images", saved)); err != nil {
		t.Fatal(err)
	}
	if got := captureMessageImages(Chat{ID: "chat", Worktree: work}, store, text); got != text {
		t.Fatal(got)
	}
}
