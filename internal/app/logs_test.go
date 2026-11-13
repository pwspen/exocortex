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

func TestRedactChatLeavesSharedApprovalSnapshotUntouched(t *testing.T) {
	original := approval("proposal", "Keep literal sk-proj-"+strings.Repeat("A", 50))
	c := Chat{Approval: original}
	clean, _, err := redactChat(c, nil, &redact.Redactor{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.Approval != original || !strings.Contains(original.Scope, "sk-proj-") || clean.Approval == original {
		t.Fatal("redaction reused the live approval pointer")
	}
	if clean.Approval.Scope == original.Scope {
		t.Fatal("fixture secret was not redacted")
	}
}
