package app

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain isolates application state and Git from the caller. In particular,
// fixture hook installation must never overwrite the sandbox's shared hook.
func TestMain(m *testing.M) {
	// CLI tests opt in before isolation so they can exercise inherited Git state.
	if os.Getenv("EXO_TEST_CLI") == "1" {
		Main()
		os.Exit(0)
	}
	// Relay tests run this binary as a stdio MCP server; see mcp_relay_test.go.
	if os.Getenv("EXO_TEST_MCP") == "1" {
		fakeMCPServer()
		os.Exit(0)
	}
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "refusing CLI arguments in app test binary; CLI tests must set EXO_TEST_CLI=1")
		os.Exit(2)
	}

	dir, err := os.MkdirTemp("", "exo-test-")
	if err != nil {
		panic(err)
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_ = os.Setenv("EXO_HOME", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestTestMainIsolatesGitHooks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"environment", "parameters", "global", "system"} {
		t.Run(source, func(t *testing.T) {
			root := t.TempDir()
			hooks := filepath.Join(root, "hooks")
			if err := os.MkdirAll(hooks, 0o755); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(root, "hook-ran")
			hook := filepath.Join(hooks, "pre-commit")
			// A harmless exo-owned hook detects both execution and replacement.
			script := []byte(fmt.Sprintf("#!/bin/sh\n# Added by exo\necho ran > %q\n", marker))
			if err := os.WriteFile(hook, script, 0o755); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, "gitconfig")
			if err := os.WriteFile(config, fmt.Appendf(nil, "[core]\n\thooksPath = %q\n", hooks), 0o600); err != nil {
				t.Fatal(err)
			}
			env := os.Environ()
			switch source {
			case "environment":
				env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks,
					"GIT_DIR="+filepath.Join(root, "missing.git"), "GIT_INDEX_FILE="+filepath.Join(root, "missing-index"))
			case "parameters":
				env = append(env, "GIT_CONFIG_PARAMETERS='core.hooksPath="+hooks+"'")
			case "global":
				env = append(env, "GIT_CONFIG_GLOBAL="+config)
			case "system":
				env = append(env, "GIT_CONFIG_NOSYSTEM=0", "GIT_CONFIG_SYSTEM="+config)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			// This fixture creates a project and installs its hook. Run only this
			// test, so a regression cannot recursively launch the whole suite.
			cmd := exec.CommandContext(ctx, self, "-test.run=^TestCreateProject$", "-test.v")
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(out, []byte("--- PASS: TestCreateProject")) {
				t.Fatalf("isolated fixture: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(hook); err != nil || !bytes.Equal(got, script) {
				t.Fatalf("inherited hook was changed: %q (%v)", got, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("fixture ran the inherited hook: %v", err)
			}
		})
	}
}

func TestTestBinaryRejectsCLIArguments(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The filter makes even a broken guard safe: it can only run a pure test.
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestGithubRepo$", "-test.v", "check", "--hook")
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
		t.Fatalf("expected CLI invocation to be refused: %v\n%s", err, out)
	}
	if !bytes.Contains(out, []byte("CLI tests must set EXO_TEST_CLI=1")) || bytes.Contains(out, []byte("=== RUN")) {
		t.Fatalf("expected refusal before any tests ran:\n%s", out)
	}
}
