// Package meter records one row per use and keeps running totals.
package meter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Dim is one metered quantity in a row.
type Dim struct {
	Dim       string  `json:"dim"`
	Quantity  float64 `json:"quantity"`
	UnitPrice float64 `json:"unit_price"`
	Currency  string  `json:"currency,omitempty"`
	Cost      float64 `json:"cost"`
}

// Row is one use of a capability.
type Row struct {
	Time       time.Time `json:"time"`
	RequestID  string    `json:"request_id"`
	User       string    `json:"user"`
	Key        string    `json:"key,omitempty"`
	Capability string    `json:"capability"`
	Plugin     string    `json:"plugin"`
	Status     string    `json:"status"` // ok | error | denied
	Error      string    `json:"error,omitempty"`
	LatencyMS  int64     `json:"latency_ms"`
	Dims       []Dim     `json:"dims,omitempty"`
}

// Ledger appends rows to a JSONL file (optional) and keeps recent rows in memory.
type Ledger struct {
	mu   sync.RWMutex
	f    *os.File
	rows  []Row
	max   int
	spend map[string]float64 // "2026-12|user|USD" -> amount, kept for every row ever recorded
}

// Open creates a ledger. An empty path keeps rows in memory only.
func Open(path string) (*Ledger, error) {
	l := &Ledger{max: 5000, spend: map[string]float64{}}
	if path == "" {
		return l, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// Replay existing rows so totals survive a restart.
	if b, err := os.ReadFile(path); err == nil {
		dec := json.NewDecoder(bytesReader(b))
		for dec.More() {
			var r Row
			if dec.Decode(&r) == nil {
				l.keep(r)
			}
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	l.f = f
	return l, nil
}

func (l *Ledger) keep(r Row) {
	month := r.Time.UTC().Format("2006-01")
	for _, d := range r.Dims {
		if d.Cost != 0 {
			l.spend[month+"|"+r.User+"|"+d.Currency] += d.Cost
		}
	}
	l.rows = append(l.rows, r)
	if len(l.rows) > l.max {
		l.rows = l.rows[len(l.rows)-l.max:]
	}
}

// Record appends a row.
func (l *Ledger) Record(r Row) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keep(r)
	if l.f != nil {
		b, _ := json.Marshal(r)
		_, _ = l.f.Write(append(b, '\n'))
	}
}

// Spent returns what a user spent in a month ("2006-01"), per currency.
func (l *Ledger) Spent(user, month string) map[string]float64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := map[string]float64{}
	prefix := month + "|" + user + "|"
	for k, v := range l.spend {
		if strings.HasPrefix(k, prefix) {
			out[strings.TrimPrefix(k, prefix)] = v
		}
	}
	return out
}

// Close flushes the file.
func (l *Ledger) Close() error {
	if l.f != nil {
		return l.f.Close()
	}
	return nil
}

// Recent returns the newest rows, optionally for one user.
func (l *Ledger) Recent(user string, n int) []Row {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []Row
	for i := len(l.rows) - 1; i >= 0 && len(out) < n; i-- {
		if user == "" || l.rows[i].User == user {
			out = append(out, l.rows[i])
		}
	}
	return out
}

// Total is spend and quantity for one group of rows.
type Total struct {
	User       string             `json:"user,omitempty"`
	Capability string             `json:"capability,omitempty"`
	Calls      int                `json:"calls"`
	Quantities map[string]float64 `json:"quantities"`
	Cost       map[string]float64 `json:"cost"` // currency -> amount
}

// Totals groups rows by user and/or capability. Pass "" to sum over all users.
func (l *Ledger) Totals(user string, byUser, byCapability bool) []Total {
	l.mu.RLock()
	defer l.mu.RUnlock()
	groups := map[string]*Total{}
	for _, r := range l.rows {
		if user != "" && r.User != user {
			continue
		}
		key := ""
		t := Total{}
		if byUser {
			key += r.User
			t.User = r.User
		}
		key += "|"
		if byCapability {
			key += r.Capability
			t.Capability = r.Capability
		}
		g := groups[key]
		if g == nil {
			t.Quantities = map[string]float64{}
			t.Cost = map[string]float64{}
			g = &t
			groups[key] = g
		}
		g.Calls++
		for _, d := range r.Dims {
			g.Quantities[d.Dim] += d.Quantity
			if d.Cost != 0 {
				g.Cost[d.Currency] += d.Cost
			}
		}
	}
	out := make([]Total, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].User != out[j].User {
			return out[i].User < out[j].User
		}
		return out[i].Capability < out[j].Capability
	})
	return out
}
