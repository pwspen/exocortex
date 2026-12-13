package app

// The MCP servers exo manages for chats besides its own: which ones there are,
// which projects get them, and which of their tools run without review. See
// mcp_servers.md.

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"exocortex/agent"
)

// MCPServer is one managed server as configured. Chats get it resolved for
// where they run, as an agent.ManagedServer.
type MCPServer struct {
	// Name is how agents know it: its tools are mcp__<name>__<tool>.
	Name string `json:"name"`
	// Command starts a stdio server and URL reaches an HTTP one; one or the
	// other. Command may use ${exo}, ${home}, ${chat}, ${dir} and ${mcp}.
	Command []string `json:"command,omitempty"`
	URL     string   `json:"url,omitempty"`
	// Host runs the command on Home, exo's own machine, and relays it to the
	// chat through exo's HTTP, so a program on this desktop is reachable from
	// any runner. One process is shared by every chat. See mcp_relay.go.
	Host bool `json:"host,omitempty"`
	// Device is the tailnet name of an idle exo that runs the server instead,
	// the one its own MCP clients set up under Name; Home relays it to chats.
	// It has no command here. See mcp_device.go.
	Device string `json:"device,omitempty"`
	// Projects are the slugs whose chats get it. None means every project.
	Projects []string `json:"projects,omitempty"`
	// Allowed are the tools that run without review. The rest follow the
	// approval path like any other MCP call.
	Allowed []string `json:"allowed,omitempty"`
}

// browserTools are Playwright's routine calls: navigating, inspecting, clicking
// and reading output. Evaluating or running code is left to review.
var browserTools = []string{
	"browser_navigate", "browser_navigate_back", "browser_snapshot", "browser_click",
	"browser_type", "browser_fill_form", "browser_hover", "browser_press_key",
	"browser_select_option", "browser_wait_for", "browser_tabs", "browser_close",
	"browser_console_messages", "browser_network_requests", "browser_take_screenshot",
	"browser_resize", "browser_handle_dialog", "browser_drag", "browser_scroll",
}

// builtinServers is the managed browser; see playwright.go for the command.
var builtinServers = []MCPServer{{
	Name:    "playwright",
	Command: []string{"${exo}", "playwright-mcp", "${home}", "${chat}", "${dir}", "${mcp}"},
	Allowed: browserTools,
}}

// relayed says chats reach it through exo's relay rather than starting it.
func (s MCPServer) relayed() bool { return s.Host || s.Device != "" }

// A nil list is the built-ins. An empty list is an explicit choice of none.
func effectiveServers(list []MCPServer) []MCPServer {
	if list == nil {
		return slices.Clone(builtinServers)
	}
	return list
}

var serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func validateServers(list []MCPServer) error {
	seen := map[string]bool{}
	for _, s := range list {
		if !serverName.MatchString(s.Name) {
			return fmt.Errorf("MCP server name %q needs lowercase letters, digits, - or _", s.Name)
		}
		if s.Name == mcpServer {
			return fmt.Errorf("%q is exo's own MCP server", s.Name)
		}
		if seen[s.Name] {
			return fmt.Errorf("two MCP servers are named %q", s.Name)
		}
		seen[s.Name] = true
		if s.Device != "" {
			if s.Host || len(s.Command) > 0 || s.URL != "" {
				return fmt.Errorf("MCP server %q runs on %s, which keeps its own command, so it takes no command, URL or Home", s.Name, s.Device)
			}
			if err := checkPublicHost(s.Device); err != nil {
				return fmt.Errorf("MCP server %q needs a device's tailnet name: %s %v", s.Name, s.Device, err)
			}
		} else if (len(s.Command) == 0) == (s.URL == "") {
			return fmt.Errorf("MCP server %q needs a command or a URL, not both", s.Name)
		}
		if s.URL != "" {
			if u, err := url.Parse(s.URL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
				return fmt.Errorf("MCP server %q needs an http or https URL", s.Name)
			}
		}
		if s.Host && len(s.Command) == 0 {
			return fmt.Errorf("MCP server %q runs on Home, so it needs a command", s.Name)
		}
		for _, arg := range s.Command {
			if arg == "" {
				return fmt.Errorf("MCP server %q has an empty argument", s.Name)
			}
			if s.Host && strings.ContainsAny(arg, "$") && strings.Contains(arg, "${") && !strings.Contains(arg, "${exo}") && !strings.Contains(arg, "${home}") {
				return fmt.Errorf("MCP server %q is shared by chats on Home, so its command can only use ${exo} and ${home}", s.Name)
			}
		}
		for _, tool := range s.Allowed {
			if tool == "" || strings.ContainsAny(tool, " \t\n") {
				return fmt.Errorf("MCP server %q has an invalid tool name %q", s.Name, tool)
			}
		}
	}
	return nil
}

// chatServers is what a chat's agent gets: the servers its project has, with
// their commands filled in for where the chat runs. dir is the project folder
// as the agent sees it.
func (a *App) chatServers(c Chat, dir string, sb Sandbox) []agent.ManagedServer {
	self, err := sb.Exo()
	if err != nil {
		return nil
	}
	home := exoHome()
	if sb.Contained() {
		home = containerHome
	}
	mcp, _ := (host{a}).MCP(c.ID)
	expand := strings.NewReplacer("${exo}", self, "${home}", home, "${chat}", c.ID, "${dir}", dir, "${mcp}", mcp)
	var out []agent.ManagedServer
	for _, s := range a.serverList() {
		if len(s.Projects) > 0 && !slices.Contains(s.Projects, c.Project) {
			continue
		}
		if s.relayed() {
			out = append(out, agent.ManagedServer{Name: s.Name, URL: mcp + "/servers/" + s.Name, Token: true, Allowed: slices.Clone(s.Allowed)})
			continue
		}
		var command []string
		for _, arg := range s.Command {
			command = append(command, expand.Replace(arg))
		}
		out = append(out, agent.ManagedServer{Name: s.Name, Command: command, URL: s.URL, Allowed: slices.Clone(s.Allowed)})
	}
	return out
}

func (a *App) serverList() []MCPServer {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return effectiveServers(a.cfg.MCPServers)
}

// saveServers replaces the list. Chats started from now on get it; a running
// chat keeps the servers and rules it began with.
func (a *App) saveServers(list []MCPServer) error {
	if list == nil {
		return errors.New("send a list of MCP servers")
	}
	if err := validateServers(list); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := updateConfig(func(c *Config) { c.MCPServers = list }); err != nil {
		return err
	}
	a.cfg.MCPServers = list
	return nil
}

// ServersView is the settings page's: the list, what can be restored, and the
// projects a server may be limited to.
type ServersView struct {
	Servers  []MCPServer     `json:"servers"`
	Builtins []MCPServer     `json:"builtins"`
	Projects []ServerProject `json:"projects"`
	// Devices are the idle exos a server can run on instead of Home.
	Devices []ServerDevice `json:"devices"`
}

// ServerProject is a project as the page offers it. Contained says its new
// chats run in a container, where this machine's loopback isn't reachable.
type ServerProject struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Contained bool   `json:"contained,omitempty"`
}

func (a *App) serversView() ServersView {
	view := ServersView{Servers: a.serverList(), Builtins: builtinServers, Devices: linkedDevices()}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, p := range a.projects {
		if !p.Archived && p.Slug != chatsProject {
			sb, ok := a.sandboxes[cmp.Or(p.Runner, a.cfg.Sandbox, SandboxHost)]
			view.Projects = append(view.Projects, ServerProject{p.Slug, p.Name, ok && sb.Contained()})
		}
	}
	return view
}
