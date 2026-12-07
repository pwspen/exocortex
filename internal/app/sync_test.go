package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// syncFixture is a repo whose origin is GitHub's me/x, rewritten to a local
// bare repo, and a second clone standing in for another machine.
func syncFixture(t *testing.T) (repo, other string) {
	t.Helper()
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare", "-b", "main")
	repo = t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.txt", "one\n")
	commitAll(t, repo, "one")
	gitRun(t, repo, "remote", "add", "origin", "https://github.com/me/x")
	gitRun(t, repo, "config", "url."+bare+".insteadOf", "https://github.com/me/x")
	if st := syncBase(context.Background(), repo, "main", true); st.Error != "" || st.Ahead != 0 || st.Synced == 0 {
		t.Fatalf("first push: %+v", st)
	}
	other = t.TempDir()
	gitRun(t, other, "clone", "-q", bare, ".")
	gitRun(t, other, "config", "user.name", "t")
	gitRun(t, other, "config", "user.email", "t@t")
	return repo, other
}

func TestSyncBasePullsPushesAndStopsAtDivergence(t *testing.T) {
	repo, other := syncFixture(t)
	write(t, other, "g.txt", "elsewhere\n")
	commitAll(t, other, "elsewhere")
	gitRun(t, other, "push", "-q", "origin", "main")
	if st := syncBase(context.Background(), repo, "main", true); st.Error != "" || st.Behind != 0 {
		t.Fatalf("pull: %+v", st)
	}
	if got, want := gitRun(t, repo, "rev-parse", "main"), gitRun(t, other, "rev-parse", "main"); got != want {
		t.Fatalf("base %s, want %s", got, want)
	}
	if _, err := os.Stat(filepath.Join(repo, "g.txt")); err != nil {
		t.Fatal("checked-out base didn't fast-forward:", err)
	}

	write(t, repo, "h.txt", "here\n")
	commitAll(t, repo, "here")
	if st := syncBase(context.Background(), repo, "main", true); st.Error != "" || st.Ahead != 0 {
		t.Fatalf("push: %+v", st)
	}
	gitRun(t, other, "pull", "-q", "--ff-only")

	write(t, repo, "f.txt", "local\n")
	commitAll(t, repo, "local")
	write(t, other, "f.txt", "remote\n")
	commitAll(t, other, "remote")
	gitRun(t, other, "push", "-q", "origin", "main")
	before := gitRun(t, repo, "rev-parse", "main")
	st := syncBase(context.Background(), repo, "main", true)
	if !st.diverged() || st.Error == "" || st.Synced != 0 {
		t.Fatalf("diverged: %+v", st)
	}
	if gitRun(t, repo, "rev-parse", "main") != before {
		t.Fatal("sync moved a diverged base")
	}
}

func TestDivergenceQueuesOneReconcileRequest(t *testing.T) {
	a := taskTestApp(t)
	repo, other := syncFixture(t)
	fakeGh(t, "", `{"isPrivate":true,"owner":{"login":"me"}}`)
	p := Project{Slug: "p", Repo: repo, Base: "main", Sync: true}
	a.projects = []Project{p}
	write(t, repo, "f.txt", "local\n")
	commitAll(t, repo, "local")
	write(t, other, "f.txt", "remote\n")
	commitAll(t, other, "remote")
	gitRun(t, other, "push", "-q", "origin", "main")
	a.syncProject(p, syncTimeout, false)
	a.syncProject(p, syncTimeout, false)
	items, err := a.workItems()
	if err != nil || len(items) != 1 || items[0].State != "pending" || !strings.Contains(items[0].Abstract, "git merge origin/main") {
		t.Fatalf("reconcile request: %v %+v", err, items)
	}
	if st := a.syncState(p); st == nil || !st.diverged() {
		t.Fatalf("state: %+v", st)
	}

	// Resolved by hand: the base contains GitHub's, so it pushes and the
	// unstarted request goes away.
	gitRun(t, repo, "merge", "-q", "-X", "ours", "--no-edit", "origin/main")
	a.syncProject(p, syncTimeout, false)
	if st := a.syncState(p); st == nil || st.Error != "" || st.Ahead != 0 {
		t.Fatalf("after resolving: %+v", st)
	}
	if items, _ := a.workItems(); len(items) != 1 || items[0].State != "dismissed" {
		t.Fatalf("request after resolving: %+v", items)
	}
}

// fakeGh puts a gh on PATH that answers as the account "me". Repos named
// in view are private and mine unless the JSON says otherwise.
func fakeGh(t *testing.T, bare, view string) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"api user") echo me ;;
"repo view")
	case "$3" in me/taken) echo '{}' ;; me/new*) exit 1 ;; *) echo '` + view + `' ;; esac ;;
"repo create")
	git -C "$6" remote add origin "https://github.com/me/$3" &&
	git -C "$6" config "url.` + bare + `.insteadOf" "https://github.com/me/$3" &&
	case " $* " in *" --push "*) git -C "$6" push -q origin HEAD:main ;; esac ;;
*) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestOwnRepo(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	if _, err := ownRepo(repo); err == nil {
		t.Fatal("accepted a repo without origin")
	}
	gitRun(t, repo, "remote", "add", "origin", "/somewhere/else")
	if _, err := ownRepo(repo); err == nil || !strings.Contains(err.Error(), "isn't a GitHub repo") {
		t.Fatalf("non-GitHub origin: %v", err)
	}
	gitRun(t, repo, "remote", "set-url", "origin", "git@github.com:me/x.git")
	cases := map[string]string{
		`{"isPrivate":true,"owner":{"login":"me"}}`:   "",
		`{"isPrivate":false,"owner":{"login":"me"}}`:  "public",
		`{"isPrivate":true,"owner":{"login":"them"}}`: "belongs to them",
		`{"isPrivate":true,"owner":{"login":"Me"}}`:   "",
		`not json`: "couldn't look up",
		`{"isPrivate":false,"owner":{"login":"them"}}`: "belongs to them",
	}
	for view, want := range cases {
		fakeGh(t, "", view)
		public, err := ownRepo(repo)
		if want == "public" {
			if err != nil || !public {
				t.Errorf("%s: got %v %v, want public", view, public, err)
			}
			continue
		}
		if public || (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: got %v %v, want %q", view, public, err, want)
		}
	}
}

func TestCreateProjectOnGithub(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@t")
	}
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare", "-b", "main")
	fakeGh(t, bare, "")
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: Config{ScanDirs: []string{parent}}, reports: map[string]*CheckResult{}, checks: map[string]*CheckResult{}, hub: &Hub{}}
	if _, err := a.CreateProject("taken", true); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("taken name: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "taken")); !os.IsNotExist(err) {
		t.Fatal("a taken GitHub name left a local repo behind")
	}
	p, err := a.CreateProject("new1", true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Sync || !a.projects[0].Sync {
		t.Fatalf("sync not on: %+v %+v", p, a.projects)
	}
	if got, want := gitRun(t, bare, "rev-parse", "main"), gitRun(t, p.Repo, "rev-parse", "main"); got != want {
		t.Fatalf("GitHub has %s, local %s", got, want)
	}
}

func TestPublishExistingProject(t *testing.T) {
	a := taskTestApp(t)
	bare := t.TempDir()
	gitRun(t, bare, "init", "-q", "--bare", "-b", "main")
	fakeGh(t, bare, "")
	repo := t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.txt", "one\n")
	commitAll(t, repo, "one")
	p := Project{Slug: "p", Repo: repo, Base: "main"}
	a.projects = []Project{p}
	for name, want := range map[string]string{"taken": "already exists", "-bad": "use letters"} {
		if _, err := a.Publish("p", name, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	if _, err := a.Publish("p", "new1", true); err == nil || !strings.Contains(err.Error(), "author email") {
		t.Fatalf("public without an author email: %v", err)
	}
	if hasOrigin(repo) {
		t.Fatal("a refused publish left an origin behind")
	}
	got, err := a.Publish("p", "new1", false)
	if err != nil || !got.Sync || !a.projects[0].Sync {
		t.Fatalf("publish: %+v %v", got, err)
	}
	if gitRun(t, bare, "rev-parse", "main") != gitRun(t, repo, "rev-parse", "main") {
		t.Fatal("the base wasn't pushed")
	}
	if _, err := a.Publish("p", "new2", false); err == nil || !strings.Contains(err.Error(), "already has an origin") {
		t.Fatalf("second publish: %v", err)
	}
}

func TestPublicSyncPushesOnlyOnPush(t *testing.T) {
	a := taskTestApp(t)
	repo, other := syncFixture(t)
	fakeGh(t, "", `{"isPrivate":false,"owner":{"login":"me"}}`)
	p := Project{Slug: "p", Repo: repo, Base: "main", Sync: true}
	a.projects = []Project{p}
	if err := a.SetSync("p", true); err == nil || !strings.Contains(err.Error(), "author email") {
		t.Fatalf("public sync without an author email: %v", err)
	}
	if _, err := a.Push("p"); err == nil || !strings.Contains(err.Error(), "author email") {
		t.Fatalf("push without an author email: %v", err)
	}
	p.Commits.AuthorEmail = "t@t"
	a.projects = []Project{p}
	remote := func() string { gitRun(t, other, "fetch", "-q"); return gitRun(t, other, "rev-parse", "origin/main") }

	// Pulls still happen on their own; pushes wait.
	write(t, other, "g.txt", "elsewhere\n")
	commitAll(t, other, "elsewhere")
	gitRun(t, other, "push", "-q", "origin", "main")
	write(t, repo, "h.txt", "here\n")
	gitRun(t, repo, "add", "h.txt")
	gitRun(t, repo, "pull", "-q", "--no-rebase", "--no-edit", "origin", "main")
	before := remote()
	gitRun(t, repo, "commit", "-qm", "here")
	if st := a.syncProject(p, syncTimeout, false); !st.Public || st.Ahead != 1 || st.Error != "" || remote() != before {
		t.Fatalf("public repo pushed on its own: %+v", st)
	}
	if st, err := a.Push("p"); err != nil || st.Ahead != 0 || remote() != gitRun(t, repo, "rev-parse", "main") {
		t.Fatalf("push: %+v %v", st, err)
	}

	// A commit by another email would publish it, so nothing goes.
	write(t, repo, "i.txt", "mine\n")
	gitRun(t, repo, "add", "i.txt")
	gitRun(t, repo, "-c", "user.email=me@home.example", "commit", "-qm", "personal")
	before = remote()
	if _, err := a.Push("p"); err == nil || !strings.Contains(err.Error(), "me@home.example") || remote() != before {
		t.Fatalf("pushed a foreign commit: %v", err)
	}

	// Made private on GitHub: the next round pushes on its own again.
	gitRun(t, repo, "commit", "-q", "--amend", "--no-edit", "--reset-author")
	fakeGh(t, "", `{"isPrivate":true,"owner":{"login":"me"}}`)
	a.visible.Delete(repo)
	if st := a.syncProject(p, syncTimeout, false); st.Public || st.Ahead != 0 || remote() != gitRun(t, repo, "rev-parse", "main") {
		t.Fatalf("private repo didn't push: %+v", st)
	}
}

func TestSyncMirrorsChatBranchesOfPrivateRepos(t *testing.T) {
	a := taskTestApp(t)
	repo, other := syncFixture(t)
	fakeGh(t, "", `{"isPrivate":true,"owner":{"login":"me"}}`)
	p := Project{Slug: "p", Repo: repo, Base: "main", Sync: true}
	a.projects = []Project{p}
	gitRun(t, repo, "branch", "exo/chat/c1", "main")
	remoteHas := func(branch string) bool {
		gitRun(t, other, "fetch", "-q", "--prune")
		return exec.Command("git", "-C", other, "rev-parse", "--verify", "-q", "origin/"+branch).Run() == nil
	}
	if st := a.syncProject(p, syncTimeout, false); st.Error != "" || !remoteHas("exo/chat/c1") {
		t.Fatalf("chat branch not mirrored: %+v", st)
	}

	// A rebased branch still lands, and a deleted one goes.
	gitRun(t, repo, "checkout", "-q", "exo/chat/c1")
	gitRun(t, repo, "commit", "-q", "--amend", "-m", "rewritten")
	gitRun(t, repo, "checkout", "-q", "main")
	gitRun(t, repo, "branch", "exo/chat/c2", "main")
	if st := a.syncProject(p, syncTimeout, false); st.Error != "" {
		t.Fatalf("%+v", st)
	}
	gitRun(t, other, "fetch", "-q", "--prune")
	if gitRun(t, other, "rev-parse", "origin/exo/chat/c1") != gitRun(t, repo, "rev-parse", "exo/chat/c1") || !remoteHas("exo/chat/c2") {
		t.Fatal("origin doesn't match the local chat branches")
	}
	gitRun(t, repo, "branch", "-D", "exo/chat/c2")
	if st := a.syncProject(p, syncTimeout, false); st.Error != "" || remoteHas("exo/chat/c2") {
		t.Fatalf("deleted branch kept on origin: %+v", st)
	}

	// Public repos keep their chat branches to themselves.
	fakeGh(t, "", `{"isPrivate":false,"owner":{"login":"me"}}`)
	a.visible.Delete(repo)
	gitRun(t, repo, "branch", "exo/chat/c3", "main")
	if st := a.syncProject(p, syncTimeout, false); !st.Public || remoteHas("exo/chat/c3") {
		t.Fatalf("public repo pushed a chat branch: %+v", st)
	}
}
