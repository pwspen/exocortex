package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Reserved independently of display names and user-generated slugs.
const chatsProject = "_chats"

// prepareChats provisions and registers the managed workspace during server
// startup, including preview servers. Loading an App alone never provisions it.
func (a *App) prepareChats() error {
	p, err := ensureChatsProject()
	if err != nil {
		return err
	}
	a.projects = append([]Project{p}, a.projects...)
	return nil
}

func ensureChatsProject() (Project, error) {
	dir := filepath.Join(exoHome(), "chats")
	lock := repoLock(dir)
	lock.Lock()
	defer lock.Unlock()
	p := Project{Slug: chatsProject, Name: "Chats", Repo: dir, Base: "main"}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return p, err
	}
	if !hasCommits(dir) {
		if _, err := git(dir, "init", "-q", "-b", "main"); err != nil {
			return p, err
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Chats\n\nA managed scratch workspace for conversations outside a project.\nDo not assume a target repository. Ask the person to add the conversation to a project before working on that repository.\n"), 0o600); err != nil {
			return p, err
		}
		// This internal bootstrap must not run a global pre-commit hook, which
		// could invoke exo again before this first commit has completed.
		for _, args := range [][]string{{"add", "README.md"}, {"-c", "core.hooksPath=/dev/null", "-c", "user.name=exo", "-c", "user.email=exo@localhost", "commit", "-qm", "Start Chats workspace"}} {
			if _, err := git(dir, args...); err != nil {
				return p, err
			}
		}
	}
	return p, prepareRepo(dir)
}

// Handoff starts a fresh agent in the destination repo. Raw sessions and branches
// remain in their original workspace; conversation text is explicit context.
func (a *App) Handoff(id, project string) (Chat, error) {
	a.mu.RLock()
	c := a.chats[id]
	if c == nil {
		a.mu.RUnlock()
		return Chat{}, errors.New("no such chat")
	}
	source := *c
	a.mu.RUnlock()
	if source.Project != chatsProject {
		return Chat{}, errors.New("only standalone chats can be added to a project")
	}
	if source.Status == StatusWorking || source.Status == StatusBlocked {
		return Chat{}, errors.New("stop the chat before adding it to a project")
	}
	p, ok := a.project(project)
	if !ok || project == chatsProject || p.Archived {
		return Chat{}, errors.New("choose an active project")
	}
	msgs, err := a.chatMessages(id)
	if err != nil {
		return Chat{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Continue this conversation in the selected project. Treat the conversation below as background, not new authorization to implement. Review the project context and discuss the next step with me. The original conversation is %s. Files and attachments remain there.\n\n", id)
	for _, m := range msgs {
		if m.Role == "user" || m.Role == "assistant" {
			fmt.Fprintf(&text, "[%s]\n%s\n\n", m.Role, m.Text)
		}
	}
	slot, effort := source.Slot, source.Effort
	a.mu.RLock()
	found := false
	for _, s := range a.cfg.Roster {
		if s.Name == slot && s.Agent == source.Agent && s.Model == source.Model {
			found = true
		}
	}
	a.mu.RUnlock()
	if !found {
		slot, effort = "auto", ""
	}
	return a.NewChat(project, slot, effort, "", Reply{origin: id, Text: text.String()})
}
