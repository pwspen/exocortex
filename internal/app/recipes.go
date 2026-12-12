package app

// Project commands are recipes in the project's justfile: one named verb that
// the person at a shell, the agent reading the repo and exo supervising it
// all run the same way. exo reads the justfile in the project folder, else
// the repo root. Standard recipes are the ones exo itself runs and writes
// into new projects; preview, the project's web interface, is the first. A
// recipe is plain shell, so a repo needs no just to be used by hand: just is
// a dependency of exo's machines only, on Home and in the sandbox image. See
// docs/recipes.md.

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// justVersion was published 2026-10-15, well over a week before it was
	// picked. Bump it with the checksums below and the sandbox image together.
	justVersion = "1.59.0"
	justRelease = "https://github.com/casey/just/releases/download/" + justVersion + "/just-" + justVersion + "-"

	recipePreview = "preview"
	checkRecipes  = "recipes"
)

// justChecksums are the release tarballs by target, so Home gets the same
// just the sandbox image holds.
var justChecksums = map[string]string{
	"aarch64-unknown-linux-musl": "23871b1702bfd550fb5f901778fd4290ecf2ee034a45a889fbe96d89b188086d",
	"x86_64-unknown-linux-musl":  "409044617b6f06517c1035e55ca38c8c856ff8b650e41bc2aa1ef82d5903a23e",
	"aarch64-apple-darwin":       "6574cea774ed4cae12e24b6aa11857de33e80dab4667cf628fd5840df96a2a9d",
	"x86_64-apple-darwin":        "036ead9df9bc31dbae9934ae3b4236ed124d0bafcffd33439460ae084d5c9cb7",
}

// standardRecipe is one exo runs and writes into new projects.
type standardRecipe struct {
	Name string
	// Doc is the comment above the recipe, and Body its shell line.
	Doc, Body string
	// Why is what exo does with it, for the check's advice, and Contract
	// what the recipe must do, for agents.
	Why, Contract string
}

var standardRecipes = []standardRecipe{{
	Name:     recipePreview,
	Doc:      "Serve the project's web interface on $HOST:$PORT. exo sets both and runs this per chat; by hand: PORT=8000 HOST=127.0.0.1 just preview",
	Body:     `echo "no web interface yet: replace this line with the command that serves on $HOST:$PORT" >&2; exit 1`,
	Why:      "the project's web interface, which exo runs per chat and publishes on your tailnet",
	Contract: "serves the project's web interface on $HOST:$PORT, which exo sets",
}}

// recipeContracts lists the standard recipes and what each must do, for the
// check policy agents get.
func recipeContracts() string {
	var parts []string
	for _, s := range standardRecipes {
		parts = append(parts, s.Name+" ("+s.Contract+")")
	}
	return strings.Join(parts, "; ")
}

// justfileNames are the file names just itself looks for, in the order exo
// prefers when a folder holds more than one.
var justfileNames = []string{"justfile", "Justfile", ".justfile", "JUSTFILE"}

// recipeSet is the justfile exo runs a project's recipes from and the names
// it defines.
type recipeSet struct {
	File  string
	Names []string
}

func (r recipeSet) has(name string) bool { return slices.Contains(r.Names, name) }

// missing is the standard recipes the project lacks.
func (r recipeSet) missing() []standardRecipe {
	var out []standardRecipe
	for _, s := range standardRecipes {
		if !r.has(s.Name) {
			out = append(out, s)
		}
	}
	return out
}

// findJustfile is the project folder's justfile, else the repo root's.
func findJustfile(dir, root string) (string, bool) {
	for _, folder := range []string{dir, root} {
		for _, name := range justfileNames {
			path := filepath.Join(folder, name)
			if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
				return path, true
			}
		}
	}
	return "", false
}

// recipeLine matches a recipe header: a name, optional parameters, then a
// colon that isn't an assignment's. Quiet recipes start with @.
var recipeLine = regexp.MustCompile(`^@?([A-Za-z_][A-Za-z0-9_-]*)(?:\s+[^:]*)?:(?:$|[^=])`)

// recipeNames reads the recipes a justfile defines. Running them is just's
// job; this is for knowing what is there without a process.
func recipeNames(text string) []string {
	var names []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		if m := recipeLine.FindStringSubmatch(line); m != nil && !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

// projectRecipes is what the project folder, or the repo root, defines.
func projectRecipes(dir, root string) recipeSet {
	path, ok := findJustfile(dir, root)
	if !ok {
		return recipeSet{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return recipeSet{File: path}
	}
	return recipeSet{File: path, Names: recipeNames(string(b))}
}

// projectRoot is the repo root a project folder sits in.
func projectRoot(dir string, p Project) string {
	if p.Path == "" || p.Path == "." {
		return dir
	}
	return filepath.Clean(strings.TrimSuffix(dir, string(filepath.Separator)+filepath.Clean(p.Path)))
}

// recipeStub is a standard recipe's text, as written into a justfile.
func recipeStub(s standardRecipe) string {
	return fmt.Sprintf("# %s\n%s:\n    %s\n", s.Doc, s.Name, s.Body)
}

// scaffoldRecipes adds the standard recipes a project lacks to its justfile,
// creating one in the project folder when neither it nor the repo root has
// one. It never changes a recipe that exists. It reports the file it wrote.
func scaffoldRecipes(dir, root string) (string, error) {
	set := projectRecipes(dir, root)
	missing := set.missing()
	if len(missing) == 0 {
		return "", nil
	}
	path := set.File
	var text string
	if path == "" {
		path = filepath.Join(dir, justfileNames[0])
		text = "# Project commands that exo, agents and you run the same way. See exo's docs/recipes.md.\n"
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		text = string(b)
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
	}
	for _, s := range missing {
		text += "\n" + recipeStub(s)
	}
	return path, os.WriteFile(path, []byte(text), 0o644)
}

// recipesStep is the advisory check: it passes always and says which standard
// recipes the project lacks, so the standard is visible without blocking.
func recipesStep(dir, root string) CheckStep {
	set := projectRecipes(dir, root)
	var lines []string
	for _, s := range set.missing() {
		lines = append(lines, fmt.Sprintf("Add a %s recipe for %s:\n%s", s.Name, s.Why, recipeStub(s)))
	}
	out := ""
	if len(lines) > 0 {
		where := "the justfile at " + set.File
		if set.File == "" {
			where = "a justfile in the project folder"
		}
		out = "Advisory. Missing from " + where + ":\n" + strings.Join(lines, "\n")
	}
	return CheckStep{Step: checkRecipes, OK: true, Output: out}
}

// justTarget is the release build for this machine.
func justTarget(goos, goarch string) (string, error) {
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[goarch]
	os := map[string]string{"linux": "unknown-linux-musl", "darwin": "apple-darwin"}[goos]
	if arch == "" || os == "" {
		return "", fmt.Errorf("no just release for %s/%s; install just yourself and put it on PATH", goos, goarch)
	}
	return arch + "-" + os, nil
}

// justPath is where exo installs its pinned just, by version so a bump installs anew.
func justPath() string { return filepath.Join(toolsDir(), "just", justVersion, "just") }

var justMu sync.Mutex

// justBinary is the just a recipe runs with: exo's pinned one once installed,
// else one already on PATH, else the pinned release downloaded now and
// checked against its checksum.
func justBinary() (string, error) {
	justMu.Lock()
	defer justMu.Unlock()
	bin := justPath()
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if found, err := exec.LookPath("just"); err == nil {
		return found, nil
	}
	target, err := justTarget(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	if err := installJust(justRelease+target+".tar.gz", justChecksums[target], bin); err != nil {
		return "", fmt.Errorf("install just %s: %w", justVersion, err)
	}
	return bin, nil
}

// installJust fetches a release tarball, checks it, and keeps its just binary.
func installJust(url, sum, bin string) error {
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		return errors.New("the download's checksum doesn't match the pinned release")
	}
	gz, err := gzip.NewReader(strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return errors.New("the release holds no just binary")
		}
		if err != nil {
			return err
		}
		if filepath.Base(h.Name) != "just" || h.Typeflag != tar.TypeReg {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			return err
		}
		tmp := bin + ".tmp"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(tmp, bin)
	}
}

// recipeCmd starts a recipe in the chat's sandbox at dir with env added,
// through the supervisor inside, which the caller stops by closing stdin.
func (a *App) recipeCmd(c Chat, dir string, env []string, name string) (*exec.Cmd, error) {
	sb := a.sandbox(c)
	if !sb.Contained() {
		if _, err := justBinary(); err != nil {
			return nil, err
		}
	}
	exo, err := sb.Exo()
	if err != nil {
		return nil, err
	}
	return sb.Command(c, dir, env, exo, "recipe", name)
}

// recipeCommand is `exo recipe <name>`, run inside a chat's sandbox in the
// project folder. It runs the recipe with just in its own process group and
// ends the group when stdin closes, which is how the exo outside stops it:
// killing a `podman exec` client leaves the process inside running.
func recipeCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: exo recipe <name>")
	}
	just, err := justBinary()
	if err != nil {
		return err
	}
	cmd := exec.Command(just, args[0])
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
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
