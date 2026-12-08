package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestContainerMountsResolveAndRefuseExoHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "exo")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXO_HOME", home)
	repo, extra := t.TempDir(), t.TempDir()
	got, err := containerMounts(Project{Repo: repo, ContainerMounts: extra + "\n\n  " + repo + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	realRepo, _ := filepath.EvalSymlinks(repo)
	realExtra, _ := filepath.EvalSymlinks(extra)
	if !slices.Equal(got, []string{realRepo, realExtra}) {
		t.Fatalf("got %q", got)
	}
	file := filepath.Join(extra, "f")
	_ = os.WriteFile(file, nil, 0o600)
	for _, bad := range []string{home, filepath.Join(home, "sandbox"), filepath.Dir(home), "/", "relative/path", filepath.Join(repo, "missing"), file} {
		if _, err := containerMounts(Project{Repo: repo, ContainerMounts: bad}); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if err := projectContainerSection.Fields[0].CheckText(extra + "\n" + home); err == nil || !strings.Contains(err.Error(), "secrets") {
		t.Fatalf("the field check let exo's home through: %v", err)
	}
}

// The Chats workspace sits under exo's own folder, so it must not be refused.
func TestContainerMountsSkipTheChatsCheckout(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	p, err := ensureChatsProject()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := containerMounts(p); err != nil || len(got) != 0 {
		t.Fatalf("got %q, %v", got, err)
	}
}

// The main checkout and listed folders mount read-only before the worktree
// and git mounts under them, which Podman then applies on top.
func TestContainerSeesTheMainCheckoutReadOnly(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	repo, extra := t.TempDir(), t.TempDir()
	gitInit(t, repo)
	write(t, repo, "f.txt", "x\n")
	commitAll(t, repo, "init")
	wt := filepath.Join(repo, ".exo", "wt", "chat")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "chat", wt).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	o := newOCI("podman")
	o.exoBin = t.TempDir()
	args, err := o.createArgs(Chat{ID: "c", Worktree: wt}, Project{Repo: repo, ContainerMounts: extra})
	if err != nil {
		t.Fatal(err)
	}
	realRepo, _ := filepath.EvalSymlinks(repo)
	realExtra, _ := filepath.EvalSymlinks(extra)
	var mounts []string
	for i, a := range args {
		if i > 0 && args[i-1] == "-v" {
			mounts = append(mounts, a)
		}
	}
	repoAt, extraAt := slices.Index(mounts, realRepo+":"+realRepo+":ro"), slices.Index(mounts, realExtra+":"+realExtra+":ro")
	worktreeAt := slices.Index(mounts, wt+":"+wt)
	if repoAt < 0 || extraAt < 0 || worktreeAt < 0 || repoAt > worktreeAt || extraAt > worktreeAt {
		t.Fatalf("mounts %q", mounts)
	}
	common, _ := filepath.EvalSymlinks(filepath.Join(repo, ".git"))
	if !slices.Contains(mounts, common+":"+common) {
		t.Fatalf("git folder no longer writable: %q", mounts)
	}
}
