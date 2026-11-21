package app

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"exocortex/internal/deps"
)

const playwrightVersion = "0.0.85"

// playwrightMCP runs as a stdio child of the adapter, in the same filesystem
// and network namespace as the app under test.
func playwrightMCP(home, chat, dir, mcp string) error {
	if chat == "" || chat == "." || chat == ".." || filepath.Base(chat) != chat {
		return fmt.Errorf("invalid Playwright chat ID")
	}
	u, err := url.Parse(mcp)
	if err != nil || u.Port() == "" {
		return fmt.Errorf("Playwright needs exo's listen port")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return fmt.Errorf("Playwright MCP requires Node.js: %w", err)
	}
	tool := "/opt/exo/playwright"
	if _, err := os.Stat(filepath.Join(tool, "node_modules", "@playwright", "mcp", "cli.js")); err != nil {
		tool = filepath.Join(home, "tools", "playwright", playwrightVersion)
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "PLAYWRIGHT_") || strings.Contains(strings.SplitN(kv, "=", 2)[0], "_MCP_TOKEN")
	})
	env = append(env, "PLAYWRIGHT_BROWSERS_PATH="+filepath.Join(tool, "browsers"))
	if tool != "/opt/exo/playwright" {
		if err := installPlaywright(tool, node, env); err != nil {
			return err
		}
	}
	shells, err := fs.Glob(os.DirFS(tool), "browsers/chromium_headless_shell-*/chrome-*/chrome-headless-shell")
	if err != nil || len(shells) != 1 {
		return fmt.Errorf("Playwright's pinned headless Chromium is missing or ambiguous under %s", tool)
	}
	out := filepath.Join(home, "playwright", chat)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	// Match the port across host aliases, including host.containers.internal.
	// Playwright's routing filter is a guard against accidental navigation.
	return syscall.Exec(node, []string{node, filepath.Join(tool, "node_modules", "@playwright", "mcp", "cli.js"),
		"--browser", "chromium", "--executable-path", filepath.Join(tool, shells[0]), "--headless", "--isolated", "--block-service-workers", "--caps", "vision",
		"--blocked-origins", "*:" + u.Port(), "--ignore-roots", "--file-paths", "absolute", "--output-dir", out}, env)
}

func installPlaywright(dir, node string, env []string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "install.lock"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	ready := filepath.Join(dir, "installed")
	if _, err := os.Stat(ready); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, args := range [][]string{
		{"npm", "install", "--ignore-scripts", "--save-exact", fmt.Sprintf("--min-release-age=%d", deps.MinAgeDays), "@playwright/mcp@" + playwrightVersion},
		{node, filepath.Join(dir, "node_modules", "playwright", "cli.js"), "install", "--only-shell", "chromium"},
	} {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("install Playwright MCP: %w: %s", err, tail(string(out), installTail))
		}
	}
	return os.WriteFile(ready, nil, 0o600)
}
