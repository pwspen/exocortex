package app

// Effort is a per-chat override, not a model or account default. Adapters expose
// their supported levels so future runners can use the same UI and validation.

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

func (a *App) effortCatalog(c Chat, directory string) (EffortCatalog, error) {
	levels, err := a.effortLevels(c, directory)
	if err != nil {
		return EffortCatalog{}, err
	}
	result := EffortCatalog{Levels: levels}
	if r, ok := a.runners[c.Agent]; ok {
		result.Default, err = r.DefaultEffort(c.Model, directory)
	}
	return result, err
}

type EffortCatalog struct {
	Levels  []string `json:"levels"`
	Default string   `json:"default"`
}

func (a *App) effortLevels(c Chat, directory string) ([]string, error) {
	r, ok := a.runners[c.Agent]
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
// before a chat exists.
func (a *App) EffortLevels(project, slot, chat string) (EffortCatalog, error) {
	if chat != "" {
		c, ok := a.chat(chat)
		if !ok {
			return EffortCatalog{}, errors.New("no such chat")
		}
		p, ok := a.project(c.Project)
		if !ok {
			return EffortCatalog{}, errors.New("no such project")
		}
		return a.effortCatalog(c, effortDir(c, p))
	}
	p, ok := a.project(project)
	if !ok {
		return EffortCatalog{}, errors.New("no such project")
	}
	s, err := a.slot(slot)
	if err != nil {
		return EffortCatalog{}, err
	}
	return a.effortCatalog(Chat{Agent: s.Agent, Model: s.Model}, p.Dir())
}

// effortDir is where to discover a chat's effort levels. Closing removes the
// worktree, so an ended chat, which the next reply reopens, asks the project.
func effortDir(c Chat, p Project) string {
	if !c.open() {
		return p.Dir()
	}
	return filepath.Join(c.Worktree, p.Path)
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
	if err := a.validateEffort(c, effortDir(c, p), effort); err != nil {
		return err
	}
	a.mu.Lock()
	live := a.chats[id]
	if live.Status == StatusImported || live.Status == StatusWorking || live.Status == StatusBlocked {
		a.mu.Unlock()
		return errors.New("effort can only change between turns")
	}
	live.Effort = effort
	a.mu.Unlock()
	a.publish(id)
	go a.persist(id, "settings")
	return nil
}
