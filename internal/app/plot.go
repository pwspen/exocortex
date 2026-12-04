package app

// A LOC plot a repo can embed in its README. It's opt-in: exo only writes it for
// a project whose README references loc.svg. It goes inside the commit it
// describes, so it never needs a follow-up commit and works in private repos,
// where an image URL from outside the repo wouldn't. It only runs on the base
// branch, so parallel chats can't conflict over it.

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	plotFile = "loc.svg"
	// plotMaxPoints thins long histories. A line this wide can't show more.
	plotMaxPoints = 400
)

var plotRefRe = regexp.MustCompile(`(\]\(\s*|src=["'])(\./)?loc\.svg[\s)"'#?]`)

func wantsPlot(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "README.md"))
	return err == nil && plotRefRe.Match(b)
}

func commaInt(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return commaInt(n) + " " + word + "s"
}

// niceStep picks a 1, 2 or 5 step giving about three gridlines.
func niceStep(maxValue int) int {
	if maxValue <= 3 {
		return 1
	}
	rough := float64(maxValue) / 3
	mag := math.Pow(10, math.Floor(math.Log10(rough)))
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= rough {
			return int(m * mag)
		}
	}
	return int(10 * mag)
}

type plotPoint struct {
	commit int // 1-based position in history
	total  int
	at     int // index in the points drawn
}

// thin keeps at most limit points, always the first and last.
func thin(points []plotPoint, limit int) []plotPoint {
	if len(points) <= limit {
		return points
	}
	out := make([]plotPoint, 0, limit)
	for i := range limit - 1 {
		out = append(out, points[i*(len(points)-1)/(limit-1)])
	}
	return append(out, points[len(points)-1])
}

// otherLang collects languages too small for their own line.
const otherLang = "Other"

// langSlots gives each language a fixed palette color, so it looks the same in
// every project. web/src/project.tsx keeps the same table.
var langSlots = map[string]int{
	"Go": 1, "TypeScript": 2, "Python": 3, "JavaScript": 4, "Rust": 5, "CSS": 6, "HTML": 7, "Shell": 8,
	"C": 5, "C++": 6, "Java": 7, "Kotlin": 8, "Swift": 1, "Ruby": 2, "SQL": 3,
}

// langLines picks the languages that get a line: those that ever reach 2% of
// the peak total, largest last value first, then Other for the rest. A project
// with one language gets none, since its line would be the total's.
func langLines(points []LOCPoint) []string {
	peak, top := 0, map[string]int{}
	for _, p := range points {
		peak = max(peak, p.Total)
		for l, n := range p.ByLang {
			top[l] = max(top[l], n)
		}
	}
	var shown []string
	other := false
	for l, n := range top {
		if n*50 >= peak && n > 0 {
			shown = append(shown, l)
		} else if n > 0 {
			other = true
		}
	}
	last := points[len(points)-1].ByLang
	sort.Slice(shown, func(i, j int) bool {
		if last[shown[i]] != last[shown[j]] {
			return last[shown[i]] > last[shown[j]]
		}
		return shown[i] < shown[j]
	})
	if other {
		shown = append(shown, otherLang)
	}
	if len(shown) < 2 {
		return nil
	}
	return shown
}

// langCount is one line's value at a commit; Other is whatever the shown
// languages leave of the total.
func langCount(p LOCPoint, lang string, shown []string) int {
	if lang != otherLang {
		return p.ByLang[lang]
	}
	n := p.Total
	for _, l := range shown {
		n -= p.ByLang[l]
	}
	return n
}

// langPalette is light and dark strokes for slots 1 to 8, matching the
// --lang-N tokens in web/src/base.css. Other is the last.
var langPalette = [][2]string{
	{"#0e8a9a", "#4cc3d1"}, {"#7b4fd0", "#ad8cf0"}, {"#b8860b", "#e2b84e"}, {"#4f8a2a", "#8fc65a"},
	{"#c8553b", "#ee8a6f"}, {"#c2408a", "#ea7dbb"}, {"#8a6a45", "#c4a27a"}, {"#5d6b7a", "#9aa8b6"},
	{"#aaa59c", "#6a665f"},
}

// langColors is the line styles for one color scheme.
func langColors(dark bool) string {
	var b strings.Builder
	if !dark {
		b.WriteString(".lang{fill:none;stroke-width:1.5;stroke-linejoin:round;stroke-linecap:round}.key{stroke-width:3;stroke-linecap:round}")
	}
	for i, c := range langPalette {
		class := fmt.Sprintf("l%d", i+1)
		if i == len(langPalette)-1 {
			class = "lo"
		}
		color := c[0]
		if dark {
			color = c[1]
		}
		fmt.Fprintf(&b, ".%s{stroke:%s}", class, color)
	}
	return b.String()
}

func langClass(lang string) string {
	if s, ok := langSlots[lang]; ok {
		return fmt.Sprintf("l%d", s)
	}
	return "lo"
}

// renderLOC draws the plot. Its colors are CSS, so it follows the viewer's light
// or dark mode. The panel is opaque, because a page's theme can differ from the
// system's and the text has to stay readable on its own background.
func renderLOC(points []LOCPoint) []byte {
	const (
		w, h        = 720, 240
		left, right = 56, 24
		bottom      = 30
		plotW       = w - left - right
		fonts       = `-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif`
		axisY       = h - bottom
		title       = "Lines of code"
	)
	langs := langLines(points)
	top := 56
	if langs != nil {
		top = 72 // room for the legend
	}
	plotH := float64(h - top - bottom)
	pts := make([]plotPoint, len(points))
	maxTotal := 0
	for i, p := range points {
		// Sampled histories carry each commit's real position.
		n := p.N
		if n == 0 {
			n = i + 1
		}
		pts[i] = plotPoint{n, p.Total, i}
		maxTotal = max(maxTotal, p.Total)
	}
	step := niceStep(maxTotal)
	ceiling := max((maxTotal+step-1)/step*step, step)
	first, last := pts[0], pts[len(pts)-1]
	x := func(c int) float64 {
		if last.commit == first.commit {
			return left + plotW/2
		}
		return left + float64(c-first.commit)/float64(last.commit-first.commit)*plotW
	}
	y := func(v int) float64 { return float64(axisY) - float64(v)/float64(ceiling)*plotH }
	date := func(i int) string { return time.UnixMilli(points[i].Time).UTC().Format("Jan 2, 2006") }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-label="%s: %s across %s">`,
		w, h, w, h, title, commaInt(last.total), plural(last.commit, "commit"))
	fmt.Fprintf(&b, `<style>text{font-family:%s;font-size:12px;fill:#5f5b54}.panel{fill:#fff;stroke:#e2dfd8}.head{font-size:14px;font-weight:600;fill:#23211e}.value{font-size:20px;font-weight:600;fill:#23211e}.grid{stroke:#ebe8e2}.base{stroke:#c9c5bc}.line{fill:none;stroke:#2f62cc;stroke-width:2;stroke-linejoin:round;stroke-linecap:round}.mark{fill:#2f62cc;stroke:#fff;stroke-width:2}%s@media (prefers-color-scheme:dark){text{fill:#a5a097}.panel{fill:#1d1c19;stroke:#35332f}.head,.value{fill:#ece9e3}.grid{stroke:#2e2c28}.base{stroke:#4a4741}.line{stroke:#5a8de8}.mark{fill:#5a8de8;stroke:#1d1c19}%s}</style>`, fonts, langColors(false), langColors(true))
	fmt.Fprintf(&b, `<rect class="panel" x="0.5" y="0.5" width="%d" height="%d" rx="8"/>`, w-1, h-1)
	fmt.Fprintf(&b, `<text class="head" x="16" y="28">%s</text>`, title)
	fmt.Fprintf(&b, `<text class="value" x="%d" y="30" text-anchor="end">%s</text>`, w-16, commaInt(last.total))
	for v := 0; v <= ceiling; v += step {
		class := "grid"
		if v == 0 {
			class = "base"
		}
		fmt.Fprintf(&b, `<line class="%s" x1="%d" x2="%d" y1="%.1f" y2="%.1f"/>`, class, left, w-right, y(v), y(v))
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" text-anchor="end">%s</text>`, left-8, y(v)+4, commaInt(v))
	}
	thinned := thin(pts, plotMaxPoints)
	line := func(value func(p plotPoint) int) string {
		var path strings.Builder
		for i, p := range thinned {
			cmd := "L"
			if i == 0 {
				cmd = "M"
			}
			fmt.Fprintf(&path, "%s%.1f %.1f", cmd, x(p.commit), y(value(p)))
		}
		return path.String()
	}
	if langs != nil {
		// Counts in the legend when they fit, at about 6.6px a character.
		label := func(l string, counts bool) string {
			if counts {
				return l + " " + commaInt(langCount(points[len(points)-1], l, langs))
			}
			return l
		}
		counts, width := true, 0.0
		for _, l := range langs {
			width += 26 + 6.6*float64(len(label(l, true)))
		}
		if width > w-32 {
			counts = false
		}
		lx := 16.0
		for _, l := range langs {
			text := label(l, counts)
			fmt.Fprintf(&b, `<line class="key %s" x1="%.1f" x2="%.1f" y1="47" y2="47"/>`, langClass(l), lx, lx+10)
			fmt.Fprintf(&b, `<text x="%.1f" y="51">%s</text>`, lx+14, text)
			lx += 26 + 6.6*float64(len(text))
		}
	}
	if len(pts) > 1 {
		for _, l := range langs {
			d := line(func(p plotPoint) int { return langCount(points[p.at], l, langs) })
			fmt.Fprintf(&b, `<path class="lang %s" d="%s"/>`, langClass(l), d)
		}
		fmt.Fprintf(&b, `<path class="line" d="%s"/>`, line(func(p plotPoint) int { return p.total }))
		fmt.Fprintf(&b, `<text x="%d" y="%d">Commit %s, %s</text>`, left, h-10, commaInt(first.commit), date(0))
	}
	fmt.Fprintf(&b, `<circle class="mark" cx="%.1f" cy="%.1f" r="5"/>`, x(last.commit), y(last.total))
	fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end">Commit %s, %s</text>`, w-right, h-10, commaInt(last.commit), date(len(points)-1))
	b.WriteString("</svg>\n")
	return []byte(b.String())
}

// projectCommits drops commits that didn't change a monorepo project's total,
// which are mostly other projects' work.
func projectCommits(p Project, points []LOCPoint) []LOCPoint {
	if p.Path == "." {
		return points
	}
	var out []LOCPoint
	for i, pt := range points {
		if i == 0 || pt.Total != points[i-1].Total {
			out = append(out, pt)
		}
	}
	return out
}

// writePlot updates the file and returns the paths git needs to stage, or none
// if nothing changed.
func writePlot(p Project, dir string, points []LOCPoint) ([]string, error) {
	points = projectCommits(p, points)
	if len(points) == 0 {
		return nil, errors.New("no commits to plot")
	}
	svg := renderLOC(points)
	path := filepath.Join(dir, plotFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, svg) {
		return nil, nil
	}
	if err := os.WriteFile(path, svg, 0o644); err != nil {
		return nil, err
	}
	files := []string{plotFile}
	// Tells GitHub to collapse it in diffs.
	attrs := filepath.Join(dir, ".gitattributes")
	b, err := os.ReadFile(attrs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if !bytes.Contains(b, []byte(plotFile)) {
		if len(b) > 0 && b[len(b)-1] != '\n' {
			b = append(b, '\n')
		}
		if err := os.WriteFile(attrs, append(b, plotFile+" linguist-generated\n"...), 0o644); err != nil {
			return nil, err
		}
		files = append(files, ".gitattributes")
	}
	return files, nil
}

// plotOnCommit runs in the pre-commit hook. The commit doesn't exist yet, so the
// last point comes from the staged tree. index is the file git is committing
// from, which isn't the usual one for a commit of named paths. Only counted
// history is drawn; the server backfills the rest, so a commit stays quick.
func (a *App) plotOnCommit(p Project, top, index string) error {
	if cur, err := gitLine(top, "symbolic-ref", "--short", "HEAD"); err != nil || cur != p.Base {
		return nil
	}
	dir := filepath.Join(top, p.Path)
	if !wantsPlot(dir) {
		return nil
	}
	env := indexEnv(index)
	staged := func() (string, error) {
		root, err := gitEnv(top, env, "write-tree")
		if err != nil {
			return "", err
		}
		trees, err := subtrees(p, []string{root})
		if err != nil || trees[0] == "" {
			return "", err
		}
		return trees[0], nil
	}
	tree, err := staged()
	if err != nil || tree == "" {
		return err
	}
	head, err := gitLine(top, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	h, err := a.loc.History(p, head)
	if err != nil {
		return err
	}
	n, counted, err := a.loc.count(p.Repo, tree)
	if err != nil {
		return err
	}
	pending := LOCPoint{Commit: tree, N: h.commits + 1, Time: nowMs(), Total: n.Total, ByLang: n.ByLang}
	files, err := writePlot(p, dir, append(h.points, pending))
	if err != nil || len(files) == 0 {
		return err
	}
	if _, err = gitEnv(dir, env, append([]string{"add", "--"}, files...)...); err != nil {
		return err
	}
	// The plot isn't code, so the tree it lands in counts the same.
	if tree, err = staged(); err == nil && tree != "" {
		err = a.loc.remember(tree, n, counted)
	}
	return err
}

// plotOnMerge amends the plot into the last commit of a chat about to land and
// returns the new tip. Amending changes the commit's id but not its LOC. A
// failure here only means a stale plot, so the merge carries on.
func (a *App) plotOnMerge(p Project, worktree, sha string) string {
	dir := filepath.Join(worktree, p.Path)
	if !wantsPlot(dir) {
		return sha
	}
	// With nothing to land, amending would rewrite the base's own commit.
	if n, err := gitLine(worktree, "rev-list", "--count", p.Base+".."+sha, "--"); err != nil || n == "0" {
		return sha
	}
	h, err := a.loc.History(p, sha)
	var n locCount
	var counted map[string]int
	if err == nil && len(h.missing) > 0 && h.missing[len(h.missing)-1].sha == sha {
		// The landing commit is new. Older gaps fill in the background.
		landing := h.missing[len(h.missing)-1]
		if n, counted, err = a.loc.count(p.Repo, landing.tree); err == nil {
			h.points = append(h.points, landing.point(n))
			h.missing = h.missing[:len(h.missing)-1]
		}
	} else if err == nil && len(h.points) > 0 {
		last := h.points[len(h.points)-1]
		n = locCount{Total: last.Total, ByLang: last.ByLang}
		counted, _ = a.loc.files(last.tree)
	}
	if err == nil {
		a.fillLOC(p, h.missing, "")
		var files []string
		if files, err = writePlot(p, dir, h.points); err == nil && len(files) > 0 {
			if _, err = git(dir, append([]string{"add", "--"}, files...)...); err == nil {
				_, err = git(worktree, append(p.Commits.exoConfig(), "commit", "-q", "--amend", "--no-edit", "--no-verify")...)
			}
		}
	}
	if err != nil {
		log.Printf("LOC plot for %s: %v", p.Name, err)
		return sha
	}
	tip, err := gitLine(worktree, "rev-parse", "HEAD")
	if err != nil {
		return sha
	}
	if trees, err := subtrees(p, []string{tip}); err == nil && trees[0] != "" && counted != nil {
		_ = a.loc.remember(trees[0], n, counted)
	}
	return tip
}
