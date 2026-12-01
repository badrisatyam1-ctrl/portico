package gateway

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// metrics keeps Prometheus counters fed by the MeterRecord hook. It has no
// dependency: the text format is small enough to write by hand. Token labels
// use OpenTelemetry GenAI attribute names (gen_ai.provider.name,
// gen_ai.request.model, gen_ai.token.type) with dots turned into underscores.
type metrics struct {
	mu       sync.Mutex
	started  time.Time
	requests map[string]float64 // labels -> count
	tokens   map[string]float64
	cost     map[string]float64
	latency  map[string]*histogram // kind -> histogram
}

var latencyBuckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

type histogram struct {
	counts []float64
	sum    float64
	n      float64
}

func newMetrics() *metrics {
	return &metrics{started: time.Now(), requests: map[string]float64{}, tokens: map[string]float64{}, cost: map[string]float64{}, latency: map[string]*histogram{}}
}

func label(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		v := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(pairs[i+1])
		fmt.Fprintf(&b, `%s="%s"`, pairs[i], v)
	}
	return b.String()
}

func (m *metrics) observe(c *Call) {
	kind, _, _ := strings.Cut(c.Capability, ":")
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[label("kind", kind, "capability", c.Capability, "plugin", c.Plugin, "status", c.Status)]++
	for _, d := range c.Dims {
		if strings.HasSuffix(d.Dim, "_tokens") && kind == "model" {
			provider, model, _ := strings.Cut(strings.TrimPrefix(c.Capability, "model:"), "/")
			m.tokens[label("gen_ai_provider_name", provider, "gen_ai_request_model", model, "gen_ai_token_type", strings.TrimSuffix(d.Dim, "_tokens"))] += d.Quantity
		}
		if d.Cost != 0 {
			m.cost[label("currency", d.Currency, "kind", kind, "plugin", c.Plugin)] += d.Cost
		}
	}
	if c.Status == "denied" {
		return
	}
	h := m.latency[kind]
	if h == nil {
		h = &histogram{counts: make([]float64, len(latencyBuckets))}
		m.latency[kind] = h
	}
	sec := time.Since(c.Started).Seconds()
	for i, b := range latencyBuckets {
		if sec <= b {
			h.counts[i]++
		}
	}
	h.sum += sec
	h.n++
}

func writeCounter(w http.ResponseWriter, name, help string, series map[string]float64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", name, help, name)
	keys := make([]string, 0, len(series))
	for k := range series {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s{%s} %g\n", name, k, series[k])
	}
}

func (m *metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mu.Lock()
	defer m.mu.Unlock()
	fmt.Fprintf(w, "# HELP portico_build_info Build information.\n# TYPE portico_build_info gauge\nportico_build_info{version=%q} 1\n", Version)
	fmt.Fprintf(w, "# HELP portico_uptime_seconds Seconds since the process started.\n# TYPE portico_uptime_seconds gauge\nportico_uptime_seconds %g\n", time.Since(m.started).Seconds())
	writeCounter(w, "portico_requests_total", "Calls to a capability, by outcome (ok, error, denied).", m.requests)
	writeCounter(w, "portico_gen_ai_tokens_total", "Model tokens, labelled with OpenTelemetry GenAI attribute names.", m.tokens)
	writeCounter(w, "portico_cost_total", "Priced cost of calls, by currency.", m.cost)
	name := "portico_request_duration_seconds"
	fmt.Fprintf(w, "# HELP %s Time from entitlement check to the last byte, by capability kind.\n# TYPE %s histogram\n", name, name)
	kinds := make([]string, 0, len(m.latency))
	for k := range m.latency {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		h := m.latency[k]
		for i, b := range latencyBuckets {
			fmt.Fprintf(w, "%s_bucket{kind=%q,le=\"%g\"} %g\n", name, k, b, h.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket{kind=%q,le=\"+Inf\"} %g\n%s_sum{kind=%q} %g\n%s_count{kind=%q} %g\n", name, k, h.n, name, k, h.sum, name, k, h.n)
	}
}
