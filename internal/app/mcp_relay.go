package app

// A relay runs a managed MCP server's command on Home and fronts it over exo's
// HTTP as /mcp/servers/<name>, so a chat on any runner, a container included,
// reaches a program on this machine. One process serves every chat: exo does
// the MCP handshake once and answers each client's initialize from it. See
// mcp_servers.md.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// relayStart is how long the server has to answer initialize.
	relayStart = time.Minute
	// relayCall matches the MCP timeout agents run with.
	relayCall = 3 * time.Minute
	// relayLine caps one message from the server.
	relayLine = 16 << 20
)

type relay struct {
	name string
	mu   sync.Mutex
	// command is what cmd was started from; a changed setting restarts it.
	command []string
	cmd     *exec.Cmd
	stdin   io.Writer
	pending map[int64]chan json.RawMessage
	next    int64
	// ready closes once the handshake ended, with initErr saying how.
	ready   chan struct{}
	initErr error
	// server is the initialize result the process gave exo.
	server json.RawMessage
	// stderr, if set, gets the process's; a probe reports its tail.
	stderr io.Writer
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

func (m rpcMessage) isRequest() bool { return len(m.ID) > 0 && string(m.ID) != "null" }

// relayFor is the running relay for a server on Home, started and initialized
// if needed. Callers that find it starting wait for the handshake.
func (a *App) relayFor(s MCPServer) (*relay, error) {
	v, _ := a.relays.LoadOrStore(s.Name, &relay{name: s.Name})
	r := v.(*relay)
	r.mu.Lock()
	if r.cmd != nil && !slices.Equal(r.command, s.Command) {
		r.stopLocked()
	}
	if r.cmd != nil {
		ready := r.ready
		r.mu.Unlock()
		<-ready
		r.mu.Lock()
		defer r.mu.Unlock()
		return r, r.initErr
	}
	if err := r.startLocked(s.Command); err != nil {
		r.mu.Unlock()
		return nil, fmt.Errorf("start MCP server %s: %w", s.Name, err)
	}
	ready := r.ready
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), relayStart)
	defer cancel()
	params, _ := json.Marshal(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "exo", "version": "1"}})
	m, err := r.call(ctx, "initialize", params)
	if err == nil && len(m.Error) > 0 {
		err = fmt.Errorf("initialize: %s", m.Error)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.stopLocked()
		err = fmt.Errorf("start MCP server %s: %w", s.Name, err)
	} else {
		r.server = m.Result
		_ = r.writeLocked(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	}
	r.initErr = err
	close(ready)
	return r, err
}

// startLocked runs the command on Home, in exo's folder, with ${exo} and
// ${home} filled in. Chat tokens never reach it.
func (r *relay) startLocked(command []string) error {
	self, _ := os.Executable()
	expand := strings.NewReplacer("${exo}", self, "${home}", exoHome())
	args := make([]string, len(command))
	for i, arg := range command {
		args[i] = expand.Replace(arg)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = exoHome()
	cmd.Stderr = r.stderr
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.Contains(strings.SplitN(kv, "=", 2)[0], "_MCP_TOKEN")
	})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r.command, r.cmd, r.stdin = slices.Clone(command), cmd, stdin
	r.pending, r.ready, r.initErr, r.server = map[int64]chan json.RawMessage{}, make(chan struct{}), nil, nil
	go r.read(stdout, cmd)
	return nil
}

// stopLocked ends the process and fails every call waiting on it. The next
// relayFor starts it again.
func (r *relay) stopLocked() {
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	for id, ch := range r.pending {
		close(ch)
		delete(r.pending, id)
	}
	r.cmd, r.stdin, r.server = nil, nil, nil
}

// read delivers the server's responses. A request from the server, such as
// sampling, has no client here to answer it, so it gets an error back.
func (r *relay) read(stdout io.Reader, cmd *exec.Cmd) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), relayLine)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m rpcMessage
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.Method != "" {
			if m.isRequest() {
				r.mu.Lock()
				_ = r.writeLocked(map[string]any{"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{"code": -32601, "message": "exo's relay doesn't answer requests from the server"}})
				r.mu.Unlock()
			}
			continue
		}
		var id int64
		if json.Unmarshal(m.ID, &id) != nil {
			continue
		}
		r.mu.Lock()
		ch := r.pending[id]
		delete(r.pending, id)
		r.mu.Unlock()
		if ch != nil {
			ch <- bytes.Clone(line)
		}
	}
	_ = cmd.Wait()
	r.mu.Lock()
	if r.cmd == cmd {
		r.stopLocked()
	}
	r.mu.Unlock()
}

func (r *relay) writeLocked(msg map[string]any) error {
	if r.stdin == nil {
		return errors.New("the MCP server isn't running")
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	_, err = r.stdin.Write(append(b, '\n'))
	return err
}

// call sends one request under a relay-wide id and waits for its answer.
func (r *relay) call(ctx context.Context, method string, params json.RawMessage) (rpcMessage, error) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if len(params) > 0 {
		msg["params"] = params
	}
	r.mu.Lock()
	r.next++
	id := r.next
	msg["id"] = id
	ch := make(chan json.RawMessage, 1)
	r.pending[id] = ch
	err := r.writeLocked(msg)
	if err != nil {
		delete(r.pending, id)
	}
	r.mu.Unlock()
	if err != nil {
		return rpcMessage{}, err
	}
	select {
	case line, ok := <-ch:
		if !ok {
			return rpcMessage{}, errors.New("the MCP server exited")
		}
		var m rpcMessage
		err := json.Unmarshal(line, &m)
		return m, err
	case <-ctx.Done():
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
		return rpcMessage{}, errors.New("the MCP server didn't answer in time")
	}
}

// notify forwards a notification; it has no answer to wait for.
func (r *relay) notify(method string, params json.RawMessage) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if len(params) > 0 {
		msg["params"] = params
	}
	r.mu.Lock()
	_ = r.writeLocked(msg)
	r.mu.Unlock()
}

// stopRelays ends every relayed server, for exo's own shutdown.
func (a *App) stopRelays() {
	a.relays.Range(func(_, v any) bool {
		r := v.(*relay)
		r.mu.Lock()
		r.stopLocked()
		r.mu.Unlock()
		return true
	})
}

// hostServer is the server on Home or a device a chat may reach by that name.
func (a *App) hostServer(name, chat string) (MCPServer, bool) {
	c, ok := a.chat(chat)
	if !ok {
		return MCPServer{}, false
	}
	for _, s := range a.serverList() {
		if s.Name == name && s.relayed() && (len(s.Projects) == 0 || slices.Contains(s.Projects, c.Project)) {
			return s, true
		}
	}
	return MCPServer{}, false
}

// serveRelay is the streamable-HTTP side of a relay. Like exo's own server,
// every reply is a single JSON response. The server's initialize result
// answers each client's initialize, and their initialized notification is
// swallowed, since exo already did that handshake.
func (a *App) serveRelay(w http.ResponseWriter, r *http.Request) {
	chat, ok := mcpChat(r)
	if !ok {
		http.Error(w, "exo's MCP server needs the token exo gave this agent", http.StatusUnauthorized)
		return
	}
	s, ok := a.hostServer(r.PathValue("name"), chat)
	if !ok {
		http.Error(w, "no MCP server by that name is relayed for this chat", http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBody))
	var req rpcMessage
	if err != nil || json.Unmarshal(body, &req) != nil {
		http.Error(w, "bad JSON-RPC request", http.StatusBadRequest)
		return
	}
	if s.Device != "" {
		forwardDevice(w, r, s, body)
		return
	}
	rl, err := a.relayFor(s)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	answerRelay(w, r, req, rl)
}

// answerRelay answers one client message from the relay's process.
func answerRelay(w http.ResponseWriter, r *http.Request, req rpcMessage, rl *relay) {
	if !req.isRequest() {
		if req.Method != "notifications/initialized" {
			rl.notify(req.Method, req.Params)
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if req.Method == "initialize" {
		rl.mu.Lock()
		out["result"] = rl.server
		rl.mu.Unlock()
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), relayCall)
		defer cancel()
		m, err := rl.call(ctx, req.Method, req.Params)
		switch {
		case err != nil:
			out["error"] = map[string]any{"code": -32000, "message": err.Error()}
		case len(m.Error) > 0:
			out["error"] = m.Error
		default:
			out["result"] = m.Result
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
