package app

// A web interface may need more than one port: a data stream beside its page,
// a viewer beside a dashboard. A project names the extras in the exo.json of
// its main checkout under "ports", each the environment variable its preview
// task reads like PORT. A chat reserves a loopback port per name when it
// starts, since a container's published ports are fixed at creation, and the
// preview publishes each beside PORT. See docs/preview.md.

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
)

// maxExtraPorts bounds what one project may ask every chat to reserve.
const maxExtraPorts = 4

var portNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// previewPortNames are the extra port variables exo.json declares, sorted and
// without repeats, and why any were refused. PORT and HOST are exo's own.
func previewPortNames(names []string) ([]string, error) {
	var out, bad []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		switch {
		case n == "PORT" || n == "HOST" || !portNameRe.MatchString(n):
			bad = append(bad, n)
		case !slices.Contains(out, n):
			out = append(out, n)
		}
	}
	slices.Sort(out)
	var err error
	if len(bad) > 0 {
		err = fmt.Errorf("exo.json: \"ports\" must name variables like GRPC_PORT, not PORT, HOST or %q", strings.Join(bad, `", "`))
	} else if len(out) > maxExtraPorts {
		err = fmt.Errorf("exo.json: \"ports\" may name at most %d extra ports", maxExtraPorts)
		out = out[:maxExtraPorts]
	}
	return out, err
}

// freePorts asks the kernel for n unused loopback ports, holding each until
// all are picked so none repeats.
func freePorts(n int) ([]int, error) {
	var ports []int
	for range n {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer l.Close()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	return ports, nil
}

// allocatePorts reserves a port per name.
func allocatePorts(names []string) (map[string]int, error) {
	if len(names) == 0 {
		return nil, nil
	}
	ports, err := freePorts(len(names))
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(names))
	for i, n := range names {
		out[n] = ports[i]
	}
	return out, nil
}

// portNames are the chat's extra port variables, in a fixed order.
func (c Chat) portNames() []string {
	names := make([]string, 0, len(c.Ports))
	for n := range c.Ports {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// ports are the chat's loopback ports: PORT first, then the extras by name.
func (c Chat) ports() []int {
	var out []int
	if c.Port > 0 {
		out = append(out, c.Port)
	}
	for _, n := range c.portNames() {
		out = append(out, c.Ports[n])
	}
	return out
}

// portEnv is each extra port as the variable the preview task reads.
func (c Chat) portEnv() []string {
	var env []string
	for _, n := range c.portNames() {
		env = append(env, fmt.Sprintf("%s=%d", n, c.Ports[n]))
	}
	return env
}

// chatPorts makes sure the chat has a port for PORT and for every name its
// project's exo.json declares. A chat made before a name existed gets its port
// on first use on Home's machine; a container was created with its ports
// published, so a contained chat can't gain one later.
func (a *App) chatPorts(id string, p Project) (Chat, error) {
	names, err := previewPortNames(loadRepoConfig(p.Dir()).Ports)
	if err != nil {
		return Chat{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.chats[id]
	if !ok {
		return Chat{}, errors.New("no such chat")
	}
	var missing []string
	for _, n := range names {
		if c.Ports[n] == 0 {
			missing = append(missing, n)
		}
	}
	if c.Port == 0 || len(missing) > 0 {
		if a.sandbox(*c).Contained() {
			if c.Port == 0 {
				return Chat{}, errors.New("this chat's container was made before chats had preview ports; start a new chat for a preview")
			}
			return Chat{}, fmt.Errorf("this chat's container was made before exo.json named %s; start a new chat for a preview with it", strings.Join(missing, ", "))
		}
		if c.Port == 0 {
			missing = append(missing, "PORT")
		}
		ports, err := allocatePorts(missing)
		if err != nil {
			return Chat{}, err
		}
		if c.Ports == nil && len(names) > 0 {
			c.Ports = map[string]int{}
		}
		for n, p := range ports {
			if n == "PORT" {
				c.Port = p
			} else {
				c.Ports[n] = p
			}
		}
	}
	return *c, nil
}
