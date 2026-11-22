package app

// GitHub sync for personal private repos. The base fast-forwards from origin
// and what merges is pushed; when the two have diverged, sync waits for a
// person to resolve it. See docs/guide.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"exocortex/agent"
)

const (
	syncEvery   = 5 * time.Minute
	syncTimeout = 30 * time.Second
	// A new chat waits at most this long for its base to catch up.
	syncStartTimeout = 5 * time.Second
)

// SyncState is what the project page shows. It isn't persisted.
type SyncState struct {
	Synced int64  `json:"synced,omitempty"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Error  string `json:"error,omitempty"`
}

func (s SyncState) diverged() bool { return s.Ahead > 0 && s.Behind > 0 }

func syncKey(p Project) string { return p.Repo + "\x00" + p.Base }

// gh runs a short GitHub CLI command and returns its trimmed output.
func gh(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), githubListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Env = agent.Env()
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func githubLogin() (string, error) {
	login, err := gh("api", "user", "--jq", ".login")
	if err != nil || login == "" {
		return "", errors.New("couldn't reach GitHub; is gh installed and signed in?")
	}
	return login, nil
}

// ownPrivateRepo checks that origin is a private GitHub repo owned by the
// signed-in gh account, the only kind exo syncs for now.
func ownPrivateRepo(repo string) error {
	// The configured URL, not get-url's, which applies insteadOf rewrites.
	url, err := gitLine(repo, "config", "--get", "remote.origin.url")
	if err != nil {
		return errors.New("this repo has no origin remote")
	}
	m := githubURLRe.FindStringSubmatch(url)
	if m == nil || !githubNameRe.MatchString(m[1]) {
		return errors.New("origin isn't a GitHub repo")
	}
	login, err := githubLogin()
	if err != nil {
		return err
	}
	out, err := gh("repo", "view", m[1], "--json", "isPrivate,owner")
	var info struct {
		IsPrivate bool `json:"isPrivate"`
		Owner     struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	if err != nil || json.Unmarshal([]byte(out), &info) != nil {
		return fmt.Errorf("couldn't look up %s on GitHub", m[1])
	}
	if !strings.EqualFold(info.Owner.Login, login) {
		return fmt.Errorf("%s belongs to %s, not %s; sync is only for your own repos", m[1], info.Owner.Login, login)
	}
	if !info.IsPrivate {
		return fmt.Errorf("%s is public; sync is only for private repos", m[1])
	}
	return nil
}

// gitRemote runs a git command that talks to origin. It never prompts, so a
// missing credential fails instead of hanging.
func gitRemote(ctx context.Context, repo string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	cmd.Env = append(agent.Env(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, tail(string(out), gitTail))
	}
	return nil
}

// syncBase fetches origin's base, fast-forwards the local one when it's only
// behind and pushes when it's only ahead. Diverged branches are left alone.
func syncBase(ctx context.Context, repo, base string) SyncState {
	tracking := "refs/remotes/origin/" + base
	missing := false
	if err := gitRemote(ctx, repo, "fetch", "-q", "origin", "+refs/heads/"+base+":"+tracking); err != nil {
		if !strings.Contains(err.Error(), "couldn't find remote ref") {
			return SyncState{Error: err.Error()}
		}
		missing = true
	}
	l := repoLock(repo)
	l.Lock()
	local, err := gitLine(repo, "rev-parse", "refs/heads/"+base)
	if err != nil {
		l.Unlock()
		return SyncState{Error: err.Error()}
	}
	var st SyncState
	if missing {
		n, _ := gitLine(repo, "rev-list", "--count", local)
		st.Ahead, _ = strconv.Atoi(n)
	} else {
		counts, err := gitLine(repo, "rev-list", "--left-right", "--count", local+"..."+tracking)
		if err != nil {
			l.Unlock()
			return SyncState{Error: err.Error()}
		}
		ahead, behind, _ := strings.Cut(counts, "\t")
		st.Ahead, _ = strconv.Atoi(ahead)
		st.Behind, _ = strconv.Atoi(behind)
	}
	if st.Ahead == 0 && st.Behind > 0 {
		remote, err := gitLine(repo, "rev-parse", tracking)
		if err == nil {
			err = advanceFrom(repo, base, remote, local)
		}
		if err != nil {
			st.Error = err.Error()
		} else {
			st.Behind = 0
		}
	}
	l.Unlock()
	// Push outside the lock: a merge meanwhile only moves the base further
	// ahead, and syncs again after it lands.
	if st.Ahead > 0 && st.Behind == 0 {
		if err := gitRemote(ctx, repo, "push", "-q", "origin", local+":refs/heads/"+base); err != nil {
			st.Error = err.Error()
		} else {
			st.Ahead = 0
			_, _ = git(repo, "update-ref", tracking, local)
		}
	}
	if st.diverged() {
		st.Error = fmt.Sprintf("%s and GitHub have diverged, so sync is paused until they're reconciled", base)
	}
	if st.Error == "" {
		st.Synced = nowMs()
	}
	return st
}

// syncProject syncs one project's base and records the outcome.
func (a *App) syncProject(p Project, timeout time.Duration) {
	l := repoLock("sync:" + p.Repo)
	l.Lock()
	defer l.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	st := syncBase(ctx, p.Repo, p.Base)
	if st.Error != "" {
		st.Error = a.redactor(p, "").Clean(st.Error)
	}
	old, _ := a.syncs.Swap(syncKey(p), st)
	prev, _ := old.(SyncState)
	if st.diverged() {
		a.queueReconcile(p, st)
	} else if st.Error == "" {
		a.dropReconcile(p)
	}
	prev.Synced, st.Synced = 0, 0
	if old == nil || prev != st {
		a.hub.send([]byte(`{"projects":true}`))
	}
}

func (a *App) syncState(p Project) *SyncState {
	if st, ok := a.syncs.Load(syncKey(p)); ok && p.Sync {
		s := st.(SyncState)
		return &s
	}
	return nil
}

// startSync syncs every synced project now and every few minutes after.
func (a *App) startSync() {
	go func() {
		for {
			a.syncAll()
			time.Sleep(syncEvery)
		}
	}()
}

func (a *App) syncAll() {
	a.mu.RLock()
	ps := slices.Clone(a.projects)
	a.mu.RUnlock()
	seen := map[string]bool{}
	for _, p := range ps {
		if p.Sync && !p.Archived && !seen[syncKey(p)] {
			seen[syncKey(p)] = true
			a.syncProject(p, syncTimeout)
		}
	}
}

// SetSync turns GitHub sync on or off for every project in the repo, since
// they share its base.
func (a *App) SetSync(slug string, on bool) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	p, ok := a.project(slug)
	if !ok {
		return errors.New("no such project")
	}
	if on {
		if err := ownPrivateRepo(p.Repo); err != nil {
			return err
		}
	}
	if err := a.markSync(p.Repo, on); err != nil {
		return err
	}
	if on {
		go a.syncProject(p, syncTimeout)
	}
	return nil
}

func (a *App) markSync(repo string, on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.projects {
		if a.projects[i].Repo == repo {
			a.projects[i].Sync = on
		}
	}
	return saveProjects(a.projects)
}

const reconcilePrefix = "sync-"

// queueReconcile asks a person, through the work queue, to start a chat that
// merges GitHub's base into the local one. There's one open request at a time.
func (a *App) queueReconcile(p Project, st SyncState) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		return
	}
	for _, w := range items {
		if !strings.HasPrefix(w.ID, reconcilePrefix+p.Slug+"-") || w.State == "dismissed" {
			continue
		}
		if c, ok := a.chat(w.Chat); w.Chat == "" || (ok && c.open()) {
			return
		}
	}
	abstract := fmt.Sprintf("exo's GitHub sync found that %[1]s and origin/%[1]s have diverged: %[2]d local commit(s) aren't on GitHub "+
		"and %[3]d GitHub commit(s) aren't here, so sync is paused. Run `git merge origin/%[1]s` in this chat's worktree, "+
		"resolve any conflicts keeping the intent of both sides, and commit. Sync resumes once this chat merges.", p.Base, st.Ahead, st.Behind)
	now := nowMs()
	w := WorkItem{ID: reconcilePrefix + p.Slug + "-" + newID(), Project: p.Slug, Title: "Reconcile " + p.Base + " with GitHub",
		Abstract: abstract, State: "pending", Origin: OriginSync, Created: now, Updated: now}
	if a.saveWork(w) == nil {
		a.workChanged()
	}
}

// dropReconcile dismisses requests nobody started once sync recovers.
func (a *App) dropReconcile(p Project) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	items, err := a.workItems()
	if err != nil {
		return
	}
	changed := false
	for _, w := range items {
		if strings.HasPrefix(w.ID, reconcilePrefix+p.Slug+"-") && w.Chat == "" && (w.State == "pending" || w.State == "queued") {
			w.State, w.Updated = "dismissed", max(nowMs(), w.Updated+1)
			changed = a.saveWork(w) == nil || changed
		}
	}
	if changed {
		a.workChanged()
	}
}
