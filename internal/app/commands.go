package app

// Project commands are tasks in the project's mise.toml: one named verb that
// the person at a shell, the agent reading the repo and exo supervising it
// all run the same way, from one manifest that can also pin the project's
// tools and env. exo reads the config in the project folder and the repo
// root, as mise does. Standard commands are the ones exo itself runs and
// writes into new projects; preview, the project's web interface, is the
// first. A task is plain shell, so a repo needs no mise to be used by hand:
// mise is a dependency of exo's machines only, on Home and in the sandbox
// image. See docs/commands.md.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// miseVersion was published 2026-12-04, the newest release at least a
	// week old when picked. Bump it with the checksums below and the sandbox
	// image together.
	miseVersion = "2026.12.3"
	miseRelease = "https://github.com/jdx/mise/releases/download/v" + miseVersion + "/mise-v" + miseVersion + "-"

	commandPreview = "preview"
	checkCommands  = "commands"
	checkTools     = "tools"
)

// miseChecksums are the release tarballs by target, so Home gets the same
// mise the sandbox image holds.
var miseChecksums = map[string]string{
	"linux-arm64": "a6233fc2a0bec749f10c578c565c1c5a6418b34e905724b671288f69ab3dd21d",
	"linux-x64":   "6bf81f3b5697e84af967aa94ebce9cc848ef5f1975216f19c1f211c6f476a172",
	"macos-arm64": "133fb88f530eb3a3e2a7637f5a568c7ea5b683c7a49f391be39fcb8f4b3e98c7",
	"macos-x64":   "cc9e11554fc3ea92e6613087759d96eb34220868df14121784d8ae2018e000c4",
}

// exoEnv are the variables exo sets when it runs a command. A project's env
// table would override them, so the check warns when it names one.
var exoEnv = []string{"PORT", "HOST"}

// standardCommand is one exo runs and writes into new projects.
type standardCommand struct {
	Name string
	// Doc is the comment above the task, Description its mise description
	// and Run its shell line.
	Doc, Description, Run string
	// Why is what exo does with it, for the check's advice, and Contract
	// what the task must do, for agents.
	Why, Contract string
}

var standardCommands = []standardCommand{{
	Name:        commandPreview,
	Doc:         "exo sets PORT and HOST and runs this per chat; by hand: PORT=8000 HOST=127.0.0.1 mise run preview",
	Description: "Serve the project's web interface on $HOST:$PORT",
	Run:         `echo "no web interface yet: replace this line with the command that serves on $HOST:$PORT" >&2; exit 1`,
	Why:         "the project's web interface, which exo runs per chat and publishes on your tailnet",
	Contract:    "serves the project's web interface on $HOST:$PORT, which exo sets",
}}

// commandContracts lists the standard commands and what each must do, for the
// check policy agents get.
func commandContracts() string {
	var parts []string
	for _, s := range standardCommands {
		parts = append(parts, s.Name+" ("+s.Contract+")")
	}
	return strings.Join(parts, "; ")
}

// miseConfigs are the config files mise reads in a folder, in the order exo
// prefers when writing. taskDirs hold file tasks, executables named for them.
var (
	miseConfigs = []string{"mise.toml", ".mise.toml", filepath.Join(".mise", "config.toml"), filepath.Join(".config", "mise", "config.toml"), filepath.Join(".config", "mise.toml")}
	taskDirs    = []string{"mise-tasks", ".mise-tasks", filepath.Join(".mise", "tasks"), filepath.Join(".config", "mise", "tasks")}
)

// commandSet is what a project's mise configs define: the files, the task
// names, the tools with their versions, and the exo variables its env tables
// would override.
type commandSet struct {
	Files   []string
	Names   []string
	Tools   []toolDecl
	EnvOver []string
}

// toolDecl is one entry of a tools table.
type toolDecl struct {
	Name, Version, File string
}

func (s commandSet) has(name string) bool { return slices.Contains(s.Names, name) }

// missing is the standard commands the project lacks.
func (s commandSet) missing() []standardCommand {
	var out []standardCommand
	for _, c := range standardCommands {
		if !s.has(c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// miseTOML is the part of a mise config exo reads.
type miseTOML struct {
	Tasks map[string]any `toml:"tasks"`
	Env   map[string]any `toml:"env"`
	Tools map[string]any `toml:"tools"`
}

// miseConfig is what one config file says.
type miseConfig struct {
	Names, Env []string
	Tools      []toolDecl
}

// readMise reads one config's task names, tools and env keys. Running tasks
// is mise's job; this is for knowing what is there without a process.
func readMise(path string) (miseConfig, error) {
	var cfg miseTOML
	var out miseConfig
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return out, err
	}
	for name := range cfg.Tasks {
		out.Names = append(out.Names, name)
	}
	for key := range cfg.Env {
		if slices.Contains(exoEnv, key) {
			out.Env = append(out.Env, key)
		}
	}
	for name, v := range cfg.Tools {
		out.Tools = append(out.Tools, toolDecl{Name: name, Version: toolVersion(v), File: path})
	}
	slices.Sort(out.Names)
	slices.Sort(out.Env)
	slices.SortFunc(out.Tools, func(a, b toolDecl) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// toolVersion reads the version a tools entry asks for: a string, the first
// of a list, or a table's version key.
func toolVersion(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 {
			return toolVersion(v[0])
		}
	case map[string]any:
		return toolVersion(v["version"])
	}
	return ""
}

// projectCommands is what the project folder and the repo root define
// together, as mise merges them, with the project folder's files first.
func projectCommands(dir, root string) commandSet {
	var set commandSet
	folders := []string{dir}
	if filepath.Clean(root) != filepath.Clean(dir) {
		folders = append(folders, root)
	}
	add := func(names ...string) {
		for _, n := range names {
			if !slices.Contains(set.Names, n) {
				set.Names = append(set.Names, n)
			}
		}
	}
	for _, folder := range folders {
		for _, name := range miseConfigs {
			path := filepath.Join(folder, name)
			if fi, err := os.Stat(path); err != nil || fi.IsDir() {
				continue
			}
			set.Files = append(set.Files, path)
			cfg, err := readMise(path)
			if err != nil {
				continue
			}
			add(cfg.Names...)
			for _, k := range cfg.Env {
				if !slices.Contains(set.EnvOver, k) {
					set.EnvOver = append(set.EnvOver, k)
				}
			}
			for _, t := range cfg.Tools {
				if !slices.ContainsFunc(set.Tools, func(d toolDecl) bool { return d.Name == t.Name }) {
					set.Tools = append(set.Tools, t)
				}
			}
		}
		for _, d := range taskDirs {
			entries, err := os.ReadDir(filepath.Join(folder, d))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() {
					add(e.Name())
				}
			}
		}
	}
	return set
}

// projectRoot is the repo root a project folder sits in.
func projectRoot(dir string, p Project) string {
	if p.Path == "" || p.Path == "." {
		return dir
	}
	return filepath.Clean(strings.TrimSuffix(dir, string(filepath.Separator)+filepath.Clean(p.Path)))
}

// commandStub is a standard command's text, as written into mise.toml.
func commandStub(c standardCommand) string {
	return fmt.Sprintf("# %s\n[tasks.%s]\ndescription = %q\nrun = '%s'\n", c.Doc, c.Name, c.Description, c.Run)
}

// scaffoldCommands adds the standard commands a project lacks to its
// mise.toml, creating one in the project folder when neither it nor the repo
// root has a config. It never changes a task that exists. It reports the
// file it wrote.
func scaffoldCommands(dir, root string) (string, error) {
	set := projectCommands(dir, root)
	missing := set.missing()
	if len(missing) == 0 {
		return "", nil
	}
	var path, text string
	if len(set.Files) == 0 {
		path = filepath.Join(dir, miseConfigs[0])
		text = "# Project commands, tools and env that exo, agents and you share. See exo's docs/commands.md.\n"
	} else {
		path = set.Files[0]
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		text = string(b)
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
	}
	for _, c := range missing {
		text += "\n" + commandStub(c)
	}
	return path, os.WriteFile(path, []byte(text), 0o644)
}

// commandsStep is the advisory check: it passes always and says which
// standard commands the project lacks, and which exo variables its env table
// would override, so the standard is visible without blocking.
func commandsStep(dir, root string) CheckStep {
	set := projectCommands(dir, root)
	var lines []string
	for _, c := range set.missing() {
		lines = append(lines, fmt.Sprintf("Add a %s task for %s:\n%s", c.Name, c.Why, commandStub(c)))
	}
	out := ""
	if len(lines) > 0 {
		where := "a mise.toml in the project folder"
		if len(set.Files) > 0 {
			where = set.Files[0]
		}
		out = "Advisory. Missing from " + where + ":\n" + strings.Join(lines, "\n")
	}
	if len(set.EnvOver) > 0 {
		out = strings.TrimSpace(out + "\nAdvisory. The env table sets " + strings.Join(set.EnvOver, ", ") +
			", which would override the values exo passes when it runs a task; leave them to exo.")
	}
	return CheckStep{Step: checkCommands, OK: true, Output: out}
}

// miseTarget is the release build for this machine.
func miseTarget(goos, goarch string) (string, error) {
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[goarch]
	os := map[string]string{"linux": "linux", "darwin": "macos"}[goos]
	if arch == "" || os == "" {
		return "", fmt.Errorf("no mise release for %s/%s; install mise yourself and put it on PATH", goos, goarch)
	}
	return os + "-" + arch, nil
}

// misePath is where exo installs its pinned mise, by version so a bump installs anew.
func misePath() string { return filepath.Join(toolsDir(), "mise", miseVersion, "mise") }

var miseMu sync.Mutex

// miseBinary is the mise a command runs with: exo's pinned one once
// installed, else one already on PATH, else the pinned release downloaded
// now and checked against its checksum.
func miseBinary(goos, goarch string) (string, error) {
	miseMu.Lock()
	defer miseMu.Unlock()
	bin := misePath()
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if found, err := exec.LookPath("mise"); err == nil {
		return found, nil
	}
	target, err := miseTarget(goos, goarch)
	if err != nil {
		return "", err
	}
	if err := installMise(miseRelease+target+".tar.gz", miseChecksums[target], bin); err != nil {
		return "", fmt.Errorf("install mise %s: %w", miseVersion, err)
	}
	return bin, nil
}

// uvVersion is the uv exo's own Python tooling runs under: SkyPilot and the
// local decision models. The sandbox image copies the same release.
const uvVersion = "0.11.4"

// miseTool installs tool@version through exo's mise when it isn't yet, and
// returns the path of its executable. Tools exo needs itself come from here,
// so one pinned mise verifies every download instead of a fetcher per tool.
func miseTool(ctx context.Context, tool, version string) (string, error) {
	mise, err := miseBinary(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	spec := tool + "@" + version
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, mise, args...)
		cmd.Env = append(os.Environ(), "MISE_YES=1")
		out, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("mise %s: %w: %s", strings.Join(args, " "), err, tail(string(exit.Stderr), installTail))
		}
		return strings.TrimSpace(string(out)), err
	}
	if _, err := run("install", spec); err != nil {
		return "", err
	}
	return run("which", tool, "--tool", spec)
}

// installMise fetches a release tarball to disk, checks it, and keeps its
// mise binary. The tarballs are tens of megabytes, so they never sit in memory.
func installMise(url, sum, bin string) error {
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	tgz := bin + ".tar.gz"
	defer os.Remove(tgz)
	if err := download(url, tgz, sum); err != nil {
		return err
	}
	out, err := exec.Command("tar", "-xzf", tgz, "-O", "mise/bin/mise").Output()
	if err != nil || len(out) == 0 {
		return fmt.Errorf("the release holds no mise binary: %v", err)
	}
	tmp := bin + ".tmp"
	if err := os.WriteFile(tmp, out, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, bin)
}

// download writes url to path and checks its sha256.
func download(url, path, sum string) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("the download's checksum doesn't match the pinned release")
	}
	return nil
}

// startCommand starts a project command in the chat's sandbox at dir with env
// added, through the supervisor inside, which the caller stops by closing
// stdin. On Home that needs mise here first.
func (a *App) startCommand(c Chat, dir string, env []string, name string) (*exec.Cmd, error) {
	sb := a.sandbox(c)
	if !sb.Contained() {
		if _, err := miseBinary(runtime.GOOS, runtime.GOARCH); err != nil {
			return nil, err
		}
	}
	exo, err := sb.Exo()
	if err != nil {
		return nil, err
	}
	return sb.Command(c, dir, env, exo, "command", name)
}

// commandCLI is `exo command <name>`, run inside a chat's sandbox in the
// project folder. It runs the task with mise in its own process group and
// ends the group when stdin closes, which is how the exo outside stops it:
// killing a `podman exec` client leaves the process inside running. The
// worktree's configs are trusted, since the chat already runs their code.
func commandCLI(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: exo command <name>")
	}
	mise, err := miseBinary(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cmd := exec.Command(mise, "run", args[0])
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "MISE_YES=1", "MISE_TRUSTED_CONFIG_PATHS="+strings.Join(trustedPaths(cwd), string(os.PathListSeparator)))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	gone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(gone)
	}()
	select {
	case err := <-exited:
		return err
	case <-gone:
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
	return nil
}

// trustedPaths is the folder a command runs in and its ancestors up to the
// repo root, where mise looks for configs.
func trustedPaths(dir string) []string {
	paths := []string{dir}
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return paths
		}
		parent := filepath.Dir(d)
		if parent == d {
			return paths
		}
		d = parent
		paths = append(paths, d)
	}
}
