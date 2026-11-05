package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileMap(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app/main.go", "package main\n\ntype App struct{}\n\nfunc (a *App) run() {}\n\nfunc main() {}\n")
	write("app/ui.tsx", "import x from 'y';\nexport function View() {}\nconst limit = 3;\n")
	write("app/main_test.go", "package main\n")
	write("other/x.py", "def f():\n  pass\n")
	if _, err := git(dir, "init", "-q"); err != nil {
		t.Skip("no git")
	}
	m, err := fileMap(dir, "app")
	if err != nil {
		t.Fatal(err)
	}
	want := "main.go (7 lines): App 3, App.run 5, main 7\nui.tsx (3 lines): View 2, limit 3\n"
	if m != want {
		t.Fatalf("got %q", m)
	}
	text, items := renderContext(dir, "app", []ContextItem{{Kind: "file", Path: "other/x.py"}, {Kind: "file", Path: "../etc/passwd"}})
	if !strings.Contains(text, `<file path="other/x.py">`) || items[0].Tokens == 0 || items[1].Err == "" {
		t.Fatalf("got %q %+v", text, items)
	}
}
