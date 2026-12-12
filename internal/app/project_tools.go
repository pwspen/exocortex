package app

// Checks run with the toolchains a project's mise.toml tools table declares.
// Before the steps, exo installs them through its mise and puts their bin
// folders first on the steps' PATH, so a pinned Go, Node, uv or Rust appears
// on its own and "X is not installed" is left for tools the table doesn't
// name. The age rule holds here as for any dependency: a version tagged under
// a week ago is left out, and the tools check reports it. See docs/commands.md.

import (
	"context"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// installProjectTools installs the exact, old enough tools the project's
// configs declare and returns their bin folders, with what went wrong, if
// anything, for the result's warnings. Only tools the catalog knows are
// installed: others are the project's to run through its tasks.
func (a *App) installProjectTools(dir, root string, catalog []Toolchain, timeout time.Duration) ([]string, string) {
	set := projectCommands(dir, root)
	var specs []string
	for _, d := range set.Tools {
		if toolchainForTool(catalog, d.Name) == nil || !exactVersion.MatchString(d.Version) {
			continue
		}
		if tag, ok := toolTags[d.Name]; ok && a.deps != nil {
			if err := a.deps.CheckTag(strings.Split(tag.repo, "/")[0], strings.Split(tag.repo, "/")[1], tag.prefix+d.Version); err != nil {
				continue
			}
		}
		specs = append(specs, d.Name+"@"+d.Version)
	}
	if len(specs) == 0 {
		return nil, ""
	}
	mise, err := miseBinary(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, mise, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "MISE_YES=1", "MISE_TRUSTED_CONFIG_PATHS="+strings.Join(trustedPaths(dir), string(os.PathListSeparator)))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	started := time.Now()
	var warn string
	if out, err := run(append([]string{"install"}, specs...)...); err != nil {
		warn = "Couldn't install " + strings.Join(specs, ", ") + " from the tools table: " + strings.TrimSpace(tail(out, installTail))
	}
	log.Printf("timing operation=checks phase=tools tools=%s elapsed=%s", strings.Join(specs, ","), time.Since(started).Round(time.Millisecond))
	out, err := run("bin-paths")
	if err != nil {
		return nil, strings.TrimSpace(warn + "\nmise bin-paths: " + strings.TrimSpace(tail(out, installTail)))
	}
	var paths []string
	for line := range strings.SplitSeq(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, warn
}
