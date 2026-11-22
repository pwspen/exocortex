package app

import (
	"bytes"
	"encoding/json"
	"log"
	"path/filepath"

	"exocortex/agent"
	"exocortex/internal/history"
	"exocortex/internal/redact"
)

func (a *App) toolContext(chat string, q *Ask) {
	if q.Cwd != "" && q.Boundary != "" {
		return
	}
	c, ok := a.chat(chat)
	if !ok {
		return
	}
	if q.Cwd == "" {
		p, _ := a.project(c.Project)
		if c.Worktree != "" {
			q.Cwd = filepath.Join(c.Worktree, p.Path)
		}
	}
	if q.Boundary == "" {
		q.Boundary = "host"
		if a.sandbox(c).Contained() {
			q.Boundary = "container"
		}
	}
}

func toolLogID(chat string, q Ask) string {
	if q.Server == mcpServer && (q.Kind == "gateway" || q.Kind == "host_command") {
		return q.ID
	}
	if q.CallID != "" {
		return chat + "/tool/" + q.CallID
	}
	return chat + "/review/" + q.ID
}

func (a *App) recordTool(chat string, q Ask, source string) {
	a.toolContext(chat, &q)
	redactor := a.chatRedactor(chat)
	clean := redactor.Clean
	row := history.Call{
		ID: toolLogID(chat, q), Chat: chat, Tool: clean(q.Tool), Title: clean(q.Detail),
		Args: auditArgs(q.Args, redactor), Kind: q.Kind, Server: clean(q.Server), Cwd: clean(q.Cwd),
		Boundary: q.Boundary, Scope: q.Scope, Source: source, Held: nowMs(),
	}
	a.logCall(row.ID, func(db *history.Store) error { return db.RecordCall(row) })
}

func (a *App) decideTool(chat string, q Ask, decision, source string) {
	id := toolLogID(chat, q)
	a.logCall(id, func(db *history.Store) error { return db.DecideCall(id, decision, source, nowMs()) })
}

// resolveTool records a review's answer. An allowed request with no call to
// observe, like a grant for the turn, is finished by its decision.
func (a *App) resolveTool(chat string, q Ask, decision, source string) {
	a.decideTool(chat, q, decision, source)
	if decision == "allow" && (q.Scope == "turn" || q.CallID == "") {
		a.finishTool(chat, toolLogID(chat, q), "", "")
	}
}

func (a *App) finishTool(chat, id, result, failure string) {
	clean := a.chatRedactor(chat).Clean
	a.logCall(id, func(db *history.Store) error { return db.FinishCall(id, nowMs(), clean(result), clean(failure)) })
}

func (a *App) observeTool(chat string, tool Tool, started bool) {
	if tool.ID == "" {
		return
	}
	args := json.RawMessage(tool.Arguments)
	if !json.Valid(args) {
		args, _ = json.Marshal(map[string]string{"input": tool.Input})
	}
	q := agent.NewAsk("", tool.Name, args)
	// The gateway owns its execution log, including calls held beyond this turn.
	if q.Server == mcpServer {
		return
	}
	q.CallID, q.Cwd = tool.ID, tool.Cwd
	if started {
		a.recordTool(chat, q, "native")
	}
	if tool.End != 0 {
		failure := ""
		if tool.Error {
			failure = tool.Output
			if failure == "" {
				failure = "tool failed"
			}
		}
		a.finishTool(chat, toolLogID(chat, q), tool.Output, failure)
	}
}

func errorText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

func (a *App) expireHeld(chat string, calls []Call) {
	for _, call := range calls {
		if call.Decision == "" {
			a.decideTool(chat, call.Ask, "expired", "lifecycle")
		}
	}
}

func auditArgs(raw json.RawMessage, r *redact.Redactor) string {
	if len(raw) == 0 {
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var args any
	if dec.Decode(&args) != nil {
		return ""
	}
	cleaned, _ := json.Marshal(redactStrings(args, r))
	text := r.Clean(string(cleaned))
	if json.Valid([]byte(text)) {
		return text
	}
	fallback, _ := json.Marshal(map[string]string{"input": text})
	return string(fallback)
}

// logCall writes a ledger event without saving or querying an agent session.
func (a *App) logCall(id string, write func(*history.Store) error) error {
	db, err := a.historyDB()
	if err == nil {
		err = write(db)
	}
	if err != nil {
		log.Printf("log call %s: %v", id, err)
	}
	return err
}
