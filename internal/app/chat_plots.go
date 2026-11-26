package app

// Interactive chat plots. An agent writes a *.plot.json spec in its worktree
// and embeds it like an image; capture validates it, drops fields the UI
// doesn't draw and stores it beside the chat's images. See plots.md.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	plotSuffix        = ".plot.json"
	chatPlotMaxSeries = 50
	chatPlotMaxPoints = 1_000_000
	chatPlotMaxText   = 200
)

var chatPlotKinds = []string{"", "line", "points", "bars"}

type plotAxis struct {
	Label string `json:"label,omitempty"`
	Log   bool   `json:"log,omitempty"`
	// Time and Values apply to x only: Unix seconds and a shared x for every series.
	Time   bool       `json:"time,omitempty"`
	Values []*float64 `json:"values,omitempty"`
}

type plotSeries struct {
	Name string     `json:"name"`
	Kind string     `json:"kind,omitempty"`
	X    []*float64 `json:"x,omitempty"`
	Y    []*float64 `json:"y"`
}

type plotSpec struct {
	Title  string       `json:"title,omitempty"`
	Kind   string       `json:"kind,omitempty"`
	X      plotAxis     `json:"x"`
	Y      plotAxis     `json:"y"`
	Series []plotSeries `json:"series"`
}

func isPlotPath(path string) bool { return strings.HasSuffix(strings.ToLower(path), plotSuffix) }

// normalizePlot returns the canonical form of a spec, or why it can't be drawn.
func normalizePlot(data []byte) ([]byte, error) {
	var p plotSpec
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("plot is not valid JSON: %w", err)
	}
	if len(p.Series) == 0 || len(p.Series) > chatPlotMaxSeries {
		return nil, fmt.Errorf("plot needs 1 to %d series", chatPlotMaxSeries)
	}
	if !validPlotKind(p.Kind) {
		return nil, fmt.Errorf("unknown plot kind %q", p.Kind)
	}
	p.Title, p.X.Label, p.Y.Label = plotText(p.Title), plotText(p.X.Label), plotText(p.Y.Label)
	p.Y.Time, p.Y.Values = false, nil
	if slices.Contains(p.X.Values, nil) {
		return nil, errors.New("shared x values can't be null")
	}
	points := 0
	for i := range p.Series {
		s := &p.Series[i]
		if s.Name = plotText(s.Name); s.Name == "" {
			s.Name = fmt.Sprintf("Series %d", i+1)
		}
		if !validPlotKind(s.Kind) {
			return nil, fmt.Errorf("series %q has unknown kind %q", s.Name, s.Kind)
		}
		if slices.Contains(s.X, nil) {
			return nil, fmt.Errorf("series %q has a null x value", s.Name)
		}
		if len(s.Y) == 0 {
			return nil, fmt.Errorf("series %q has no y values", s.Name)
		}
		if x := len(s.X); x == 0 && p.X.Values != nil && len(p.X.Values) != len(s.Y) || x != 0 && x != len(s.Y) {
			return nil, fmt.Errorf("series %q has %d y values but a different number of x values", s.Name, len(s.Y))
		}
		points += len(s.Y)
	}
	if points > chatPlotMaxPoints {
		return nil, fmt.Errorf("plot has %d points; the limit is %d", points, chatPlotMaxPoints)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func validPlotKind(kind string) bool {
	return slices.Contains(chatPlotKinds, kind)
}

func plotText(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > chatPlotMaxText {
		return string(r[:chatPlotMaxText])
	}
	return s
}

func savePlot(dir string, data []byte) (string, error) {
	spec, err := normalizePlot(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(spec)
	name := hex.EncodeToString(sum[:8]) + plotSuffix
	path := filepath.Join(dir, "images", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return name, os.WriteFile(path, spec, 0o600)
}
