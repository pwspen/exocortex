package history

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestCopyToAndMoveWorktrees(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{`{"id":"a","worktree":"/old/repo/.exo/wt/a"}`, `{"id":"b","worktree":"/old/repository/.exo/wt/b"}`} {
		if err = s.Save(string(c[7]), Record{Chat: json.RawMessage(c)}); err != nil {
			t.Fatal(err)
		}
	}
	copied := filepath.Join(dir, "copy.sqlite")
	if err = s.CopyTo(copied); err != nil {
		t.Fatal(err)
	}
	if err = s.CopyTo(copied); err == nil {
		t.Fatal("copying over an existing file should fail")
	}
	c, err := Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	// Only chats under the repo move; a repo whose path merely starts the same stays.
	if n, err := c.MoveWorktrees("/old/repo", "/new/repo"); err != nil || n != 1 {
		t.Fatalf("moved %d, %v", n, err)
	}
	chats, _ := c.Chats()
	var got []struct{ Worktree string }
	for _, raw := range chats {
		var w struct{ Worktree string }
		_ = json.Unmarshal(raw, &w)
		got = append(got, w)
	}
	if got[0].Worktree != "/new/repo/.exo/wt/a" || got[1].Worktree != "/old/repository/.exo/wt/b" {
		t.Fatalf("worktrees %+v", got)
	}
	// The source is untouched.
	orig, _ := s.Chats()
	var w struct{ Worktree string }
	_ = json.Unmarshal(orig[0], &w)
	if w.Worktree != "/old/repo/.exo/wt/a" {
		t.Fatal("copy changed the source:", w.Worktree)
	}
}
