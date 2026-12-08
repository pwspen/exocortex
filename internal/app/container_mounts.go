package app

// What a project's container chats may look at beyond their worktree: the
// main checkout, so a chat can see what the person has there, and the folders
// the project lists. All of it read-only, at the same paths as out here.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"exocortex/fields"
)

// containerMounts resolves a project's read-only folders for a new container.
// Symlinks are resolved so a mount under another, like the git folder under
// the checkout, nests the way Podman orders them. The Chats workspace lives
// under exo's own folder and holds only its README, so it shows no checkout.
func containerMounts(p Project) ([]string, error) {
	var paths []string
	if p.Slug != chatsProject {
		paths = append(paths, p.Repo)
	}
	for _, line := range strings.Split(p.ContainerMounts, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			paths = append(paths, t)
		}
	}
	var out []string
	for _, path := range paths {
		if err := checkMount(path); err != nil {
			return nil, err
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("container folder %s: %w", path, err)
		}
		if !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out, nil
}

// checkMount refuses what a read-only mount must never show: anything under
// exo's own folder, which holds secrets, or a folder that contains it, such
// as the home folder or the root.
func checkMount(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%q needs to be an absolute path", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", path)
	}
	home := exoHome()
	if within(path, home) || within(home, path) {
		return fmt.Errorf("%s would show exo's own folder %s, which holds secrets", path, home)
	}
	return nil
}

// within is whether path is dir or under it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

var projectContainerSection = fields.Section{
	Help: "Container chats see their worktree, the repo's git folder and the project's main checkout, read-only " +
		"at its own path, so a chat can look at what you have there. List other folders on this machine they " +
		"should also see read-only, one absolute path per line. Nothing under exo's own folder can be listed. " +
		"Containers created from now on get the list; a chat's existing container keeps what it started with.",
	Fields: []fields.Field{{Key: "container_mounts", Label: "Folders container chats also see", Kind: fields.Multiline,
		Placeholder: "/Users/you/projects/shared-lib", CheckText: func(s string) error {
			for _, line := range strings.Split(s, "\n") {
				if t := strings.TrimSpace(line); t != "" {
					if err := checkMount(t); err != nil {
						return err
					}
				}
			}
			return nil
		}}},
}

func (a *App) ProjectContainerSettings(slug string) (SettingsView, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SettingsView{}, errors.New("no such project")
	}
	return SettingsView{projectContainerSection, projectContainerSection.Values(p)}, nil
}

func (a *App) SetProjectContainer(slug string, values map[string]any) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	clean, err := projectContainerSection.Check(values)
	if err != nil {
		return err
	}
	mounts, _ := clean["container_mounts"].(string)
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(q Project) bool { return q.Slug == slug })
	if i < 0 {
		return fmt.Errorf("no project %q", slug)
	}
	a.projects[i].ContainerMounts = mounts
	return saveProjects(a.projects)
}
