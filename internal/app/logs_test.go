package app

import (
	"strings"
	"testing"

	"exocortex/internal/redact"
)

func TestCodexImageRedaction(t *testing.T) {
	dir := t.TempDir()
	r := &redact.Redactor{}
	for _, raw := range []string{`{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}`, `{"type":"image","url":"data:image/png;base64,aGVsbG8="}`, `{"type":"image","data":"aGVsbG8=","mimeType":"image/png"}`} {
		got := cleanRaw([]byte(raw), dir, r)
		if strings.Contains(string(got), "aGVsbG8=") || !strings.Contains(string(got), "images/") {
			t.Fatalf("image retained: %s", got)
		}
	}
}
