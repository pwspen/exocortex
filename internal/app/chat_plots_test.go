package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapturePlot(t *testing.T) {
	work := t.TempDir()
	store := t.TempDir()
	spec := `{"title":" Loss ","color":"red","x":{"label":"step","values":[1,2,3]},"y":{"log":true,"time":true},
		"series":[{"name":"train","y":[0.9,null,0.2]},{"kind":"points","x":[1,3],"y":[1,0.5]}]}`
	if err := os.WriteFile(filepath.Join(work, "loss.plot.json"), []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	text := captureMessageImages(Chat{ID: "chat", Worktree: work}, store, "![loss](loss.plot.json)")
	name := strings.TrimSuffix(strings.TrimPrefix(text, "![loss](/api/chats/chat/images/"), ")")
	if !strings.HasSuffix(name, ".plot.json") || strings.Contains(name, "/") {
		t.Fatal(text)
	}
	saved, err := os.ReadFile(filepath.Join(store, "images", name))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"title":"Loss","x":{"label":"step","values":[1,2,3]},"y":{"log":true},"series":[{"name":"train","y":[0.9,null,0.2]},{"name":"Series 2","kind":"points","x":[1,3],"y":[1,0.5]}]}` + "\n"
	if string(saved) != want {
		t.Fatalf("saved %s", saved)
	}
}

func TestPlotRejectsUndrawable(t *testing.T) {
	for _, spec := range []string{
		`not json`,
		`{"series":[]}`,
		`{"kind":"pie","series":[{"y":[1]}]}`,
		`{"series":[{"y":[]}]}`,
		`{"series":[{"x":[1,2],"y":[1]}]}`,
		`{"x":{"values":[1,2]},"series":[{"y":[1]}]}`,
		`{"series":[{"x":[1,null],"y":[1,2]}]}`,
	} {
		if _, err := normalizePlot([]byte(spec)); err == nil {
			t.Errorf("accepted %s", spec)
		}
	}
}
