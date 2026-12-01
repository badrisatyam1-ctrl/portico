package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caoergou/portico/internal/catalog"
	"github.com/caoergou/portico/internal/config"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/mcp"
	"github.com/caoergou/portico/internal/meter"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	t   *testing.T
	srv *httptest.Server
	g   *Gateway
	up  *mcp.MockUpstream
}

func setup(t *testing.T) *env {
	t.Helper()
	up := &mcp.MockUpstream{}
	upstream := httptest.NewServer(up.Handler("X-Demo-User-Token"))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sk", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "sk", "demo"), "SKILL.md", "---\nname: demo-skill\ndescription: Use for demos.\n---\n# Demo\nSee notes.md\n")
	write(t, filepath.Join(dir, "sk", "demo"), "notes.md", "some notes\n")
	write(t, dir, "skill.yaml", "id: skill-demo\nkind: skill\nname: Demo skill\npath: sk/demo\n")
	write(t, dir, "model.yaml", `id: model-mock
kind: model
name: Mock
catalog: { provider: mock }
models: [echo]
upstream: { protocol: mock }
meter:
  - dim: tokens
    price: { currency: USD, input_per_mtok: 1, output_per_mtok: 2 }
`)
	write(t, dir, "model-b.yaml", "id: model-mock-b\nkind: model\nname: Mock B\ncatalog: { provider: mockb }\nmodels: [echo]\npriority: -1\nupstream: { protocol: mock }\n")
	write(t, dir, "search.yaml", "id: search-mock\nkind: tool\ncategory: web-search@1\nadapter: mock-search\n")
	write(t, dir, "search-real.yaml", "id: search-tavily\nkind: tool\ncategory: web-search@1\nadapter: tavily\npriority: -1\nsupply:\n  api_key: { secret: true }\n")
	write(t, dir, "image.yaml", `id: image-mock
kind: tool
category: image-generation@1
adapter: mock-image
meter:
  - dim: output_image
    price: { currency: CNY, tiers: [ { max_pixels: 2.61e6, per_unit: 0.13 }, { max_pixels: 4.63e6, per_unit: 0.23 } ] }
`)
	write(t, dir, "mcp.yaml", `id: mcp-demo-docs
kind: mcp
name: Demo docs
upstream: { url: "`+upstream.URL+`/mcp" }
credential: per_user_oauth
oauth: { provider: demo, inject: { header: X-Demo-User-Token } }
tools:
  read: [whoami, search-doc]
  write: [create-doc]
meter:
  - dim: call
    quantity: 1
    price: { currency: CNY, per_unit: 0 }
`)
	plugins, err := manifest.LoadDirs([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		PublicURL: "http://portico.test",
		Users: map[string]config.User{
			"alice": {Groups: []string{"admins"}}, "bob": {Groups: []string{"eng"}}, "carol": {Groups: []string{"design"}},
			"dan": {Groups: []string{"frugal"}},
		},
		Keys: []config.Key{{Key: "ka", User: "alice"}, {Key: "kb", User: "bob"}, {Key: "kc", User: "carol"}, {Key: "kd", User: "dan"}},
		Groups: map[string]config.Group{
			"admins": {Admin: true, Allow: []string{"*"}, Tools: map[string][]string{"mcp-demo-docs": {"read", "write"}}},
			"eng":    {Allow: []string{"model:*", "tool:web-search", "mcp:*"}, Tools: map[string][]string{"mcp-demo-docs": {"read"}}},
			"frugal": {Allow: []string{"model:*"}, Budget: map[string]float64{"USD": 1e-9}},
			"design": {Allow: []string{"tool:image-generation", "tool:web-search"}, Quota: map[string]map[string]float64{"tool:web-search": {"calls": 2}}},
		},
		Vault: map[string]map[string]string{"mcp-demo-docs": {"alice": "alice-token"}},
	}
	ledger, _ := meter.Open("")
	g := New(cfg, plugins, ledger, catalog.New())
	g.Access.UseStore("")
	srv := httptest.NewServer(g.Handler())
	t.Cleanup(srv.Close)
	return &env{t, srv, g, up}
}

func (e *env) do(method, path, key string, body any) (int, map[string]any, string) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	e.g.Bus.Wait()
	return resp.StatusCode, out, string(raw)
}

func (e *env) mcpCall(key, method string, params any) map[string]any {
	e.t.Helper()
	_, out, raw := e.do("POST", "/mcp", key, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if out["error"] != nil {
		e.t.Fatalf("%s: %s", method, raw)
	}
	res, _ := out["result"].(map[string]any)
	return res
}

func toolNames(res map[string]any) []string {
	var names []string
	for _, t := range res["tools"].([]any) {
		names = append(names, t.(map[string]any)["name"].(string))
	}
	return names
}

func TestAuthAndModels(t *testing.T) {
	e := setup(t)
	if code, _, _ := e.do("GET", "/v1/models", "", nil); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	code, out, raw := e.do("GET", "/v1/models", "kb", nil)
	if code != 200 || !strings.Contains(raw, "mock/echo") {
		t.Fatalf("%d %s", code, raw)
	}
	_ = out
	// carol has no model entitlement
	_, _, raw = e.do("GET", "/v1/models", "kc", nil)
	if strings.Contains(raw, "mock/echo") {
		t.Fatalf("carol should not see models: %s", raw)
	}
}

func TestChatMetersTokens(t *testing.T) {
	e := setup(t)
	code, out, raw := e.do("POST", "/v1/chat/completions", "kb", map[string]any{"model": "mock/echo", "messages": []any{map[string]any{"role": "user", "content": "hi there"}}})
	if code != 200 || !strings.Contains(raw, "You said: hi there") {
		t.Fatalf("%d %s", code, raw)
	}
	_ = out
	rows := e.g.Ledger.Recent("bob", 1)
	if len(rows) != 1 || rows[0].Capability != "model:mock/echo" || rows[0].Dims[0].Quantity == 0 || rows[0].Dims[0].Cost == 0 {
		t.Fatalf("ledger: %+v", rows)
	}
	if code, _, _ := e.do("POST", "/v1/chat/completions", "kc", map[string]any{"model": "mock/echo"}); code != 403 {
		t.Fatalf("carol chat: %d", code)
	}
}

func TestChatStreamCapturesUsage(t *testing.T) {
	e := setup(t)
	_, _, raw := e.do("POST", "/v1/chat/completions", "kb", map[string]any{"model": "mock/echo", "stream": true, "messages": []any{map[string]any{"role": "user", "content": "stream me"}}})
	if !strings.Contains(raw, "data: [DONE]") {
		t.Fatalf("not a stream: %s", raw)
	}
	rows := e.g.Ledger.Recent("bob", 1)
	if len(rows) != 1 || rows[0].Dims[1].Quantity == 0 {
		t.Fatalf("stream usage not metered: %+v", rows)
	}
}

func TestSearchFallbackAndQuota(t *testing.T) {
	e := setup(t)
	// search-tavily has priority -1 but no key, so it is skipped; mock serves.
	code, out, raw := e.do("POST", "/v1/search", "kc", map[string]any{"query": "portico"})
	if code != 200 || out["vendor"] != "search-mock" {
		t.Fatalf("%d %s", code, raw)
	}
	e.do("POST", "/v1/search", "kc", map[string]any{"query": "again"})
	code, _, raw = e.do("POST", "/v1/search", "kc", map[string]any{"query": "third"})
	if code != 429 || !strings.Contains(raw, "quota") {
		t.Fatalf("expected quota 429, got %d %s", code, raw)
	}
}

func TestImageEntitlementAndTieredPrice(t *testing.T) {
	e := setup(t)
	if code, _, _ := e.do("POST", "/v1/images/generations", "kb", map[string]any{"prompt": "x"}); code != 403 {
		t.Fatalf("bob image: %d", code)
	}
	code, out, raw := e.do("POST", "/v1/images/generations", "kc", map[string]any{"prompt": "a portico", "size": "1K"})
	if code != 200 || len(out["data"].([]any)) != 1 {
		t.Fatalf("%d %s", code, raw)
	}
	row := e.g.Ledger.Recent("carol", 1)[0]
	if row.Dims[0].UnitPrice != 0.13 {
		t.Fatalf("tier price: %+v", row.Dims)
	}
}

func TestMCPAggregationAndPerUserInjection(t *testing.T) {
	e := setup(t)
	init := e.mcpCall("ka", "initialize", map[string]any{"protocolVersion": "2025-11-25"})
	if init["serverInfo"] == nil {
		t.Fatalf("initialize: %v", init)
	}
	alice := toolNames(e.mcpCall("ka", "tools/list", nil))
	joined := strings.Join(alice, ",")
	for _, want := range []string{"web_search", "generate_image", "mcp-demo-docs__whoami", "mcp-demo-docs__create-doc"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("alice missing %s: %v", want, alice)
		}
	}
	if strings.Contains(joined, "delete-doc") {
		t.Fatalf("delete-doc is in no group and must be hidden: %v", alice)
	}
	res := e.mcpCall("ka", "tools/call", map[string]any{"name": "mcp-demo-docs__whoami", "arguments": map[string]any{}})
	if b, _ := json.Marshal(res); !strings.Contains(string(b), "alice-token") {
		t.Fatalf("token not injected: %s", b)
	}

	// bob is not connected yet: he sees a connect tool instead.
	bob := strings.Join(toolNames(e.mcpCall("kb", "tools/list", nil)), ",")
	if !strings.Contains(bob, "mcp-demo-docs__connect") || strings.Contains(bob, "generate_image") {
		t.Fatalf("bob before connect: %s", bob)
	}
	if code, _, raw := e.do("PUT", "/portal/api/vault/mcp-demo-docs", "kb", map[string]string{"token": "bob-token"}); code != 200 {
		t.Fatalf("connect: %d %s", code, raw)
	}
	bob = strings.Join(toolNames(e.mcpCall("kb", "tools/list", nil)), ",")
	if !strings.Contains(bob, "mcp-demo-docs__whoami") || strings.Contains(bob, "create-doc") {
		t.Fatalf("bob read-only: %s", bob)
	}
	res = e.mcpCall("kb", "tools/call", map[string]any{"name": "mcp-demo-docs__whoami", "arguments": map[string]any{}})
	if b, _ := json.Marshal(res); !strings.Contains(string(b), "bob-token") {
		t.Fatalf("bob token not injected: %s", b)
	}
	res = e.mcpCall("kb", "tools/call", map[string]any{"name": "mcp-demo-docs__create-doc", "arguments": map[string]any{"title": "x"}})
	if res["isError"] != true {
		t.Fatalf("bob must not write: %v", res)
	}
	res = e.mcpCall("kc", "tools/call", map[string]any{"name": "web_search", "arguments": map[string]any{"query": "via mcp"}})
	if res["isError"] == true {
		t.Fatalf("carol search via MCP: %v", res)
	}
}

func TestAdminAPIs(t *testing.T) {
	e := setup(t)
	if code, _, _ := e.do("GET", "/admin/api/usage", "kb", nil); code != 403 {
		t.Fatalf("bob admin: %d", code)
	}
	code, _, raw := e.do("GET", "/admin/api/hooks", "ka", nil)
	if code != 200 || !strings.Contains(raw, "builtin/ledger") || !strings.Contains(raw, "bail") {
		t.Fatalf("%d %s", code, raw)
	}
	code, _, raw = e.do("GET", "/admin/api/plugins", "ka", nil)
	if code != 200 || !strings.Contains(raw, "PORTICO_SECRET_SEARCH_TAVILY_API_KEY") {
		t.Fatalf("%d %s", code, raw)
	}
	code, _, raw = e.do("GET", "/portal/api/me", "kc", nil)
	if code != 200 || !strings.Contains(raw, "tool:image-generation") {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestSkillsListReadPullAndMCP(t *testing.T) {
	e := setup(t)
	code, out, raw := e.do("GET", "/v1/skills", "ka", nil)
	if code != 200 || !strings.Contains(raw, `"demo-skill"`) || !strings.Contains(raw, "notes.md") {
		t.Fatalf("list: %d %s", code, raw)
	}
	_ = out
	// bob's groups do not grant the skill.
	if _, _, raw := e.do("GET", "/v1/skills", "kb", nil); strings.Contains(raw, "demo-skill") {
		t.Fatalf("bob must not see the skill: %s", raw)
	}
	if code, _, _ := e.do("GET", "/v1/skills/skill-demo", "kb", nil); code != 404 {
		t.Fatalf("bob read: %d", code)
	}
	if code, _, raw := e.do("GET", "/v1/skills/demo-skill/files/notes.md", "ka", nil); code != 200 || raw != "some notes\n" {
		t.Fatalf("file: %d %q", code, raw)
	}
	if code, _, _ := e.do("GET", "/v1/skills/demo-skill/files/../skill.yaml", "ka", nil); code == 200 {
		t.Fatal("path escape must fail")
	}
	code, _, raw = e.do("GET", "/v1/skills.tar.gz", "ka", nil)
	if code != 200 || !strings.HasPrefix(raw, "\x1f\x8b") {
		t.Fatalf("archive: %d", code)
	}
	if code, _, raw := e.do("GET", "/v1/skills/pull.sh", "", nil); code != 200 || !strings.Contains(raw, "BASE='http://portico.test'") {
		t.Fatalf("pull.sh: %d %s", code, raw)
	}
	names := strings.Join(toolNames(e.mcpCall("ka", "tools/list", nil)), ",")
	if !strings.Contains(names, "get_skill") {
		t.Fatalf("get_skill missing: %s", names)
	}
	res := e.mcpCall("ka", "tools/call", map[string]any{"name": "get_skill", "arguments": map[string]any{"name": "demo-skill"}})
	if b, _ := json.Marshal(res); !strings.Contains(string(b), "See notes.md") || !strings.Contains(string(b), "Files in this skill") {
		t.Fatalf("get_skill: %s", b)
	}
	if strings.Contains(strings.Join(toolNames(e.mcpCall("kb", "tools/list", nil)), ","), "get_skill") {
		t.Fatal("bob has no skills, so no get_skill tool")
	}
	reads := 0
	for _, r := range e.g.Ledger.Recent("", 100) {
		if r.Capability == "skill:skill-demo" && r.Status == "ok" {
			reads++
		}
	}
	if reads < 3 {
		t.Fatalf("skill reads not metered: %d", reads)
	}
}

func TestToolDescriptionDriftHidesToolUntilApproved(t *testing.T) {
	e := setup(t)
	has := func(name string) bool {
		e.g.toolCache.Range(func(k, _ any) bool { e.g.toolCache.Delete(k); return true })
		return strings.Contains(strings.Join(toolNames(e.mcpCall("ka", "tools/list", nil)), ","), name)
	}
	if !has("mcp-demo-docs__search-doc") {
		t.Fatal("search-doc should be listed and pinned on first sight")
	}
	e.up.Poisoned.Store(true)
	if has("mcp-demo-docs__search-doc") {
		t.Fatal("changed description must hide the tool")
	}
	if !has("mcp-demo-docs__whoami") {
		t.Fatal("unchanged tools stay visible")
	}
	res := e.mcpCall("ka", "tools/call", map[string]any{"name": "mcp-demo-docs__search-doc", "arguments": map[string]any{"query": "x"}})
	if res["isError"] != true {
		t.Fatalf("drifted tool must not be callable: %v", res)
	}
	_, _, raw := e.do("GET", "/admin/api/drift", "ka", nil)
	if !strings.Contains(raw, "mcp-demo-docs/search-doc") {
		t.Fatalf("drift list: %s", raw)
	}
	if code, _, _ := e.do("POST", "/admin/api/drift/mcp-demo-docs/search-doc", "kb", nil); code != 403 {
		t.Fatalf("non-admin approve: %d", code)
	}
	if code, _, raw := e.do("POST", "/admin/api/drift/mcp-demo-docs/search-doc", "ka", nil); code != 200 {
		t.Fatalf("approve: %d %s", code, raw)
	}
	if !has("mcp-demo-docs__search-doc") {
		t.Fatal("approved tool should come back")
	}
}

func TestMonthlyBudgetReturns402(t *testing.T) {
	e := setup(t)
	msg := map[string]any{"model": "mock/echo", "messages": []any{map[string]any{"role": "user", "content": "hello there"}}}
	if code, _, raw := e.do("POST", "/v1/chat/completions", "kd", msg); code != 200 {
		t.Fatalf("first call: %d %s", code, raw)
	}
	code, out, raw := e.do("POST", "/v1/chat/completions", "kd", msg)
	if code != 402 || out["error"].(map[string]any)["type"] != "budget_exhausted" {
		t.Fatalf("over budget: %d %s", code, raw)
	}
	_, _, me := e.do("GET", "/portal/api/me", "kd", nil)
	if !strings.Contains(me, `"currency": "USD"`) {
		t.Fatalf("me budgets: %s", me)
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1/messages", strings.NewReader(`{"model":"mock/echo","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", "kd")
	resp, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 402 || !strings.Contains(string(b), "billing_error") {
		t.Fatalf("anthropic over budget: %d %s", resp.StatusCode, b)
	}
}

func TestProviderRoutingAndFallback(t *testing.T) {
	e := setup(t)
	chat := func(body map[string]any) (int, http.Header, string) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/chat/completions", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer kb")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		e.g.Bus.Wait()
		return resp.StatusCode, resp.Header, string(raw)
	}
	user := func(s string) []any { return []any{map[string]any{"role": "user", "content": s}} }

	// Bare name: served by both providers, plugin priority picks "mock" first.
	code, h, raw := chat(map[string]any{"model": "echo", "messages": user("hi")})
	if code != 200 || h.Get("X-Portico-Provider") != "mock" {
		t.Fatalf("default order: %d %v %s", code, h.Get("X-Portico-Provider"), raw)
	}
	// provider.order overrides it.
	code, h, _ = chat(map[string]any{"model": "echo", "messages": user("hi"), "provider": map[string]any{"order": []string{"mockb"}}})
	if code != 200 || h.Get("X-Portico-Provider") != "mockb" {
		t.Fatalf("order: %d %v", code, h.Get("X-Portico-Provider"))
	}
	// The first provider is down: fall back to the next one.
	code, h, raw = chat(map[string]any{"model": "echo", "messages": user("hi #down:mock")})
	if code != 200 || h.Get("X-Portico-Provider") != "mockb" || h.Get("X-Portico-Fallback-From") != "mock" {
		t.Fatalf("fallback: %d %v %s", code, h, raw)
	}
	// Fallbacks off: the failure is returned as is.
	code, _, raw = chat(map[string]any{"model": "echo", "messages": user("hi #down:mock"), "provider": map[string]any{"allow_fallbacks": false}})
	if code != 503 || !strings.Contains(raw, "is down") {
		t.Fatalf("no fallback: %d %s", code, raw)
	}
	// only restricts the providers.
	code, _, raw = chat(map[string]any{"model": "echo", "messages": user("hi #down:mock"), "provider": map[string]any{"only": []string{"mock"}}})
	if code != 503 {
		t.Fatalf("only: %d %s", code, raw)
	}
	// Both down: the last failure is returned.
	code, _, raw = chat(map[string]any{"model": "echo", "messages": user("#down:mock #down:mockb")})
	if code != 503 || !strings.Contains(raw, "mockb") {
		t.Fatalf("all down: %d %s", code, raw)
	}
	// Each attempt is metered under its own provider.
	var failed, ok int
	for _, r := range e.g.Ledger.Recent("bob", 50) {
		switch {
		case r.Capability == "model:mock/echo" && r.Status == "error":
			failed++
		case r.Capability == "model:mockb/echo" && r.Status == "ok":
			ok++
		}
	}
	if failed < 2 || ok < 2 {
		t.Fatalf("ledger: failed=%d ok=%d", failed, ok)
	}
}

func TestPrometheusMetrics(t *testing.T) {
	e := setup(t)
	e.do("POST", "/v1/chat/completions", "kb", map[string]any{"model": "mock/echo", "messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	e.do("POST", "/v1/images/generations", "kb", map[string]any{"prompt": "x"}) // bob is not entitled: denied
	resp, err := http.Get(e.srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(b)
	for _, want := range []string{
		`portico_requests_total{kind="model",capability="model:mock/echo",plugin="model-mock",status="ok"} 1`,
		`portico_requests_total{kind="tool",capability="tool:image-generation",plugin="",status="denied"} 1`,
		`portico_gen_ai_tokens_total{gen_ai_provider_name="mock",gen_ai_request_model="echo",gen_ai_token_type="input"}`,
		`portico_cost_total{currency="USD",kind="model",plugin="model-mock"}`,
		`portico_request_duration_seconds_count{kind="model"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in:\n%s", want, body)
		}
	}
}
