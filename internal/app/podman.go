package app

// The container sandbox, through Podman's command line, which Docker's
// matches closely enough that adding Docker is mostly a different binary and
// user mapping. Each chat gets a long-lived container, exo-<chat id>, that
// commands run in with `exec`. It mounts:
//
//   - the worktree, read-write, except its .git file, which says where git is;
//   - the repo's git folder writable, so git can take packed-refs.lock to
//     delete refs and rerere can record, but for what makes git run commands
//     or look elsewhere when exo runs git out here (see gitMounts);
//   - a folder holding a Linux build of exo, for Claude Code's hooks and exo's
//     checks, which a rebuild of exo can update under running containers;
//   - a private EXO_HOME holding only this repo's projects, the README cache,
//     Claude Code's sessions and Codex's state, but never your Codex login;
//   - this repo's preview export directory, read-only;
//   - a private /tmp in memory, for temp files and per-run caches;
//   - a shared volume for Go, uv and npm caches, which lives in the container
//     VM, not on your disk.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
	"exocortex/sandbox"
)

const cacheVolume = "exo-cache"

type ociSandbox struct {
	tool string

	mu    sync.Mutex
	chats map[string]*sync.Mutex // serializes Start per chat

	imageMu  sync.Mutex
	building bool
	buildErr string

	exoMu  sync.Mutex
	exoBin string // the folder exoDir copied exo into, once per run

	netOnce    sync.Once
	netCmd     string // Podman's rootless network command, on Linux
	netVersion string
}

func newOCI(tool string) *ociSandbox {
	return &ociSandbox{tool: tool, chats: map[string]*sync.Mutex{}}
}

// bin finds the tool. Podman's macOS installer puts it outside the usual PATH.
func (o *ociSandbox) bin() (string, error) {
	if p, err := exec.LookPath(o.tool); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/opt/podman/bin", "/opt/homebrew/bin", "/usr/local/bin"} {
		p := filepath.Join(dir, o.tool)
		if st, err := os.Stat(p); err == nil && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s isn't installed", o.tool)
}

// run runs the tool and returns its trimmed output.
func (o *ociSandbox) run(args ...string) (string, error) {
	bin, err := o.bin()
	if err != nil {
		return "", err
	}
	var out, errb bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", o.tool, args[0], err, tail(errb.String(), 600))
	}
	return strings.TrimSpace(out.String()), nil
}

func containerName(id string) string { return "exo-" + id }

// image is named by the Containerfile's content, so a new exo with a changed
// file builds a new image and running chats keep theirs.
func image() string {
	sum := sha256.Sum256(sandbox.Containerfile)
	return "localhost/exo-sandbox:" + hex.EncodeToString(sum[:6])
}

// ensureImage builds the image unless it exists. Concurrent callers wait.
func (o *ociSandbox) ensureImage() error {
	o.imageMu.Lock()
	defer o.imageMu.Unlock()
	if _, err := o.run("image", "exists", image()); err == nil {
		o.buildErr = ""
		return nil
	}
	dir, err := os.MkdirTemp("", "exo-image-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), sandbox.Containerfile, 0o644); err != nil {
		return err
	}
	o.building = true
	defer func() { o.building = false }()
	logPath := filepath.Join(sandboxDir(), "build.log")
	if err := os.MkdirAll(sandboxDir(), 0o700); err != nil {
		return err
	}
	logf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer logf.Close()
	bin, err := o.bin()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "build", "-t", image(), dir)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Run(); err != nil {
		b, _ := os.ReadFile(logPath)
		o.buildErr = fmt.Sprintf("building the sandbox image failed: %v\n%s", err, tail(string(b), 1500))
		return errors.New(o.buildErr)
	}
	o.buildErr = ""
	return nil
}

// status is for settings: whether a chat could start in a container now.
func (o *ociSandbox) status() (bool, string) {
	// Linux runs containers directly; only macOS and Windows need Podman's VM,
	// and `podman machine` on Linux builds a nested VM exo would never use.
	linux := runtime.GOOS == "linux"
	if _, err := o.bin(); err != nil {
		if linux {
			return false, fmt.Sprintf("%s isn't installed. Install it with your package manager (apt install podman, dnf install podman). It needs no podman machine on Linux.", o.tool)
		}
		return false, fmt.Sprintf("%s isn't installed. Install it from podman.io, then run podman machine init and podman machine start.", o.tool)
	}
	if _, err := o.run("info", "--format", "{{.Host.Arch}}"); err != nil {
		if linux {
			return false, fmt.Sprintf("%s isn't answering. Check podman info in a terminal; rootless Podman needs uidmap and an entry for you in /etc/subuid and /etc/subgid. It needs no podman machine on Linux.\n%v", o.tool, err)
		}
		return false, fmt.Sprintf("%s isn't answering. Start its VM with podman machine start.\n%v", o.tool, err)
	}
	if _, err := o.linuxExo(); err != nil {
		return false, err.Error()
	}
	o.imageMu.Lock()
	building, buildErr := o.building, o.buildErr
	o.imageMu.Unlock()
	if building {
		return false, "Building the sandbox image. This takes a few minutes, once."
	}
	if buildErr != "" {
		return false, buildErr
	}
	if _, err := o.run("image", "exists", image()); err != nil {
		return false, "The sandbox image isn't built yet. It builds when the first chat starts, or when you choose this again."
	}
	return true, "Ready." + gpuNote(runtime.GOOS, cdiSpecDirs, nvidiaDriverAt)
}

// linuxExo is the Linux build of exo for the VM's architecture, which the
// build task puts beside exo itself.
func (o *ociSandbox) linuxExo() (string, error) {
	arch, err := o.run("info", "--format", "{{.Host.Arch}}")
	if err != nil {
		return "", err
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	p := self + "-linux-" + arch
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%s is missing. Run mise run build, which builds it, and if exo runs as a service, ./setup-service.sh", p)
	}
	return p, nil
}

// exoDir is the folder containers mount at /opt/exo/bin, where the image links
// /opt/exo/exo. A build replaces the file beside exo, and a container that
// mounted that one file would be left with a deleted file; a file renamed into
// a mounted folder shows through. Copying once per run keeps the containers'
// exo the same version as the service.
func (o *ociSandbox) exoDir() (string, error) {
	o.exoMu.Lock()
	defer o.exoMu.Unlock()
	if o.exoBin != "" {
		return o.exoBin, nil
	}
	src, err := o.linuxExo()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(sandboxDir(), "bin")
	if err := replaceFile(src, dir, "exo"); err != nil {
		return "", fmt.Errorf("copy exo for containers: %w", err)
	}
	o.exoBin = dir
	return dir, nil
}

// replaceFile copies src to dir/name through a rename, so a container running
// the old file keeps it and the next exec gets the new one.
func replaceFile(src, dir, name string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func (o *ociSandbox) lock(id string) func() {
	o.mu.Lock()
	m := o.chats[id]
	if m == nil {
		m = &sync.Mutex{}
		o.chats[id] = m
	}
	o.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (o *ociSandbox) Start(c Chat, p Project) error {
	defer o.lock(c.ID)()
	// Existing containers keep the shared binary mount across service restarts.
	// Refresh it before either reuse path, not just when creating a container.
	if _, err := o.exoDir(); err != nil {
		return err
	}
	name := containerName(c.ID)
	switch running, err := o.run("container", "inspect", "--format", "{{.State.Running}}", name); {
	case err == nil && running == "true":
		return o.refreshCommitHook(name)
	case err == nil:
		if _, err = o.run("start", name); err != nil {
			return err
		}
		return o.refreshCommitHook(name)
	}
	if err := o.ensureImage(); err != nil {
		return err
	}
	args, err := o.createArgs(c, p)
	if err != nil {
		return err
	}
	// A file git has just replaced (a first worktree turns on worktreeConfig,
	// a rule change rewrites config.worktree) can be missing in Podman's VM for
	// several seconds, so wait for the VM's share to catch up.
	for try := 0; ; try++ {
		_, err = o.run(args...)
		if err == nil || try == 6 || !strings.Contains(err.Error(), "statfs") || !strings.Contains(err.Error(), "no such file") {
			return err
		}
		_, _ = o.run("rm", "-f", name)
		time.Sleep(3 * time.Second)
	}
}

// Reused containers predate image updates. Refresh these exo-owned hooks along
// with the binary so existing chats gain commit references and message checks
// without recreation.
func (o *ociSandbox) refreshCommitHook(name string) error {
	const script = "cat > /opt/exo/hooks/prepare-commit-msg <<'EXO_HOOK'\n#!/bin/sh\n# Added by exo.\nexec /opt/exo/exo commit-message \"$1\"\nEXO_HOOK\nchmod 755 /opt/exo/hooks/prepare-commit-msg\n" +
		"cat > /opt/exo/hooks/commit-msg <<'EXO_HOOK'\n#!/bin/sh\n# Added by exo. Skip once with: git commit --no-verify\nexec /opt/exo/exo check --message \"$1\"\nEXO_HOOK\nchmod 755 /opt/exo/hooks/commit-msg"
	// Root owns the hooks in the image, and --userns=keep-id on Linux makes the
	// container's default user you rather than root, so ask for root by name.
	_, err := o.run("exec", "--user", "0", name, "sh", "-c", script)
	return err
}

// createArgs is the `run` command for a chat's container. Mounting a file
// over a writable folder makes that one file read-only.
func (o *ociSandbox) createArgs(c Chat, p Project) ([]string, error) {
	exo, err := o.exoDir()
	if err != nil {
		return nil, err
	}
	common, err := gitLine(c.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	git, err := gitMounts(common, filepath.Join(common, "worktrees", filepath.Base(c.Worktree)))
	if err != nil {
		return nil, err
	}
	home := filepath.Join(sandboxDir(), c.ID)
	if err := o.prepareHome(home, p); err != nil {
		return nil, err
	}
	readmes := filepath.Dir(seenPath("x"))
	if err := os.MkdirAll(readmes, 0o700); err != nil {
		return nil, err
	}
	ro := func(path string) string { return path + ":" + path + ":ro" }
	rw := func(path string) string { return path + ":" + path }
	// Mount the directory so replacing the snapshot file is visible on the
	// next preview start, including when no export exists at container creation.
	preview := filepath.Dir(snapshotPath(filepath.Dir(common)))
	if err := os.MkdirAll(preview, 0o700); err != nil {
		return nil, err
	}
	mounts, err := containerMounts(p)
	if err != nil {
		return nil, err
	}
	args := []string{"run", "-d", "--name", containerName(c.ID), "--label", "exo.chat=" + c.ID, "--hostname", "exo-sandbox"}
	// The chat's preview port, published on Home's loopback only; exo maps it
	// on the tailnet itself when a preview comes up. See preview_server.go.
	if c.Port > 0 {
		args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:%d", c.Port, c.Port))
	}
	// What the chat may look at but not change comes first: Podman applies the
	// worktree and git mounts under the main checkout after it, so they stay writable.
	for _, m := range mounts {
		args = append(args, "-v", ro(m))
	}
	args = append(args,
		"-v", rw(c.Worktree), "-v", ro(filepath.Join(c.Worktree, ".git")),
		"-v", exo+":/opt/exo/bin:ro",
		"-v", ro(preview),
		"-v", home+":"+containerHome,
		"-v", readmes+":/exo-home/cache/readmes",
		"-v", cacheVolume+":/cache",
		"--tmpfs", "/tmp:rw,mode=1777",
	)
	args = append(args, git...)
	// Rootless Podman on Linux runs containers in your own user namespace, so
	// files the agent writes stay yours. In a VM, the VM's share maps them.
	if runtime.GOOS == "linux" {
		args = append(args, "--userns=keep-id")
	}
	args = append(args, o.networkArgs(runtime.GOOS)...)
	args = append(args, o.gpuArgs()...)
	return append(args, image()), nil
}

// gitMounts mounts the repo's common git folder writable, since deleting any
// ref rewrites packed-refs through packed-refs.lock beside it, and then puts
// read-only mounts, which Podman applies after their parents, over what can
// make exo's git out here run a command or read another folder's:
//
//   - config and config.worktree, for hooksPath, fsmonitor, filters, aliases
//     and includes;
//   - hooks and info, whose attributes pick filter and diff drivers;
//   - modules, the submodules' git folders with their own config and hooks;
//   - worktrees, so a chat can't edit another chat's git folder, with this
//     chat's folder writable again but for commondir and gitdir, which point
//     git elsewhere, and its config.worktree.
//
// Everything else is left writable as data git doesn't execute: objects,
// refs, logs, packed-refs, rr-cache, the main checkout's HEAD, index and
// merge state, and FETCH_HEAD and shallow. Refs were already writable, so an
// agent could always move branches. Missing paths are created first, since a
// mount needs a target and an agent mustn't be able to create one under the
// writable folder. File mounts hold the inode, so a container keeps the config
// it started with; containers made before this layout keep theirs until the
// chat closes.
func gitMounts(common, admin string) ([]string, error) {
	for _, d := range []string{"hooks", "info", "modules", "worktrees"} {
		if err := os.MkdirAll(filepath.Join(common, d), 0o755); err != nil {
			return nil, err
		}
	}
	for _, dir := range []string{common, admin} {
		f, err := os.OpenFile(filepath.Join(dir, "config.worktree"), os.O_CREATE|os.O_RDONLY, 0o644)
		if err != nil {
			return nil, err
		}
		f.Close()
	}
	mount := func(dir string, ro bool, names ...string) []string {
		var args []string
		for _, name := range names {
			p := filepath.Join(dir, name)
			if ro {
				p += ":" + p + ":ro"
			} else {
				p += ":" + p
			}
			args = append(args, "-v", p)
		}
		return args
	}
	args := mount(common, false, "")
	args = append(args, mount(common, true, "config", "config.worktree", "hooks", "info", "modules", "worktrees")...)
	args = append(args, mount(admin, false, "")...)
	return append(args, mount(admin, true, "commondir", "gitdir", "config.worktree")...), nil
}

// containerHome is EXO_HOME inside a container, from sandbox/Containerfile.
const containerHome = "/exo-home"

// prepareHome writes the private EXO_HOME: the projects in this repo and the
// limits, so the pre-commit hook knows which checks apply, and a link to the
// image's JS tools.
func (o *ociSandbox) prepareHome(home string, p Project) error {
	projectHomesMu.Lock()
	defer projectHomesMu.Unlock()
	// cache exists before Podman mounts readmes under it: a mount point Podman
	// creates inside a bind mount belongs to root inside the container, which
	// under --userns=keep-id the agent isn't, and exo's deps cache goes there.
	for _, d := range []string{"claude", "codex", "pi", "cache"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			return err
		}
	}
	all, err := loadProjects()
	if err != nil {
		return err
	}
	var here []Project
	for _, q := range all {
		if q.Repo == p.Repo {
			here = append(here, q)
		}
	}
	if err := jsonfile.Write(filepath.Join(home, "projects.json"), here); err != nil {
		return err
	}
	cfg, err := readConfig()
	if err != nil {
		return err
	}
	if err := writeHomeLimits(home, cfg.Limits); err != nil {
		return err
	}
	tools := filepath.Join(home, "tools")
	if _, err := os.Lstat(tools); errors.Is(err, os.ErrNotExist) {
		return os.Symlink("/opt/exo/tools", tools)
	}
	return nil
}

// Command passes env by name, so values like the Claude token never appear in
// a process listing.
func (o *ociSandbox) Command(c Chat, dir string, env []string, args ...string) (*exec.Cmd, error) {
	bin, err := o.bin()
	if err != nil {
		return nil, err
	}
	full := []string{"exec", "-i", "-w", dir}
	if c.Worktree != "" {
		env = append(gitIdentity(c.Worktree), env...)
	}
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			full = append(full, "-e", k)
		}
	}
	full = append(append(full, containerName(c.ID)), args...)
	cmd := exec.Command(bin, full...)
	cmd.Env = append(os.Environ(), env...)
	return cmd, nil
}

// gitIdentity is who an agent's commits in a container are by. Containers have
// no global gitconfig, so pass the repo's identity on this machine, or exo's.
func gitIdentity(dir string) []string {
	name, _ := gitLine(dir, "config", "user.name")
	email, _ := gitLine(dir, "config", "user.email")
	if name == "" {
		name = "exo"
	}
	if email == "" {
		email = "exo@localhost"
	}
	return []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email,
		"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email}
}

func (o *ociSandbox) Exo() (string, error) { return "/opt/exo/exo", nil }

func (o *ociSandbox) MCP(listen string) string {
	_, port, _ := strings.Cut(listen, ":")
	return "http://host.containers.internal:" + port + "/mcp"
}

// Reach probes the URL from inside, since whether host.containers.internal
// answers depends on the network backend (see podman_network.go). Any HTTP
// status will do; only a connection that never gets one fails.
func (o *ociSandbox) Reach(c Chat, dir, url string) error {
	cmd, err := o.Command(c, dir, nil, "curl", "-sS", "-o", "/dev/null", "--max-time", "5", url)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the container can't reach exo at %s: %s; on Linux exo maps that name to this machine's loopback through pasta or slirp4netns (see the guide's Sandboxes section)",
			url, strings.TrimSpace(tail(string(out), 300)))
	}
	return nil
}

func (o *ociSandbox) ClaudeEnv() ([]string, error) {
	tok := readSecrets()[claudeTokenSecret]
	if tok == "" {
		return nil, errors.New("container chats sign in to Claude with a token: run claude setup-token and save it under Settings → Sandbox")
	}
	return []string{"CLAUDE_CODE_OAUTH_TOKEN=" + tok}, nil
}

func (o *ociSandbox) ClaudeHome(c Chat) string { return filepath.Join(sandboxDir(), c.ID, "claude") }

func (o *ociSandbox) CodexHome(c Chat) string { return filepath.Join(sandboxDir(), c.ID, "codex") }

func (o *ociSandbox) PiHome(c Chat) (string, string) {
	return filepath.Join(sandboxDir(), c.ID, "pi"), "/exo-home/pi"
}

func (o *ociSandbox) Contained() bool { return true }

// Stop keeps the container's writable layer and mounts for the next Start.
func (o *ociSandbox) Stop(id string) error {
	defer o.lock(id)()
	bin, err := o.bin()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "stop", "--ignore", "-t", "2", containerName(id)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s stop: %w: %s", o.tool, err, tail(string(out), 600))
	}
	return nil
}

// Remove keeps the chat's folder under ~/.exo/sandbox, whose sessions let a
// reopened chat resume.
func (o *ociSandbox) Remove(id string) {
	go func() {
		defer o.lock(id)()
		if _, err := o.run("rm", "-f", "-t", "2", containerName(id)); err != nil && !strings.Contains(err.Error(), "no such container") {
			log.Printf("remove sandbox %s: %v", id, err)
		}
	}()
}

func (o *ociSandbox) sweep(open map[string]bool) {
	if _, err := o.bin(); err != nil {
		return
	}
	names, err := o.run("ps", "-a", "--filter", "label=exo.chat", "--format", "{{.Names}}")
	if err != nil {
		return
	}
	for _, name := range strings.Fields(names) {
		if id, ok := strings.CutPrefix(name, "exo-"); ok && !open[id] {
			o.Remove(id)
		}
	}
}
