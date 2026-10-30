package main

// The tree: every directory is a node. A node.toml (optional) gives it a
// stable id and settings; README.md gives it a description. Everything shown
// in the views is computed on read from the filesystem and git, so nothing
// derived is ever committed (no index file to conflict on).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Node struct {
	Key      string  `json:"key"`  // "." / "a/b" in main checkout, "@fork:a/b" inside a fork
	Path     string  `json:"path"` // repo-relative path ("" = root)
	WS       string  `json:"ws,omitempty"`
	Name     string  `json:"name"`
	ID       string  `json:"id"`
	Kind     string  `json:"kind"` // dir | fork
	Status   string  `json:"status,omitempty"`
	Files    int     `json:"files"`
	LOC      int     `json:"loc"`
	Chats    int     `json:"chats"`
	Chats7d  int     `json:"chats7d"`
	Last     int64   `json:"last"` // unix ms of last activity (commit, dirty edit, chat)
	Inactive bool    `json:"inactive,omitempty"`
	Readme   string  `json:"readme,omitempty"`
	Meta     TOML    `json:"meta,omitempty"`
	Children []*Node `json:"children,omitempty"`
}

func nodeKey(ws, p string) string {
	if p == "" {
		p = "."
	}
	if ws == "" {
		return p
	}
	return "@" + ws + ":" + p
}

func parseKey(k string) (ws, p string) {
	if strings.HasPrefix(k, "@") {
		ws, p, _ = strings.Cut(k[1:], ":")
	} else {
		p = k
	}
	if p == "." {
		p = ""
	}
	return
}

// wsDir is the checkout a workspace lives in: the root, or a fork worktree.
func (a *App) wsDir(ws string) string {
	if ws == "" {
		return a.cfg.Root
	}
	return filepath.Join(a.cfg.Root, ".exo", "wt", ws)
}

func (a *App) keyDir(k string) string {
	ws, p := parseKey(k)
	return filepath.Join(a.wsDir(ws), filepath.FromSlash(p))
}

// dirKey maps an absolute directory (e.g. an OpenCode session's location)
// back to a node key, or "" if it is outside the tree.
func (a *App) dirKey(dir string) string {
	rel, err := filepath.Rel(a.cfg.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rest, ok := strings.CutPrefix(rel, ".exo/wt/"); ok {
		ws, p, _ := strings.Cut(rest, "/")
		return nodeKey(ws, p)
	}
	if rel == "." {
		rel = ""
	}
	return nodeKey("", rel)
}

// --- per-file caches (keyed by abs path, invalidated by mtime+size) ---

type fileStat struct {
	mod  int64
	size int64
	loc  int
	chat *ChatInfo
}

func (a *App) cachedStat(abs string, fi os.FileInfo) *fileStat {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, ok := a.files[abs]; ok && c.mod == fi.ModTime().UnixNano() && c.size == fi.Size() {
		return c
	}
	c := &fileStat{mod: fi.ModTime().UnixNano(), size: fi.Size()}
	a.files[abs] = c
	return c
}

func countLOC(abs string, size int64) int {
	if size > 2<<20 {
		return 0
	}
	b, err := os.ReadFile(abs)
	if err != nil || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
		return 0 // unreadable or binary
	}
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// ChatInfo is the header of an exported chat log plus its message times.
type ChatInfo struct {
	Session string  `json:"session"`
	Title   string  `json:"title"`
	Machine string  `json:"machine"`
	Node    string  `json:"node"`
	Parent  string  `json:"parent,omitempty"`
	ForkAt  string  `json:"fork_at,omitempty"`
	Created int64   `json:"created"`
	Updated int64   `json:"updated"`
	Model   string  `json:"model,omitempty"`
	Msgs    int     `json:"msgs"`
	Times   []int64 `json:"-"`
	File    string  `json:"file"`
}

func readChatInfo(abs string) *ChatInfo {
	f, err := os.Open(abs)
	if err != nil {
		return nil
	}
	defer f.Close()
	ci := &ChatInfo{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	first := true
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if first {
			first = false
			json.Unmarshal(sc.Bytes(), ci)
			continue
		}
		if t, ok := m["time"].(float64); ok {
			ci.Times = append(ci.Times, int64(t))
			ci.Updated = max(ci.Updated, int64(t))
		}
		if mo, ok := m["model"].(string); ok && mo != "" {
			ci.Model = mo
		}
		ci.Msgs++
	}
	return ci
}

// --- scanning ---

func gitFiles(dir, under string) []string {
	if under == "" {
		under = "."
	}
	out, _ := git(dir, "ls-files", "-co", "--exclude-standard", "-z", "--", under)
	var fs []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			fs = append(fs, f)
		}
	}
	return fs
}

func gitDirty(dir, under string) map[string]bool {
	if under == "" {
		under = "."
	}
	out, _ := git(dir, "status", "--porcelain", "-z", "--untracked-files=all", "--", under)
	d := map[string]bool{}
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if len(p) < 4 {
			continue
		}
		d[p[3:]] = true
		if p[0] == 'R' || p[0] == 'C' {
			i++ // rename source follows
		}
	}
	return d
}

func splitSpecial(f string) (owner, kind string) {
	segs := strings.Split(f, "/")
	for i, s := range segs {
		if s == ".chats" || s == ".metrics" {
			return strings.Join(segs[:i], "/"), s
		}
	}
	return "", ""
}

// scanWS scans the subtree `under` of a workspace into nodes.
func (a *App) scanWS(ws, under string, hist *History) *Node {
	dir := a.wsDir(ws)
	nodes := map[string]*Node{}
	var get func(p string) *Node
	get = func(p string) *Node {
		if n, ok := nodes[p]; ok {
			return n
		}
		name := path.Base(p)
		if p == "" {
			name = filepath.Base(a.cfg.Root)
		}
		n := &Node{Key: nodeKey(ws, p), Path: p, WS: ws, Name: name, ID: "p:" + p, Kind: "dir"}
		nodes[p] = n
		if p != under {
			parent := path.Dir(p)
			if parent == "." {
				parent = ""
			}
			pn := get(parent)
			pn.Children = append(pn.Children, n)
		}
		return n
	}
	root := get(under)
	dirty := gitDirty(dir, under)
	weekAgo := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	for _, f := range gitFiles(dir, under) {
		abs := filepath.Join(dir, filepath.FromSlash(f))
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			continue
		}
		owner, special := splitSpecial(f)
		if special == ".metrics" {
			continue
		}
		if special == ".chats" {
			if !strings.HasSuffix(f, ".jsonl") {
				continue
			}
			c := a.cachedStat(abs, fi)
			if c.chat == nil {
				c.chat = readChatInfo(abs)
			}
			if c.chat == nil {
				continue
			}
			n := get(owner)
			n.Chats++
			if c.chat.Created > weekAgo {
				n.Chats7d++
			}
			n.Last = max(n.Last, c.chat.Updated)
			continue
		}
		parent := path.Dir(f)
		if parent == "." {
			parent = ""
		}
		n := get(parent)
		n.Files++
		c := a.cachedStat(abs, fi)
		if c.loc == 0 && c.size > 0 {
			c.loc = countLOC(abs, c.size)
		}
		n.LOC += c.loc
		if dirty[f] {
			n.Last = max(n.Last, fi.ModTime().UnixMilli())
		}
		switch path.Base(f) {
		case "node.toml":
			n.Meta = readTOML(abs)
			if id := n.Meta.Str("id", ""); id != "" {
				n.ID = id
			}
		case "README.md":
			n.Readme = readmeTitle(abs)
		}
	}
	if hist != nil {
		for p, n := range nodes {
			n.Last = max(n.Last, hist.last[p]*1000)
		}
	}
	rollup(root, a.cfg.Decay, weekAgo)
	return root
}

func readmeTitle(abs string) string {
	b, _ := os.ReadFile(abs)
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
			return l
		}
	}
	return ""
}

func rollup(n *Node, decay float64, weekAgo int64) {
	sort.Slice(n.Children, func(i, j int) bool { return n.Children[i].Name < n.Children[j].Name })
	for _, c := range n.Children {
		rollup(c, decay, weekAgo)
		n.Files += c.Files
		n.LOC += c.LOC
		n.Chats += c.Chats
		n.Chats7d += c.Chats7d
		n.Last = max(n.Last, c.Last)
	}
	switch n.Meta.Str("status", "") {
	case "inactive":
		n.Inactive = true
	case "active", "pinned":
	default:
		n.Inactive = n.Path != "" && float64(n.Chats7d) < decay && n.Last < weekAgo
	}
}

// Tree is the main checkout with every open fork grafted under the node it
// forked (and forks of forks under their parent fork), to any depth.
func (a *App) Tree() *Node {
	a.mu.Lock()
	if a.tree != nil && time.Since(a.treeAt) < 2*time.Second {
		t := a.tree
		a.mu.Unlock()
		return t
	}
	a.mu.Unlock()

	hist := a.History("")
	root := a.scanWS("", "", hist)
	index := map[string]*Node{}
	var walk func(n *Node)
	walk = func(n *Node) {
		index[n.Key] = n
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	forks := a.Forks()
	sort.Slice(forks, func(i, j int) bool { return len(forks[i].Name) < len(forks[j].Name) }) // parents first
	for _, f := range forks {
		if f.Status == "merged" || f.Status == "rejected" {
			continue
		}
		if _, err := os.Stat(a.wsDir(f.Name)); err != nil {
			continue
		}
		fn := a.scanWS(f.Name, f.Node, a.History(f.Name))
		fn.Kind, fn.Status = "fork", f.Status
		fn.Name = "⑂ " + f.Leaf()
		fn.Last = max(fn.Last, f.Created)
		fn.Inactive = false // open forks never decay; merge or reject them instead
		walk(fn)
		parentKey := nodeKey(f.Parent(), f.Node)
		if p, ok := index[parentKey]; ok {
			p.Children = append(p.Children, fn)
		} else if p, ok := index[nodeKey("", f.Node)]; ok {
			p.Children = append(p.Children, fn)
		}
	}
	// Re-roll so a fork's activity bubbles up into its ancestors' recency.
	var bubble func(n *Node) int64
	bubble = func(n *Node) int64 {
		for _, c := range n.Children {
			n.Last = max(n.Last, bubble(c))
		}
		return n.Last
	}
	bubble(root)

	a.mu.Lock()
	a.tree, a.treeAt = root, time.Now()
	a.mu.Unlock()
	return root
}

// --- history from git ---

type History struct {
	rev   string
	times map[string][]int64    // path -> commit times (unix s), ascending
	loc   map[string][][2]int64 // path -> (t, cumulative loc)
	last  map[string]int64
}

// History parses `git log --numstat` once per (workspace, head) and gives
// every directory its commit times and a cumulative-LOC series.
func (a *App) History(ws string) *History {
	dir := a.wsDir(ws)
	rangeSpec, under := "HEAD", "."
	if ws != "" {
		f, ok := a.Fork(ws)
		if !ok {
			return nil
		}
		rangeSpec, under = f.ParentBranch()+"..exo/"+f.Name, nonEmpty(f.Node, ".")
	}
	rev, _ := git(dir, "rev-parse", "HEAD")
	key := ws + "@" + strings.TrimSpace(rev)
	a.mu.Lock()
	if h, ok := a.hists[key]; ok {
		a.mu.Unlock()
		return h
	}
	a.mu.Unlock()

	h := &History{rev: key, times: map[string][]int64{}, loc: map[string][][2]int64{}, last: map[string]int64{}}
	out, _ := git(dir, "log", "--reverse", "--no-renames", "--format=%x01%ct", "--numstat", rangeSpec, "--", under)
	cum := map[string]int64{}
	var t int64
	touched := map[string]int64{}
	flush := func() {
		for p, d := range touched {
			cum[p] += d
			h.loc[p] = append(h.loc[p], [2]int64{t, cum[p]})
			if ts := h.times[p]; len(ts) == 0 || ts[len(ts)-1] != t {
				h.times[p] = append(h.times[p], t)
			}
			h.last[p] = t
		}
		touched = map[string]int64{}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "\x01") {
			flush()
			t, _ = strconv.ParseInt(line[1:], 10, 64)
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		if _, special := splitSpecial(parts[2]); special != "" {
			for _, d := range ancestors(parts[2]) {
				touched[d] += 0
			}
			continue
		}
		add, _ := strconv.ParseInt(parts[0], 10, 64)
		del, _ := strconv.ParseInt(parts[1], 10, 64)
		for _, d := range ancestors(parts[2]) {
			touched[d] += add - del
		}
	}
	flush()
	a.mu.Lock()
	a.hists[key] = h
	a.mu.Unlock()
	return h
}

// ancestors of "a/b/c.go" are "a/b", "a", "".
func ancestors(f string) []string {
	var out []string
	for d := path.Dir(f); ; d = path.Dir(d) {
		if d == "." || d == "/" {
			out = append(out, "")
			return out
		}
		out = append(out, d)
	}
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// ActivityTimes is per node key: every activity moment (commits and chat
// messages, rounded to the minute), for the time-front scrubber.
func (a *App) ActivityTimes() map[string][]int64 {
	out := map[string]map[int64]bool{}
	add := func(k string, t int64) {
		if out[k] == nil {
			out[k] = map[int64]bool{}
		}
		out[k][t/60000*60000] = true
	}
	addHist := func(ws string, h *History) {
		if h == nil {
			return
		}
		for p, ts := range h.times {
			for _, t := range ts {
				add(nodeKey(ws, p), t*1000)
			}
		}
	}
	addHist("", a.History(""))
	for _, f := range a.Forks() {
		if _, err := os.Stat(a.wsDir(f.Name)); err == nil {
			addHist(f.Name, a.History(f.Name))
		}
	}
	a.mu.Lock()
	for abs, c := range a.files {
		if c.chat == nil {
			continue
		}
		k := a.dirKey(filepath.Dir(filepath.Dir(filepath.Dir(abs))))
		if k == "" {
			continue
		}
		ws, p := parseKey(k)
		for _, t := range c.chat.Times {
			add(k, t)
			for _, anc := range ancestors(p + "/x") {
				add(nodeKey(ws, anc), t)
			}
		}
	}
	a.mu.Unlock()
	res := map[string][]int64{}
	for k, set := range out {
		ts := make([]int64, 0, len(set))
		for t := range set {
			ts = append(ts, t)
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
		if len(ts) > 600 {
			ts = ts[len(ts)-600:]
		}
		res[k] = ts
	}
	return res
}

// --- metrics: append-only, one file per machine, so merges never conflict ---

type Metric struct {
	T      int64   `json:"t"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Commit string  `json:"commit,omitempty"`
	Note   string  `json:"note,omitempty"`
	By     string  `json:"by,omitempty"`
}

func recordMetric(dir, machine string, m Metric) error {
	if m.T == 0 {
		m.T = time.Now().UnixMilli()
	}
	if m.Commit == "" {
		if c, err := git(dir, "rev-parse", "--short", "HEAD"); err == nil {
			m.Commit = strings.TrimSpace(c)
		}
	}
	p := filepath.Join(dir, ".metrics", machine+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(m)
	_, err = f.Write(append(b, '\n'))
	return err
}

func readMetrics(dir string) []Metric {
	var out []Metric
	files, _ := filepath.Glob(filepath.Join(dir, ".metrics", "*.jsonl"))
	for _, p := range files {
		b, _ := os.ReadFile(p)
		for _, l := range strings.Split(string(b), "\n") {
			var m Metric
			if json.Unmarshal([]byte(l), &m) == nil && m.Name != "" {
				out = append(out, m)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

// Series for one node: LOC over time plus every recorded metric, with one
// line per workspace (main + each fork of this node) so variants compare.
func (a *App) Series(key string) map[string]any {
	ws, p := parseKey(key)
	locs := map[string][][2]int64{}
	metrics := map[string]map[string][]Metric{}
	addWS := func(ws string) {
		label := nonEmpty(ws, "main")
		if h := a.History(ws); h != nil {
			series := h.loc[p]
			if f, ok := a.Fork(ws); ok {
				// Fork history only covers commits since the fork; anchor it so
				// its last point equals the fork's current size.
				var delta int64
				if len(series) > 0 {
					delta = series[len(series)-1][1]
				}
				base := int64(a.nodeLOC(nodeKey(ws, p))) - delta
				shifted := [][2]int64{{f.Created / 1000, base}}
				for _, pt := range series {
					shifted = append(shifted, [2]int64{pt[0], pt[1] + base})
				}
				series = shifted
			}
			locs[label] = series
		}
		f, isFork := a.Fork(ws)
		for _, m := range readMetrics(filepath.Join(a.wsDir(ws), filepath.FromSlash(p))) {
			if isFork && m.T < f.Created {
				continue // inherited from the parent; it is already on the parent's line
			}
			if metrics[m.Name] == nil {
				metrics[m.Name] = map[string][]Metric{}
			}
			metrics[m.Name][label] = append(metrics[m.Name][label], m)
		}
	}
	addWS(ws)
	if ws == "" {
		for _, f := range a.Forks() {
			if f.Node == p && f.Status != "merged" && f.Status != "rejected" {
				addWS(f.Name)
			}
		}
	}
	return map[string]any{"loc": locs, "metrics": metrics}
}

func (a *App) nodeLOC(key string) int {
	var find func(n *Node) int
	find = func(n *Node) int {
		if n.Key == key {
			return n.LOC
		}
		for _, c := range n.Children {
			if v := find(c); v >= 0 {
				return v
			}
		}
		return -1
	}
	return max(0, find(a.Tree()))
}
