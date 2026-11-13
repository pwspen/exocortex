package app

import (
	"fmt"
	"os"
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
	Created, Updated                                int64
	Messages                                        []Msg
	Turns                                           []Turn
	Commits                                         []Commit
}

func snapshotPath(repo string) string { return filepath.Join(repo, ".exo", "preview.json") }
func (a *App) savePreview(dir string) error {
	ps, _, err := a.projectsHere(dir)
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		return fmt.Errorf("this repository has no registered projects")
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
		s.Chats = append(s.Chats, previewChat{c.ID, c.Project, c.Title, c.Short, c.Agent, c.Model, c.Status, c.Created, c.Updated, msgs, turns, c.Commits})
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

// No startup workers run; repository reads use an independent clone, and the
// HTTP guard rejects mutations. Loaded display state stays in memory.
func previewCommand(args []string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, err := repoRoot(dir)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "snapshot" {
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
	path := snapshotPath(repo)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		home := os.Getenv("EXO_HOME")
		source := os.Getenv("EXO_PREVIEW_SOURCE_HOME")
		_ = os.Setenv("EXO_HOME", source)
		a, e := newApp()
		if e == nil {
			e = a.savePreview(dir)
			a.closeHistory()
		}
		_ = os.Setenv("EXO_HOME", home)
		if e != nil {
			return e
		}
	}
	var s previewSnapshot
	if err := jsonfile.Read(path, &s); err != nil {
		return err
	}
	if s.Version != 1 {
		return fmt.Errorf("unsupported preview snapshot version %d", s.Version)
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
	_ = os.Setenv("EXO_HOME", filepath.Join(home, "home"))
	_ = os.Setenv("EXO_NO_AUTH", "1")
	a, err := newApp()
	if err != nil {
		return err
	}
	defer a.closeHistory()
	a.previewMode = true
	a.projects = s.Projects
	for i := range a.projects {
		a.projects[i].Repo = clone
	}
	if err := a.prepareChats(); err != nil {
		return err
	}
	for _, v := range s.Chats {
		c := &Chat{ID: v.ID, Project: v.Project, Title: v.Title, Short: v.Short, Agent: v.Agent, Model: v.Model, Status: v.Status, Created: v.Created, Updated: v.Updated, Worktree: clone, Commits: v.Commits}
		if c.Status == StatusWorking || c.Status == StatusBlocked {
			c.Status = StatusInterrupted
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
