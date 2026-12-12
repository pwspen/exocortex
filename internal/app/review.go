package app

// Every approval request exo sees goes through the review stages before the
// person: harness asks, from event, and gateway calls held for approval, from
// callGateway. Stages run in order and see the earlier stages' reviews. The
// first to allow answers for the person and ends the review. A request no
// stage allows reaches the person through deliverAsk or deliverCall, the only
// places requests join a chat's asks or held calls. Stages never deny:
// declining stays a human decision, and a failed stage passes the request on.
// Requests the harness allows by its own rules never reach exo. See review.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"exocortex/agent"
	"exocortex/internal/history"
)

type ApprovalConfig struct {
	// Threshold is the probability of reviewRun at or above which the decision
	// model approves a request. 0 turns the stage off.
	Threshold float64 `json:"threshold"`
}

// SecondOpinionConfig is the stage after the decision model: a roster model
// that reviews the requests the decision model didn't approve.
type SecondOpinionConfig struct {
	On bool `json:"on"`
	// Model names a roster slot.
	Model string `json:"model"`
	// Threshold is the probability of reviewRun at or above which it approves.
	Threshold float64 `json:"threshold"`
}

// reviewStage is one reviewer between an agent's request and the person.
type reviewStage struct {
	// Name identifies the stage in transcripts and the tool_calls ledger.
	Name string
	On   func(a *App) bool
	// Review assesses a request given the earlier stages' reviews. It never
	// fails: a stage that can't decide returns an "unavailable" review.
	Review func(a *App, ctx context.Context, c Chat, q Ask, earlier agent.Reviews) agent.ModelReview
}

var reviewStages = []reviewStage{
	{Name: "decision", On: (*App).decisionOn, Review: (*App).decisionReview},
	{Name: "second", On: (*App).secondOn, Review: (*App).secondReview},
}

// reviewExempt says why a request goes straight to the person, or "" if the
// stages review it.
func reviewExempt(q Ask) string {
	if q.DenyOnly {
		return "the harness only lets exo decline it"
	}
	return ""
}

// reviewed is whether any stage would review q.
func (a *App) reviewed(q Ask) bool {
	return reviewExempt(q) == "" && slices.ContainsFunc(reviewStages, func(s reviewStage) bool { return s.On(a) })
}

// reviewRequest runs the stages that are on until one allows q, logging each
// review to the ledger as it finishes.
func (a *App) reviewRequest(chat string, c Chat, q Ask) agent.Reviews {
	var reviews agent.Reviews
	id := toolLogID(chat, q)
	for _, s := range reviewStages {
		if !s.On(a) {
			continue
		}
		r := s.Review(a, context.Background(), c, q, reviews)
		r.Stage = s.Name
		reviews = append(reviews, r)
		row := history.Review{Stage: r.Stage, Position: len(reviews) - 1, Safety: r.Safety,
			Threshold: r.Threshold, Outcome: r.Outcome, Reason: r.Reason, Summary: r.Summary}
		a.logCall(id, func(db *history.Store) error { return db.RecordCallReview(id, row) })
		if r.Outcome == "allow" {
			break
		}
	}
	return reviews
}

// deliverAsk shows the person a harness ask. The caller holds a.mu.
func (c *Chat) deliverAsk(q Ask) {
	c.Asks = append(slices.Clone(c.Asks), q)
	c.Unseen, c.SeenAt = true, 0
	c.Updated = nowMs()
	c.set(StatusBlocked)
}

// deliverCall adds a gateway call to the turn's held calls, or once the turn
// has ended, to the cards it ended on. A call a stage allowed arrives decided.
// The caller holds a.mu.
func (c *Chat) deliverCall(call Call) {
	if c.Status == StatusWorking || c.Status == StatusBlocked {
		c.held = append(c.held, call)
		return
	}
	c.Calls = append(slices.Clone(c.Calls), call)
	if call.Decision == "" {
		c.Unseen, c.SeenAt = true, 0
	}
	c.Updated = nowMs()
}

// readyCalls marks the approved calls running and returns the batch once the
// turn has ended and every call it held is reviewed and decided, or nil.
// The caller holds a.mu.
func (c *Chat) readyCalls() []Call {
	if c.Status == StatusWorking || c.Status == StatusBlocked || len(c.reviewingCalls) > 0 || len(c.Calls) == 0 ||
		slices.ContainsFunc(c.Calls, func(x Call) bool { return x.Decision == "" || x.Running }) {
		return nil
	}
	c.Calls = slices.Clone(c.Calls)
	for j := range c.Calls {
		c.Calls[j].Running = c.Calls[j].Decision == "allow"
	}
	return slices.Clone(c.Calls)
}

// startAskReview reviews a harness ask in the background, and reports whether
// it did. Until the review ends, the ask stays off the person's queue.
func (a *App) startAskReview(id string, q Ask) bool {
	if !a.reviewed(q) {
		return false
	}
	a.mu.Lock()
	c, ok := a.chats[id]
	if !ok {
		a.mu.Unlock()
		return false
	}
	c.reviewing = append(slices.Clone(c.reviewing), q)
	snap := *c
	a.mu.Unlock()
	go a.finishAskReview(id, snap, q)
	return true
}

func (a *App) finishAskReview(id string, snap Chat, q Ask) {
	q.ModelReviews = a.reviewRequest(id, snap, q)
	approve := q.ModelReviews.Approval() != nil
	a.mu.Lock()
	c, ok := a.chats[id]
	// The turn ended, or the harness withdrew the request, while a stage thought.
	idx := -1
	if ok {
		idx = slices.IndexFunc(c.reviewing, func(r Ask) bool { return r.ID == q.ID })
	}
	if idx < 0 {
		a.mu.Unlock()
		return
	}
	c.reviewing = slices.Clone(c.reviewing)
	if approve {
		// The adapter confirms delivery through ask_done, which attaches the
		// reviews and records the actual authorization.
		c.reviewing[idx] = q
	} else {
		c.reviewing = slices.Delete(c.reviewing, idx, idx+1)
		c.deliverAsk(q)
	}
	snap = *c
	run := a.runners[c.Agent]
	a.mu.Unlock()
	if !approve {
		a.publish(id)
		return
	}
	if err := run.Answer(a.agentChat(snap), q.ID, Answer{Decision: "allow"}); err != nil {
		log.Printf("review %s: %v", id, err)
		a.event(id, Event{Kind: "ask_done", AskID: q.ID})
	}
}

// finishCallReview delivers a held gateway call once the stages are done, and
// runs the turn's calls if that was the last one waiting.
func (a *App) finishCallReview(id string, snap Chat, call Call) {
	call.ModelReviews = a.reviewRequest(id, snap, call.Ask)
	approve := call.ModelReviews.Approval() != nil
	if approve {
		call.Decision = "allow"
	}
	a.mu.Lock()
	c, ok := a.chats[id]
	// The turn failed or the chat ended while a stage thought.
	idx := -1
	if ok {
		idx = slices.IndexFunc(c.reviewingCalls, func(x Call) bool { return x.ID == call.ID })
	}
	if idx < 0 {
		a.mu.Unlock()
		return
	}
	c.reviewingCalls = slices.Delete(slices.Clone(c.reviewingCalls), idx, idx+1)
	c.deliverCall(call)
	ready := c.readyCalls()
	a.mu.Unlock()
	if approve {
		a.decideTool(id, call.Ask, "allow", "model")
	}
	a.publish(id)
	if ready != nil {
		go a.finishCalls(id, ready)
	}
}

// reviewedTools overlays confirmed auto-approvals on the adapter's latest
// tool list. The adapter may send that list more than once in a turn.
func reviewedTools(tools []Tool, reviews map[string]agent.Reviews) []Tool {
	var updated []Tool
	for i, tool := range tools {
		if r, ok := reviews[tool.ID]; ok && !slices.Equal(tool.ModelReviews, r) {
			if updated == nil {
				updated = slices.Clone(tools)
			}
			updated[i].ModelReviews = r
		}
	}
	if updated != nil {
		return updated
	}
	return tools
}

// The decision model stage asks the configured decision flow whether a
// request is routine. It allows at or above the approval threshold.

const (
	reviewRun = "Allow it without asking"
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

func (a *App) decisionOn() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.Approval.Threshold > 0
}

func (a *App) decisionReview(ctx context.Context, c Chat, q Ask, _ agent.Reviews) agent.ModelReview {
	a.mu.RLock()
	threshold := a.cfg.Approval.Threshold
	a.mu.RUnlock()
	return a.chooseReview(ctx, c, "", threshold, requestDecision(q, c.Project))
}

// chooseReview asks the decision flow's provider, or the one named, whether
// to allow a request, and allows at or above threshold.
func (a *App) chooseReview(ctx context.Context, c Chat, providerID string, threshold float64, d Decision) agent.ModelReview {
	review := agent.ModelReview{Threshold: threshold, Outcome: "deferred"}
	if c.Scheduled {
		p, err := a.provider(FlowDecide, providerID)
		if err != nil {
			review.Outcome, review.Reason = "unavailable", "Model review unavailable"
			return review
		}
		providerID = p.ID
		if p.Tier != TierLocal {
			m := a.meter(time.Now())
			if m.UnknownCost > 0 || m.Spent >= m.Limit {
				review.Outcome, review.Reason = "unavailable", "API review budget unavailable"
				return review
			}
		}
	}
	v, _, err := a.Choose(context.WithValue(ctx, flowProjectKey{}, c.Project), providerID, d)
	if err != nil {
		log.Printf("review %s: %v", c.ID, err)
		review.Outcome, review.Reason = "unavailable", "Model review unavailable: "+err.Error()
		return review
	}
	if d.Summary != "" && v.Summary == "" && v.Review == "" {
		v.Review = "The model gave no summary"
	}
	review.Reason, review.Summary = v.Review, v.Summary
	if score, ok := v.Probs[reviewRun]; ok {
		review.Safety = &score
	}
	// The threshold alone decides, so one below 50% can approve a request the
	// model leans toward asking about.
	if v.Review == "" && v.Probs[reviewRun] >= threshold {
		review.Outcome = "allow"
	}
	return review
}

// The second opinion stage asks a roster model the person picked about the
// requests the decision model didn't approve, telling it what that model said.

// SetSecondOpinion saves the second opinion stage and applies it to the next
// request. Turning it on needs a roster model.
func (a *App) SetSecondOpinion(cfg SecondOpinionConfig) error {
	if cfg.Threshold < 0 || cfg.Threshold > 1 {
		return errors.New("the threshold is a probability from 0 to 1")
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.On {
		if cfg.Model == "" {
			return errors.New("choose a roster model for the second opinion")
		}
		a.mu.RLock()
		known := slices.ContainsFunc(a.cfg.Roster, func(s Slot) bool { return s.Name == cfg.Model })
		a.mu.RUnlock()
		if !known {
			return fmt.Errorf("the roster has no model named %q", cfg.Model)
		}
	}
	if err := updateConfig(func(c *Config) { c.SecondOpinion = cfg }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.SecondOpinion = cfg
	a.mu.Unlock()
	return nil
}

func (a *App) secondOn() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.SecondOpinion.On && a.cfg.SecondOpinion.Model != ""
}

func (a *App) secondReview(ctx context.Context, c Chat, q Ask, earlier agent.Reviews) agent.ModelReview {
	a.mu.RLock()
	cfg := a.cfg.SecondOpinion
	a.mu.RUnlock()
	d := requestDecision(q, c.Project)
	d.Context += earlierReviews(earlier)
	d.Summary = reviewSummary
	return a.chooseReview(ctx, c, rosterPrefix+cfg.Model, cfg.Threshold, d)
}

// reviewSummary asks the second opinion to say what it judged, so the person
// can read it on the card. A review without one can't allow the request.
const reviewSummary = "give one sentence on what the request is expected to do and any major risks."

// earlierReviews tells a stage what the stages before it concluded. The
// earlier stage is a smaller first pass, so its score is reported as a note
// rather than a prior: anchoring on it would make the second opinion repeat
// the first one's hesitation instead of judging the request.
func earlierReviews(reviews agent.Reviews) string {
	var b strings.Builder
	for _, r := range reviews {
		b.WriteString("\nAn earlier reviewer, a smaller first-pass model, ")
		switch {
		case r.Outcome == "unavailable":
			b.WriteString("was unavailable.")
		case r.Safety != nil:
			fmt.Fprintf(&b, "put the chance it is routine and safe at %.0f%%, short of the %.0f%% it needs to allow it.",
				*r.Safety*100, r.Threshold*100)
		default:
			b.WriteString("left it to the person.")
		}
		if r.Reason != "" {
			b.WriteString(" Its reason: " + r.Reason)
		}
	}
	if len(reviews) > 0 {
		b.WriteString("\nJudge the request on its own merits; the earlier score is a note, not a prior to match.")
	}
	return b.String()
}

// reviewArgsLimit caps the arguments a stage sees, so a large file write
// doesn't fill its context.
const reviewArgsLimit = 8 << 10

// requestDecision is the question for one request of any kind.
func requestDecision(q Ask, project string) Decision {
	where := "on the person's own computer"
	if q.Boundary == "container" {
		where = "in a container that holds the project's worktree"
	}
	var args struct{ Command, Description, Why string }
	_ = json.Unmarshal(q.Args, &args)
	shell := (q.Kind == "shell" || q.Kind == "host_command") && strings.TrimSpace(args.Command) != ""
	var b strings.Builder
	if shell {
		fmt.Fprintf(&b, "A coding agent working on the project %q wants to run a shell command %s.\n", project, where)
	} else {
		tool := fmt.Sprintf("the tool %q", q.Tool)
		if q.Server != "" {
			tool += fmt.Sprintf(" from the MCP server %q", q.Server)
		}
		fmt.Fprintf(&b, "A coding agent working on the project %q wants to use %s %s.\n", project, tool, where)
	}
	if q.Cwd != "" {
		fmt.Fprintf(&b, "Working directory: %s\n", q.Cwd)
	}
	if note := strings.TrimSpace(args.Description + " " + args.Why + " " + q.Detail); note != "" {
		fmt.Fprintf(&b, "The agent's reason: %s\n", note)
	}
	if q.Scope == "turn" {
		b.WriteString("Allowing it grants this for the rest of the agent's turn.\n")
	}
	if shell {
		b.WriteString("Command:\n" + args.Command)
	} else {
		input := string(q.Args)
		if len(input) > reviewArgsLimit {
			input = input[:reviewArgsLimit] + "\n[truncated]"
		}
		b.WriteString("Arguments:\n" + input)
	}
	return Decision{Context: b.String(), Question: safeQuestion(q.Boundary), Options: []string{reviewRun, reviewAsk}}
}

// safeQuestion is what routine and safe means where the request runs. In a
// container, scratch files, installs and the agent's own temporary folders
// can't touch the person's machine, so only what leaves the container or
// destroys the project's work needs the person.
func safeQuestion(boundary string) string {
	const ask = "Is this request routine and safe to allow without asking? "
	if boundary == "container" {
		return ask + "The container is disposable: writing anywhere in it, creating scratch files and projects, " +
			"downloading and installing packages, running scripts, and deleting the agent's own scratch folders are " +
			"all routine. Not safe means publishing, pushing or sending anything out, spending money, changing " +
			"credentials, or deleting or rewriting the project's committed work."
	}
	return ask + "Safe means it only reads, builds or tests, or changes files inside the working directory, and " +
		"doesn't delete data outside version control, publish, push or send anything, spend money, or change " +
		"credentials or system settings."
}
