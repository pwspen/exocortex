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
	approve := err == nil && v.Review == "" && v.Choice == reviewRun && v.Probs[reviewRun] >= threshold
	a.mu.Lock()
	c, ok := a.chats[id]
	// The turn ended, or the harness withdrew the request, while the model thought.
	if !ok || !slices.ContainsFunc(c.reviewing, func(r Ask) bool { return r.ID == q.ID }) {
		a.mu.Unlock()
		return
	}
	c.reviewing = slices.DeleteFunc(slices.Clone(c.reviewing), func(r Ask) bool { return r.ID == q.ID })
	if !approve {
		c.Asks = append(slices.Clone(c.Asks), q)
		c.Unseen, c.SeenAt = true, 0
		c.Updated = nowMs()
		c.set(StatusBlocked)
	}
	snap := *c
	run := a.runners[c.Agent]
	a.mu.Unlock()
	if !approve {
		a.publish(id)
		return
	}
	// The adapter's ask_done finds nothing left to resolve, so the ledger
	// records the model as the source here.
	if err := run.Answer(a.agentChat(snap), q.ID, Answer{Decision: "allow"}); err != nil {
		log.Printf("review %s: %v", id, err)
		a.resolveTool(id, q, "expired", "lifecycle")
		return
	}
	a.resolveTool(id, q, "allow", "model")
}
