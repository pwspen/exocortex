package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"exocortex/agent"
)

func TestChatNamingAcrossHarnesses(t *testing.T) {
	for kind := range agent.Kinds {
		t.Run(kind, func(t *testing.T) {
			for _, result := range []string{"success", "error", "empty", "exhaust"} {
				t.Run(result, func(t *testing.T) {
					a := flowApp(t)
					a.hub = &Hub{}
					a.chats["chat"] = &Chat{ID: "chat", Agent: kind, Title: "original message"}
					calls := 0
					a.runners = map[string]Runner{"claude": textRunner{write: func(ctx context.Context, model, system, prompt string) (string, Turn, error) {
						calls++
						if result == "exhaust" || result == "error" && calls == 1 {
							return "", Turn{}, os.ErrDeadlineExceeded
						}
						if result == "empty" && calls == 1 {
							return "", Turn{}, nil
						}
						return "Fix chat naming", Turn{}, nil
					}}}
					a.nameChat("chat", "original message")
					want, attempts := "Fix chat naming", 2
					if result == "success" {
						attempts = 1
					}
					if result == "exhaust" {
						want = ""
					}
					if c := a.chats["chat"]; c.Short != want || c.Title != "original message" || calls != attempts {
						t.Fatalf("chat=%+v calls=%d, want short=%q calls=%d", c, calls, want, attempts)
					}
				})
			}
		})
	}
}

func TestOpenChatsKeepStartOrder(t *testing.T) {
	a := &App{chats: map[string]*Chat{
		"b": {ID: "b", Status: StatusWorking, Created: 2, Updated: 90},
		"a": {ID: "a", Status: StatusIdle, Unseen: true, Created: 1, Updated: 10},
		"m": {ID: "m", Status: StatusMerged, Created: 0},
		"c": {ID: "c", Status: StatusBlocked, Created: 3, Updated: 50},
	}, msgs: map[string][]Msg{}}
	got := a.OpenChats()
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "c" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Rank != 3 || got[1].Rank != -1 || got[2].Rank != 0 {
		t.Fatalf("ranks %d %d %d", got[0].Rank, got[1].Rank, got[2].Rank)
	}
}

func TestStaleChatsAreReadAndUnanswered(t *testing.T) {
	hour := int64(60 * 60 * 1000)
	now := 10 * hour
	old := now - hour - 1
	a := &App{cfg: Config{ChatLifetimeMinutes: 60}, chats: map[string]*Chat{
		"stale":   {Status: StatusIdle, SeenAt: old},
		"stopped": {Status: StatusInterrupted, SeenAt: old},
		"fresh":   {Status: StatusIdle, SeenAt: now - hour + 1},
		"unread":  {Status: StatusIdle, Unseen: true, SeenAt: old},
		"never":   {Status: StatusIdle},
		"working": {Status: StatusWorking, SeenAt: old},
		"asking":  {Status: StatusIdle, SeenAt: old, Asks: []Ask{{ID: "q"}}},
		"merged":  {Status: StatusMerged, SeenAt: old},
	}}
	got := a.staleChats(now)
	slices.Sort(got)
	if !slices.Equal(got, []string{"stale", "stopped"}) {
		t.Fatalf("got %v", got)
	}
	a.cfg.ChatLifetimeMinutes = 0
	if got := a.staleChats(now); got != nil {
		t.Fatalf("off: %v", got)
	}
}

func TestMarkSeenStartsTheClock(t *testing.T) {
	a := &App{chats: map[string]*Chat{"a": {ID: "a", Status: StatusIdle, Unseen: true}}, hub: &Hub{}}
	a.MarkSeen("a")
	if c := a.chats["a"]; c.Unseen || c.SeenAt == 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestSetMovesSinceOnlyOnChange(t *testing.T) {
	c := &Chat{Status: StatusIdle, Since: 1}
	c.set(StatusIdle)
	if c.Since != 1 {
		t.Fatal("same status moved Since")
	}
	c.set(StatusWorking)
	if c.Since == 1 || c.Status != StatusWorking {
		t.Fatalf("got %+v", c)
	}
}

func TestChatCommits(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if _, err := git(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("a.txt", "one\ntwo\n")
	run("add", "-A")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "chat")
	write("a.txt", "one\nthree\nfour\n")
	run("commit", "-q", "-am", "first")
	write("b.txt", "x\n")
	run("add", "-A")
	run("commit", "-q", "-m", "second")
	got := chatCommits(dir, "main")
	if len(got) != 2 {
		t.Fatalf("got %d commits: %+v", len(got), got)
	}
	if got[0].Title != "first" || got[0].Adds != 2 || got[0].Dels != 1 {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Title != "second" || got[1].Adds != 1 || got[1].Dels != 0 || got[1].Time == 0 {
		t.Errorf("second = %+v", got[1])
	}
}

// quietRunner is an agent with nothing running.
type quietRunner struct{ Runner }

func (quietRunner) Text(context.Context, string, string, string) (string, Turn, error) {
	return "", Turn{}, os.ErrNotExist
}

func (quietRunner) Stop(agent.Chat) error                  { return nil }
func (quietRunner) Forget(string)                          {}
func (quietRunner) Raw(agent.Chat) (string, []byte, error) { return "", nil, nil }

// readerRunner models an RPC adapter: Raw needs the protocol reader to resume
// after its synchronous Event callback returns.
type readerRunner struct {
	quietRunner
	requested chan struct{}
	resume    <-chan struct{}
}

func (r readerRunner) Raw(agent.Chat) (string, []byte, error) {
	r.requested <- struct{}{}
	<-r.resume
	return "session.jsonl", []byte("{\"thread\":\"saved\"}\n"), nil
}

func TestEndEventDoesNotWaitForTranscriptReader(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		name := "completion"
		if inFlight {
			name = "save already waiting for reader"
		}
		t.Run(name, func(t *testing.T) {
			a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
			a.hub = &Hub{}
			a.chats["c"] = &Chat{ID: "c", Project: "p", Agent: "fake", Session: "session", Status: StatusWorking}
			a.msgs["c"] = []Msg{{Role: "assistant", Text: "Committed."}}
			resume := make(chan struct{})
			run := readerRunner{requested: make(chan struct{}, 4), resume: resume}
			a.runners = map[string]Runner{"fake": run}
			sub := a.hub.add()
			defer a.hub.drop(sub)
			saved := make(chan struct{})
			if inFlight {
				go func() { a.persist("c", "prompt"); close(saved) }()
				select {
				case <-run.requested:
				case <-time.After(5 * time.Second):
					close(resume)
					t.Fatal("prompt save never requested the transcript")
				}
			} else {
				close(saved)
			}
			returned := make(chan struct{})
			go func() {
				a.event("c", Event{Kind: "end", Turns: []Turn{{Input: 7}}})
				close(returned)
			}()
			select {
			case <-returned:
				select {
				case <-sub.ch:
				default:
					t.Error("completion wasn't published before the reader resumed")
				}
			case <-time.After(time.Second):
				t.Error("completion callback blocked on transcript persistence")
			}
			close(resume)
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
				t.Fatal("completion callback never recovered")
			}
			<-saved
			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, running := a.finishing.Load("c"); !running {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("background completion never finished")
				}
				time.Sleep(time.Millisecond)
			}
			if turns := savedUsage(t, a, "c"); len(turns) != 1 || turns[0].Input != 7 {
				t.Fatalf("completion lost or duplicated usage: %+v", turns)
			}
			if b, err := os.ReadFile(filepath.Join(chatAssetsDir("c"), "raw", "session.jsonl")); err != nil || string(b) != "{\"thread\":\"saved\"}\n" {
				t.Fatalf("raw transcript wasn't saved: %q %v", b, err)
			}
		})
	}
}

func TestReopenRestoresClosedChat(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "init")
	p := Project{Slug: "p", Repo: repo, Base: "main"}
	branch, dir, err := createWorktree(p, "c", "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "c", Project: "p", Agent: "fake", Branch: branch, Worktree: dir, Status: StatusIdle, SeenAt: 1}
	a := &App{cfg: Config{ChatLifetimeMinutes: 60}, projects: []Project{p}, chats: map[string]*Chat{"c": c},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": quietRunner{}},
		hub: &Hub{}}
	if _, err := a.Reopen("c"); err == nil {
		t.Fatal("an open chat shouldn't reopen")
	}
	if err := a.Close("c"); err != nil {
		t.Fatal(err)
	}
	a.waitCleanup("c")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("close should remove the worktree")
	}
	got, err := a.Reopen("c")
	if err != nil {
		t.Fatal(err)
	}
	a.waitSetup("c")
	if got.Status != StatusIdle || got.Worktree != dir {
		t.Fatalf("got %+v", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil || string(b) != "b\n" {
		t.Fatalf("uncommitted work should come back from the close snapshot: %q %v", b, err)
	}
	if head, _ := gitLine(dir, "branch", "--show-current"); head != branch {
		t.Fatalf("on %q", head)
	}
	if stale := a.staleChats(nowMs()); len(stale) != 0 {
		t.Fatalf("a reopened chat shouldn't expire right away: %v", stale)
	}
}

func TestSendReopensClosedChat(t *testing.T) {
	isolatedGitHooks(t)
	a, c, run, _ := mergeSetup(t)
	t.Setenv("EXO_HOME", t.TempDir())
	if err := a.Close(c.ID); err != nil {
		t.Fatal(err)
	}
	a.waitCleanup(c.ID)
	if _, err := a.send(c.ID, Reply{Text: "auto"}, whyChecks); err == nil {
		t.Fatal("an automatic send shouldn't reopen a closed chat")
	}
	if _, err := a.Send(c.ID, Reply{Text: "Follow up"}); err != nil {
		t.Fatal(err)
	}
	if got := <-run.sent; !strings.Contains(got, "Follow up") {
		t.Fatalf("reply lost: %s", got)
	}
	if got, _ := a.chat(c.ID); !got.open() {
		t.Fatalf("send should reopen the chat: %s", got.Status)
	}
	a.mu.Lock()
	a.chats[c.ID].Status = StatusImported
	a.mu.Unlock()
	if _, err := a.Send(c.ID, Reply{Text: "again"}); err == nil {
		t.Fatal("imported chats stay read-only")
	}
}

// mergeSetup is a project with a chat whose branch changed f.txt, and an App
// whose agent records what it's sent.
func mergeSetup(t *testing.T) (*App, *Chat, sendRunner, string) {
	t.Helper()
	// Not t.TempDir: transcripts are still being written in the background
	// when a test ends, and that cleanup fails on a changing directory.
	repo, err := os.MkdirTemp("", "merge")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	gitInit(t, repo)
	write(t, repo, ".gitignore", ".exo/\n")
	write(t, repo, "README.md", "# t\n")
	write(t, repo, "f.txt", "base\n")
	commitAll(t, repo, "init")
	p := Project{Slug: "p", Repo: repo, Base: "main"}
	branch, dir, err := createWorktree(p, "c", "main")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "f.txt", "chat\n")
	commitAll(t, dir, "chat change")
	run := sendRunner{quietRunner{}, make(chan string, 4)}
	c := &Chat{ID: "c", Project: "p", Agent: "fake", Branch: branch, Worktree: dir, Status: StatusIdle}
	a := &App{cfg: Config{AutoFixRounds: 2}, projects: []Project{p}, chats: map[string]*Chat{"c": c},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": run},
		hub: &Hub{}}
	t.Cleanup(func() {
		a.cleanups.Range(func(_, done any) bool { <-done.(chan struct{}); return true })
	})
	return a, c, run, repo
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMergeConflictGoesToAgentAndRetries(t *testing.T) {
	a, c, run, repo := mergeSetup(t)
	write(t, repo, "f.txt", "main\n")
	commitAll(t, repo, "main change")
	if _, err := a.Merge("c"); err == nil {
		t.Fatal("a conflict should fail the merge")
	}
	if got := <-run.sent; !strings.Contains(got, "git rebase main") || !strings.Contains(got, "f.txt") {
		t.Fatalf("got %q", got)
	}
	got, _ := a.chat("c")
	if got.ideating() || !got.Task || !got.MergeRetry || got.AutoFixes != 1 {
		t.Fatalf("the fix should run as a task and retry: %+v", got)
	}

	// The agent resolves the conflict and ends its turn.
	if _, err := git(c.Worktree, "rebase", "main"); err == nil {
		t.Fatal("expected a conflict")
	}
	write(t, c.Worktree, "f.txt", "both\n")
	if _, err := git(c.Worktree, "add", "f.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := gitEnv(c.Worktree, []string{"GIT_EDITOR=true"}, "rebase", "--continue"); err != nil {
		t.Fatal(err)
	}
	a.event("c", Event{Kind: "end"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if got, _ := a.chat("c"); got.Commit != "" {
			if got.Status != StatusIdle || got.Landed != len(got.Commits) {
				t.Fatalf("a merge should leave the chat open with its commits landed: %+v", got)
			}
			for _, commit := range got.Commits {
				if commit.LandedAt == 0 || commit.LandedAt > got.Updated {
					t.Fatalf("missing merge time for recap: %+v", commit)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			got, _ := a.chat("c")
			t.Fatalf("the fixed chat should merge: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "f.txt")); string(b) != "both\n" {
		t.Fatalf("main has %q", b)
	}
	if merges, _ := gitLine(repo, "rev-list", "--merges", "main"); merges != "" {
		t.Fatal("main should stay linear")
	}
}

func TestMergeConflictRestartsFailedOrInterruptedAgent(t *testing.T) {
	for _, status := range []string{StatusFailed, StatusInterrupted} {
		t.Run(status, func(t *testing.T) {
			t.Setenv("EXO_HOME", t.TempDir())
			a, c, run, repo := mergeSetup(t)
			c.Status = status
			write(t, repo, "f.txt", "main\n")
			commitAll(t, repo, "main change")
			if _, err := a.Merge("c"); err == nil {
				t.Fatal("a conflict should fail the merge")
			}
			select {
			case prompt := <-run.sent:
				if !strings.Contains(prompt, "git rebase main") {
					t.Fatalf("missing repair instructions: %q", prompt)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("merge conflict did not restart the agent")
			}
			got, _ := a.chat("c")
			if got.Status != StatusWorking || !got.MergeRetry || got.AutoFixes != 1 {
				t.Fatalf("repair did not start with a bounded retry: %+v", got)
			}
		})
	}
}

func TestMergeCheckFailureGoesToAgent(t *testing.T) {
	a, c, run, repo := mergeSetup(t)
	write(t, repo, "legacy.zzz", "untouched legacy source\n")
	commitAll(t, repo, "legacy source")
	write(t, c.Worktree, "x.zzz", "no toolchain\n")
	commitAll(t, c.Worktree, "unchecked file")
	if _, err := a.Merge("c"); err == nil {
		t.Fatal("failing checks should fail the merge")
	}
	if got := <-run.sent; !strings.Contains(got, "\n\nMerging this chat failed: exo's checks failed") || !strings.Contains(got, "x.zzz") {
		t.Fatalf("got %q", got)
	}
}

func TestMergeFailureOutsideTheChatStaysWithPerson(t *testing.T) {
	a, _, run, repo := mergeSetup(t)
	// Local edits in the main checkout block the fast-forward.
	write(t, repo, "f.txt", "local\n")
	if _, err := a.Merge("c"); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatalf("got %v", err)
	}
	select {
	case got := <-run.sent:
		t.Fatalf("the agent shouldn't be sent %q", got)
	case <-time.After(200 * time.Millisecond):
	}
	if got, _ := a.chat("c"); got.MergeRetry || got.AutoFixes != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestReopenMergedChatUsesCurrentBase(t *testing.T) {
	repo := t.TempDir()
	gitInit(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "init")
	p := Project{Slug: "p", Repo: repo, Base: "main"}
	branch, dir, err := createWorktree(p, "c", "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "c", Project: "p", Agent: "fake", Branch: branch, Worktree: dir, Status: StatusIdle, SeenAt: 1}
	a := &App{cfg: Config{ChatLifetimeMinutes: 60}, projects: []Project{p}, chats: map[string]*Chat{"c": c},
		msgs: map[string][]Msg{}, runners: map[string]Runner{"fake": quietRunner{}},
		hub: &Hub{}}
	if _, err := a.Reopen("c"); err == nil {
		t.Fatal("an open chat shouldn't reopen")
	}
	a.finish("c", StatusMerged, "old")
	a.waitCleanup("c")
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("new base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "advance base")
	got, err := a.Reopen("c")
	if err != nil {
		t.Fatal(err)
	}
	a.waitSetup("c")
	if got.Status != StatusIdle || got.Worktree != dir {
		t.Fatalf("got %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if got.Commit != "" || len(got.Commits) != 0 {
		t.Fatal("stale merge metadata")
	}
	if head, _ := gitLine(dir, "branch", "--show-current"); head != branch {
		t.Fatalf("on %q", head)
	}
	if stale := a.staleChats(nowMs()); len(stale) != 0 {
		t.Fatalf("a reopened chat shouldn't expire right away: %v", stale)
	}
}
