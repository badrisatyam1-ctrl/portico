package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"net/http"
	"strconv"
	"time"

	"github.com/caoergou/portico/internal/access"
	"github.com/caoergou/portico/internal/category"
	"github.com/caoergou/portico/internal/hooks"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/model"
)

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var data []map[string]any
	for _, c := range g.Capabilities(p) {
		if c.Kind == "model" && c.Entitled && c.Available {
			data = append(data, map[string]any{"id": c.Name, "object": "model", "owned_by": c.Plugin})
		}
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

// resolveAlias maps a bare model name to provider/model using model_aliases.
func (g *Gateway) resolveAlias(id string) string {
	if strings.Contains(id, "/") {
		return id
	}
	if t, ok := g.Cfg.ModelAliases[id]; ok {
		return t
	}
	best, target := -1, ""
	for pat, t := range g.Cfg.ModelAliases {
		if strings.HasSuffix(pat, "*") && strings.HasPrefix(id, strings.TrimSuffix(pat, "*")) && len(pat) > best {
			best, target = len(pat), t
		}
	}
	if target != "" {
		return target
	}
	return id
}

func (g *Gateway) findModel(id string) (*manifest.Manifest, string, error) {
	id = g.resolveAlias(id)
	provider, name, ok := model.Split(id)
	if !ok {
		return nil, "", fmt.Errorf("%w: model must be provider/model, got %q", errBadRequest, id)
	}
	for _, m := range g.Plugins() {
		if m.Kind != manifest.KindModel || m.Provider() != provider {
			continue
		}
		for _, mid := range g.modelIDs(m) {
			if mid == id {
				if miss := m.MissingSecrets(); len(miss) > 0 {
					return nil, "", fmt.Errorf("%w: %s is not configured (set %v)", category.ErrNoVendor, m.ID, miss)
				}
				return m, name, nil
			}
		}
	}
	return nil, "", fmt.Errorf("%w: unknown model %q", errBadRequest, id)
}

func (g *Gateway) handleChat(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var body map[string]any
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	pp := providerPrefs(body)
	cands, err := g.candidates(p, fmt.Sprint(body["model"]), pp)
	if err != nil {
		writeErr(w, err)
		return
	}
	// Try providers in order. A provider that fails before sending anything
	// useful (connection error, 429, 5xx) hands over to the next one.
	var tried []string
	for i, c := range cands {
		call, err := g.begin(r.Context(), p, "model:"+c.id)
		if err != nil {
			writeErr(w, err)
			return
		}
		a := newAttempt(w)
		a.Header().Set("X-Portico-Request-Id", call.RequestID)
		a.Header().Set("X-Portico-Provider", c.m.Provider())
		if len(tried) > 0 {
			a.Header().Set("X-Portico-Fallback-From", strings.Join(tried, ","))
		}
		usage, _, err := model.Proxy(r.Context(), c.m, c.upstream, copyBody(body), a)
		if err != nil && a.status == 0 {
			err = fmt.Errorf("%s: %w", c.m.Provider(), err)
		}
		g.finish(r.Context(), call, c.m, c.upstream, usage, err)
		if a.committed {
			return
		}
		tried = append(tried, c.m.Provider())
		if i < len(cands)-1 && (a.status == 0 || retryable(a.status)) {
			continue
		}
		if a.status == 0 {
			writeErr(w, fmt.Errorf("all providers failed (%s): %v", strings.Join(tried, ", "), err))
			return
		}
		a.release()
		return
	}
}

// copyBody gives each attempt its own request map; Proxy rewrites fields.
func copyBody(b map[string]any) map[string]any {
	out := make(map[string]any, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

// handleMessages serves the Anthropic Messages API. Anthropic upstreams get the
// request as is; other upstreams get it translated to Chat Completions and back.
func (g *Gateway) handleMessages(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var body map[string]any
	if err := decode(r, &body); err != nil {
		writeAnthropicErr(w, err)
		return
	}
	asked := fmt.Sprint(body["model"])
	cands, err := g.candidates(p, asked, providerPrefs(body))
	if err != nil {
		writeAnthropicErr(w, err)
		return
	}
	m, upstreamModel, id := cands[0].m, cands[0].upstream, cands[0].id
	call, err := g.begin(r.Context(), p, "model:"+id)
	if err != nil {
		writeAnthropicErr(w, err)
		return
	}
	w.Header().Set("X-Portico-Request-Id", call.RequestID)
	if m.Upstream.Protocol == "anthropic" {
		usage, _, err := model.ProxyAnthropic(r.Context(), m, upstreamModel, body, r.Header, w)
		g.finish(r.Context(), call, m, upstreamModel, usage, err)
		return
	}
	oa := model.AnthropicToOpenAI(body)
	if stream, _ := body["stream"].(bool); stream {
		tw := model.NewSSETranslator(w, asked)
		_, _, err := model.Proxy(r.Context(), m, upstreamModel, oa, tw)
		usage := tw.Finish()
		g.finish(r.Context(), call, m, upstreamModel, usage, err)
		return
	}
	rec := model.NewRecorder()
	usage, status, err := model.Proxy(r.Context(), m, upstreamModel, oa, rec)
	g.finish(r.Context(), call, m, upstreamModel, usage, err)
	if err != nil || status >= 300 {
		if status == 0 {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]any{"type": "error", "error": map[string]string{"type": "upstream_error", "message": strings.TrimSpace(rec.Body.String() + " " + fmt.Sprint(err))}})
		return
	}
	out, err := model.OpenAIToAnthropic(rec.Body.Bytes(), asked)
	if err != nil {
		writeAnthropicErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// handleCountTokens gives a rough estimate (about four characters per token).
func (g *Gateway) handleCountTokens(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decode(r, &body); err != nil {
		writeAnthropicErr(w, err)
		return
	}
	b, _ := json.Marshal(map[string]any{"system": body["system"], "messages": body["messages"], "tools": body["tools"]})
	writeJSON(w, 200, map[string]any{"input_tokens": len(b)/4 + 1})
}

func (g *Gateway) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req category.SearchRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	resp, err := g.search(r.Context(), principalFrom(r.Context()), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, resp)
}

func (g *Gateway) search(ctx context.Context, p *access.Principal, req category.SearchRequest) (category.SearchResponse, error) {
	if req.Query == "" {
		return category.SearchResponse{}, fmt.Errorf("%w: query is required", errBadRequest)
	}
	call, err := g.begin(ctx, p, "tool:web-search")
	if err != nil {
		return category.SearchResponse{}, err
	}
	resp, at, err := g.Router.Search(ctx, g.Plugins(), req)
	g.finish(ctx, call, at.Plugin, "", at.Usage, err)
	return resp, err
}

func (g *Gateway) handleImages(w http.ResponseWriter, r *http.Request) {
	var req category.ImageRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	resp, err := g.generate(r.Context(), principalFrom(r.Context()), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	data := make([]map[string]string, len(resp.Images))
	for i, im := range resp.Images {
		data[i] = map[string]string{"url": im.URL}
	}
	writeJSON(w, 200, map[string]any{"created": time.Now().Unix(), "data": data, "vendor": resp.Vendor})
}

func (g *Gateway) generate(ctx context.Context, p *access.Principal, req category.ImageRequest) (category.ImageResponse, error) {
	if req.Prompt == "" {
		return category.ImageResponse{}, fmt.Errorf("%w: prompt is required", errBadRequest)
	}
	call, err := g.begin(ctx, p, "tool:image-generation")
	if err != nil {
		return category.ImageResponse{}, err
	}
	resp, at, err := g.Router.Generate(ctx, g.Plugins(), req)
	g.finish(ctx, call, at.Plugin, "", at.Usage, err)
	return resp, err
}

// --- portal API ---

func (g *Gateway) handleMe(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	writeJSON(w, 200, map[string]any{
		"principal":    p,
		"public_url":   g.Cfg.PublicURL,
		"capabilities": g.Capabilities(p),
		"budgets":      g.budgets(p),
		"version":      Version,
	})
}

func (g *Gateway) handleMyUsage(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 || n > 500 {
		n = 50
	}
	writeJSON(w, 200, map[string]any{
		"recent": g.Ledger.Recent(p.User, n),
		"totals": g.Ledger.Totals(p.User, false, true),
	})
}

func (g *Gateway) handleSetVault(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	id := r.PathValue("plugin")
	m := g.plugin(id)
	if m == nil || m.Credential != "per_user_oauth" {
		writeErr(w, fmt.Errorf("%w: %s does not take a per-user credential", errBadRequest, id))
		return
	}
	token := ""
	if r.Method == http.MethodPut {
		var body struct {
			Token string `json:"token"`
		}
		if err := decode(r, &body); err != nil {
			writeErr(w, err)
			return
		}
		token = body.Token
	}
	g.Access.SetVaultToken(id, p.User, token)
	g.toolCache.Delete(id + "|" + p.User)
	writeJSON(w, 200, map[string]any{"plugin": id, "connected": token != ""})
}

// --- admin API ---

func (g *Gateway) handleAdminPlugins(w http.ResponseWriter, _ *http.Request) {
	type row struct {
		*manifest.Manifest
		Missing []string `json:"missing_secrets,omitempty"`
		Secrets []string `json:"secret_env,omitempty"`
	}
	var out []row
	for _, m := range g.Plugins() {
		var envs []string
		for _, f := range m.SecretFields() {
			envs = append(envs, m.SecretEnv(f))
		}
		out = append(out, row{m, m.MissingSecrets(), envs})
	}
	writeJSON(w, 200, map[string]any{"plugins": out, "catalog": g.Catalog.Status()})
}

func (g *Gateway) handleAdminUsage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"by_user":            g.Ledger.Totals("", true, false),
		"by_user_capability": g.Ledger.Totals("", true, true),
		"recent":             g.Ledger.Recent("", 100),
	})
}

func (g *Gateway) handleAdminHooks(w http.ResponseWriter, _ *http.Request) {
	type ev struct {
		Event     string   `json:"event"`
		Mode      string   `json:"mode"`
		Listeners []string `json:"listeners"`
	}
	reg := g.Bus.Registered()
	var out []ev
	for name, mode := range hooksModes() {
		out = append(out, ev{name, mode, reg[name]})
	}
	writeJSON(w, 200, out)
}

func hooksModes() map[string]string {
	out := map[string]string{}
	for k, v := range hooks.Modes {
		out[k] = v.String()
	}
	return out
}
