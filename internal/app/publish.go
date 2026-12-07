package app

// Publishing turns a project whose repo has no origin into a new GitHub repo
// of yours, with sync on. See docs/guide.md.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func hasOrigin(repo string) bool {
	_, err := gitLine(repo, "config", "--get", "remote.origin.url")
	return err == nil
}

// Publish creates <you>/<name> from the project's repo, pushes its base and
// turns sync on. An empty name uses the repo folder's. A public repo follows
// Push's rule: the author email is set and wrote every commit it sends.
func (a *App) Publish(slug, name string, public bool) (Project, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return Project{}, errors.New("no such project")
	}
	if hasOrigin(p.Repo) {
		return Project{}, errors.New("this repo already has an origin remote")
	}
	if name = strings.TrimSpace(name); name == "" {
		name = filepath.Base(p.Repo)
	}
	if !newNameRe.MatchString(name) {
		return Project{}, errors.New("use letters, digits, dots, dashes and underscores, starting with a letter or digit")
	}
	if public {
		if p.Commits.AuthorEmail == "" {
			return Project{}, errors.New("set an author email under Commits first, so publishing doesn't reveal your own")
		}
		if err := foreignCommits(p); err != nil {
			return Project{}, err
		}
	}
	login, err := githubLogin()
	if err != nil {
		return Project{}, err
	}
	full := login + "/" + name
	if _, err := gh("repo", "view", full, "--json", "name"); err == nil {
		return Project{}, fmt.Errorf("github.com/%s already exists; pick another name", full)
	}
	if err := a.createGithubRepo(p.Repo, name, public, false); err != nil {
		return Project{}, err
	}
	// Sync goes on even if the first push fails, so the project page shows
	// what's left to send and a private repo retries on its own.
	a.visible.Delete(p.Repo)
	if err := a.markSync(p.Repo, true); err != nil {
		return Project{}, err
	}
	p.Sync = true
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	if err := gitRemote(ctx, p.Repo, "push", "-q", "origin", p.Base+":refs/heads/"+p.Base); err != nil {
		return p, fmt.Errorf("created github.com/%s, but the first push failed: %w", full, err)
	}
	a.syncs.Store(syncKey(p), SyncState{Synced: nowMs(), Public: public})
	return p, nil
}
