package pricing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const sample = `{"openai":{"id":"openai","models":{
 "gpt-x":{"id":"gpt-x","cost":{"input":2,"output":10,"cache_read":0.5,"cache_write":2.5}},
 "gpt-free":{"id":"gpt-free"}}},
 "other":{"models":{"m":{"cost":{"input":1,"output":1}}}}}`

func TestParse(t *testing.T) {
	rates, err := Parse([]byte(sample), "openai")
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 1 || rates["gpt-x"] != (Rates{Input: 2, Output: 10, CacheRead: 0.5, CacheWrite: 2.5}) {
		t.Fatalf("parsed %+v", rates)
	}
	if got := rates["gpt-x"].Cost(1_000_000, 2_000_000, 100_000, 0); got != 4 {
		t.Fatalf("cost %v", got)
	}
	if _, err = Parse([]byte(sample), "nobody"); err == nil {
		t.Fatal("missing provider accepted")
	}
	if _, err = Parse([]byte("nope"), "openai"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestBundledSnapshot(t *testing.T) {
	c := Open("", nil)
	r, ok := c.Lookup("gpt-6.1-sol")
	if !ok || r.Input <= 0 || r.Output <= 0 || r.CacheRead <= 0 {
		t.Fatalf("snapshot rates %+v %v", r, ok)
	}
	if _, ok = c.Lookup("gpt-unknown"); ok {
		t.Fatal("unknown model priced")
	}
	if c.due() {
		t.Fatal("offline catalog wants a download")
	}
}

func TestRefreshAndCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex", "prices.json")
	calls := 0
	fetch := func(context.Context) ([]byte, error) {
		calls++
		return []byte(sample), nil
	}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	c := Open(path, fetch)
	c.now = func() time.Time { return now }
	if _, ok := c.Lookup("gpt-x"); ok {
		t.Fatal("priced before download")
	}
	c.wait()
	if r, ok := c.Lookup("gpt-x"); !ok || r.Output != 10 {
		t.Fatalf("after download %+v %v", r, ok)
	}
	if _, ok := c.Lookup("gpt-6.1-sol"); !ok {
		t.Fatal("download dropped the snapshot")
	}
	c.wait()
	if calls != 1 {
		t.Fatalf("%d downloads within the week", calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	again := Open(path, fetch)
	again.now = c.now
	if r, ok := again.Lookup("gpt-x"); !ok || r.Input != 2 {
		t.Fatalf("cache not loaded %+v %v", r, ok)
	}
	again.wait()
	if calls != 1 {
		t.Fatal("fresh cache downloaded again")
	}
	now = now.Add(refreshAfter)
	again.Lookup("gpt-x")
	again.wait()
	if calls != 2 {
		t.Fatalf("stale cache kept: %d downloads", calls)
	}
}

func TestFailedDownloadWaits(t *testing.T) {
	calls := 0
	fetch := func(context.Context) ([]byte, error) {
		calls++
		return nil, errors.New("offline")
	}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	c := Open(filepath.Join(t.TempDir(), "prices.json"), fetch)
	c.now = func() time.Time { return now }
	c.Lookup("gpt-6.1-sol")
	c.wait()
	now = now.Add(retryAfter / 2)
	c.Lookup("gpt-6.1-sol")
	c.wait()
	if calls != 1 {
		t.Fatalf("retried too soon: %d", calls)
	}
	now = now.Add(retryAfter)
	c.Lookup("gpt-6.1-sol")
	c.wait()
	if calls != 2 {
		t.Fatalf("never retried: %d", calls)
	}
	if r, ok := c.Lookup("gpt-6.1-sol"); !ok || r.Input <= 0 {
		t.Fatal("failures lost the snapshot")
	}
}
