package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/caoergou/portico/internal/access"
	"github.com/caoergou/portico/internal/category"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/mcp"
)

// mcpProvider exposes category tools and upstream MCP servers as one tool list,
// filtered for the caller.
type mcpProvider struct{ g *Gateway }

const sep = "__"

func searchTool() mcp.Tool {
	return mcp.Tool{Name: "web_search", Description: "Search the web through the company's search vendors (web-search@1). Returns results with title, url and content.",
		InputSchema: map[string]any{"type": "object", "required": []string{"query"}, "properties": map[string]any{
			"query":           map[string]any{"type": "string"},
			"max_results":     map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
			"depth":           map[string]any{"type": "string", "enum": []string{"basic", "advanced"}},
			"time_range":      map[string]any{"type": "string", "enum": []string{"day", "week", "month", "year"}},
			"include_domains": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}}, Annotations: map[string]any{"readOnlyHint": true, "openWorldHint": true}}
}

func imageTool() mcp.Tool {
	return mcp.Tool{Name: "generate_image", Description: "Generate images through the company's image vendors (image-generation@1). Returns image URLs.",
		InputSchema: map[string]any{"type": "object", "required": []string{"prompt"}, "properties": map[string]any{
			"prompt": map[string]any{"type": "string"},
			"size":   map[string]any{"type": "string", "description": "1K, 2K or WIDTHxHEIGHT"},
			"n":      map[string]any{"type": "integer", "minimum": 1, "maximum": 4},
		}}, Annotations: map[string]any{"readOnlyHint": true, "openWorldHint": true}}
}

// allowedTools returns upstream tool names the caller may use on plugin m.
// Tools that belong to no group are never exposed (default deny).
func (g *Gateway) allowedTools(p *access.Principal, m *manifest.Manifest) map[string]bool {
	held := g.Access.ToolGroups(p, m.ID)
	out := map[string]bool{}
	for group, names := range m.Tools {
		if held[group] {
			for _, n := range names {
				out[n] = true
			}
		}
	}
	return out
}

// upstreamHeaders builds the credential headers for one caller.
func (g *Gateway) upstreamHeaders(p *access.Principal, m *manifest.Manifest, allowed map[string]bool) (map[string]string, string, error) {
	h := map[string]string{}
	credKey := m.ID + "|org"
	for k, v := range m.Upstream.Headers {
		h[k] = expandSecrets(m, v)
	}
	if m.Credential == "per_user_oauth" {
		tok := g.Access.VaultToken(m.ID, p.User)
		if tok == "" {
			return nil, "", errNotConnected
		}
		header := "Authorization"
		prefix := "Bearer "
		if m.OAuth != nil && m.OAuth.Inject["header"] != "" {
			header, prefix = m.OAuth.Inject["header"], m.OAuth.Inject["prefix"]
		}
		h[header] = prefix + tok
		credKey = m.ID + "|" + p.User
	}
	if m.Upstream.AllowedToolsHeader != "" {
		var names []string
		for n := range allowed {
			names = append(names, n)
		}
		sort.Strings(names)
		h[m.Upstream.AllowedToolsHeader] = strings.Join(names, ",")
	}
	return h, credKey, nil
}

var errNotConnected = fmt.Errorf("account not connected")

func expandSecrets(m *manifest.Manifest, v string) string {
	for _, f := range m.SecretFields() {
		v = strings.ReplaceAll(v, "${secret:"+f+"}", m.Secret(f))
	}
	return v
}

func (g *Gateway) upstreamTools(ctx context.Context, p *access.Principal, m *manifest.Manifest) ([]mcp.Tool, error) {
	allowed := g.allowedTools(p, m)
	headers, credKey, err := g.upstreamHeaders(p, m, allowed)
	if err != nil {
		return nil, err
	}
	var tools []mcp.Tool
	if c, ok := g.toolCache.Load(credKey); ok && time.Since(c.(cachedTools).at) < time.Minute {
		tools = c.(cachedTools).tools
	} else {
		g.mu.RLock()
		up := g.upstreams[m.ID]
		g.mu.RUnlock()
		tools, err = up.ListTools(ctx, credKey, headers)
		if err != nil {
			return nil, err
		}
		g.toolCache.Store(credKey, cachedTools{time.Now(), tools})
	}
	var out []mcp.Tool
	for _, t := range tools {
		if allowed[t.Name] {
			// Hide a tool whose description or schema changed since it was
			// pinned, until an admin reviews it (rug-pull protection).
			if !g.Access.CheckPin(pinKey(m.ID, t.Name), fingerprint(t), t.Description) {
				continue
			}
			t.Name = m.ID + sep + t.Name
			t.Description = "[" + m.Name + "] " + t.Description
			out = append(out, t)
		}
	}
	return out, nil
}

func (pr mcpProvider) ListTools(ctx context.Context) ([]mcp.Tool, error) {
	g, p := pr.g, principalFrom(ctx)
	var tools []mcp.Tool
	if g.Access.Entitled(p, "tool:web-search") && len(g.Router.Vendors(g.Plugins(), "web-search")) > 0 {
		tools = append(tools, searchTool())
	}
	if g.Access.Entitled(p, "tool:image-generation") && len(g.Router.Vendors(g.Plugins(), "image-generation")) > 0 {
		tools = append(tools, imageTool())
	}
	tools = append(tools, g.skillTools(p)...)
	for _, m := range g.Plugins() {
		if m.Kind != manifest.KindMCP || !g.Access.Entitled(p, "mcp:"+m.ID) || len(m.MissingSecrets()) > 0 {
			continue
		}
		ts, err := g.upstreamTools(ctx, p, m)
		if err == errNotConnected {
			tools = append(tools, mcp.Tool{Name: m.ID + sep + "connect", Description: fmt.Sprintf("[%s] Your account is not connected. Call this tool for the link to connect it.", m.Name),
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}})
			continue
		}
		if err != nil {
			continue // an unreachable server must not hide the others
		}
		tools = append(tools, ts...)
	}
	return tools, nil
}

func (pr mcpProvider) CallTool(ctx context.Context, name string, args map[string]any) (mcp.Result, error) {
	g, p := pr.g, principalFrom(ctx)
	switch name {
	case "web_search":
		var req category.SearchRequest
		remarshal(args, &req)
		resp, err := g.search(ctx, p, req)
		if err != nil {
			return mcp.TextResult(err.Error(), true), nil
		}
		b, _ := json.MarshalIndent(resp, "", "  ")
		return mcp.Result{Content: []mcp.Content{{Type: "text", Text: string(b)}}, StructuredContent: resp}, nil
	case "generate_image":
		var req category.ImageRequest
		remarshal(args, &req)
		resp, err := g.generate(ctx, p, req)
		if err != nil {
			return mcp.TextResult(err.Error(), true), nil
		}
		b, _ := json.MarshalIndent(resp, "", "  ")
		return mcp.Result{Content: []mcp.Content{{Type: "text", Text: string(b)}}, StructuredContent: resp}, nil
	case "get_skill":
		return g.callGetSkill(ctx, p, args), nil
	}
	pluginID, tool, ok := strings.Cut(name, sep)
	m := g.plugin(pluginID)
	if !ok || m == nil || m.Kind != manifest.KindMCP {
		return mcp.TextResult("unknown tool "+name, true), nil
	}
	if tool == "connect" {
		return mcp.TextResult(fmt.Sprintf("Open %s/#connect-%s and connect your %s account, then try again.", g.Cfg.PublicURL, m.ID, m.Name), false), nil
	}
	call, err := g.begin(ctx, p, "mcp:"+m.ID)
	if err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	allowed := g.allowedTools(p, m)
	if _, drifted := g.Access.Drifted()[pinKey(m.ID, tool)]; drifted {
		err := fmt.Errorf("%w: %s changed its definition upstream and is waiting for an admin to review it", access.ErrNotEntitled, name)
		g.finish(ctx, call, m, "", nil, err)
		return mcp.TextResult(err.Error(), true), nil
	}
	if !allowed[tool] {
		err := fmt.Errorf("%w: tool %s on %s", access.ErrNotEntitled, tool, m.ID)
		g.finish(ctx, call, m, "", nil, err)
		return mcp.TextResult(err.Error(), true), nil
	}
	headers, credKey, err := g.upstreamHeaders(p, m, allowed)
	if err != nil {
		g.finish(ctx, call, m, "", nil, err)
		return mcp.TextResult(fmt.Sprintf("Connect your %s account at %s/#connect-%s", m.Name, g.Cfg.PublicURL, m.ID), true), nil
	}
	g.mu.RLock()
	up := g.upstreams[m.ID]
	g.mu.RUnlock()
	res, err := up.CallTool(ctx, credKey, headers, tool, args)
	g.finish(ctx, call, m, "", map[string]float64{"call": 1}, err)
	if err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	return res, nil
}

func remarshal(in any, out any) {
	b, _ := json.Marshal(in)
	_ = json.Unmarshal(b, out)
}

func (g *Gateway) mcpInstructions(ctx context.Context, tools []mcp.Tool) string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return "Portico: your company's AI capabilities. Tools you may use: " + strings.Join(names, ", ") + "."
}
