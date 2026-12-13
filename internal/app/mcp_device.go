package app

// A server on a device runs on one of the person's other machines, an idle exo
// such as the Mac with a CAD app, and Home's relay forwards each chat's message
// to it. The device only runs the commands its own MCP clients set up, looked
// up by name, so Home can pick one but never sends a command. It answers only
// its recorded Home, proven by Tailscale identity. See mcp_servers.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
)

// deviceOffers is what this machine agrees to run for its Home: the command
// servers Claude Code, Claude Desktop, Cursor and Codex have set up here.
func deviceOffers() []ImportedServer {
	home, err := os.UserHomeDir()
	if err != nil {
		return []ImportedServer{}
	}
	return slices.DeleteFunc(importableServers(home, nil), func(s ImportedServer) bool { return len(s.Command) == 0 })
}

// fromHome says the request came over Tailscale Serve from the Home this idle
// exo follows.
func (a *App) fromHome(r *http.Request) bool {
	_, host, ok := movePeer(r)
	a.mu.RLock()
	defer a.mu.RUnlock()
	return ok && a.role == roleIdle && a.homeAt != "" && host == a.homeAt
}

// serveDeviceOffers lists what this device runs, for Home's import.
func (a *App) serveDeviceOffers(w http.ResponseWriter, r *http.Request) {
	if !a.fromHome(r) {
		http.Error(w, "only this device's Home may ask", http.StatusForbidden)
		return
	}
	reply(w, deviceOffers(), nil)
}

// serveDeviceMCP relays one message from Home to the named server here.
func (a *App) serveDeviceMCP(w http.ResponseWriter, r *http.Request) {
	if !a.fromHome(r) {
		http.Error(w, "only this device's Home may ask", http.StatusForbidden)
		return
	}
	name := r.PathValue("name")
	offers := deviceOffers()
	i := slices.IndexFunc(offers, func(s ImportedServer) bool { return s.Name == name })
	if i < 0 {
		http.Error(w, "no MCP client on this device has a server named "+name, http.StatusNotFound)
		return
	}
	var req rpcMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMCPBody)).Decode(&req); err != nil {
		http.Error(w, "bad JSON-RPC request", http.StatusBadRequest)
		return
	}
	rl, err := a.relayFor(MCPServer{Name: name, Command: offers[i].Command})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	answerRelay(w, r, req, rl)
}

func deviceMCPURL(device, name string) string {
	return peerScheme + "://" + device + "/api/device/mcp/" + name
}

// forwardDevice passes a chat's message to the device and its answer back.
func forwardDevice(w http.ResponseWriter, r *http.Request, s MCPServer, body []byte) {
	ctx, cancel := context.WithTimeout(r.Context(), relayStart+relayCall)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deviceMCPURL(s.Device, s.Name), bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := moveClient.Do(req)
	if err != nil {
		http.Error(w, fmt.Sprintf("couldn't reach %s for MCP server %s: %v", s.Device, s.Name, err), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(res.Body, relayLine))
}

// ServerDevice is an idle exo linked to this Home, which can run servers.
type ServerDevice struct {
	Host string `json:"host"`
	Name string `json:"name"`
}

// linkedDevices are the idle exos on the tailnet that follow this Home.
func linkedDevices() []ServerDevice {
	self, peers, err := tailnet()
	if err != nil {
		return nil
	}
	var out []ServerDevice
	for _, p := range probePeers(peers) {
		if p.Role == roleIdle && p.answer.Home == self.Host && p.User == self.User {
			out = append(out, ServerDevice{Host: p.Host, Name: p.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// deviceImports asks each linked device what it runs, leaving out names Home
// already has.
func deviceImports(ctx context.Context, devices []ServerDevice, have []MCPServer) []ImportedServer {
	out := []ImportedServer{}
	for _, d := range devices {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerScheme+"://"+d.Host+"/api/device/mcp", nil)
		if err != nil {
			continue
		}
		res, err := moveClient.Do(req)
		if err != nil {
			continue
		}
		var offers []ImportedServer
		ok := res.StatusCode == http.StatusOK && json.NewDecoder(res.Body).Decode(&offers) == nil
		res.Body.Close()
		if !ok {
			continue
		}
		for _, o := range offers {
			taken := func(s MCPServer) bool { return s.Name == o.Name }
			if slices.ContainsFunc(have, taken) || slices.ContainsFunc(importedConfigs(out), taken) {
				continue
			}
			out = append(out, ImportedServer{MCPServer: MCPServer{Name: o.Name, Device: d.Host},
				Source: o.Source + " on " + d.Name + ": " + strings.Join(o.Command, " ")})
		}
	}
	return out
}
