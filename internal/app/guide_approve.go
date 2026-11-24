package app

// approve lets a project guide approve pending work in its own project, with a
// note that joins the approved scope. It is a gateway tool, so its policy in
// settings decides how a call runs: held for the review stages and the person
// (the default), allowed at once as a standing authorization, or hidden. An
// approved item enters Ready and starts the same way as one the person approved.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const toolApprove = "approve"

var guideTools = []gatewayTool{{
	Name: toolApprove,
	Description: "Approve a pending work item of this project that queue filed, so a worker can start it. " +
		"Use it only for items whose scope the person has discussed with you or that follow their stated priorities. " +
		"The note is required: give the worker the recent context from this conversation that the abstract lacks, " +
		"a paragraph or two. It joins the approved scope.",
	Schema: object([]string{"id", "note"}, map[string]any{
		"id":   map[string]any{"type": "string", "description": "The work item ID that queue returned."},
		"note": map[string]any{"type": "string", "maxLength": 10000, "description": "Context for the worker from this conversation."},
	}),
	Policy: PolicyApprove, Policies: []string{PolicyApprove, PolicyAllow, PolicyHidden},
	Hold: holdApprove, Run: runApprove,
}}

// noteByGuide labels the guide's note in the abstract.
const noteByGuide = "the guide"

type approveArgs struct {
	ID   string `json:"id"`
	Note string `json:"note"`
	// Updated is pinned by the hold, so approving its card can't authorize
	// an item edited after the card showed it.
	Updated int64 `json:"updated,omitempty"`
}

// isGuide is whether a chat is a project guide. Only guides are offered approve.
func (a *App) isGuide(chat string) bool {
	c, ok := a.chat(chat)
	return ok && c.Role == roleGuide
}

// guideWork resolves the pending item a guide chat may approve. The caller
// holds tasks when the answer must still be true as it is saved.
func (a *App) guideWork(chat string, args json.RawMessage) (approveArgs, WorkItem, error) {
	var in approveArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return in, WorkItem{}, err
	}
	if strings.TrimSpace(in.Note) == "" {
		return in, WorkItem{}, errors.New("give the worker a note with the context behind this approval")
	}
	c, ok := a.chat(chat)
	if !ok || c.Role != roleGuide || !c.open() {
		return in, WorkItem{}, errors.New("only a project guide can approve work")
	}
	items, err := a.workItems()
	if err != nil {
		return in, WorkItem{}, err
	}
	for _, w := range items {
		if w.ID != in.ID {
			continue
		}
		if w.Project != c.Project {
			return in, WorkItem{}, errors.New("that work belongs to another project")
		}
		if w.State != "pending" {
			return in, WorkItem{}, errors.New("only pending work needs approval")
		}
		return in, w, nil
	}
	return in, WorkItem{}, fmt.Errorf("no work item %q", in.ID)
}

// holdApprove describes the item and the note, so the review stages and the
// person see exactly what is being authorized.
func holdApprove(a *App, chat string, args json.RawMessage) (Call, error) {
	in, w, err := a.guideWork(chat, args)
	if err != nil {
		return Call{}, err
	}
	in.Updated = w.Updated
	pinned, err := json.Marshal(in)
	if err != nil {
		return Call{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**\n\n> %s\n\n%s", w.Title, strings.ReplaceAll(strings.TrimSpace(in.Note), "\n", "\n> "), w.Abstract)
	return Call{Title: fmt.Sprintf("approving ‘%s’", w.Title), Ask: Ask{Detail: b.String(), Args: pinned}}, nil
}

// runApprove queues the item the way the person's Approve does, naming the
// guide as the approver. The item is read again under the lock, so one that
// changed since the call was held is refused.
func runApprove(a *App, chat string, args json.RawMessage) (string, error) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	in, w, err := a.guideWork(chat, args)
	if err != nil {
		return "", err
	}
	if in.Updated != 0 && in.Updated != w.Updated {
		return "", errors.New("the work changed after this approval was held; read it again before approving")
	}
	if err := a.approve(&w, in.Note, noteByGuide, "guide", chat); err != nil {
		return "", err
	}
	w.Updated = max(nowMs(), w.Updated+1)
	if err := a.saveWork(w); err != nil {
		return "", err
	}
	a.workChanged()
	return fmt.Sprintf("Work %s is approved and ready; a worker starts it through dispatch or when the person starts it.", w.ID), nil
}
