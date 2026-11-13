package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestUsageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	turns := []Turn{{Time: 1, Model: "opus", Billing: BillingAPI, Cost: 0.5, Input: 1}, {Time: 2, Model: "haiku", Cost: 1}}
	if err := writeUsage(dir, turns); err != nil {
		t.Fatal(err)
	}
	got, err := readLegacyRecords[Turn](filepath.Join(dir, "usage.jsonl"))
	if err != nil || !reflect.DeepEqual(got, turns) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func usageApp(t *testing.T, now time.Time) *App {
	t.Helper()
	t.Setenv("EXO_HOME", t.TempDir())
	at := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	a := &App{
		cfg: Config{Budget: Budget{20, "day"}}, projects: []Project{{Slug: "exo", Name: "Exo"}},
		chats: map[string]*Chat{"a": {ID: "a", Title: "First", Project: "exo", Agent: "pi"}, "b": {ID: "b", Title: "Second", Project: "exo", Agent: "claude"}},
	}
	t.Cleanup(a.closeHistory)
	for id, turns := range map[string][]Turn{
		"a": {{Time: at(time.Hour), Model: "opus", Billing: BillingAPI, Cost: 2, Input: 10, Output: 5, CacheRead: 1000}, {Time: at(3 * 24 * time.Hour), Model: "opus", Billing: BillingAPI, Cost: 4}},
		"b": {{Time: at(2 * time.Hour), Model: "haiku", Billing: BillingSubscription, Cost: 8, Output: 7}},
	} {
		if err := a.storeChat(*a.chats[id], nil, turns); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func TestMeterCountsOnlyBilledTurnsInThePeriod(t *testing.T) {
	now := time.Now()
	a := usageApp(t, now)
	a.quota = Quota{ByAgent: map[string]Quota{"claude": {Windows: []QuotaWindow{{Name: "five_hour", Used: 0.4, Resets: now.Add(time.Hour).UnixMilli()}, {Name: "seven_day", Used: 0.9, Resets: now.Add(-time.Hour).UnixMilli()}}}}}
	m := a.meter(now)
	if m.Spent != 2 || m.Limit != 20 || m.Period != "day" {
		t.Fatalf("got %+v", m)
	}
	if len(m.Quota) != 1 || m.Quota[0].Name != "five_hour" {
		t.Fatalf("a window past its reset should be dropped: %+v", m.Quota)
	}
	want := map[string]Counts{"pi": {Input: 10, Output: 5, CacheRead: 1000}, "claude": {Output: 7}}
	if !reflect.DeepEqual(m.Tokens, want) {
		t.Fatalf("tokens %+v", m.Tokens)
	}
}

func TestMeterNextAPIExpiry(t *testing.T) {
	now := time.Now()
	a := usageApp(t, now)
	extra := []Turn{
		{Time: now.Add(-24 * time.Hour).UnixMilli(), Billing: BillingAPI, Cost: 5},
		{Time: now.Add(-23 * time.Hour).UnixMilli(), Billing: BillingAPI},
		{Time: now.Add(-3 * time.Hour).UnixMilli(), Billing: BillingAPI, CostUnknown: true},
		{Time: now.Add(-2 * time.Hour).UnixMilli(), Billing: BillingAPI, Cost: 1},
	}
	db, _ := a.historyDB()
	for _, turn := range extra {
		b, _ := json.Marshal(turn)
		if err := db.AppendFlow(FlowText, b); err != nil {
			t.Fatal(err)
		}
	}
	m := a.meter(now)
	if m.Resets != now.Add(21*time.Hour).UnixMilli() || m.Spent != 3 {
		t.Fatalf("got %+v", m)
	}
	empty := historyApp(t, Project{})
	empty.cfg = a.cfg
	if m := empty.meter(now); m.Resets != 0 {
		t.Fatalf("empty usage has a reset: %+v", m)
	}
}

func TestUsageReportKeepsDollarKindsApart(t *testing.T) {
	now := time.Now()
	r, err := usageApp(t, now).usageReport("day", now)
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
	r, err := usageApp(t, now).usageReport("all", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total.Billed != 6 || r.Total.Turns != 3 {
		t.Fatalf("got %+v", r.Total)
	}
	if len(r.Buckets) < 4 || len(r.Buckets) > 5 {
		t.Fatalf("%d buckets", len(r.Buckets))
	}
	if _, err := usageApp(t, now).usageReport("decade", now); err == nil {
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

func TestSetQuota(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	c := &Chat{ID: "c", Status: StatusFailed}
	a := &App{chats: map[string]*Chat{"c": c}, hub: &Hub{}}
	want := []QuotaWindow{{Name: "five_hour", Used: 0.29, Resets: 1793604600000}}
	a.setQuota("c", Quota{Status: "allowed", Windows: want})
	if !reflect.DeepEqual(a.quota.ByAgent["claude"].Windows, want) || c.Limited {
		t.Fatalf("got %+v, limited %v", a.quota, c.Limited)
	}
	if !reflect.DeepEqual(loadQuota().ByAgent["claude"].Windows, want) {
		t.Fatal("quota didn't survive a restart")
	}
	a.setQuota("c", Quota{Status: "rejected"})
	if !c.Limited || !reflect.DeepEqual(a.quota.ByAgent["claude"].Windows, want) {
		t.Fatalf("a reading without windows should keep the last ones: %+v, limited %v", a.quota, c.Limited)
	}
}

func TestMeterListsQuotaByAgent(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	now := time.Now()
	resets := now.Add(time.Hour).UnixMilli()
	a := &App{chats: map[string]*Chat{"claude": {}, "codex": {Agent: "codex"}}, hub: &Hub{}}
	a.setQuota("codex", Quota{Status: "allowed", Windows: []QuotaWindow{{Name: "300m", Used: .75, Resets: resets}}})
	a.setQuota("claude", Quota{Status: "allowed", Windows: []QuotaWindow{{Name: "five_hour", Used: .25, Resets: resets}}})
	m := a.meter(now)
	if len(m.Quota) != 2 || m.Quota[0].Agent != "claude" || m.Quota[1].Agent != "codex" {
		t.Fatalf("%+v", m.Quota)
	}
}
func TestUnknownCostIsNotFree(t *testing.T) {
	var r UsageRow
	r.add(Turn{CostUnknown: true, Input: 10})
	if r.UnknownCost != 1 || r.Tokens != 10 {
		t.Fatalf("%+v", r)
	}
}

// Legacy fixture writer; active usage is stored only in SQLite.
func writeUsage(dir string, turns []Turn) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, t := range turns {
		if err := enc.Encode(t); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "usage.jsonl"), b.Bytes(), 0o644)
}

func (r *UsageRow) add(t Turn) {
	if t.CostUnknown {
		r.UnknownCost++
		if t.Billing == BillingAPI {
			r.UnknownBilled++
		} else {
			r.UnknownEquivalent++
		}
	}
	if t.Billing == BillingAPI {
		r.Billed += t.Cost
	} else {
		r.Equivalent += t.Cost
	}
	r.Tokens += t.Tokens()
	r.Counts.add(t)
	r.Turns++
}

func savedUsage(t *testing.T, a *App, id string) []Turn {
	t.Helper()
	db, e := a.historyDB()
	if e != nil {
		t.Fatal(e)
	}
	rows, e := db.Records(id, "usage", 0, -1)
	if e != nil {
		t.Fatal(e)
	}
	turns, e := decodeRecords[Turn](rows)
	if e != nil {
		t.Fatal(e)
	}
	return turns
}

func TestPendingUsageRetriesWithoutDuplicatingLedger(t *testing.T) {
	a := historyApp(t, Project{Slug: "p", Repo: t.TempDir()})
	c := Chat{ID: "a", Project: "p", Agent: "pi", Status: StatusIdle, Counts: Counts{Input: 7}}
	a.chats[c.ID] = &c
	if err := a.storeChat(c, nil, nil); err != nil {
		t.Fatal(err)
	}
	a.usagePending = map[string][]Turn{c.ID: {{Time: 1, Agent: "pi", Input: 7}}}
	db, _ := a.historyDB()
	db.Close()
	a.persist(c.ID, "failed write")
	if len(a.usagePending[c.ID]) != 1 {
		t.Fatal("failed write dropped pending usage")
	}
	a.closeHistory()
	a.persist(c.ID, "retry")
	a.persist(c.ID, "metadata only")
	if len(a.usagePending) != 0 || len(savedUsage(t, a, c.ID)) != 1 {
		t.Fatal("retry lost or duplicated usage")
	}
}
