package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installingMise puts a mise on PATH that logs its arguments and answers bin-paths
// with one folder, with no exo-installed mise under EXO_HOME to shadow it.
func installingMise(t *testing.T) string {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\n[ \"$1\" = bin-paths ] && echo /fake/go/bin\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return log
}

func TestInstallProjectToolsInstallsDeclaredTools(t *testing.T) {
	a := toolsApp(t)
	log := installingMise(t)
	dir := t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if paths, warn := a.installProjectTools(dir, dir, builtinToolchains, time.Minute); paths != nil || warn != "" {
		t.Errorf("no config: nothing to install, nothing to say: %v %q", paths, warn)
	}
	// Loose pins and tools no language claims are the tools check's to
	// report; only the exact Go is installed, and the paths come back.
	write("[tools]\ngo = \"1.27.3\"\nnode = \"latest\"\njq = \"1.7\"\n")
	paths, warn := a.installProjectTools(dir, dir, builtinToolchains, time.Minute)
	calls, _ := os.ReadFile(log)
	if warn != "" || len(paths) != 1 || paths[0] != "/fake/go/bin" || string(calls) != "install go@1.27.3\nbin-paths\n" {
		t.Errorf("paths %v warn %q calls %q", paths, warn, calls)
	}
	// A release under a week old is not installed, like any dependency.
	_ = os.Remove(log)
	write("[tools]\ngo = \"1.28.0\"\n")
	if paths, _ := a.installProjectTools(dir, dir, builtinToolchains, time.Minute); paths != nil {
		t.Errorf("a too-new tool is left out: %v", paths)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("mise ran with nothing to install")
	}
}

func TestToolEnvOrdersProjectToolsAfterTheRepo(t *testing.T) {
	t.Setenv("EXO_HOME", "/exo")
	t.Setenv("PATH", "/usr/bin")
	for _, kv := range toolEnv("/repo", []string{"/mise/go/bin"}, "/repo/web") {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			want := "/repo/web/node_modules/.bin:/repo/node_modules/.bin:/mise/go/bin:/exo/tools/node_modules/.bin:/usr/bin"
			if p != want {
				t.Errorf("got %s\nwant %s", p, want)
			}
			return
		}
	}
	t.Error("no PATH")
}
