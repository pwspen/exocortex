package app

// A chat's preview URL changes with every chat, so nothing can be bookmarked.
// Each project therefore gets one fixed tailnet port, its address, which shows
// the preview that last came up or that the person pointed it at, by switching
// the Tailscale Serve mapping rather than the process. Chats keep their own
// URLs too. When the shown preview stops, the address moves to another live
// preview of the project, else it is withdrawn. See docs/preview.md.

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
)

// projectPortFirst is where project addresses start. Chat ports come from
// the kernel's ephemeral range, far above, so the two never meet.
const projectPortFirst = 7801

// projectPreviewPort is the project's address port, picked on first use: the
// lowest from projectPortFirst no project holds and nothing here listens on.
func (a *App) projectPreviewPort(slug string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 {
		return 0, fmt.Errorf("no project %q", slug)
	}
	if a.projects[i].PreviewPort > 0 {
		return a.projects[i].PreviewPort, nil
	}
	used := map[int]bool{}
	for _, p := range a.projects {
		used[p.PreviewPort] = true
		for _, ports := range p.ServicePorts {
			for _, port := range ports {
				used[port] = true
			}
		}
	}
	port, err := pickProjectPort(used)
	if err != nil {
		return 0, err
	}
	a.projects[i].PreviewPort = port
	return port, saveProjects(a.projects)
}

// pickProjectPort is the lowest port from projectPortFirst that no project
// holds and nothing here listens on. Services share the range; see services.go.
func pickProjectPort(used map[int]bool) (int, error) {
	for port := projectPortFirst; port < 65536; port++ {
		if used[port] {
			continue
		}
		l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			continue
		}
		_ = l.Close()
		return port, nil
	}
	return 0, errors.New("no port left in the project range")
}

// showPreview points the project's address at the chat's preview and tells
// the project's other live previews which chat it shows now. It returns the
// address, or why there is none; the caller records it on the chat itself.
func (a *App) showPreview(id string, c Chat) (address string, err error) {
	host := a.publicHost()
	if host == "" {
		return "", errors.New("the project's address needs a public host; see Settings → Remote access")
	}
	port, err := a.projectPreviewPort(c.Project)
	if err == nil {
		err = previewServe(port, c.Port)
	}
	if err != nil {
		return "", fmt.Errorf("the project's address isn't mapped: %w", err)
	}
	a.shown.Store(c.Project, id)
	address = fmt.Sprintf("https://%s:%d/", host, port)
	for _, other := range a.projectPreviews(c.Project) {
		if other != id {
			a.setPreview(other, func(pv *Preview) { pv.Address, pv.Shows = address, id })
		}
	}
	return address, nil
}

// showLive points the address at a chat whose preview is already up.
func (a *App) showLive(id string, c Chat) error {
	address, err := a.showPreview(id, c)
	if err != nil {
		return err
	}
	a.setPreview(id, func(pv *Preview) { pv.Address, pv.Shows = address, id })
	return nil
}

// projectPreviews are the project's chats whose preview is up.
func (a *App) projectPreviews(slug string) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var ids []string
	for id, c := range a.chats {
		if c.Project == slug && c.Preview != nil && c.Preview.Up {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// unshowPreview runs when the chat's preview ends: if the address showed it,
// the address moves to another live preview of the project or is withdrawn.
func (a *App) unshowPreview(id string, c Chat) {
	if !a.shown.CompareAndDelete(c.Project, id) {
		return
	}
	for _, other := range a.projectPreviews(c.Project) {
		if oc, ok := a.chat(other); ok && other != id && a.showLive(other, oc) == nil {
			return
		}
	}
	if p, ok := a.project(c.Project); ok && p.PreviewPort > 0 {
		previewUnserve(p.PreviewPort)
	}
}

// ShowPreview points the project's address at this chat's preview, on request.
func (a *App) ShowPreview(id string) (Preview, error) {
	c, ok := a.chat(id)
	if !ok {
		return Preview{}, errors.New("no such chat")
	}
	if c.Preview == nil || !c.Preview.Up {
		return Preview{}, errors.New("the preview isn't up yet")
	}
	if err := a.showLive(id, c); err != nil {
		return Preview{}, err
	}
	return a.previewOf(id), nil
}
