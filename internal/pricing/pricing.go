// Package pricing supplies public API rates for models whose harness reports
// tokens but no dollars. Rates come from models.dev, an open catalog; a
// bundled snapshot covers fresh installs and offline machines, and a cache
// file under the caller's folder keeps the last download.
package pricing

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

// Rates are US dollars per million tokens of each kind.
type Rates struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read,omitempty"`
	CacheWrite float64 `json:"cache_write,omitempty"`
}

// Cost prices one turn's token counts.
func (r Rates) Cost(input, cacheRead, output, cacheWrite int64) float64 {
	return (float64(input)*r.Input + float64(cacheRead)*r.CacheRead +
		float64(output)*r.Output + float64(cacheWrite)*r.CacheWrite) / 1e6
}

// Fetch downloads the catalog. It is nil when the catalog must stay offline.
type Fetch func(context.Context) ([]byte, error)

// Source is where Download reads models.dev's catalog.
const Source = "https://models.dev/api.json"

const (
	// refreshAfter is how old a download may get before the next lookup
	// starts another, and retryAfter how long a failed download waits.
	refreshAfter = 7 * 24 * time.Hour
	retryAfter   = time.Hour
	downloadWait = 30 * time.Second
)

// Download is the Fetch that reads the public catalog.
func Download(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", Source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "exo (model price lookup)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", Source, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

//go:embed openai.json
var bundled []byte

// Parse keeps one provider's rates out of a models.dev catalog.
func Parse(catalog []byte, provider string) (map[string]Rates, error) {
	var all map[string]struct {
		Models map[string]struct {
			Cost *Rates `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(catalog, &all); err != nil {
		return nil, fmt.Errorf("models.dev catalog: %w", err)
	}
	p, ok := all[provider]
	if !ok || len(p.Models) == 0 {
		return nil, fmt.Errorf("models.dev catalog has no %s models", provider)
	}
	out := map[string]Rates{}
	for id, m := range p.Models {
		if m.Cost != nil {
			out[id] = *m.Cost
		}
	}
	return out, nil
}

// cache is the file that outlives a restart.
type cache struct {
	Fetched int64            `json:"fetched"`
	Rates   map[string]Rates `json:"rates"`
}

// Catalog answers rate lookups for one provider and refreshes itself in the
// background when the cached download is old.
type Catalog struct {
	provider string
	path     string
	fetch    Fetch
	now      func() time.Time

	mu         sync.Mutex
	rates      map[string]Rates
	fetched    time.Time
	attempted  time.Time
	refreshing bool
	done       chan struct{}
}

// Open loads the bundled snapshot and whatever the cache file at path adds.
// An empty path or nil fetch keeps the catalog at the snapshot.
func Open(path string, fetch Fetch) *Catalog {
	c := &Catalog{provider: "openai", path: path, fetch: fetch, now: time.Now, rates: map[string]Rates{}}
	_ = json.Unmarshal(bundled, &c.rates)
	if path == "" {
		return c
	}
	var saved cache
	if err := jsonfile.Read(path, &saved); err == nil && len(saved.Rates) > 0 {
		c.fetched = time.UnixMilli(saved.Fetched)
		for id, r := range saved.Rates {
			c.rates[id] = r
		}
	}
	return c
}

// Lookup reports the rates for an exact model ID, and starts a refresh when
// the download is due.
func (c *Catalog) Lookup(model string) (Rates, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.due() {
		c.refreshing = true
		c.attempted = c.now()
		c.done = make(chan struct{})
		go c.refresh(c.done)
	}
	r, ok := c.rates[model]
	return r, ok
}

func (c *Catalog) due() bool {
	if c.fetch == nil || c.path == "" || c.refreshing {
		return false
	}
	now := c.now()
	return now.Sub(c.fetched) >= refreshAfter && now.Sub(c.attempted) >= retryAfter
}

// Refresh downloads now and waits for the result, for callers that want to
// know whether it worked.
func (c *Catalog) Refresh(ctx context.Context) error {
	if c.fetch == nil {
		return errors.New("pricing: no download configured")
	}
	body, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	rates, err := Parse(body, c.provider)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, r := range rates {
		c.rates[id] = r
	}
	c.fetched = c.now()
	if c.path == "" {
		return nil
	}
	return jsonfile.Write(c.path, cache{Fetched: c.fetched.UnixMilli(), Rates: rates})
}

func (c *Catalog) refresh(done chan struct{}) {
	defer close(done)
	err := c.Refresh(context.Background())
	c.mu.Lock()
	c.refreshing = false
	c.mu.Unlock()
	if err != nil {
		log.Print("model prices: ", err)
	}
}

// wait blocks until a refresh started by Lookup has finished, for tests.
func (c *Catalog) wait() {
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	if done != nil {
		<-done
	}
}
