package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"exocortex/internal/jsonfile"
)

// Display fields only: no settings, credentials, raw transcripts or sessions.
type previewSnapshot struct {
	Version  int
	Projects []Project
	Chats    []previewChat
	Tasks    []WorkItem
}
type previewChat struct {
	ID, Project, Title, Short, Agent, Model, Status string
	Role, QueueTask                                 string
	Created, Updated                                int64
	ActiveMS                                        int64
	Messages                                        []Msg
	Turns                                           []Turn
	Commits                                         []Commit
	Landed                                          int
}

func snapshotPath(repo string) string { return filepath.Join(repo, ".exo", "preview", "snapshot.json") }

var errNoProjects = errors.New("this repository has no registered projects")

func (a *App) savePreview(dir string) error {
	ps, _, err := a.projectsHere(dir)
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		return errNoProjects
	}
	if err := a.loadHistory(false, false); err != nil {
		return err
	}
	s := previewSnapshot{Version: 1}
	selected := map[string]bool{}
	for _, p := range ps {
		selected[p.Slug] = true
		s.Projects = append(s.Projects, Project{Slug: p.Slug, Name: p.Name, Path: p.Path, Base: p.Base})
	}
	for _, c := range a.chats {
		if !selected[c.Project] {
			continue
		}
		msgs, err := a.chatMessages(c.ID)
		if err != nil {
			return err
		}
		for i := range msgs {
			msgs[i].Images = nil
			msgs[i].Context = nil
		}
		db, e := a.historyDB()
		if e != nil {
			return e
		}
		rows, e := db.Records(c.ID, "usage", 0, -1)
		if e != nil {
			return e
		}
		turns, e := decodeRecords[Turn](rows)
		if e != nil {
			return e
		}
		s.Chats = append(s.Chats, previewChat{
			ID: c.ID, Project: c.Project, Title: c.Title, Short: c.Short, Agent: c.Agent, Model: c.Model, Status: c.Status,
			Role: c.Role, QueueTask: c.QueueTask, Created: c.Created, Updated: c.Updated, ActiveMS: c.ActiveMS,
			Messages: msgs, Turns: turns, Commits: c.Commits, Landed: c.Landed,
		})
	}
	items, err := a.workItems()
	if err != nil {
		return err
	}
	for _, w := range items {
		if selected[w.Project] {
			w.Approval, w.ApprovalHistory, w.ImagesChat = nil, nil, ""
			s.Tasks = append(s.Tasks, w)
		}
	}

	repo, err := repoRoot(dir)
	if err != nil {
		return err
	}
	path := snapshotPath(repo)
	if err := jsonfile.Write(path, s); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// seedPreview writes the snapshot a first serve uses, from the source home. A
// repo that home doesn't know gets an empty one, so the page still renders.
func seedPreview(dir, path string) error {
	a, err := newApp()
	if err == nil {
		err = a.savePreview(dir)
		a.closeHistory()
	}
	if !errors.Is(err, errNoProjects) {
		return err
	}
	if err := jsonfile.Write(path, previewSnapshot{Version: 1}); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func loadPreview(dir, repo string, contained bool) (previewSnapshot, error) {
	var s previewSnapshot
	path := snapshotPath(repo)
	err := jsonfile.Read(path, &s)
	if errors.Is(err, os.ErrNotExist) && contained {
		fmt.Fprintln(os.Stderr, "exo: no preview snapshot is visible here. Run `exo preview snapshot` from the host checkout and restart the preview. Older containers need to be recreated.")
		a, err := newApp()
		if err != nil {
			return s, err
		}
		defer a.closeHistory()
		projects, _, err := a.projectsHere(dir)
		return previewSnapshot{Version: 1, Projects: projects}, err
	}
	if errors.Is(err, os.ErrNotExist) {
		// Older host exports still work locally until the next explicit refresh.
		err = jsonfile.Read(filepath.Join(repo, ".exo", "preview.json"), &s)
		if errors.Is(err, os.ErrNotExist) {
			if err := seedPreview(dir, path); err != nil {
				return s, err
			}
			err = jsonfile.Read(path, &s)
		}
	}
	if err == nil && s.Version != 1 {
		err = fmt.Errorf("unsupported preview snapshot version %d", s.Version)
	}
	return s, err
}

// No startup workers run; repository reads use an independent clone, and the
// HTTP guard rejects mutations. Loaded display state stays in memory.
func previewCommand(args []string) error {
	if len(args) > 0 && args[0] == "run" {
		err := previewRunCommand(args[1:])
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, err := repoRoot(dir)
	if err != nil {
		return err
	}
	contained := os.Getenv("EXO_HOME") == containerHome
	if len(args) == 1 && args[0] == "snapshot" {
		if contained {
			return errors.New("run exo preview snapshot from the host checkout")
		}
		a, e := newApp()
		if e != nil {
			return e
		}
		defer a.closeHistory()
		return a.savePreview(dir)
	}
	if len(args) != 1 || args[0] != "serve" {
		return fmt.Errorf("usage: exo preview snapshot|serve")
	}
	s, err := loadPreview(dir, repo, contained)
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "exo-seeded-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	clone := filepath.Join(home, "repo")
	if _, err := git(repo, "clone", "--no-hardlinks", "--", repo, clone); err != nil {
		return err
	}
	installed := sccPath()
	_ = os.Setenv("EXO_HOME", filepath.Join(home, "home"))
	_ = os.Setenv("EXO_NO_AUTH", "1")
	a, err := newApp()
	if err != nil {
		return err
	}
	defer a.closeHistory()
	a.previewMode = true
	// Previews never install tools. They count with exo's own scc if it has one.
	a.loc.scc = func() (string, error) {
		if _, err := os.Stat(installed); err != nil {
			return "", errors.New("previews count lines with exo's own scc, which isn't installed yet")
		}
		return installed, nil
	}
	a.projects = s.Projects
	for i := range a.projects {
		a.projects[i].Repo = clone
	}
	if err := a.prepareChats(); err != nil {
		return err
	}
	for _, v := range s.Chats {
		c := &Chat{ID: v.ID, Project: v.Project, Title: v.Title, Short: v.Short, Agent: v.Agent, Model: v.Model, Status: v.Status,
			Role: v.Role, QueueTask: v.QueueTask, Created: v.Created, Updated: v.Updated, ActiveMS: v.ActiveMS,
			Worktree: clone, Commits: v.Commits, Landed: v.Landed}
		if c.Status == StatusWorking || c.Status == StatusBlocked {
			c.Status = StatusInterrupted
		}
		if c.open() {
			a.seat(c)
		}
		a.chats[c.ID] = c
		if c.open() {
			a.msgs[c.ID] = v.Messages
		}
		c.Ref = newChatRef()
		if err := a.storeChat(*c, v.Messages, v.Turns); err != nil {
			return err
		}
		for _, t := range v.Turns {
			c.Counts.add(t)
			c.Tokens += t.Tokens()
			c.Cost += t.Cost
		}
	}
	for _, w := range s.Tasks {
		if err := a.saveWork(w); err != nil {
			return err
		}
	}
	l, err := a.listen()
	if err != nil {
		return err
	}
	return a.serve(l)
}
