package main

// Config files are a flat TOML subset: `key = value` lines, `[section]`
// headers (which prefix keys as "section.key"), and `#` comments. Values are
// strings, numbers, bools, or one-line arrays of strings. That is all exo
// needs, and it keeps the binary dependency-free.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type TOML map[string]any

func readTOML(path string) TOML {
	t := TOML{}
	f, err := os.Open(path)
	if err != nil {
		return t
	}
	defer f.Close()
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(stripComment(sc.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1:len(line)-1]) + "."
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		t[section+strings.Trim(strings.TrimSpace(k), `"`)] = parseValue(strings.TrimSpace(v))
	}
	return t
}

func stripComment(s string) string {
	inStr := false
	for i, c := range s {
		switch {
		case c == '"' && (i == 0 || s[i-1] != '\\'):
			inStr = !inStr
		case c == '#' && !inStr:
			return s[:i]
		}
	}
	return s
}

func parseValue(v string) any {
	switch {
	case strings.HasPrefix(v, `"`):
		if s, err := strconv.Unquote(v); err == nil {
			return s
		}
		return strings.Trim(v, `"`)
	case strings.HasPrefix(v, "["):
		var out []string
		for _, p := range splitArray(strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")) {
			if s, ok := parseValue(p).(string); ok {
				out = append(out, s)
			}
		}
		return out
	case v == "true" || v == "false":
		return v == "true"
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return f
	}
	return v
}

func splitArray(s string) []string {
	var out []string
	cur, inStr := strings.Builder{}, false
	for i, c := range s {
		if c == '"' && (i == 0 || s[i-1] != '\\') {
			inStr = !inStr
		}
		if c == ',' && !inStr {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteRune(c)
	}
	if p := strings.TrimSpace(cur.String()); p != "" {
		out = append(out, p)
	}
	return out
}

func (t TOML) Str(k, def string) string {
	if v, ok := t[k].(string); ok {
		return v
	}
	return def
}

func (t TOML) Num(k string, def float64) float64 {
	if v, ok := t[k].(float64); ok {
		return v
	}
	return def
}

func (t TOML) List(k string) []string {
	v, _ := t[k].([]string)
	return v
}

// Prefixed returns {suffix: value} for every "prefix.suffix" string key.
func (t TOML) Prefixed(prefix string) map[string]string {
	out := map[string]string{}
	for k, v := range t {
		if s, ok := v.(string); ok && strings.HasPrefix(k, prefix+".") {
			out[strings.TrimPrefix(k, prefix+".")] = s
		}
	}
	return out
}

// writeTOML writes flat top-level keys in sorted order (stable, diff-friendly).
func writeTOML(path string, t TOML) error {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s = %s\n", k, formatValue(t[k]))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func formatValue(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case []string:
		q := make([]string, len(x))
		for i, s := range x {
			q[i] = strconv.Quote(s)
		}
		return "[" + strings.Join(q, ", ") + "]"
	}
	return strconv.Quote(fmt.Sprint(v))
}

// Config is exo.toml (shared, committed) merged with .exo/local.toml
// (per-machine, gitignored).
type Config struct {
	Root     string            `json:"root"`
	Machine  string            `json:"machine"`
	Listen   string            `json:"-"`
	Token    string            `json:"-"`
	Roster   []RosterSlot      `json:"roster"`
	Peers    map[string]string `json:"peers"`
	Decay    float64           `json:"decay_per_week"`
	Levels   int               `json:"levels"`
	Ideas    int               `json:"ideas"`
	OCURL    string            `json:"-"`
	OCPass   string            `json:"-"`
	OCPort   int               `json:"-"`
	OCBinary string            `json:"-"`
}

type RosterSlot struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

func (r RosterSlot) Ref() map[string]string {
	return map[string]string{"providerID": r.Provider, "id": r.Model}
}

func loadConfig(root string) *Config {
	shared := readTOML(filepath.Join(root, "exo.toml"))
	local := readTOML(filepath.Join(root, ".exo", "local.toml"))
	host, _ := os.Hostname()
	host = strings.ToLower(strings.Split(host, ".")[0])
	c := &Config{
		Root:     root,
		Machine:  local.Str("machine", host),
		Listen:   local.Str("listen", "127.0.0.1:7777"),
		Token:    local.Str("token", os.Getenv("EXO_TOKEN")),
		Peers:    shared.Prefixed("peer"),
		Decay:    shared.Num("decay_per_week", 1),
		Levels:   int(shared.Num("view.levels", 4)),
		Ideas:    int(shared.Num("view.ideas", 5)),
		OCURL:    local.Str("opencode_url", ""),
		OCPass:   local.Str("opencode_password", ""),
		OCPort:   int(local.Num("opencode_port", 4097)),
		OCBinary: local.Str("opencode_bin", "opencode"),
	}
	for k, v := range local.Prefixed("peer") {
		c.Peers[k] = v
	}
	names := shared.List("roster_names")
	for i, m := range shared.List("roster") {
		prov, model, _ := strings.Cut(m, "/")
		name := fmt.Sprintf("%d", i+1)
		if i < len(names) {
			name = names[i]
		}
		c.Roster = append(c.Roster, RosterSlot{name, prov, model})
	}
	return c
}

// findRoot walks up from dir to the directory holding exo.toml. Inside a fork
// worktree (.exo/wt/<name>) it still resolves to the main root, so the CLI
// works from wherever an agent happens to be.
func findRoot(dir string) (string, error) {
	dir, _ = filepath.Abs(dir)
	if i := strings.Index(dir, string(filepath.Separator)+".exo"+string(filepath.Separator)+"wt"+string(filepath.Separator)); i >= 0 {
		return dir[:i], nil
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "exo.toml")); err == nil {
			return d, nil
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("no exo.toml above %s (run `exo init`)", dir)
		}
	}
}
