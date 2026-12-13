package app

// Images for chat containers. The base image comes from sandbox/Containerfile,
// embedded in exo and tagged by its content, so a new exo with a changed file
// builds a new image and running chats keep theirs. A project can layer its
// own recipe on top, named by "container" in its exo.json: a Containerfile
// that starts FROM ${EXO_BASE}, which exo fills with the base tag. It is read
// from the main checkout, like the allow list, so a change applies to new
// chats once it lands, and the image is tagged by both files' content under a
// repository named after the project. Builds run in the background when exo
// starts, a merge lands or the container runner is chosen, so a chat waits
// only for a build still under way. Once a build succeeds, the other images of
// its repository go; Podman keeps any a container still uses.

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"exocortex/sandbox"
)

const imageRepo = "localhost/exo-sandbox"

// imageSpec is one image to build.
type imageSpec struct {
	tag  string
	name string // what the build is called in errors
	file []byte // the Containerfile
	// context is the build context folder; "" builds from the file alone.
	context string
	// base is the tag EXO_BASE gets, for a project image; "" for the base.
	base string
	log  string // the build log's name under sandboxDir()
}

func baseImage() imageSpec {
	return imageSpec{tag: image(), name: "sandbox", file: sandbox.Containerfile, log: "build.log"}
}

// image is the base image's tag.
func image() string { return imageRepo + ":" + shortHash(sandbox.Containerfile) }

func shortHash(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil)[:6])
}

// projectImage is the image a project's chats run in: the base, or the
// project's own recipe layered on it. COPY paths in the recipe are relative
// to its folder.
func projectImage(p Project) (imageSpec, error) {
	rel := strings.TrimSpace(loadRepoConfig(p.Dir()).Container)
	if rel == "" {
		return baseImage(), nil
	}
	if !filepath.IsLocal(rel) {
		return imageSpec{}, fmt.Errorf("exo.json: \"container\" %q must be a path inside the project", rel)
	}
	path := filepath.Join(p.Dir(), rel)
	file, err := os.ReadFile(path)
	if err != nil {
		return imageSpec{}, fmt.Errorf("exo.json names a container recipe: %w", err)
	}
	if !bytes.Contains(file, []byte("${EXO_BASE}")) && !bytes.Contains(file, []byte("$EXO_BASE")) {
		return imageSpec{}, fmt.Errorf("%s must build on exo's image: start it with ARG EXO_BASE and FROM ${EXO_BASE}", path)
	}
	return imageSpec{
		tag:     imageRepo + "-" + p.Slug + ":" + shortHash(sandbox.Containerfile, file),
		name:    p.Name + " container",
		file:    file,
		context: filepath.Dir(path),
		base:    image(),
		log:     "build-" + p.Slug + ".log",
	}, nil
}

// ensureImage builds the project's image unless it exists, and the base image
// first when the project layers on it. Concurrent callers wait.
func (o *ociSandbox) ensureImage(p Project) error {
	spec, err := projectImage(p)
	if err != nil {
		return err
	}
	o.imageMu.Lock()
	defer o.imageMu.Unlock()
	if spec.base != "" {
		if err := o.build(baseImage()); err != nil {
			return err
		}
	}
	return o.build(spec)
}

// build runs one build under imageMu, logging to the spec's file.
func (o *ociSandbox) build(spec imageSpec) error {
	if _, err := o.run("image", "exists", spec.tag); err == nil {
		o.buildErr = ""
		return nil
	}
	dir, err := os.MkdirTemp("", "exo-image-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "Containerfile")
	if err := os.WriteFile(file, spec.file, 0o644); err != nil {
		return err
	}
	o.building = true
	defer func() { o.building = false }()
	logPath := filepath.Join(sandboxDir(), spec.log)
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
	args := []string{"build", "-t", spec.tag, "-f", file}
	if spec.base != "" {
		args = append(args, "--build-arg", "EXO_BASE="+spec.base)
	}
	cmd := exec.Command(bin, append(args, cmp.Or(spec.context, dir))...)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Run(); err != nil {
		b, _ := os.ReadFile(logPath)
		o.buildErr = fmt.Sprintf("building the %s image failed: %v\n%s", spec.name, err, tail(string(b), 1500))
		return errors.New(o.buildErr)
	}
	o.buildErr = ""
	o.prune(spec.tag)
	return nil
}

// prune removes the other images of keep's repository, so a rebuilt image
// replaces the one before it. Podman refuses to remove an image a container
// uses or another image builds on, and that refusal is the point: a running
// chat keeps its image.
func (o *ociSandbox) prune(keep string) {
	out, err := o.run("images", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return
	}
	for _, ref := range pruneTargets(strings.Fields(out), keep) {
		_, _ = o.run("rmi", ref)
	}
}

// pruneTargets picks the refs sharing keep's repository, other than keep.
func pruneTargets(refs []string, keep string) []string {
	repo, _, _ := strings.Cut(keep, ":")
	var out []string
	for _, r := range refs {
		if rr, _, ok := strings.Cut(r, ":"); ok && rr == repo && r != keep {
			out = append(out, r)
		}
	}
	return out
}

// prebuildImage builds a project's image in the background when its chats run
// in containers, so the next chat finds it ready.
func (a *App) prebuildImage(p Project) {
	o, ok := a.sandboxes[SandboxPodman].(*ociSandbox)
	if !ok || p.Archived {
		return
	}
	if _, err := o.bin(); err != nil {
		return
	}
	a.mu.RLock()
	runner := cmp.Or(p.Runner, a.cfg.Sandbox)
	a.mu.RUnlock()
	if runner != SandboxPodman {
		return
	}
	if err := o.ensureImage(p); err != nil {
		log.Printf("exo: %s: sandbox image: %v", p.Name, err)
	}
}

// prebuildImages does so for every project, at startup and when the container
// runner is chosen.
func (a *App) prebuildImages() {
	a.mu.RLock()
	ps := slices.Clone(a.projects)
	a.mu.RUnlock()
	for _, p := range ps {
		a.prebuildImage(p)
	}
}
