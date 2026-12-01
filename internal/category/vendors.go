package category

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/pricing"
)

var httpClient = &http.Client{Timeout: 90 * time.Second}

func postJSON(ctx context.Context, url, bearer string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("upstream %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return json.Unmarshal(raw, out)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// --- Tavily (web-search@1) ---

type tavily struct{}

func (tavily) Search(ctx context.Context, m *manifest.Manifest, req SearchRequest) (SearchResponse, pricing.Usage, error) {
	body := map[string]any{"query": req.Query, "include_usage": true}
	if req.MaxResults > 0 {
		body["max_results"] = req.MaxResults
	}
	if req.Depth != "" {
		body["search_depth"] = req.Depth
	}
	if req.TimeRange != "" {
		body["time_range"] = req.TimeRange
	}
	if len(req.IncludeDomains) > 0 {
		body["include_domains"] = req.IncludeDomains
	}
	var out struct {
		Answer  string `json:"answer"`
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"published_date"`
		} `json:"results"`
		Usage struct {
			Credits float64 `json:"credits"`
		} `json:"usage"`
	}
	url := m.Upstream.URL
	if url == "" {
		url = "https://api.tavily.com/search"
	}
	if err := postJSON(ctx, url, m.Secret("api_key"), body, &out); err != nil {
		return SearchResponse{}, nil, err
	}
	resp := SearchResponse{Answer: out.Answer}
	for _, r := range out.Results {
		resp.Results = append(resp.Results, SearchResult{Title: r.Title, URL: r.URL, Content: r.Content, PublishedAt: r.PublishedDate})
	}
	credits := out.Usage.Credits
	if credits == 0 {
		credits = 1
		if req.Depth == "advanced" {
			credits = 2
		}
	}
	return resp, pricing.Usage{"credit": credits}, nil
}

// --- Mock search: deterministic results, no network ---

type mockSearch struct{}

func (mockSearch) Search(_ context.Context, _ *manifest.Manifest, req SearchRequest) (SearchResponse, pricing.Usage, error) {
	if strings.Contains(req.Query, "#fail") {
		return SearchResponse{}, nil, fmt.Errorf("mock vendor asked to fail")
	}
	n := req.MaxResults
	if n <= 0 || n > 5 {
		n = 3
	}
	resp := SearchResponse{Answer: "Mock answer for: " + req.Query}
	for i := 1; i <= n; i++ {
		resp.Results = append(resp.Results, SearchResult{
			Title:   fmt.Sprintf("Result %d for %q", i, req.Query),
			URL:     "https://example.com/search/" + strconv.Itoa(i),
			Content: "This is a mock search result. Configure a real vendor (e.g. Tavily) to get live results.",
		})
	}
	return resp, pricing.Usage{"call": 1}, nil
}

// --- Doubao Seedream (image-generation@1) ---

type seedream struct{}

func sizePixels(size string) float64 {
	switch strings.ToUpper(size) {
	case "1K":
		return 1024 * 1024
	case "", "2K":
		return 2048 * 2048
	case "4K":
		return 4096 * 4096
	}
	if w, h, ok := strings.Cut(strings.ToLower(size), "x"); ok {
		a, _ := strconv.Atoi(w)
		b, _ := strconv.Atoi(h)
		return float64(a * b)
	}
	return 2048 * 2048
}

func (seedream) Generate(ctx context.Context, m *manifest.Manifest, req ImageRequest) (ImageResponse, pricing.Usage, error) {
	body := map[string]any{"model": m.Upstream.Model, "prompt": req.Prompt, "response_format": "url", "watermark": false}
	for k, v := range m.Upstream.Fixed {
		body[k] = v
	}
	if req.Size != "" {
		body["size"] = req.Size
	}
	if req.OutputFormat != "" {
		body["output_format"] = req.OutputFormat
	}
	if len(req.ReferenceImages) > 0 {
		body["image"] = req.ReferenceImages
	}
	var out struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := postJSON(ctx, m.Upstream.URL, m.Secret("api_key"), body, &out); err != nil {
		return ImageResponse{}, nil, err
	}
	var resp ImageResponse
	for _, d := range out.Data {
		resp.Images = append(resp.Images, Image{URL: d.URL})
	}
	u := pricing.Usage{"output_image": float64(len(out.Data)), "pixels": sizePixels(req.Size)}
	if len(req.ReferenceImages) > 0 {
		u["input_image"] = float64(len(req.ReferenceImages))
	}
	return resp, u, nil
}

// --- Mock image: an SVG placeholder as a data URL ---

type mockImage struct{}

func (mockImage) Generate(_ context.Context, _ *manifest.Manifest, req ImageRequest) (ImageResponse, pricing.Usage, error) {
	n := req.N
	if n <= 0 || n > 4 {
		n = 1
	}
	label := req.Prompt
	if len(label) > 60 {
		label = label[:60] + "…"
	}
	var resp ImageResponse
	for i := 0; i < n; i++ {
		svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512"><rect width="512" height="512" fill="#f3dccd"/><text x="256" y="240" font-family="sans-serif" font-size="22" text-anchor="middle" fill="#2a241d">mock image %d</text><text x="256" y="280" font-family="sans-serif" font-size="14" text-anchor="middle" fill="#6f6558">%s</text></svg>`, i+1, htmlEscape(label))
		resp.Images = append(resp.Images, Image{URL: "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))})
	}
	return resp, pricing.Usage{"output_image": float64(n), "pixels": sizePixels(req.Size)}, nil
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
