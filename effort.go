package main

// Effort is a per-chat override, not a model or account default. Adapters expose
// their supported levels so future runners can use the same UI and validation.

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

type effortRunner interface {
	Efforts(model, directory string) ([]string, error)
}

func intersectEfforts(a, b []string) []string {
	out := []string{}
	for _, level := range a {
		if slices.Contains(b, level) {
			out = append(out, level)
		}
	}
	return out
}

func (a *App) effortLevels(c Chat, directory string) ([]string, error) {
	r, ok := a.runners[c.Agent].(effortRunner)
	if !ok {
		return []string{}, nil
	}
	return r.Efforts(c.Model, directory)
}

func (a *App) validateEffort(c Chat, directory, effort string) error {
	// Empty leaves the agent's defaults alone, even if discovery is unavailable.
	if effort == "" {
		return nil
	}
	levels, err := a.effortLevels(c, directory)
	if err != nil {
		return err
	}
	if !slices.Contains(levels, effort) {
		return fmt.Errorf("effort %q is not supported by %s: %s", effort, c.Agent, c.Model)
	}
	return nil
}

// EffortLevels discovers capabilities in the chat's worktree, or in the project
// before a chat exists. OpenCode's catalog is directory-scoped.
func (a *App) EffortLevels(project, slot, chat string) ([]string, error) {
	if chat != "" {
		c, ok := a.chat(chat)
		if !ok {
			return nil, errors.New("no such chat")
		}
		p, ok := a.project(c.Project)
		if !ok {
			return nil, errors.New("no such project")
		}
		return a.effortLevels(c, filepath.Join(c.Worktree, p.Path))
	}
	p, ok := a.project(project)
	if !ok {
		return nil, errors.New("no such project")
	}
	s, err := a.slot(slot)
	if err != nil {
		return nil, err
	}
	return a.effortLevels(Chat{Agent: s.Agent, Model: s.Model}, p.Dir())
}

// SetEffort only records the next turn's setting. Never interrupt a live turn.
func (a *App) SetEffort(id, effort string) error {
	c, ok := a.chat(id)
	if !ok {
		return errors.New("no such chat")
	}
	p, ok := a.project(c.Project)
	if !ok {
		return errors.New("no such project")
	}
	if err := a.validateEffort(c, filepath.Join(c.Worktree, p.Path), effort); err != nil {
		return err
	}
	a.mu.Lock()
	live := a.chats[id]
	if !live.open() || live.Status == StatusWorking || live.Status == StatusBlocked {
		a.mu.Unlock()
		return errors.New("effort can only change between turns in an open chat")
	}
	live.Effort = effort
	a.mu.Unlock()
	a.publish(id)
	go a.persist(id, "settings")
	return nil
}
