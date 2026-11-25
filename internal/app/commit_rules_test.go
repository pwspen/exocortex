package app

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"exocortex/internal/jsonfile"
)

func TestSplitMessageAndProblems(t *testing.T) {
	title, body := splitMessage("Add rules\nwrapped\n\n# a comment\nWhy it matters.\n\nHow it was tested.\n\nCo-Authored-By: X <x@y>\nExo-Chat: abc\n")
	if title != "Add rules wrapped" || !slices.Equal(body, []string{"Why it matters.", "How it was tested."}) {
		t.Fatalf("title %q body %q", title, body)
	}
	if _, body := splitMessage("Title\n\nExo-Chat: abc\n"); len(body) != 0 {
		t.Fatalf("trailers counted as description: %q", body)
	}
	r := CommitRules{TitlePattern: `^[A-Z]`, BodyOver: 10, BodyMax: 1}
	if got := messageProblems("Fix it\n", 10, r); len(got) != 0 {
		t.Fatalf("a short title on a small commit passed nothing: %q", got)
	}
	got := strings.Join(messageProblems("fix "+strings.Repeat("x", 70)+"\n", 11, r), "; ")
	for _, want := range []string{"74-character title", "doesn't match", "no description"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if got := messageProblems("Fix\n\nOne.\nTwo.\n", 0, r); len(got) != 1 || !strings.Contains(got[0], "2-line description") {
		t.Fatalf("long description: %q", got)
	}
	if got := messageProblems("\n\n", 0, r); len(got) != 1 || got[0] != "has no title" {
		t.Fatalf("empty message: %q", got)
	}
}

func TestBranchCommitRules(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	write(t, dir, "README.md", "base\n")
	commitAll(t, dir, "base")
	if _, err := git(dir, "checkout", "-qb", "chat"); err != nil {
		t.Fatal(err)
	}
	// Already on GitHub's base, so neither its title nor its author count.
	write(t, dir, "theirs.txt", "x\n")
	commitAll(t, dir, strings.Repeat("long ", 20))
	if _, err := git(dir, "update-ref", "refs/remotes/origin/main", "HEAD"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "a.txt", "a\n")
	commitAll(t, dir, "Short title")
	r := CommitRules{AuthorName: "Pat", AuthorEmail: "pat@example.com"}
	steps := branchCommitRules(dir, "main", CheckPolicy{}, r, nil)
	if len(steps) != 2 || !steps[0].OK || steps[1].OK || !strings.Contains(steps[1].Output, `"Short title" was authored by t <t@t>`) ||
		strings.Contains(steps[1].Output, "long") || !strings.Contains(steps[1].Output, "--reset-author") {
		t.Fatalf("steps: %+v", steps)
	}
	if steps := branchCommitRules(dir, "main", CheckPolicy{}, CommitRules{}, nil); len(steps) != 1 || !steps[0].OK {
		t.Fatalf("without an identity only messages are checked: %+v", steps)
	}
	if steps := branchCommitRules(dir, "main", CheckPolicy{Disabled: []string{"commit_message", "commit_author"}}, r, nil); len(steps) != 0 {
		t.Fatalf("disabled checks ran: %+v", steps)
	}
	if _, err := gitEnv(dir, r.env("AUTHOR", "COMMITTER"), "commit", "-q", "--amend", "--no-edit", "--reset-author"); err != nil {
		t.Fatal(err)
	}
	// exo commits what an agent left as the project too.
	write(t, dir, "left.txt", "left\n")
	if err := snapshot(dir, "lowercase", r); err != nil {
		t.Fatal(err)
	}
	r.TitlePattern = `^[A-Z]`
	steps = branchCommitRules(dir, "main", CheckPolicy{}, r, nil)
	if len(steps) != 2 || steps[0].OK || !strings.Contains(steps[0].Output, `"lowercase" has a title`) || !steps[1].OK {
		t.Fatalf("steps: %+v", steps)
	}
}

func TestMessageHookChecksStagedProject(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	repo := t.TempDir()
	gitInit(t, repo)
	write(t, repo, "README.md", "# Fixture\n")
	commitAll(t, repo, "base")
	repo, err := repoRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	p := Project{Slug: "fixture", Name: "fixture", Repo: repo, Path: ".", Base: "main", Commits: CommitRules{TitleMax: 20}}
	if err := saveProjects([]Project{p}); err != nil {
		t.Fatal(err)
	}
	if err := installHook(repo, "commit-msg", `check --message "$1"`); err != nil {
		t.Fatal(err)
	}
	hooks, _ := repoHookPath(repo, "commit-msg")
	write(t, repo, "note.txt", "x\n")
	if _, err := git(repo, "add", "note.txt"); err != nil {
		t.Fatal(err)
	}
	commit := func(msg string) error {
		_, err := gitEnv(repo, []string{"EXO_TEST_CLI=1"}, "-c", "core.hooksPath="+filepath.Dir(hooks), "commit", "-qm", msg)
		return err
	}
	if err := commit("A title well over twenty characters"); err == nil || !strings.Contains(err.Error(), "over the limit of 20") {
		t.Fatalf("long title committed: %v", err)
	}
	if err := commit("Short title"); err != nil {
		t.Fatal(err)
	}
}

func TestMergeCommitsAsProjectIdentity(t *testing.T) {
	a, c, run, repo := mergeSetup(t)
	r := CommitRules{AuthorName: "Pat", AuthorEmail: "pat@users.noreply.github.com"}
	a.projects[0].Commits = r
	if _, err := a.Merge("c"); err == nil {
		t.Fatal("a commit by someone else should fail the merge")
	}
	if got := <-run.sent; !strings.Contains(got, "was authored by t <t@t>") {
		t.Fatalf("got %q", got)
	}
	// The agent recommits as the project and main moves, so landing rebases.
	mb, _ := gitLine(c.Worktree, "merge-base", "main", "HEAD")
	if _, err := gitEnv(c.Worktree, r.env("AUTHOR", "COMMITTER"), "rebase", "-q", "--exec", "git commit --amend --no-edit --reset-author", mb); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "other.txt", "main\n")
	commitAll(t, repo, "main change")
	a.event("c", Event{Kind: "end"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if got, _ := a.chat("c"); got.Commit != "" {
			break
		}
		if time.Now().After(deadline) {
			got, _ := a.chat("c")
			t.Fatalf("the recommitted chat should merge: %+v %+v", got, got.Checks)
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := git(repo, "log", "--format=%an <%ae> %cn <%ce>", "main~1..main")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "Pat <pat@users.noreply.github.com> Pat <pat@users.noreply.github.com>" {
			t.Fatalf("landed commits by someone else:\n%s", out)
		}
	}
}

func TestCommitRulesSettings(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	p := Project{Slug: "p", Repo: t.TempDir(), Path: "."}
	home := filepath.Join(sandboxDir(), "existing-chat", "projects.json")
	if err := jsonfile.Write(home, []Project{p}); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: []Project{p}, checks: map[string]*CheckResult{}, hub: &Hub{}}
	view, err := a.ProjectCommitRules("p")
	if err != nil || view.Values["title_max"] != float64(defaultTitleMax) || view.Values["author_email"] != "" {
		t.Fatalf("defaults: %+v %v", view.Values, err)
	}
	values := map[string]any{"title_max": 72, "title_pattern": `^[A-Z]`, "body_over": 50, "body_max": 0,
		"author_name": "Pat", "author_email": "pat@users.noreply.github.com"}
	if err := a.SetCommitRules("p", values); err != nil {
		t.Fatal(err)
	}
	want := CommitRules{TitlePattern: `^[A-Z]`, BodyOver: 50, AuthorName: "Pat", AuthorEmail: "pat@users.noreply.github.com"}
	var contained []Project
	if err := jsonfile.Read(home, &contained); err != nil {
		t.Fatal(err)
	}
	saved, err := loadProjects()
	if err != nil {
		t.Fatal(err)
	}
	for _, projects := range [][]Project{saved, a.projects, contained} {
		if projects[0].Commits != want {
			t.Fatalf("rules were not saved everywhere: %+v", projects[0].Commits)
		}
	}
	for key, bad := range map[string]any{"title_pattern": "(", "author_email": "pat", "author_name": "<Pat>", "title_max": 5} {
		changed := maps.Clone(values)
		changed[key] = bad
		if err := a.SetCommitRules("p", changed); err == nil {
			t.Fatalf("accepted %s %v", key, bad)
		}
	}
	if guide := checkPolicyGuide(a.projects[0], p.Repo, 4); !strings.Contains(guide, "must match the regular expression ^[A-Z]") ||
		!strings.Contains(guide, "must be by Pat <pat@users.noreply.github.com>") {
		t.Fatalf("guide: %s", guide)
	}
}
