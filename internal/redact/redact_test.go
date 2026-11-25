package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactPatterns(t *testing.T) {
	r := &Redactor{}
	secrets := map[string]string{
		"anthropic": "key is sk-ant-api03-abcdefghijklmnop1234567890",
		"github":    "ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"aws":       "AKIAIOSFODNN7EXAMPLE",
		"slack":     "xoxb-123456789012-abcdefghij",
		"jwt":       "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.dozjgNryP4J3jVmNHl0w5N",
		"assign":    "DATABASE_PASSWORD=hunter22hunter",
		"json":      `{"api_key": "abc123def456"}`,
		"bearer":    "Authorization: Bearer abcdefghijklmnopqrstuvwxyz",
		"url":       "postgres://app:s3cretvalue@db.internal/prod",
		"pem":       "-----BEGIN RSA PRIVATE KEY-----\nMIIE\nabc\n-----END RSA PRIVATE KEY-----",
	}
	for name, in := range secrets {
		out := r.Clean(in)
		if !strings.Contains(out, Marker) {
			t.Errorf("%s: nothing redacted in %q", name, out)
		}
	}
	for _, leak := range []string{"hunter22", "abc123def456", "s3cretvalue", "MIIE"} {
		for _, in := range secrets {
			if strings.Contains(r.Clean(in), leak) {
				t.Errorf("leaked %q from %q", leak, in)
			}
		}
	}
}

func TestRedactKeepsOrdinaryText(t *testing.T) {
	r := &Redactor{}
	for _, in := range []string{
		"func tokenize(s string) []string { return nil }",
		"The token count was high, see the password reset page.",
		"https://example.com/a:b/c",
		"sk-short",
	} {
		if out := r.Clean(in); out != in {
			t.Errorf("changed %q to %q", in, out)
		}
	}
}

func TestRedactLiterals(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("# note\nPLAIN=value-with-no-shape-at-all\nSHORT=abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MY_SERVICE_TOKEN", "opaque-literal-value")
	r := New(map[string]string{"service": "literal-service-secret"}, dir)
	out := r.Clean("got value-with-no-shape-at-all and opaque-literal-value and literal-service-secret and abc")
	if strings.Contains(out, "no-shape") || strings.Contains(out, "opaque") || strings.Contains(out, "literal-service-secret") {
		t.Errorf("literal leaked: %q", out)
	}
	if !strings.Contains(out, "abc") {
		t.Errorf("short value should stay: %q", out)
	}
}

func TestFindNamesStrongSignalsOnly(t *testing.T) {
	r := New(map[string]string{"service": "literal-service-secret"})
	got := r.Find("token ghp_abcdefghijklmnopqrstuvwxyz0123456789 and AKIAIOSFODNN7EXAMPLE and literal-service-secret")
	if strings.Join(got, ", ") != "a secret value from this machine, a GitHub token, an AWS key" {
		t.Errorf("found %q", got)
	}
	if got := r.Find(`DATABASE_PASSWORD=hunter22hunter; {"api_key": "abc123def456"}`); len(got) != 0 {
		t.Errorf("name-based guesses block: %q", got)
	}
}
