package redact

// Durable chat history passes through here first. This favors redacting too
// much over too little.

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Marker replaces any detected secret.
const Marker = "[REDACTED]"

// secretPatterns are key formats, named for reports that must not show the key.
var secretPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`)},
	{"an API key", regexp.MustCompile(`\b(sk-ant|sk-proj|sk-or|sk-svcacct|sk)-[A-Za-z0-9_\-]{16,}`)},
	{"a GitHub token", regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`)},
	{"a GitHub token", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{"a GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{16,}`)},
	{"an AWS key", regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[A-Za-z0-9_\-]{30,}`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9\-]{10,}`)},
	{"a Stripe key", regexp.MustCompile(`\b[sr]k_(live|test)_[A-Za-z0-9]{16,}`)},
	{"an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`)},
	{"a JWT", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`)},
}

var (
	// NAME=value, "name": "value" and name: value, where the name looks secret.
	assignRe    = regexp.MustCompile(`(?i)([A-Za-z0-9_\-]*(?:secret|token|password|passwd|api[_\-]?key|apikey|private[_\-]?key|credential|auth[_\-]?key)[A-Za-z0-9_\-]*["']?\s*[:=]\s*["']?)([^\s"',;]{4,})`)
	bearerRe    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9+/_.\-=]{12,}`)
	urlRe       = regexp.MustCompile(`([a-z][a-z0-9+.\-]*://[^\s:/@]+:)[^\s@/]+@`)
	secretEnvRe = regexp.MustCompile(`(?i)(secret|token|password|passwd|api_?key|credential|private_?key)`)
)

// Redactor also knows the literal values of this machine's secret environment
// variables, caller-supplied service secrets and .env files in the repo, which no
// pattern could recognize.
type Redactor struct {
	literals []string
}

// New collects service, environment and repository literals without reading app settings.
func New(secrets map[string]string, dirs ...string) *Redactor {
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if len(v) >= 8 {
			seen[v] = true
		}
	}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && secretEnvRe.MatchString(k) {
			add(v)
		}
	}
	for _, v := range secrets {
		add(v)
	}
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, ".env*"))
		for _, m := range matches {
			f, err := os.Open(m)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(line, "#") {
					continue
				}
				if _, v, ok := strings.Cut(line, "="); ok {
					add(v)
				}
			}
			_ = f.Close()
		}
	}
	r := &Redactor{}
	for v := range seen {
		r.literals = append(r.literals, v)
	}
	// Longest first, so a value containing another is replaced whole.
	sort.Slice(r.literals, func(i, j int) bool { return len(r.literals[i]) > len(r.literals[j]) })
	return r
}

func (r *Redactor) Clean(s string) string {
	for _, v := range r.literals {
		s = strings.ReplaceAll(s, v, Marker)
	}
	for _, p := range secretPatterns {
		s = p.re.ReplaceAllString(s, Marker)
	}
	s = assignRe.ReplaceAllString(s, "${1}"+Marker)
	s = bearerRe.ReplaceAllString(s, "${1} "+Marker)
	return urlRe.ReplaceAllString(s, "${1}"+Marker+"@")
}

// Find names the secrets in s without their values. It uses only the strong
// signals, literal values and key formats, and leaves out the name-based
// guesses Clean also redacts, which match ordinary code too often to block on.
func (r *Redactor) Find(s string) []string {
	var found []string
	for _, v := range r.literals {
		if strings.Contains(s, v) {
			found = append(found, "a secret value from this machine")
			break
		}
	}
	for _, p := range secretPatterns {
		if p.re.MatchString(s) && !slices.Contains(found, p.name) {
			found = append(found, p.name)
		}
	}
	return found
}
