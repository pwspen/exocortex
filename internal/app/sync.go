package app

// GitHub sync for your own repos. The base fast-forwards from origin and what
// merges is pushed, except to public repos, which push only when a person
// presses Push; when the two have diverged, sync waits for a person to
// resolve it. See docs/guide.md.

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
	// Public repos push only through Push. Unknown visibility counts as public.
	Public bool `json:"public,omitempty"`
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

// ownRepo checks that origin is a GitHub repo owned by the signed-in gh
// account, the only kind exo syncs, and says whether it's public.
func ownRepo(repo string) (public bool, err error) {
	// The configured URL, not get-url's, which applies insteadOf rewrites.
	url, err := gitLine(repo, "config", "--get", "remote.origin.url")
	if err != nil {
		return false, errors.New("this repo has no origin remote")
	}
	m := githubURLRe.FindStringSubmatch(url)
	if m == nil || !githubNameRe.MatchString(m[1]) {
		return false, errors.New("origin isn't a GitHub repo")
	}
	login, err := githubLogin()
	if err != nil {
		return false, err
	}
	out, err := gh("repo", "view", m[1], "--json", "isPrivate,owner")
	var info struct {
		IsPrivate bool `json:"isPrivate"`
		Owner     struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	if err != nil || json.Unmarshal([]byte(out), &info) != nil {
		return false, fmt.Errorf("couldn't look up %s on GitHub", m[1])
	}
	if !strings.EqualFold(info.Owner.Login, login) {
		return false, fmt.Errorf("%s belongs to %s, not %s; sync is only for your own repos", m[1], info.Owner.Login, login)
	}
	return !info.IsPrivate, nil
}

type repoVisibility struct {
	public bool
	at     time.Time
}

// publicRepo says whether origin is public, asking GitHub at most once a sync
// round, so a repo made public later stops pushing on its own. When GitHub
// can't say, it counts as public.
func (a *App) publicRepo(repo string) (bool, error) {
	if v, ok := a.visible.Load(repo); ok && time.Since(v.(repoVisibility).at) < syncEvery {
		return v.(repoVisibility).public, nil
	}
	public, err := ownRepo(repo)
	if err != nil {
		a.visible.Delete(repo)
		return true, err
	}
	a.visible.Store(repo, repoVisibility{public, time.Now()})
	return public, nil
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
// behind and, if push, pushes when it's only ahead. Diverged branches are
// left alone.
func syncBase(ctx context.Context, repo, base string, push bool) SyncState {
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
	if push && st.Ahead > 0 && st.Behind == 0 {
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

// mirrorChatBranches makes origin's exo/chat/* match this repo's, so a chat's
// work is off this machine as soon as it's committed and a restore elsewhere
// can clone it. Local is authoritative: exo rebases these branches and deletes
// them with their worktree, so the push forces and prunes within that
// namespace. Private repos only; a public repo's chat branches are unreviewed
// work the person hasn't chosen to publish.
func mirrorChatBranches(ctx context.Context, repo string) error {
	return gitRemote(ctx, repo, "push", "-q", "--force", "--prune", "origin", "refs/heads/exo/chat/*:refs/heads/exo/chat/*")
}

// syncProject syncs one project's base and chat branches and records the
// outcome. A public repo pushes only when asked to by pushPublic.
func (a *App) syncProject(p Project, timeout time.Duration, pushPublic bool) SyncState {
	if !a.move.operations.TryRLock() {
		return SyncState{Error: "Home is moving"}
	}
	defer a.move.operations.RUnlock()
	l := repoLock("sync:" + p.Repo)
	l.Lock()
	defer l.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	public, err := a.publicRepo(p.Repo)
	st := syncBase(ctx, p.Repo, p.Base, err == nil && (!public || pushPublic))
	st.Public = public
	if err == nil && !public && st.Error == "" {
		if perr := mirrorChatBranches(ctx, p.Repo); perr != nil {
			st.Error, st.Synced = perr.Error(), 0
		}
	}
	if err != nil && st.Error == "" {
		st.Error, st.Synced = err.Error(), 0
	}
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
	now := st
	prev.Synced, now.Synced = 0, 0
	if old == nil || prev != now {
		a.hub.send([]byte(`{"projects":true}`))
	}
	return st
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
			a.syncProject(p, syncTimeout, false)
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
		a.visible.Delete(p.Repo)
		public, err := a.publicRepo(p.Repo)
		if err != nil {
			return err
		}
		if public && p.Commits.AuthorEmail == "" {
			return errors.New("this repo is public: set an author email under Commits first, so commits don't publish your own")
		}
	}
	if err := a.markSync(p.Repo, on); err != nil {
		return err
	}
	if on {
		go a.syncProject(p, syncTimeout, false)
	}
	return nil
}

// Push sends a public repo's merged commits to GitHub, which sync leaves to a
// person. Every commit it sends must be by the project's author email.
func (a *App) Push(slug string) (SyncState, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SyncState{}, errors.New("no such project")
	}
	if !p.Sync {
		return SyncState{}, errors.New("turn on sync first")
	}
	if p.Commits.AuthorEmail == "" {
		return SyncState{}, errors.New("set an author email under Commits first, so commits don't publish your own")
	}
	if _, err := a.publicRepo(p.Repo); err != nil {
		return SyncState{}, err
	}
	if err := foreignCommits(p); err != nil {
		return SyncState{}, err
	}
	st := a.syncProject(p, syncTimeout, true)
	if st.Error != "" {
		return st, errors.New(st.Error)
	}
	return st, nil
}

// foreignCommits refuses commits on the base that GitHub doesn't have yet and
// that someone other than the project's author email wrote or committed.
func foreignCommits(p Project) error {
	revs := []string{p.Base}
	if _, err := gitLine(p.Repo, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+p.Base); err == nil {
		revs = append(revs, "^refs/remotes/origin/"+p.Base)
	}
	out, err := git(p.Repo, append([]string{"log", "--format=%h %ae %ce %s"}, revs...)...)
	if err != nil {
		return err
	}
	var bad []string
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(line, " ", 4)
		if len(f) == 4 && (!strings.EqualFold(f[1], p.Commits.AuthorEmail) || !strings.EqualFold(f[2], p.Commits.AuthorEmail)) {
			bad = append(bad, fmt.Sprintf("%s %q by %s, committed by %s", f[0], f[3], f[1], f[2]))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("nothing was pushed: %d commit(s) aren't by %s, and pushing would publish their emails: %s. "+
		"Rewrite them, or change the author email under Commits", len(bad), p.Commits.AuthorEmail, strings.Join(bad[:min(len(bad), 5)], "; "))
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
