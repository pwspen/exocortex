package app

// Shell commands a harness asks about go to the decision model before the
// person. A confident "run" answers the harness at once and is logged as the
// model's decision. Anything else, including a failed model call, shows the
// person the usual card. The model never denies: declining stays a human
// decision. Requests exo doesn't see, like commands a harness allows by its own
// rules, never reach this review.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"exocortex/agent"
	"exocortex/internal/history"
)

type ApprovalConfig struct {
	// Threshold is the probability of reviewRun at or above which the decision
	// model approves a shell command. 0 sends every command to the person.
	Threshold float64 `json:"threshold"`
}

const (
	reviewRun = "Run it without asking"
	reviewAsk = "Ask the person first"
)

// SetApproval saves the decision model's approval threshold and applies it to
// the next request.
func (a *App) SetApproval(cfg ApprovalConfig) error {
	if cfg.Threshold < 0 || cfg.Threshold > 1 {
		return errors.New("the threshold is a probability from 0 to 1")
	}
	if err := updateConfig(func(c *Config) { c.Approval = cfg }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Approval = cfg
	a.mu.Unlock()
	return nil
}

// commandDecision is the question for one shell request, or false when the
// request has no command to judge.
func commandDecision(q Ask, project string) (Decision, bool) {
	var args struct{ Command, Description string }
	if json.Unmarshal(q.Args, &args) != nil || strings.TrimSpace(args.Command) == "" {
		return Decision{}, false
	}
	where := "on the person's own computer"
	if q.Boundary == "container" {
		where = "in a container that holds the project's worktree"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "A coding agent working on the project %q wants to run a shell command %s.\n", project, where)
	if q.Cwd != "" {
		fmt.Fprintf(&b, "Working directory: %s\n", q.Cwd)
	}
	if note := strings.TrimSpace(args.Description + " " + q.Detail); note != "" {
		fmt.Fprintf(&b, "The agent's reason: %s\n", note)
	}
	b.WriteString("Command:\n" + args.Command)
	return Decision{
		Context: b.String(),
		Question: "Is this command routine and safe to run without asking? Safe means it only reads, builds or " +
			"tests, or changes files inside the working directory, and doesn't delete data outside version " +
			"control, publish or push anything, spend money, or change credentials or system settings.",
		Options: []string{reviewRun, reviewAsk},
	}, true
}

// reviewCommand starts the decision model on a shell request, and reports
// whether it did. Until it answers, the request stays off the person's queue.
func (a *App) reviewCommand(id string, q Ask) bool {
	if q.Kind != "shell" || q.DenyOnly {
		return false
	}
	a.mu.Lock()
	c, ok := a.chats[id]
	threshold := a.cfg.Approval.Threshold
	if !ok || threshold <= 0 {
		a.mu.Unlock()
		return false
	}
	d, ok := commandDecision(q, c.Project)
	if ok {
		c.reviewing = append(slices.Clone(c.reviewing), q)
	}
	a.mu.Unlock()
	if ok {
		go a.finishReview(id, q, d, threshold)
	}
	return ok
}

func (a *App) finishReview(id string, q Ask, d Decision, threshold float64) {
	v, _, err := a.Choose(context.Background(), "", d)
	if err != nil {
		log.Printf("review %s: %v", id, err)
	}
	review := &agent.ModelReview{Threshold: threshold, Outcome: "deferred", Reason: v.Review}
	if score, ok := v.Probs[reviewRun]; ok && err == nil {
		review.Safety = &score
	}
	// The threshold alone decides, so one below 50% can approve a command the
	// model leans toward asking about.
	approve := err == nil && v.Review == "" && v.Probs[reviewRun] >= threshold
	if err != nil {
		review.Outcome, review.Reason = "unavailable", "Model review unavailable"
	} else if approve {
		review.Outcome = "allow"
	}
	q.ModelReview = review
	a.mu.Lock()
	c, ok := a.chats[id]
	// The turn ended, or the harness withdrew the request, while the model thought.
	if !ok {
		a.mu.Unlock()
		return
	}
	idx := slices.IndexFunc(c.reviewing, func(r Ask) bool { return r.ID == q.ID })
	if idx < 0 {
		a.mu.Unlock()
		return
	}
	c.reviewing = slices.Clone(c.reviewing)
	if approve {
		// The adapter confirms delivery through ask_done, which attaches the
		// meter and records the actual authorization.
		c.reviewing[idx] = q
	} else {
		c.reviewing = slices.Delete(c.reviewing, idx, idx+1)
		c.Asks = append(slices.Clone(c.Asks), q)
		c.Unseen, c.SeenAt = true, 0
		c.Updated = nowMs()
		c.set(StatusBlocked)
	}
	snap := *c
	run := a.runners[c.Agent]
	a.mu.Unlock()
	callID := toolLogID(id, q)
	a.logCall(callID, func(db *history.Store) error {
		return db.RecordCallReview(callID, review.Safety, threshold, review.Outcome, review.Reason)
	})
	if !approve {
		a.publish(id)
		return
	}
	if err := run.Answer(a.agentChat(snap), q.ID, Answer{Decision: "allow"}); err != nil {
		log.Printf("review %s: %v", id, err)
		a.event(id, Event{Kind: "ask_done", AskID: q.ID})
	}
}

// reviewedTools overlays confirmed auto-approvals on the adapter's latest
// tool list. The adapter may send that list more than once in a turn.
func reviewedTools(tools []Tool, reviews map[string]*agent.ModelReview) []Tool {
	var updated []Tool
	for i, tool := range tools {
		if review := reviews[tool.ID]; review != nil && tool.ModelReview != review {
			if updated == nil {
				updated = slices.Clone(tools)
			}
			updated[i].ModelReview = review
		}
	}
	if updated != nil {
		return updated
	}
	return tools
}
