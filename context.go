package main

// The context tray: what a person attaches to a message, on top of the README
// stack. Items are rendered into the message they're sent with, never into the
// system prompt, so they sit in the history at a fixed place and the prompt
// cache keeps working when a chat resumes or a file changes later.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ContextItem is one attachment. Kind is "map", a symbol map of the project's
// code, or "file", whose Path is relative to the repo root.
type ContextItem struct {
	Kind   string `json:"kind"`
	Path   string `json:"path,omitempty"`
	Label  string `json:"label,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Err    string `json:"err,omitempty"`
}

const (
	maxAttachedFile = 200 << 10
	// maxMapLine is the longest source line the file map reads past.
	maxMapLine = 1 << 20
	// maxMapChars keeps the map a small part of a chat's first prompt. Past it the
	// map drops symbols and lists files only.
	maxMapChars = 24000
)

// estTokens is a rough count, about four characters per token.
func estTokens(s string) int { return (len(s) + 3) / 4 }

// renderContext reads each item from the worktree at top and returns the text
// to put before the message, with labels and sizes filled in. scope is the
// project folder, where the agent works.
func renderContext(top, scope string, items []ContextItem) (string, []ContextItem) {
	var b strings.Builder
	var out []ContextItem
	for _, it := range items {
		body, err := contextBody(top, scope, &it)
		if err != nil {
			it.Err = err.Error()
			out = append(out, it)
			continue
		}
		it.Tokens = estTokens(body)
		out = append(out, it)
		b.WriteString(body)
	}
	if b.Len() == 0 {
		return "", out
	}
	return "<context note=\"Attached by the person to this message, as of now. Files may change after.\">\n" +
		b.String() + "</context>\n\n", out
}

func contextBody(top, scope string, it *ContextItem) (string, error) {
	switch it.Kind {
	case "map":
		it.Label = "File map"
		m, err := fileMap(top, scope)
		if err != nil {
			return "", err
		}
		return "<file-map note=\"Top-level symbols with line numbers, paths relative to your working folder. Tests are left out.\">\n" +
			m + "</file-map>\n", nil
	case "file":
		rel := path.Clean(filepath.ToSlash(it.Path))
		if rel == "." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
			return "", errors.New("not a file in this repo")
		}
		it.Path, it.Label = rel, rel
		root, err := os.OpenRoot(top)
		if err != nil {
			return "", err
		}
		defer root.Close()
		st, err := root.Lstat(rel)
		if err != nil || !st.Mode().IsRegular() {
			return "", errors.New("not a file in this repo")
		}
		if st.Size() > maxAttachedFile {
			return "", fmt.Errorf("too large to attach (%d KB)", st.Size()>>10)
		}
		data, err := root.ReadFile(rel)
		if err != nil {
			return "", err
		}
		if bytes.IndexByte(data[:min(len(data), sniffBytes)], 0) >= 0 {
			return "", errors.New("binary file")
		}
		return fmt.Sprintf("<file path=%q>\n%s\n</file>\n", rel, strings.TrimRight(string(data), "\n")), nil
	}
	return "", fmt.Errorf("unknown item %q", it.Kind)
}

var symbolRes = map[string][]*regexp.Regexp{
	"Go": {
		regexp.MustCompile(`^func (?:\(\w*\s*\*?(\w+)(?:\[[^\]]*\])?\) )?(\w+)`),
		regexp.MustCompile(`^type (\w+)`),
	},
	"TypeScript": {regexp.MustCompile(`^(?:export )?(?:default )?(?:declare )?(?:async )?(?:function\*?|class|interface|type|enum|const) (\w+)`)},
	"Python":     {regexp.MustCompile(`^(?:async )?(?:def|class) (\w+)`)},
	"Rust": {
		regexp.MustCompile(`^(?:pub(?:\([^)]*\))? )?(?:async )?(?:fn|struct|enum|trait|type|mod) (\w+)`),
		regexp.MustCompile(`^impl(?:<[^>]*>)? (?:\w+ for )?(\w+)`),
	},
}

func init() { symbolRes["JavaScript"] = symbolRes["TypeScript"] }

// fileMap lists every code file under scope with its line count and top-level
// symbols, so an agent can open the right lines instead of whole files.
func fileMap(top, scope string) (string, error) {
	files, err := listFiles(top)
	if err != nil {
		return "", err
	}
	scope = path.Clean(filepath.ToSlash(scope))
	var full, bare strings.Builder
	for _, f := range files {
		lang := countsAsCode(f)
		rel := f
		if scope != "." {
			var ok bool
			if rel, ok = strings.CutPrefix(f, scope+"/"); !ok {
				continue
			}
		}
		if lang == "" {
			continue
		}
		lines, syms := fileSymbols(filepath.Join(top, f), symbolRes[lang])
		fmt.Fprintf(&bare, "%s (%d lines)\n", rel, lines)
		fmt.Fprintf(&full, "%s (%d lines)", rel, lines)
		if len(syms) > 0 {
			full.WriteString(": " + strings.Join(syms, ", "))
		}
		full.WriteString("\n")
	}
	if full.Len() <= maxMapChars {
		return full.String(), nil
	}
	if bare.Len() <= maxMapChars {
		return bare.String(), nil
	}
	cut := bare.String()[:maxMapChars]
	return cut[:strings.LastIndexByte(cut, '\n')+1] + "[cut: too many files]\n", nil
}

func fileSymbols(file string, res []*regexp.Regexp) (int, []string) {
	f, err := os.Open(file)
	if err != nil {
		return 0, nil
	}
	defer f.Close()
	var syms []string
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxMapLine)
	for sc.Scan() {
		n++
		line := sc.Text()
		for _, re := range res {
			if m := re.FindStringSubmatch(line); m != nil {
				name := m[len(m)-1]
				if len(m) == 3 && m[1] != "" {
					name = m[1] + "." + name
				}
				syms = append(syms, fmt.Sprintf("%s %d", name, n))
				break
			}
		}
	}
	return n, syms
}

// contextDir is where a chat's items are read from: its worktree while open,
// or the project's checkout for a chat that hasn't started.
func (a *App) contextDir(project, chat string) (top, scope string, err error) {
	p, ok := a.project(project)
	if chat != "" {
		c, found := a.chat(chat)
		if !found || !c.open() {
			return "", "", errors.New("no such chat")
		}
		p, ok = a.project(c.Project)
		if !ok {
			return "", "", errors.New("no such project")
		}
		return c.Worktree, p.Path, nil
	}
	if !ok {
		return "", "", errors.New("no such project")
	}
	top, err = gitLine(p.Repo, "rev-parse", "--show-toplevel")
	return top, p.Path, err
}

// ContextPreview sizes a tray before sending. For a chat that hasn't started it
// also sizes the README stack and guide, which go in the system prompt.
func (a *App) ContextPreview(project, chat string, items []ContextItem) (map[string]any, error) {
	top, scope, err := a.contextDir(project, chat)
	if err != nil {
		return nil, err
	}
	_, out := renderContext(top, scope, items)
	res := map[string]any{"items": out}
	if chat == "" {
		p, _ := a.project(project)
		stack, seen := readmeStack(top, filepath.ToSlash(p.Path), nil)
		var folders []string
		for dir := range seen {
			folders = append(folders, dir)
		}
		res["readmes"] = map[string]any{"tokens": estTokens(agentGuide(p) + stack), "folders": folders}
	}
	return res, nil
}
