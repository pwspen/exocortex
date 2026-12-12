package app

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"exocortex/agent"
)

// reviewRunner answers decisions with reply and records approvals the way an
// adapter does, by reporting ask_done.
type reviewRunner struct {
	quietRunner
	a       *App
	reply   func(prompt string) string
	mu      sync.Mutex
	answers []string
	models  []string
	sent    chan string
}

func (r *reviewRunner) Send(_ agent.Chat, _ []Msg, text string, _ []Image) (string, error) {
	r.sent <- text
	return "", nil
}

func (r *reviewRunner) Text(_ context.Context, model, _, prompt string) (string, Turn, error) {
	r.mu.Lock()
	reply := r.reply
	r.models = append(r.models, model)
	r.mu.Unlock()
	return reply(prompt), Turn{}, nil
}

func (r *reviewRunner) Answer(c agent.Chat, ask string, ans Answer) error {
	r.mu.Lock()
	r.answers = append(r.answers, ask+"="+ans.Decision)
	r.mu.Unlock()
	r.a.event(c.ID, Event{Kind: "ask_done", AskID: ask, Decision: ans.Decision})
	return nil
}

func (r *reviewRunner) asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.models...)
}

func (r *reviewRunner) answered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.answers...)
}

func reviewApp(t *testing.T, reply func(string) string) (*App, *reviewRunner) {
	t.Helper()
	a := historyApp(t, Project{Slug: "p"})
	a.hub = &Hub{}
	a.cfg.Approval.Threshold = 0.9
	a.cfg.Roster = []Slot{{Name: "fast", Agent: "claude", Model: "haiku"}}
	run := &reviewRunner{a: a, reply: reply, sent: make(chan string, 4)}
	a.runners = map[string]Runner{"claude": run}
	a.chats["c"] = &Chat{ID: "c", Project: "p", Agent: "claude", Status: StatusWorking, Worktree: t.TempDir()}
	return a, run
}

func shellAsk(id, command string) *Ask {
	args, _ := json.Marshal(map[string]string{"command": command, "description": "List build output"})
	q := agent.NewAsk(id, "Bash", args)
	q.CallID = "call-" + id
	return &q
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func TestDecisionModelApprovesRoutineCommands(t *testing.T) {
	var prompt string
	a, run := reviewApp(t, func(p string) string { prompt = p; return `{"1": 0.97, "2": 0.03}` })
	msg := Msg{Role: "assistant", Tools: []Tool{{ID: "call-r1", Name: "Bash", Start: 1}}}
	a.event("c", Event{Kind: "update", Msg: &msg})
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls build")})
	eventually(t, "the model did not approve", func() bool { return len(run.answered()) == 1 })
	if got := run.answered()[0]; got != "r1=allow" {
		t.Fatalf("answered %s", got)
	}
	if c, _ := a.chat("c"); len(c.Asks) != 0 || c.Status != StatusWorking {
		t.Fatalf("an approved command reached the person: %+v", c)
	}
	if !strings.Contains(prompt, "ls build") || !strings.Contains(prompt, "List build output") || !strings.Contains(prompt, "own computer") {
		t.Fatalf("prompt lacks the request: %s", prompt)
	}
	db, _ := a.historyDB()
	eventually(t, "the ledger lacks the model's decision", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.Decision == "allow" && row.Source == "model" && len(row.Reviews) == 1 &&
			row.Reviews[0].Stage == "decision" && row.Reviews[0].Outcome == "allow" &&
			*row.Reviews[0].Safety == 0.97 && row.Reviews[0].Threshold == 0.9
	})
	for _, update := range []bool{false, true} {
		if update {
			msg.Tools = []Tool{{ID: "call-r1", Name: "Bash", Start: 1, End: 2}}
			a.event("c", Event{Kind: "update", Msg: &msg})
		}
		msgs, err := a.chatMessages("c")
		if err != nil || len(msgs) != 1 || msgs[0].Tools[0].ModelReviews.Approval() == nil || *msgs[0].Tools[0].ModelReviews[0].Safety != 0.97 {
			t.Fatalf("auto-approval missing from transcript: %+v, %v", msgs, err)
		}
	}
	if !a.persist("c", "test") {
		t.Fatal("could not save transcript")
	}
	a.mu.Lock()
	delete(a.msgs, "c")
	a.mu.Unlock()
	msgs, err := a.chatMessages("c")
	if err != nil || len(msgs) != 1 || msgs[0].Tools[0].ModelReviews.Approval() == nil || *msgs[0].Tools[0].ModelReviews[0].Safety != 0.97 {
		t.Fatalf("auto-approval missing from stored transcript: %+v, %v", msgs, err)
	}
}

// The rubric follows the boundary: a container is disposable, so scratch files
// and installs are routine there and only leaving it or destroying committed
// work needs the person. On the person's machine the stricter rubric holds.
func TestSafetyRubricFollowsTheBoundary(t *testing.T) {
	q := *shellAsk("r1", "cd /tmp && mkdir probe && uv add build123d")
	q.Boundary = "container"
	d := requestDecision(q, "robot")
	for _, want := range []string{"in a container", "disposable", "installing packages", "scratch", "pushing or sending", "committed work"} {
		if !strings.Contains(d.Context+d.Question, want) {
			t.Fatalf("container rubric lacks %q: %s %s", want, d.Context, d.Question)
		}
	}
	if strings.Contains(d.Question, "inside the working directory") {
		t.Fatalf("container rubric keeps the host's working-directory rule: %s", d.Question)
	}
	q.Boundary = "host"
	if d := requestDecision(q, "robot"); !strings.Contains(d.Question, "inside the working directory") ||
		strings.Contains(d.Question, "disposable") || !strings.Contains(d.Context, "own computer") {
		t.Fatalf("host rubric: %s %s", d.Context, d.Question)
	}
	// The second opinion hears the first pass as a note, not a prior.
	safety := 0.46
	if s := earlierReviews(agent.Reviews{{Outcome: "deferred", Safety: &safety, Threshold: 0.5}}); !strings.Contains(s, "smaller first-pass model") ||
		!strings.Contains(s, "at 46%, short of the 50%") || !strings.Contains(s, "not a prior") {
		t.Fatalf("earlier reviews: %s", s)
	}
	if earlierReviews(nil) != "" {
		t.Fatal("no earlier reviews should add nothing")
	}
}

func TestDecisionModelDefersToThePerson(t *testing.T) {
	a, run := reviewApp(t, func(string) string { return `{"1": 0.6, "2": 0.4}` })
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "git push --force")})
	eventually(t, "an uncertain command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1 && c.Status == StatusBlocked
	})
	if len(run.answered()) != 0 {
		t.Fatal("the model answered an uncertain command")
	}
	c, _ := a.chat("c")
	reviews := c.Asks[0].ModelReviews
	if len(reviews) != 1 || reviews[0].Stage != "decision" || *reviews[0].Safety != 0.6 || reviews[0].Threshold != 0.9 {
		t.Fatalf("approval card reviews: %+v", reviews)
	}
	// The person's answer goes through as before and is logged as theirs.
	if err := a.Answer("c", "r1", Answer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	db, _ := a.historyDB()
	if row, err := db.LoadCall("c/tool/call-r1"); err != nil || row.Decision != "deny" || row.Source != "human" ||
		len(row.Reviews) != 1 || row.Reviews[0].Outcome != "deferred" || *row.Reviews[0].Safety != 0.6 || row.Reviews[0].Threshold != 0.9 {
		t.Fatalf("row %+v, %v", row, err)
	}
}

func TestLowThresholdApprovesBelowEvenOdds(t *testing.T) {
	a, run := reviewApp(t, func(string) string { return `{"1": 0.493, "2": 0.507}` })
	a.mu.Lock()
	a.cfg.Approval.Threshold = 0.2
	a.mu.Unlock()
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "go test ./...")})
	eventually(t, "a command above the threshold was not approved", func() bool { return len(run.answered()) == 1 })
	if c, _ := a.chat("c"); len(c.Asks) != 0 {
		t.Fatalf("an approved command reached the person: %+v", c.Asks)
	}
	db, _ := a.historyDB()
	eventually(t, "the ledger lacks the model's decision", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && len(row.Reviews) == 1 && row.Reviews[0].Outcome == "allow" && *row.Reviews[0].Safety == 0.493
	})
}

func TestWithdrawnRequestEndsItsReview(t *testing.T) {
	release := make(chan struct{})
	a, run := reviewApp(t, func(string) string { <-release; return `{"1": 1}` })
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls")})
	a.event("c", Event{Kind: "ask_done", AskID: "r1"})
	close(release)
	db, _ := a.historyDB()
	eventually(t, "the withdrawn request was not expired", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.Decision == "expired"
	})
	time.Sleep(50 * time.Millisecond)
	if c, _ := a.chat("c"); len(run.answered()) != 0 || len(c.Asks) != 0 {
		t.Fatalf("a withdrawn request was answered or shown: %v %+v", run.answered(), c.Asks)
	}
}

// Every kind of request a harness can send reaches the person only after the
// stages have seen it.
func TestEveryRequestIsReviewedBeforeThePerson(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	a, run := reviewApp(t, func(p string) string {
		mu.Lock()
		prompts = append(prompts, p)
		mu.Unlock()
		return `{"1": 0.2, "2": 0.8}`
	})
	asks := map[string]string{
		"Bash":                              `{"command":"ls"}`,
		"Edit":                              `{"file_path":"/etc/hosts"}`,
		"WebFetch":                          `{"url":"https://example.com"}`,
		"mcp__playwright__browser_evaluate": `{"function":"() => document.title"}`,
		"permissions":                       `{"network":true}`,
		"SomeNewTool":                       `{}`,
	}
	n := 0
	for tool, args := range asks {
		n++
		q := agent.NewAsk(fmt.Sprint("r", n), tool, json.RawMessage(args))
		a.event("c", Event{Kind: "ask", Ask: &q})
	}
	eventually(t, "a request skipped review or never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == len(asks)
	})
	c, _ := a.chat("c")
	for _, q := range c.Asks {
		if len(q.ModelReviews) != 1 || q.ModelReviews[0].Outcome != "deferred" {
			t.Errorf("%s reached the person without its review: %+v", q.Tool, q.ModelReviews)
		}
	}
	mu.Lock()
	all := strings.Join(prompts, "\n")
	mu.Unlock()
	if len(prompts) != len(asks) || !strings.Contains(all, `"mcp__playwright__browser_evaluate" from the MCP server "playwright"`) ||
		!strings.Contains(all, "document.title") || !strings.Contains(all, "rest of the agent's turn") {
		t.Fatalf("the stage saw %d prompts:\n%s", len(prompts), all)
	}
	if len(run.answered()) != 0 {
		t.Fatal("the model answered a request it deferred")
	}
}

func TestExemptRequestsGoStraightToThePerson(t *testing.T) {
	a, _ := reviewApp(t, func(string) string { t.Error("the model saw an exempt request"); return "" })
	q := *shellAsk("r1", "ls")
	q.DenyOnly = true
	a.event("c", Event{Kind: "ask", Ask: &q})
	if c, _ := a.chat("c"); len(c.Asks) != 1 {
		t.Fatal("a deny-only request didn't reach the person")
	}
	a.cfg.Approval.Threshold = 0
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r2", "ls")})
	if c, _ := a.chat("c"); len(c.Asks) != 2 {
		t.Fatal("with every stage off, a request still waited on one")
	}
}

// heldTool is an approve-policy gateway tool that counts its runs.
func heldTool(t *testing.T) *int32 {
	t.Helper()
	var runs int32
	saved := integrations
	t.Cleanup(func() { integrations = saved })
	integrations = append(slices.Clone(integrations), integration{Name: "test", Tools: []gatewayTool{{
		Name: "test_hold", Policy: PolicyApprove, Schema: object(nil, map[string]any{}),
		Run: func(*App, string, json.RawMessage) (string, error) { atomic.AddInt32(&runs, 1); return "ran", nil },
	}}})
	return &runs
}

func TestHeldCallsAreReviewed(t *testing.T) {
	a, run := reviewApp(t, func(p string) string {
		if strings.Contains(p, "routine") {
			return `{"1": 0.99, "2": 0.01}`
		}
		return `{"1": 0.1, "2": 0.9}`
	})
	runs := heldTool(t)
	if _, err := a.callGateway("c", "test_hold", json.RawMessage(`{"why":"routine"}`)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the approved call was never held", func() bool {
		a.mu.RLock()
		defer a.mu.RUnlock()
		return len(a.chats["c"].held) == 1
	})
	a.event("c", Event{Kind: "end"})
	select {
	case got := <-run.sent:
		if !strings.Contains(got, "exo's review approved test_hold") || !strings.Contains(got, "ran") {
			t.Fatalf("the agent heard %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an approved call never ran")
	}
	if atomic.LoadInt32(runs) != 1 {
		t.Fatal("the approved call ran other than once")
	}

	// A call the model defers waits on the person, even when the turn ends first.
	release := make(chan struct{})
	run.mu.Lock()
	run.reply = func(string) string { <-release; return `{"1": 0.1, "2": 0.9}` }
	run.mu.Unlock()
	a.mu.Lock()
	a.chats["c"].Calls = nil
	a.chats["c"].set(StatusWorking)
	a.mu.Unlock()
	if _, err := a.callGateway("c", "test_hold", json.RawMessage(`{"why":"risky"}`)); err != nil {
		t.Fatal(err)
	}
	a.event("c", Event{Kind: "end"})
	if _, err := a.Send("c", Reply{Text: "hi"}); err == nil || !strings.Contains(err.Error(), "reviewing") {
		t.Fatalf("a reply went through while a held call was under review: %v", err)
	}
	close(release)
	eventually(t, "the deferred call never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Calls) == 1 && c.Calls[0].Decision == "" && len(c.Calls[0].ModelReviews) == 1
	})
	if c, _ := a.chat("c"); func() string { _, why := attention(&c); return why }() != "Waiting on your approval" {
		t.Fatal("the deferred call doesn't ask for the person")
	}
	if atomic.LoadInt32(runs) != 1 {
		t.Fatal("a deferred call ran")
	}
}

// TestOnlyDeliveryAddsRequests holds the review's one rule in the source: no
// code but deliverAsk and deliverCall adds to what waits on the person.
func TestOnlyDeliveryAddsRequests(t *testing.T) {
	fset := gotoken.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Name.Name == "deliverAsk" || fn.Name.Name == "deliverCall" {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				assign, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, lhs := range assign.Lhs {
					sel, ok := lhs.(*ast.SelectorExpr)
					if !ok || (sel.Sel.Name != "Asks" && sel.Sel.Name != "held") || i >= len(assign.Rhs) {
						continue
					}
					if call, ok := assign.Rhs[i].(*ast.CallExpr); ok {
						if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "append" {
							t.Errorf("%s adds to %s outside review.go's delivery", fset.Position(call.Pos()), sel.Sel.Name)
						}
					}
				}
				return true
			})
		}
	}
}

func TestApprovalThresholdIsAProbability(t *testing.T) {
	a := flowApp(t)
	if a.cfg.Approval.Threshold != 0.95 {
		t.Fatalf("default threshold %v", a.cfg.Approval.Threshold)
	}
	if err := a.SaveSettings("approval", map[string]any{"threshold": 1.5}); err == nil {
		t.Fatal("a threshold above 1 was saved")
	}
	if err := a.SaveSettings("approval", map[string]any{"threshold": 0.8}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := loadConfig(); cfg.Approval.Threshold != 0.8 {
		t.Fatalf("saved %v", cfg.Approval.Threshold)
	}
}

// secondOpinionApp has the decision model, "fast", defer with 60% and the
// second opinion, "deep", answer with second.
func secondOpinionApp(t *testing.T, second string) (*App, *reviewRunner, *[]string) {
	t.Helper()
	var prompts []string
	var mu sync.Mutex
	a, run := reviewApp(t, func(p string) string {
		mu.Lock()
		prompts = append(prompts, p)
		mu.Unlock()
		if strings.Contains(p, "An earlier reviewer") {
			return second
		}
		return `{"1": 0.6, "2": 0.4}`
	})
	a.mu.Lock()
	a.cfg.Roster = append(a.cfg.Roster, Slot{Name: "deep", Agent: "claude", Model: "opus"})
	a.cfg.SecondOpinion = SecondOpinionConfig{On: true, Model: "deep", Threshold: 0.8}
	a.mu.Unlock()
	return a, run, &prompts
}

func TestSecondOpinionApprovesWhatTheDecisionModelDefers(t *testing.T) {
	a, run, prompts := secondOpinionApp(t, `{"summary": "Deletes the build folder.", "1": 0.85, "2": 0.15}`)
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "rm -rf build")})
	eventually(t, "the second opinion did not approve", func() bool { return len(run.answered()) == 1 })
	if c, _ := a.chat("c"); len(c.Asks) != 0 {
		t.Fatalf("an approved command reached the person: %+v", c.Asks)
	}
	if got := run.asked(); !slices.Equal(got, []string{"haiku", "opus"}) {
		t.Fatalf("models asked %v", got)
	}
	if p := (*prompts)[1]; !strings.Contains(p, "rm -rf build") || !strings.Contains(p, "at 60%, short of the 90%") ||
		!strings.Contains(p, "major risks") {
		t.Fatalf("second prompt lacks the request or the decision model's review: %s", p)
	}
	db, _ := a.historyDB()
	eventually(t, "the ledger lacks both reviews", func() bool {
		row, err := db.LoadCall("c/tool/call-r1")
		return err == nil && row.Decision == "allow" && row.Source == "model" && len(row.Reviews) == 2 &&
			row.Reviews[0].Stage == "decision" && row.Reviews[0].Outcome == "deferred" &&
			row.Reviews[1].Stage == "second" && row.Reviews[1].Outcome == "allow" &&
			*row.Reviews[1].Safety == 0.85 && row.Reviews[1].Threshold == 0.8 &&
			row.Reviews[1].Summary == "Deletes the build folder."
	})
}

func TestSecondOpinionWithoutASummaryDefers(t *testing.T) {
	a, run, _ := secondOpinionApp(t, `{"1": 0.99, "2": 0.01}`)
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls")})
	eventually(t, "the command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1
	})
	if len(run.answered()) != 0 {
		t.Fatal("a review without a summary approved the command")
	}
	c, _ := a.chat("c")
	if r := c.Asks[0].ModelReviews; len(r) != 2 || r[1].Outcome != "deferred" || r[1].Reason != "The model gave no summary" {
		t.Fatalf("approval card reviews: %+v", r)
	}
}

func TestBothStagesDeferToThePerson(t *testing.T) {
	a, run, _ := secondOpinionApp(t, `{"1": 0.5, "2": 0.5}`)
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "git push --force")})
	eventually(t, "the command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1
	})
	if len(run.answered()) != 0 {
		t.Fatal("a stage answered a command both deferred")
	}
	c, _ := a.chat("c")
	reviews := c.Asks[0].ModelReviews
	if len(reviews) != 2 || reviews[0].Stage != "decision" || *reviews[0].Safety != 0.6 ||
		reviews[1].Stage != "second" || *reviews[1].Safety != 0.5 || reviews[1].Outcome != "deferred" {
		t.Fatalf("approval card reviews: %+v", reviews)
	}
}

func TestUnavailableSecondOpinionPassesTheRequestOn(t *testing.T) {
	a, _, _ := secondOpinionApp(t, `{"1": 0.99, "2": 0.01}`)
	a.mu.Lock()
	a.cfg.SecondOpinion.Model = "gone"
	a.mu.Unlock()
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls")})
	eventually(t, "the command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1
	})
	c, _ := a.chat("c")
	if r := c.Asks[0].ModelReviews; len(r) != 2 || r[1].Stage != "second" || r[1].Outcome != "unavailable" ||
		!strings.Contains(r[1].Reason, `"roster:gone"`) {
		t.Fatalf("approval card reviews: %+v", r)
	}
}

func TestSecondOpinionOffChangesNothing(t *testing.T) {
	a, run, _ := secondOpinionApp(t, `{"1": 0.99, "2": 0.01}`)
	a.mu.Lock()
	a.cfg.SecondOpinion.On = false
	a.mu.Unlock()
	a.event("c", Event{Kind: "ask", Ask: shellAsk("r1", "ls")})
	eventually(t, "the command never reached the person", func() bool {
		c, _ := a.chat("c")
		return len(c.Asks) == 1
	})
	c, _ := a.chat("c")
	if r := c.Asks[0].ModelReviews; len(r) != 1 || r[0].Stage != "decision" || len(run.asked()) != 1 {
		t.Fatalf("reviews %+v after asking %v", r, run.asked())
	}
}

func TestSecondOpinionNeedsARosterModel(t *testing.T) {
	a := flowApp(t)
	roster := []Slot{{Name: "fast", Agent: "claude", Model: "haiku"}, {Name: "deep", Agent: "claude", Model: "opus"}}
	if err := saveModels(roster, &ModelRoles{}); err != nil {
		t.Fatal(err)
	}
	a.cfg.Roster = roster
	if err := a.SaveSettings("second_opinion", map[string]any{"on": true, "model": "gone", "threshold": 0.9}); err == nil {
		t.Fatal("a model outside the roster was saved")
	}
	if err := a.SaveSettings("second_opinion", map[string]any{"on": true, "model": "deep", "threshold": 0.9}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := loadConfig(); cfg.SecondOpinion != (SecondOpinionConfig{On: true, Model: "deep", Threshold: 0.9}) {
		t.Fatalf("saved %+v", cfg.SecondOpinion)
	}
	view, err := a.Settings("second_opinion")
	if err != nil || !slices.Equal(view.Fields[1].Suggest, []string{"fast", "deep"}) {
		t.Fatalf("suggested %+v, %v", view.Fields, err)
	}
	if err := saveModels(roster[:1], nil); err == nil {
		t.Fatal("removed the roster model the second opinion uses")
	}
}
