package main

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestClaudeTurnsTakesTheDifference(t *testing.T) {
	prev := map[string]Turn{"opus": {Cost: 1, Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40}}
	now := map[string]Turn{
		"opus":  {Cost: 1.5, Input: 12, Output: 25, CacheRead: 60, CacheWrite: 40},
		"haiku": {Cost: 0.25, Input: 1, Output: 2},
	}
	got := claudeTurns(prev, now, BillingSubscription)
	want := []Turn{
		{Model: "haiku", Billing: BillingSubscription, Cost: 0.25, Input: 1, Output: 2},
		{Model: "opus", Billing: BillingSubscription, Cost: 0.5, Input: 2, Output: 5, CacheRead: 30},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeTurnsSkipsModelsThatDidNothing(t *testing.T) {
	same := map[string]Turn{"opus": {Cost: 1, Output: 5}}
	if got := claudeTurns(same, same, BillingAPI); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeTurnsHandlesARestartedCounter(t *testing.T) {
	prev := map[string]Turn{"opus": {Cost: 5, Output: 100}}
	now := map[string]Turn{"opus": {Cost: 0.5, Output: 10}}
	got := claudeTurns(prev, now, BillingAPI)
	if len(got) != 1 || got[0].Cost != 0.5 || got[0].Output != 10 {
		t.Fatalf("got %+v", got)
	}
}

func TestOcTurnsGroupsByModel(t *testing.T) {
	msg := func(kind, model string, cost float64, in, out int64) ocMessage {
		m := ocMessage{Type: kind, Cost: cost}
		m.Model.Provider, m.Model.ID = "openrouter", model
		m.Tokens.Input, m.Tokens.Output, m.Tokens.Reasoning = in, out, 1
		m.Tokens.Cache.Read = 100
		return m
	}
	got := ocTurns([]ocMessage{msg("assistant", "a", 0.5, 1, 2), msg("idle", "", 0, 0, 0), msg("assistant", "a", 0.25, 3, 4), msg("assistant", "b", 1, 5, 6)})
	want := []Turn{
		{Model: "openrouter/a", Billing: BillingAPI, Cost: 0.75, Input: 4, Output: 8, CacheRead: 200},
		{Model: "openrouter/b", Billing: BillingAPI, Cost: 1, Input: 5, Output: 7, CacheRead: 100},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestUsageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	turns := []Turn{{Time: 1, Model: "opus", Billing: BillingAPI, Cost: 0.5, Input: 1}, {Time: 2, Model: "haiku", Cost: 1}}
	if err := writeUsage(dir, turns); err != nil {
		t.Fatal(err)
	}
	got, err := readUsage(dir)
	if err != nil || !reflect.DeepEqual(got, turns) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func usageApp(now time.Time) *App {
	at := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	return &App{
		cfg:      Config{Budget: Budget{20, "day"}},
		projects: []Project{{Slug: "exo", Name: "Exo"}},
		chats:    map[string]*Chat{"a": {ID: "a", Title: "First", Project: "exo", Agent: "opencode"}, "b": {ID: "b", Title: "Second", Project: "exo", Agent: "claude"}},
		turns: map[string][]Turn{
			"a": {
				{Time: at(time.Hour), Model: "opus", Billing: BillingAPI, Cost: 2, Input: 10, Output: 5, CacheRead: 1000},
				{Time: at(3 * 24 * time.Hour), Model: "opus", Billing: BillingAPI, Cost: 4},
			},
			"b": {{Time: at(2 * time.Hour), Model: "haiku", Billing: BillingSubscription, Cost: 8, Output: 7}},
		},
	}
}

func TestMeterCountsOnlyBilledTurnsInThePeriod(t *testing.T) {
	now := time.Now()
	a := usageApp(now)
	a.quota = Quota{Windows: []QuotaWindow{{"five_hour", 0.4, now.Add(time.Hour).UnixMilli()}, {"seven_day", 0.9, now.Add(-time.Hour).UnixMilli()}}}
	m := a.meter(now)
	if m.Spent != 2 || m.Limit != 20 || m.Period != "day" {
		t.Fatalf("got %+v", m)
	}
	if len(m.Quota) != 1 || m.Quota[0].Name != "five_hour" {
		t.Fatalf("a window past its reset should be dropped: %+v", m.Quota)
	}
	want := map[string]Counts{"opencode": {Input: 10, Output: 5, CacheRead: 1000}, "claude": {Output: 7}}
	if !reflect.DeepEqual(m.Tokens, want) {
		t.Fatalf("tokens %+v", m.Tokens)
	}
}

func TestUsageReportKeepsDollarKindsApart(t *testing.T) {
	now := time.Now()
	r, err := usageApp(now).usageReport("day", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total.Billed != 2 || r.Total.Equivalent != 8 || r.Total.Tokens != 22 || r.Total.CacheRead != 1000 || r.Total.Turns != 2 {
		t.Fatalf("got %+v", r.Total)
	}
	if len(r.Chats) != 2 || r.Chats[0].Key != "b" || r.Chats[0].Label != "Second" {
		t.Fatalf("chats %+v", r.Chats)
	}
	if len(r.Projects) != 1 || r.Projects[0].Label != "Exo" || len(r.Models) != 2 {
		t.Fatalf("projects %+v models %+v", r.Projects, r.Models)
	}
	sum := 0.0
	for _, b := range r.Buckets {
		sum += b.Billed + b.Equivalent
	}
	if sum != 10 {
		t.Fatalf("buckets hold %v of 10", sum)
	}
}

func TestUsageReportAllStartsAtTheFirstTurn(t *testing.T) {
	now := time.Now()
	r, err := usageApp(now).usageReport("all", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total.Billed != 6 || r.Total.Turns != 3 {
		t.Fatalf("got %+v", r.Total)
	}
	if len(r.Buckets) < 4 || len(r.Buckets) > 5 {
		t.Fatalf("%d buckets", len(r.Buckets))
	}
	if _, err := usageApp(now).usageReport("decade", now); err == nil {
		t.Fatal("accepted an unknown period")
	}
}

func TestBucketStartsCoverThePeriod(t *testing.T) {
	now := time.Date(2026, 11, 2, 15, 7, 0, 0, time.Local)
	counts := map[string]int{"hour": 13, "day": 25, "week": 8, "month": 31}
	for period, want := range counts {
		starts := bucketStarts(now.Add(-periods[period]), now, period)
		if len(starts) != want {
			t.Errorf("%s: %d buckets, want %d", period, len(starts), want)
		}
		if starts[0].After(now.Add(-periods[period])) {
			t.Errorf("%s: starts after the period does", period)
		}
	}
}

func TestSaveBudgetRejectsNonsense(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	for _, b := range []Budget{{0, "day"}, {-1, "day"}, {20, "decade"}, {20, ""}} {
		if saveBudget(b) == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	if err := saveBudget(Budget{5, "week"}); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig()
	if err != nil || c.Budget != (Budget{5, "week"}) {
		t.Fatalf("got %+v, %v", c.Budget, err)
	}
}

func TestLimitedChatSaysOutOfQuota(t *testing.T) {
	c := &Chat{Status: StatusFailed, Limited: true}
	if _, why := attention(c); why != "Out of quota" {
		t.Fatalf("got %q", why)
	}
}

func claudeApp(t *testing.T, c *Chat) (*Claude, *App) {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{chats: map[string]*Chat{c.ID: c}, msgs: map[string][]Msg{}, turns: map[string][]Turn{}, hub: &Hub{subs: map[chan []byte]bool{}}}
	return &Claude{app: a}, a
}

// result is shaped like Claude Code 2.1.302's: modelUsage is cumulative and
// usage is this turn's.
func result(cost float64, output int) []byte {
	return fmt.Appendf(nil, `{"type":"result","total_cost_usd":%g,"usage":{"input_tokens":2,"output_tokens":3,"cache_read_input_tokens":7,"cache_creation_input_tokens":0},
		"modelUsage":{"claude-haiku-5-5":{"inputTokens":2,"outputTokens":%d,"cacheReadInputTokens":7,"cacheCreationInputTokens":0,"costUSD":%g}}}`, cost, output, cost)
}

func TestClaudeResumeDoesNotCountTheSessionTwice(t *testing.T) {
	c := &Chat{ID: "c", Status: StatusWorking}
	cl, a := claudeApp(t, c)
	first := &claudeProc{pending: map[string]pendingAsk{}}
	cl.line(*c, first, []byte(`{"type":"system","subtype":"init","apiKeySource":"none"}`))
	cl.line(*c, first, result(0.5, 10))
	cl.line(*c, first, result(0.75, 20))
	// A new process, whose counters carry on from where the last one stopped.
	resumed := &claudeProc{pending: map[string]pendingAsk{}, totals: a.chats["c"].Totals}
	cl.line(*c, resumed, []byte(`{"type":"system","subtype":"init","apiKeySource":"none"}`))
	cl.line(*c, resumed, result(1, 30))
	if c.Cost != 1 || c.Billing != BillingSubscription {
		t.Fatalf("cost %v, billing %q", c.Cost, c.Billing)
	}
	if n := len(a.turns["c"]); n != 3 {
		t.Fatalf("%d turns", n)
	}
	if got := a.turns["c"][2]; got.Cost != 0.25 || got.Output != 10 || got.Model != "claude-haiku-5-5" {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeForkStartsFromABaseline(t *testing.T) {
	c := &Chat{ID: "c", Status: StatusWorking}
	cl, a := claudeApp(t, c)
	p := &claudeProc{pending: map[string]pendingAsk{}, baseline: true}
	cl.line(*c, p, []byte(`{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}`))
	cl.line(*c, p, result(5, 100))
	cl.line(*c, p, result(5.5, 110))
	if c.Cost != 0.5 || len(a.turns["c"]) != 2 {
		t.Fatalf("cost %v, turns %+v", c.Cost, a.turns["c"])
	}
	if got := a.turns["c"][0]; got.Cost != 0 || got.Output != 3 || got.Billing != BillingAPI {
		t.Fatalf("got %+v", got)
	}
}

func TestClaudeRateLimitEvent(t *testing.T) {
	c := &Chat{ID: "c", Status: StatusFailed}
	cl, a := claudeApp(t, c)
	p := &claudeProc{pending: map[string]pendingAsk{}}
	cl.line(*c, p, []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.29,"resetsAt":1793604600},"seven_day":{"utilization":0.37,"resetsAt":1793595600}}}}`))
	want := []QuotaWindow{{"five_hour", 0.29, 1793604600000}, {"seven_day", 0.37, 1793595600000}}
	if !reflect.DeepEqual(a.quota.Windows, want) || c.Limited {
		t.Fatalf("got %+v, limited %v", a.quota, c.Limited)
	}
	if !reflect.DeepEqual(loadQuota().Windows, want) {
		t.Fatal("quota didn't survive a restart")
	}
	cl.line(*c, p, []byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}`))
	if !c.Limited || !reflect.DeepEqual(a.quota.Windows, want) {
		t.Fatalf("got %+v, limited %v", a.quota, c.Limited)
	}
}
