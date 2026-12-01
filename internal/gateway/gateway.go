// Package gateway wires identity, entitlements, quota, plugins and metering
// into one HTTP data plane.
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caoergou/portico/internal/access"
	"github.com/caoergou/portico/internal/auth"
	"github.com/caoergou/portico/internal/catalog"
	"github.com/caoergou/portico/internal/category"
	"github.com/caoergou/portico/internal/config"
	"github.com/caoergou/portico/internal/hooks"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/mcp"
	"github.com/caoergou/portico/internal/meter"
	"github.com/caoergou/portico/internal/pricing"
	"github.com/caoergou/portico/internal/skills"
)

// Version is set at build time.
var Version = "dev"

// Gateway is the data plane.
type Gateway struct {
	Cfg     *config.Config
	Access  *access.Service
	Ledger  *meter.Ledger
	Catalog *catalog.Catalog
	Router  *category.Router
	Bus     *hooks.Bus
	Auth    *auth.Manager // nil when OIDC sign-in is off

	mu        sync.RWMutex
	plugins   []*manifest.Manifest
	upstreams map[string]*mcp.Upstream
	skills    map[string]*skills.Skill // plugin id -> loaded skill folder
	toolCache sync.Map // credKey -> cachedTools
	metrics   *metrics
	mcpServer *mcp.Server
}

type cachedTools struct {
	at    time.Time
	tools []mcp.Tool
}

// Call is the payload that flows through hooks for one use of a capability.
type Call struct {
	RequestID  string
	Principal  *access.Principal
	Capability string
	Plugin     string
	Started    time.Time
	Dims       []meter.Dim
	Status     string
	Err        string
}

// New builds a gateway and registers the built-in hooks.
func New(cfg *config.Config, plugins []*manifest.Manifest, ledger *meter.Ledger, cat *catalog.Catalog) *Gateway {
	g := &Gateway{
		Cfg: cfg, Access: access.New(cfg), Ledger: ledger, Catalog: cat,
		Router: category.NewRouter(), Bus: hooks.New(), upstreams: map[string]*mcp.Upstream{},
		metrics: newMetrics(),
	}
	g.SetPlugins(plugins)
	g.installBuiltins()
	g.mcpServer = &mcp.Server{Name: "portico", Version: Version, OnDemandOver: 40, Provider: mcpProvider{g}, Instructions: g.mcpInstructions}
	return g
}

// SetPlugins replaces the loaded plugin set (used at start and on reload).
func (g *Gateway) SetPlugins(ps []*manifest.Manifest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.plugins = ps
	g.skills = map[string]*skills.Skill{}
	for _, m := range ps {
		if m.Kind == manifest.KindMCP && g.upstreams[m.ID] == nil {
			g.upstreams[m.ID] = mcp.NewUpstream(m.Upstream.URL)
		}
		if m.Kind == manifest.KindSkill {
			sk, err := skills.Load(m.ID, m.Path)
			if err != nil {
				slog.Warn("skill not loaded", "plugin", m.ID, "err", err)
				continue
			}
			g.skills[m.ID] = sk
		}
	}
}

// Plugins returns the current plugin set.
func (g *Gateway) Plugins() []*manifest.Manifest {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.plugins
}

func (g *Gateway) plugin(id string) *manifest.Manifest {
	for _, m := range g.Plugins() {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// installBuiltins registers the core policy as ordinary hook listeners.
func (g *Gateway) installBuiltins() {
	g.Bus.On(hooks.Entitle, "builtin/entitlements", 100, func(_ context.Context, p any) (any, error) {
		c := p.(*Call)
		if !g.Access.Entitled(c.Principal, c.Capability) {
			return fmt.Errorf("%w: %s may not use %s", access.ErrNotEntitled, c.Principal.User, c.Capability), nil
		}
		return nil, nil
	})
	g.Bus.On(hooks.QuotaReserve, "builtin/quota", 100, func(_ context.Context, p any) (any, error) {
		c := p.(*Call)
		return nil, g.Access.Check(c.Principal, c.Capability)
	})
	g.Bus.On(hooks.QuotaReserve, "builtin/budget", 90, func(_ context.Context, p any) (any, error) {
		c := p.(*Call)
		return nil, g.checkBudget(c.Principal)
	})
	g.Bus.On(hooks.MeterRecord, "builtin/metrics", 50, func(_ context.Context, p any) (any, error) {
		g.metrics.observe(p.(*Call))
		return nil, nil
	})
	g.Bus.On(hooks.MeterRecord, "builtin/ledger", 100, func(_ context.Context, p any) (any, error) {
		c := p.(*Call)
		g.Ledger.Record(meter.Row{
			Time: c.Started, RequestID: c.RequestID, User: c.Principal.User, Key: c.Principal.KeyName,
			Capability: c.Capability, Plugin: c.Plugin, Status: c.Status, Error: c.Err,
			LatencyMS: time.Since(c.Started).Milliseconds(), Dims: c.Dims,
		})
		if c.Status == "ok" {
			g.Access.Consume(c.Principal, c.Capability, pricing.Quantities(c.Dims))
		}
		return nil, nil
	})
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// begin runs entitlement and quota for one call.
func (g *Gateway) begin(ctx context.Context, p *access.Principal, capability string) (*Call, error) {
	c := &Call{RequestID: newID(), Principal: p, Capability: capability, Started: time.Now()}
	if v, err := g.Bus.Bail(ctx, hooks.Entitle, c); err != nil || v != nil {
		if err == nil {
			err, _ = v.(error)
			if err == nil {
				err = fmt.Errorf("%w: %v", access.ErrNotEntitled, v)
			}
		}
		c.Status, c.Err = "denied", err.Error()
		g.Bus.Emit(ctx, hooks.MeterRecord, c)
		return nil, err
	}
	if err := g.Bus.Serial(ctx, hooks.QuotaReserve, c); err != nil {
		c.Status, c.Err = "denied", err.Error()
		g.Bus.Emit(ctx, hooks.MeterRecord, c)
		return nil, err
	}
	return c, nil
}

// finish prices and records the call.
func (g *Gateway) finish(ctx context.Context, c *Call, m *manifest.Manifest, model string, u pricing.Usage, err error) {
	if m != nil {
		c.Plugin = m.ID
		if u != nil {
			c.Dims = pricing.Price(m, g.Catalog, model, u)
		}
	}
	c.Status = "ok"
	if err != nil {
		c.Status, c.Err = "error", err.Error()
	}
	g.Bus.Emit(ctx, hooks.MeterRecord, c)
}

// --- HTTP plumbing ---

type ctxKey struct{}

func principalFrom(ctx context.Context) *access.Principal {
	p, _ := ctx.Value(ctxKey{}).(*access.Principal)
	return p
}

func (g *Gateway) auth(next http.HandlerFunc) http.HandlerFunc { return g.authWith(writeErr, next) }

func (g *Gateway) authWith(fail func(http.ResponseWriter, error), next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var p *access.Principal
		var err error
		if key := access.BearerKey(r); key != "" || g.Auth == nil {
			p, err = g.Access.Authenticate(key)
		} else if user := g.Auth.SessionUser(r); user != "" {
			p, err = g.Access.PrincipalFor(user)
		} else {
			err = access.ErrUnauthenticated
		}
		if err != nil {
			fail(w, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	}
}

func (g *Gateway) admin(next http.HandlerFunc) http.HandlerFunc {
	return g.auth(func(w http.ResponseWriter, r *http.Request) {
		if !principalFrom(r.Context()).Admin {
			writeErr(w, fmt.Errorf("%w: admin only", access.ErrNotEntitled))
			return
		}
		next(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status, typ := errStatus(w, err)
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": err.Error(), "type": typ}})
}

// writeAnthropicErr uses the Anthropic error envelope and type names for
// /v1/messages, so Anthropic SDKs and Claude Code classify errors correctly.
func writeAnthropicErr(w http.ResponseWriter, err error) {
	status, typ := errStatus(w, err)
	switch {
	case status == 400:
		typ = "invalid_request_error"
	case status == 401:
		typ = "authentication_error"
	case status == 402:
		typ = "billing_error"
	case status == 403:
		typ = "permission_error"
	case status == 404:
		typ = "not_found_error"
	case status == 429:
		typ = "rate_limit_error"
	default:
		typ = "api_error"
	}
	writeJSON(w, status, map[string]any{"type": "error", "error": map[string]string{"type": typ, "message": err.Error()}})
}

func errStatus(w http.ResponseWriter, err error) (int, string) {
	status, typ := http.StatusBadGateway, "upstream_error"
	switch {
	case errors.Is(err, access.ErrUnauthenticated):
		status, typ = http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, access.ErrNotEntitled):
		status, typ = http.StatusForbidden, "not_entitled"
	case errors.Is(err, access.ErrBudget):
		status, typ = http.StatusPaymentRequired, "budget_exhausted"
	case errors.Is(err, access.ErrQuota):
		status, typ = http.StatusTooManyRequests, "quota_exhausted"
		w.Header().Set("Retry-After", fmt.Sprint(secondsToMidnightUTC()))
	case errors.Is(err, errBadRequest):
		status, typ = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, category.ErrNoVendor):
		status, typ = http.StatusServiceUnavailable, "no_vendor"
	}
	return status, typ
}

var errBadRequest = errors.New("bad request")

func secondsToMidnightUTC() int {
	now := time.Now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	return int(next.Sub(now).Seconds())
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<20)).Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}

// Handler returns the HTTP routes.
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ready")) })
	mux.Handle("GET /metrics", g.metrics)

	mux.HandleFunc("GET /v1/models", g.auth(g.handleModels))
	mux.HandleFunc("POST /v1/chat/completions", g.auth(g.handleChat))
	mux.HandleFunc("POST /v1/messages", g.authWith(writeAnthropicErr, g.handleMessages))
	mux.HandleFunc("POST /v1/messages/count_tokens", g.authWith(writeAnthropicErr, g.handleCountTokens))
	mux.HandleFunc("POST /v1/search", g.auth(g.handleSearch))
	mux.HandleFunc("POST /v1/images/generations", g.auth(g.handleImages))
	for _, m := range []string{"POST", "GET", "DELETE"} {
		mux.HandleFunc(m+" /mcp", g.auth(g.mcpServer.ServeHTTP))
	}

	mux.HandleFunc("GET /auth/info", g.handleAuthInfo)
	mux.HandleFunc("GET /auth/login", g.handleLogin)
	mux.HandleFunc("GET /auth/callback", g.handleCallback)
	mux.HandleFunc("POST /auth/logout", g.handleLogout)
	if g.Auth != nil && g.Auth.IsMock() {
		idp := http.StripPrefix("/mock-idp", g.Auth.Mock.Handler())
		mux.Handle("GET /mock-idp/", idp)
		mux.Handle("POST /mock-idp/", idp)
	}
	mux.HandleFunc("GET /portal/api/keys", g.auth(g.handleListKeys))
	mux.HandleFunc("POST /portal/api/keys", g.auth(g.handleCreateKey))
	mux.HandleFunc("DELETE /portal/api/keys/{id}", g.auth(g.handleRevokeKey))
	mux.HandleFunc("GET /portal/api/me", g.auth(g.handleMe))
	mux.HandleFunc("GET /portal/api/usage", g.auth(g.handleMyUsage))
	mux.HandleFunc("PUT /portal/api/vault/{plugin}", g.auth(g.handleSetVault))
	mux.HandleFunc("DELETE /portal/api/vault/{plugin}", g.auth(g.handleSetVault))

	mux.HandleFunc("GET /admin/api/plugins", g.admin(g.handleAdminPlugins))
	mux.HandleFunc("GET /admin/api/usage", g.admin(g.handleAdminUsage))
	mux.HandleFunc("GET /admin/api/hooks", g.admin(g.handleAdminHooks))
	mux.HandleFunc("GET /admin/api/drift", g.admin(g.handleDrift))
	mux.HandleFunc("POST /admin/api/drift/{plugin}/{tool}", g.admin(g.handleApproveDrift))

	mux.HandleFunc("GET /v1/skills", g.auth(g.handleSkills))
	mux.HandleFunc("GET /v1/skills.tar.gz", g.auth(g.handleSkillsArchive))
	mux.HandleFunc("GET /v1/skills/pull.sh", g.handlePullScript)
	mux.HandleFunc("GET /v1/skills/{id}", g.auth(g.handleSkill))
	mux.HandleFunc("GET /v1/skills/{id}/files/{path...}", g.auth(g.handleSkillFile))

	mux.Handle("GET /", portalHandler())
	return logRequests(mux)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		h.ServeHTTP(sw, r)
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
			slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// --- capability listing (shared by portal, /v1/models and MCP) ---

// Capability is one thing the caller can see in the catalog.
type Capability struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Name        string         `json:"name"`
	Plugin      string         `json:"plugin"`
	Available   bool           `json:"available"`
	Missing     []string       `json:"missing_secrets,omitempty"`
	Entitled    bool           `json:"entitled"`
	Limits      []access.Limit `json:"limits,omitempty"`
	Credential  string         `json:"credential,omitempty"`
	Connected   *bool          `json:"connected,omitempty"`
	Description string         `json:"description,omitempty"`
}

func (g *Gateway) modelIDs(m *manifest.Manifest) []string {
	ids := m.ModelList()
	if ids == nil && m.Catalog != nil && m.Catalog.Source == "models.dev" {
		ids = g.Catalog.Models(m.Provider())
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = m.Provider() + "/" + id
	}
	return out
}

// Capabilities lists what exists, marking what p may use.
func (g *Gateway) Capabilities(p *access.Principal) []Capability {
	var out []Capability
	seenCat := map[string]bool{}
	for _, m := range g.Plugins() {
		miss := m.MissingSecrets()
		switch m.Kind {
		case manifest.KindModel:
			for _, id := range g.modelIDs(m) {
				cid := "model:" + id
				out = append(out, Capability{ID: cid, Kind: "model", Name: id, Plugin: m.ID, Available: len(miss) == 0, Missing: miss,
					Entitled: g.Access.Entitled(p, cid), Limits: g.Access.Limits(p, cid)})
			}
		case manifest.KindTool:
			cat := m.CategoryName()
			cid := "tool:" + cat
			if seenCat[cid] {
				continue
			}
			seenCat[cid] = true
			vendors := g.Router.Vendors(g.Plugins(), cat)
			var names []string
			for _, v := range vendors {
				names = append(names, v.ID)
			}
			out = append(out, Capability{ID: cid, Kind: "tool", Name: cat, Plugin: strings.Join(names, ", "), Available: len(vendors) > 0,
				Entitled: g.Access.Entitled(p, cid), Limits: g.Access.Limits(p, cid), Description: "Vendors in order: " + strings.Join(names, " → ")})
		case manifest.KindMCP:
			cid := "mcp:" + m.ID
			c := Capability{ID: cid, Kind: "mcp", Name: m.Name, Plugin: m.ID, Available: len(miss) == 0, Missing: miss,
				Entitled: g.Access.Entitled(p, cid), Limits: g.Access.Limits(p, cid), Credential: m.Credential}
			if m.Credential == "per_user_oauth" {
				ok := g.Access.VaultToken(m.ID, p.User) != ""
				c.Connected = &ok
			}
			out = append(out, c)
		case manifest.KindSkill:
			cid := "skill:" + m.ID
			c := Capability{ID: cid, Kind: "skill", Name: m.Name, Plugin: m.ID, Entitled: g.Access.Entitled(p, cid)}
			if sk := g.skill(m.ID); sk != nil {
				c.Available, c.Description = true, sk.Description
			} else {
				c.Missing = []string{"path: " + m.Path}
			}
			out = append(out, c)
		default:
			out = append(out, Capability{ID: m.Kind + ":" + m.ID, Kind: m.Kind, Name: m.Name, Plugin: m.ID, Description: "not implemented in this demo"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// checkBudget fails when a person has used up a monthly budget in any currency.
func (g *Gateway) checkBudget(p *access.Principal) error {
	budgets := g.Access.Budgets(p)
	if len(budgets) == 0 {
		return nil
	}
	spent := g.Ledger.Spent(p.User, time.Now().UTC().Format("2006-01"))
	for cur, lim := range budgets {
		if spent[cur] >= lim {
			return fmt.Errorf("%w: spent %.4f of %.2f %s this month", access.ErrBudget, spent[cur], lim, cur)
		}
	}
	return nil
}

// Budget is one monthly cap and what has been spent against it.
type Budget struct {
	Currency string  `json:"currency"`
	Limit    float64 `json:"limit"`
	Spent    float64 `json:"spent"`
}

func (g *Gateway) budgets(p *access.Principal) []Budget {
	spent := g.Ledger.Spent(p.User, time.Now().UTC().Format("2006-01"))
	var out []Budget
	for cur, lim := range g.Access.Budgets(p) {
		out = append(out, Budget{cur, lim, spent[cur]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out
}
