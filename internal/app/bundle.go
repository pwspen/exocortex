package app

// A bundle is everything Home holds that can't be rebuilt: the private state
// files, the history with its assets, and a git bundle per repo with the base
// and every exo/chat/* branch. `exo backup` writes one, and `exo restore`
// unpacks one into an empty home, placing the repos and rewriting their paths
// where they moved. Moving Home to another machine is a restore there. Caches,
// installed tools and agents' native sessions are left out and rebuilt. See
// history.md, "Recovery".

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"exocortex/internal/history"
	"exocortex/internal/jsonfile"
)

// stateFiles are the files under the home that hold state, as opposed to caches.
var stateFiles = []string{"config.json", "projects.json", "secrets.json", "token", "voice.json", "quota.json", "runpod.json", "home.json"}

type bundleManifest struct {
	Origin  string       `json:"origin,omitempty"`
	Created time.Time    `json:"created"`
	Repos   []bundleRepo `json:"repos"`
}

type bundleRepo struct {
	Path    string `json:"path"`
	Origin  string `json:"origin,omitempty"`
	File    string `json:"file"`
	Base    string `json:"base"`
	Managed bool   `json:"managed,omitempty"`
}

// backup writes a bundle into a new timestamped folder under dir and returns it.
func (a *App) backup(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out, err := os.MkdirTemp(dir, time.Now().UTC().Format("2006-01-02T150405Z")+"-")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(out)
		}
	}()
	if err := os.Mkdir(filepath.Join(out, "repos"), 0o700); err != nil {
		return "", err
	}
	home := exoHome()
	for _, name := range stateFiles {
		if err := copyFile(filepath.Join(home, name), filepath.Join(out, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if err := copyTree(filepath.Join(home, "history", "assets"), filepath.Join(out, "history", "assets")); err != nil {
		return "", err
	}
	s, err := a.historyDB()
	if err != nil {
		return "", err
	}
	if err := s.CopyTo(filepath.Join(out, "history", "history.sqlite")); err != nil {
		return "", err
	}
	m := bundleManifest{Created: time.Now().UTC(), Origin: a.publicHost()}
	a.mu.RLock()
	projects := slices.Clone(a.projects)
	a.mu.RUnlock()
	chats := filepath.Join(home, "chats")
	if hasCommits(chats) && !slices.ContainsFunc(projects, func(p Project) bool { return p.Slug == chatsProject }) {
		projects = append(projects, Project{Slug: chatsProject, Name: "Chats", Repo: chats, Base: "main"})
	}
	for _, p := range projects {
		if slices.ContainsFunc(m.Repos, func(r bundleRepo) bool { return r.Path == p.Repo }) {
			continue
		}
		r := bundleRepo{Path: p.Repo, Base: p.Base, Managed: p.Slug == chatsProject, File: fmt.Sprintf("%d-%s.bundle", len(m.Repos), filepath.Base(p.Repo))}
		r.Origin, _ = gitLine(p.Repo, "remote", "get-url", "origin")
		// The full ref: a file named like the base branch would make it ambiguous.
		if _, err := git(p.Repo, "bundle", "create", "-q", filepath.Join(out, "repos", r.File), "refs/heads/"+p.Base, "--branches=exo/chat/*"); err != nil {
			return "", fmt.Errorf("%s: %w", p.Name, err)
		}
		m.Repos = append(m.Repos, r)
	}
	if err := jsonfile.Write(filepath.Join(out, "manifest.json"), m); err != nil {
		return "", err
	}
	complete = true
	return out, nil
}

// restore unpacks the bundle at src into this home, which must hold no history
// yet. Repos go under reposDir, or back to their recorded paths when it's
// empty; a repo already at its destination is kept as it is. Project and
// chat paths follow the repos.
func restore(src, reposDir string) error {
	if linkedDevice() {
		return errors.New("restore into an empty exo home; this installation is already linked")
	}
	return restoreBundle(src, exoHome(), reposDir, false)
}

func restoreBundle(src, home, reposDir string, moving bool) error {
	for _, name := range []string{"projects.json", filepath.Join("history", "history.sqlite")} {
		if _, err := os.Stat(filepath.Join(home, name)); err == nil {
			return fmt.Errorf("%s already holds exo state; restore into an empty home", home)
		}
	}
	var m bundleManifest
	if err := jsonfile.Read(filepath.Join(src, "manifest.json"), &m); err != nil {
		return err
	}
	if !moving {
		origin := m.Origin
		if origin == "" {
			var cfg Config
			if jsonfile.Read(filepath.Join(src, "config.json"), &cfg) == nil {
				origin = cfg.PublicHost
			}
		}
		if _, peers, err := tailnet(); err == nil {
			if host, ok := findHome(peers); ok {
				return fmt.Errorf("Home is still running at %s; use Move Home", host)
			}
		}
		if origin != "" && checkPublicHost(origin) == nil {
			if ans, ok := probeHome(origin); ok && ans.Role == roleHome {
				return fmt.Errorf("Home is still running at %s; use Move Home", origin)
			}
		}
	}
	moved := map[string]string{}
	destinations := map[string]bool{}
	for _, r := range m.Repos {
		dest := r.Path
		if reposDir != "" {
			dest = filepath.Join(reposDir, filepath.Base(r.Path))
		}
		if r.Managed {
			dest = filepath.Join(home, "chats")
		} else if moving {
			base := dest
			for i := 2; ; i++ {
				if _, err := os.Lstat(dest); errors.Is(err, os.ErrNotExist) && !destinations[dest] {
					break
				} else if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				dest = fmt.Sprintf("%s-%d", base, i)
			}
			destinations[dest] = true
		}
		if filepath.Base(r.File) != r.File || r.File == "." || r.File == ".." {
			return fmt.Errorf("invalid bundle filename %q", r.File)
		}
		if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
			fmt.Fprintf(os.Stderr, "exo: kept %s\n", dest)
		} else if err := cloneBundle(filepath.Join(src, "repos", r.File), dest, r); err != nil {
			return err
		}
		if r.Managed && moving {
			dest = filepath.Join(exoHome(), "chats")
		}
		if dest != r.Path {
			moved[r.Path] = dest
		}
	}
	for _, name := range stateFiles {
		if err := copyFile(filepath.Join(src, name), filepath.Join(home, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := copyTree(filepath.Join(src, "history"), filepath.Join(home, "history")); err != nil {
		return err
	}
	return movePaths(home, moved, reposDir)
}

// cloneBundle recreates a repo from its bundle with the base checked out, every
// chat branch local, and origin set so sync can resume.
func cloneBundle(bundle, dest string, r bundleRepo) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	// Git won't fetch into the checked-out branch, even an unborn one, so init
	// on a placeholder that the checkout leaves behind.
	steps := [][]string{{"init", "-q", "-b", "exo-restore"}, {"fetch", "-q", bundle, "refs/heads/*:refs/heads/*"}, {"checkout", "-q", r.Base}}
	if r.Origin != "" {
		steps = append(steps, []string{"remote", "add", "origin", r.Origin})
	}
	for _, args := range steps {
		if _, err := git(dest, args...); err != nil {
			return fmt.Errorf("%s: %w", dest, err)
		}
	}
	return nil
}

// movePaths points projects, chats and scan folders at where the repos went.
func movePaths(home string, moved map[string]string, reposDir string) error {
	var ps []Project
	projectsPath := filepath.Join(home, "projects.json")
	err := jsonfile.Read(projectsPath, &ps)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := range ps {
		if to, ok := moved[ps[i].Repo]; ok {
			ps[i].Repo = to
		}
	}
	if err := jsonfile.Write(projectsPath, ps); err != nil {
		return err
	}
	if reposDir != "" {
		cfg, err := readConfigAt(home)
		if err != nil {
			return err
		}
		cfg.ScanDirs = slices.DeleteFunc(cfg.ScanDirs, func(d string) bool { _, err := os.Stat(d); return err != nil })
		if !slices.Contains(cfg.ScanDirs, reposDir) {
			cfg.ScanDirs = append(cfg.ScanDirs, reposDir)
		}
		if err := jsonfile.Write(filepath.Join(home, "config.json"), cfg); err != nil {
			return err
		}
	}
	s, err := history.Open(filepath.Join(home, "history", "history.sqlite"))
	if err != nil {
		return err
	}
	defer s.Close()
	for from, to := range moved {
		if _, err := s.MoveWorktrees(from, to); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies one private file, creating its folder.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyTree copies a folder of private files; a missing source copies nothing.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == from && errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		dest := filepath.Join(to, strings.TrimPrefix(path, from))
		if d.IsDir() {
			return os.MkdirAll(dest, 0o700)
		}
		return copyFile(path, dest)
	})
}
