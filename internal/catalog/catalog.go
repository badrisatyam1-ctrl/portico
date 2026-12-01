// Package catalog syncs model metadata and list prices from models.dev.
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Model is what Portico uses from a models.dev entry.
type Model struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Input   float64 `json:"input_per_mtok"`  // USD per 1M input tokens
	Output  float64 `json:"output_per_mtok"` // USD per 1M output tokens
	Cache   float64 `json:"cache_read_per_mtok,omitempty"`
	Context int     `json:"context,omitempty"`
}

// Catalog holds providers -> models.
type Catalog struct {
	mu        sync.RWMutex
	providers map[string]map[string]Model
	loadedAt  time.Time
	source    string
	err       error
}

// New returns an empty catalog.
func New() *Catalog { return &Catalog{providers: map[string]map[string]Model{}} }

type apiModel struct {
	Name string `json:"name"`
	Cost struct {
		Input     float64 `json:"input"`
		Output    float64 `json:"output"`
		CacheRead float64 `json:"cache_read"`
	} `json:"cost"`
	Limit struct {
		Context int `json:"context"`
	} `json:"limit"`
}

type apiProvider struct {
	Models map[string]apiModel `json:"models"`
}

// Load fetches models.dev's api.json (v1 shape: provider -> models).
func (c *Catalog) Load(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "portico/0 (+https://github.com/caoergou/portico)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.setErr(err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		err := fmt.Errorf("catalog: %s returned %d", url, resp.StatusCode)
		c.setErr(err)
		return err
	}
	var raw map[string]apiProvider
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		c.setErr(err)
		return err
	}
	c.Set(url, raw)
	return nil
}

// Set replaces the catalog contents (also used by tests).
func (c *Catalog) Set(source string, raw map[string]apiProvider) {
	out := map[string]map[string]Model{}
	for pid, p := range raw {
		ms := map[string]Model{}
		for mid, m := range p.Models {
			ms[mid] = Model{ID: mid, Name: m.Name, Input: m.Cost.Input, Output: m.Cost.Output, Cache: m.Cost.CacheRead, Context: m.Limit.Context}
		}
		out[pid] = ms
	}
	c.mu.Lock()
	c.providers, c.loadedAt, c.source, c.err = out, time.Now(), source, nil
	c.mu.Unlock()
}

// SetModels adds models for one provider (tests and offline seeds).
func (c *Catalog) SetModels(provider string, models ...Model) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.providers[provider] == nil {
		c.providers[provider] = map[string]Model{}
	}
	for _, m := range models {
		c.providers[provider][m.ID] = m
	}
}

func (c *Catalog) setErr(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
}

// Lookup returns one model.
func (c *Catalog) Lookup(provider, model string) (Model, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m, ok := c.providers[provider][model]
	return m, ok
}

// Models lists a provider's model IDs.
func (c *Catalog) Models(provider string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	for id := range c.providers[provider] {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Status reports when and from where the catalog was loaded.
func (c *Catalog) Status() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	st := map[string]any{"providers": len(c.providers), "source": c.source}
	if !c.loadedAt.IsZero() {
		st["loaded_at"] = c.loadedAt
	}
	if c.err != nil {
		st["error"] = c.err.Error()
	}
	return st
}

// StartSync loads now and then every interval, in the background.
func (c *Catalog) StartSync(ctx context.Context, url string, every time.Duration) {
	if url == "" || url == "off" {
		return
	}
	go func() {
		for {
			lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := c.Load(lctx, url); err != nil {
				slog.Warn("catalog sync failed; model prices fall back to manifest values", "err", err)
			} else {
				slog.Info("catalog synced", "source", url, "providers", c.Status()["providers"])
			}
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
	}()
}
