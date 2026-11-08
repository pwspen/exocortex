package redact

// Everything written to the logs branch passes through here first. Git history
// is hard to scrub, so this favors redacting too much over too little.

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Marker replaces any detected secret.
const Marker = "[REDACTED]"

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`),
	regexp.MustCompile(`\b(sk-ant|sk-proj|sk-or|sk-svcacct|sk)-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`\bAIza[A-Za-z0-9_\-]{30,}`),
	regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`\b[sr]k_(live|test)_[A-Za-z0-9]{16,}`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`),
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
	for _, re := range secretPatterns {
		s = re.ReplaceAllString(s, Marker)
	}
	s = assignRe.ReplaceAllString(s, "${1}"+Marker)
	s = bearerRe.ReplaceAllString(s, "${1} "+Marker)
	return urlRe.ReplaceAllString(s, "${1}"+Marker+"@")
}
