package app

// A probe starts a managed MCP server on Home, or reaches its URL, and asks it
// what it is and which tools it has, the way an agent would at startup. The
// settings page uses it to refuse something that isn't an MCP server and to
// offer the tools marked read-only as running without review. See
// mcp_servers.md.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// probeTimeout bounds one probe, starting the server included.
const probeTimeout = 30 * time.Second

// ServerProbe is what a server said about itself. Skipped, when set, says why
// exo didn't start it.
type ServerProbe struct {
	Name    string       `json:"name,omitempty"`
	Version string       `json:"version,omitempty"`
	Tools   []ProbedTool `json:"tools"`
	Skipped string       `json:"skipped,omitempty"`
}

// ProbedTool is one tool as tools/list gave it. ReadOnly is the server's own
// readOnlyHint.
type ProbedTool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"read_only,omitempty"`
}

// chatPlaceholder is a placeholder only a chat can fill in.
var chatPlaceholder = regexp.MustCompile(`\$\{(chat|dir|mcp)\}`)

// probeServer asks the server for its tools. A command runs on Home with
// ${exo} and ${home} filled in, as a relay would run it; a device's server is
// asked through the device, as Home's relay would.
func probeServer(ctx context.Context, s MCPServer) (ServerProbe, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if s.URL != "" {
		return probeSession(ctx, &httpSession{url: s.URL})
	}
	if s.Device != "" {
		return probeSession(ctx, &httpSession{url: deviceMCPURL(s.Device, s.Name)})
	}
	for _, arg := range s.Command {
		if chatPlaceholder.MatchString(arg) {
			return ServerProbe{Tools: []ProbedTool{}, Skipped: "Its command uses ${chat}, ${dir} or ${mcp}, which only a chat fills in, so exo didn't start it to check."}, nil
		}
	}
	stderr := &syncTail{t: tailWriter{max: 2048}}
	r := &relay{name: s.Name, stderr: stderr}
	r.mu.Lock()
	err := r.startLocked(s.Command)
	r.mu.Unlock()
	if err != nil {
		return ServerProbe{}, fmt.Errorf("couldn't start %s: %w", s.Command[0], err)
	}
	defer func() {
		r.mu.Lock()
		r.stopLocked()
		r.mu.Unlock()
	}()
	probe, err := probeSession(ctx, stdioSession{r})
	if err != nil {
		if tail := strings.TrimSpace(stderr.String()); tail != "" {
			err = fmt.Errorf("%w; it printed: %s", err, tail)
		}
	}
	return probe, err
}

// mcpSession sends a request and waits for its answer, or a notification.
type mcpSession interface {
	call(ctx context.Context, method string, params any) (rpcMessage, error)
	notify(ctx context.Context, method string)
}

// probeSession is the handshake an agent does, then every page of tools/list.
func probeSession(ctx context.Context, s mcpSession) (ServerProbe, error) {
	m, err := s.call(ctx, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "exo", "version": "1"}})
	if err != nil {
		return ServerProbe{}, err
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if len(m.Error) > 0 {
		return ServerProbe{}, fmt.Errorf("it refused MCP's initialize: %s", m.Error)
	}
	if json.Unmarshal(m.Result, &init) != nil || init.ProtocolVersion == "" {
		return ServerProbe{}, errors.New("it answered initialize, but not the way an MCP server does")
	}
	s.notify(ctx, "notifications/initialized")
	probe := ServerProbe{Name: init.ServerInfo.Name, Version: init.ServerInfo.Version, Tools: []ProbedTool{}}
	cursor := ""
	for page := 0; page < 50; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		m, err := s.call(ctx, "tools/list", params)
		if err != nil {
			return ServerProbe{}, err
		}
		if len(m.Error) > 0 {
			return ServerProbe{}, fmt.Errorf("tools/list failed: %s", m.Error)
		}
		var list struct {
			Tools []struct {
				Name        string `json:"name"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Annotations struct {
					Title        string `json:"title"`
					ReadOnlyHint bool   `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(m.Result, &list); err != nil {
			return ServerProbe{}, fmt.Errorf("tools/list gave an unexpected result: %w", err)
		}
		for _, t := range list.Tools {
			probe.Tools = append(probe.Tools, ProbedTool{Name: t.Name, Title: cmp.Or(t.Title, t.Annotations.Title),
				Description: t.Description, ReadOnly: t.Annotations.ReadOnlyHint})
		}
		if cursor = list.NextCursor; cursor == "" {
			break
		}
	}
	return probe, nil
}

// stdioSession talks to a server process through a relay that isn't shared.
type stdioSession struct{ r *relay }

func (s stdioSession) call(ctx context.Context, method string, params any) (rpcMessage, error) {
	b, _ := json.Marshal(params)
	return s.r.call(ctx, method, b)
}

func (s stdioSession) notify(_ context.Context, method string) { s.r.notify(method, nil) }

// httpSession speaks streamable HTTP: a POST per message, answered with JSON or
// an event stream, carrying the session id the server handed out.
type httpSession struct {
	url, session, version string
	next                  int
}

func (h *httpSession) call(ctx context.Context, method string, params any) (rpcMessage, error) {
	h.next++
	m, err := h.post(ctx, map[string]any{"jsonrpc": "2.0", "id": h.next, "method": method, "params": params}, h.next)
	if err == nil && method == "initialize" {
		var init struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Result, &init)
		h.version = init.ProtocolVersion
	}
	return m, err
}

func (h *httpSession) notify(ctx context.Context, method string) {
	_, _ = h.post(ctx, map[string]any{"jsonrpc": "2.0", "method": method}, 0)
}

func (h *httpSession) post(ctx context.Context, msg map[string]any, id int) (rpcMessage, error) {
	body, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return rpcMessage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if h.session != "" {
		req.Header.Set("Mcp-Session-Id", h.session)
	}
	if h.version != "" {
		req.Header.Set("MCP-Protocol-Version", h.version)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), "malformed HTTP") {
			return rpcMessage{}, fmt.Errorf("%s answered, but not over HTTP, so it isn't an MCP server; it may be an app's own control port, with its MCP server a command instead", h.url)
		}
		return rpcMessage{}, fmt.Errorf("couldn't reach %s: %w", h.url, err)
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		h.session = s
	}
	if id == 0 {
		return rpcMessage{}, nil
	}
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return rpcMessage{}, fmt.Errorf("%s answered HTTP %d, not MCP: %s", h.url, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, relayLine))
	if err != nil {
		return rpcMessage{}, err
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return eventReply(body, id)
	}
	var m rpcMessage
	if json.Unmarshal(body, &m) != nil || string(m.ID) != fmt.Sprint(id) {
		return rpcMessage{}, fmt.Errorf("%s answered, but not with an MCP message", h.url)
	}
	return m, nil
}

// eventReply finds the answer to id among an event stream's messages.
func eventReply(body []byte, id int) (rpcMessage, error) {
	var data bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(append(body, '\n', '\n')))
	sc.Buffer(make([]byte, 64<<10), relayLine)
	for sc.Scan() {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "data:"); ok {
			data.WriteString(strings.TrimPrefix(rest, " "))
			continue
		}
		if line == "" && data.Len() > 0 {
			var m rpcMessage
			if json.Unmarshal(data.Bytes(), &m) == nil && string(m.ID) == fmt.Sprint(id) {
				return m, nil
			}
			data.Reset()
		}
	}
	return rpcMessage{}, errors.New("the event stream ended without an answer")
}

// syncTail is a tailWriter the process's stderr copier and a probe share.
type syncTail struct {
	mu sync.Mutex
	t  tailWriter
}

func (s *syncTail) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.t.Write(p)
}

func (s *syncTail) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.t.String()
}
