package app

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func series(totals ...int) []LOCPoint {
	out := make([]LOCPoint, len(totals))
	for i, n := range totals {
		out[i] = LOCPoint{Total: n, Time: int64(i+1) * 86400000}
	}
	return out
}

func validXML(t *testing.T, b []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		if _, err := dec.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("bad svg: %v", err)
		}
	}
}

func TestRenderLOC(t *testing.T) {
	cases := map[string][]LOCPoint{
		"one commit": series(12),
		"empty repo": series(0),
		"all zero":   series(0, 0, 0),
		"normal":     series(10, 250, 1200, 900),
		"large":      series(1, 2500000),
	}
	for name, pts := range cases {
		out := renderLOC(pts)
		validXML(t, out)
		if !bytes.Equal(out, renderLOC(pts)) {
			t.Errorf("%s: output differs between runs", name)
		}
		if bytes.Contains(out, []byte("NaN")) || bytes.Contains(out, []byte("Inf")) {
			t.Errorf("%s: bad number in %s", name, out)
		}
	}
	out := string(renderLOC(series(10, 1234)))
	for _, want := range []string{"1,234", "Commit 2", "2 commits", "prefers-color-scheme"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(string(renderLOC(series(5))), "<path") {
		t.Error("one commit can't draw a line")
	}
}

func TestLangLines(t *testing.T) {
	pt := func(langs map[string]int) LOCPoint {
		p := LOCPoint{ByLang: langs}
		for _, n := range langs {
			p.Total += n
		}
		return p
	}
	pts := []LOCPoint{pt(map[string]int{"Go": 100}), pt(map[string]int{"Go": 900, "TypeScript": 1000, "CSS": 10, "Shell": 5})}
	got := langLines(pts)
	if strings.Join(got, ",") != "TypeScript,Go,Other" {
		t.Fatalf("got %v", got)
	}
	if n := langCount(pts[1], otherLang, got); n != 15 {
		t.Errorf("other = %d", n)
	}
	if langLines([]LOCPoint{pt(map[string]int{"Go": 5})}) != nil {
		t.Error("one language needs no lines of its own")
	}
	out := renderLOC(pts)
	validXML(t, out)
	for _, want := range []string{`class="lang l2"`, `class="lang l1"`, `class="lang lo"`, "TypeScript 1,000", "Other 15"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("missing %q", want)
		}
	}
	if bytes.Contains(renderLOC(series(1, 2)), []byte(`class="lang`)) {
		t.Error("no languages, no language lines")
	}
}

func TestThin(t *testing.T) {
	var pts []plotPoint
	for i := range 5000 {
		pts = append(pts, plotPoint{commit: i + 1, total: i})
	}
	got := thin(pts, 400)
	if len(got) != 400 || got[0].commit != 1 || got[399].commit != 5000 {
		t.Errorf("len %d first %v last %v", len(got), got[0], got[len(got)-1])
	}
	if len(thin(pts[:10], 400)) != 10 {
		t.Error("short history should be untouched")
	}
}

func TestNiceStep(t *testing.T) {
	for maxValue, want := range map[int]int{0: 1, 3: 1, 10: 5, 16: 10, 1234: 500, 4800: 2000, 2500000: 1000000} {
		if got := niceStep(maxValue); got != want {
			t.Errorf("niceStep(%d) = %d, want %d", maxValue, got, want)
		}
	}
}

func TestWantsPlot(t *testing.T) {
	cases := map[string]bool{
		"![Lines of code](loc.svg)":     true,
		"![x](./loc.svg)":               true,
		`<img src="loc.svg" width=400>`: true,
		"see loc.svg for details":       false,
		"![x](other-loc.svg)":           false,
		"![x](loc.svg.bak)":             false,
		"no plot here":                  false,
	}
	for body, want := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := wantsPlot(dir); got != want {
			t.Errorf("%q: got %v", body, got)
		}
	}
	if wantsPlot(t.TempDir()) {
		t.Error("no README can't opt in")
	}
}

func TestProjectCommits(t *testing.T) {
	pts := series(5, 5, 9, 9, 4)
	if got := projectCommits(Project{Path: "."}, pts); len(got) != 5 {
		t.Errorf("whole repo keeps every commit: %d", len(got))
	}
	if got := projectCommits(Project{Path: "alpha"}, pts); len(got) != 3 || got[2].Total != 4 {
		t.Errorf("monorepo project: %v", got)
	}
}

func TestWritePlotMarksGenerated(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.png binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Project{Path: "."}
	files, err := writePlot(p, dir, series(1, 2))
	if err != nil || len(files) != 2 {
		t.Fatalf("%v %v", files, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".gitattributes"))
	if string(b) != "*.png binary\nloc.svg linguist-generated\n" {
		t.Errorf("%q", b)
	}
	if files, err := writePlot(p, dir, series(1, 2)); err != nil || len(files) != 0 {
		t.Errorf("unchanged plot should stage nothing: %v %v", files, err)
	}
	if files, err := writePlot(p, dir, series(1, 3)); err != nil || len(files) != 1 {
		t.Errorf("attribute line should be added once: %v %v", files, err)
	}
}

// A sampled history keeps each commit's real number on the axis and in the label.
func TestRenderLOCSampled(t *testing.T) {
	pts := []LOCPoint{{N: 1, Total: 10, Time: 86400000}, {N: 512, Total: 900, Time: 2 * 86400000}, {N: 1000, Total: 1234, Time: 3 * 86400000}}
	out := string(renderLOC(pts))
	for _, want := range []string{"Commit 1,000", "1,000 commits", "1,234"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	validXML(t, []byte(out))
}
