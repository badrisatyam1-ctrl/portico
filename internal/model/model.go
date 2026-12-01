// Package model proxies OpenAI-compatible chat completions to model plugins.
package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/pricing"
)

var client = &http.Client{Timeout: 10 * time.Minute}

// Split turns "provider/model" into its parts.
func Split(id string) (provider, model string, ok bool) {
	provider, model, ok = strings.Cut(id, "/")
	return provider, model, ok && provider != "" && model != ""
}

// Proxy forwards one chat completion. It writes the response to w and returns
// token usage for metering. For streams it asks the upstream to include usage
// in the last chunk and reads it while relaying.
func Proxy(ctx context.Context, m *manifest.Manifest, upstreamModel string, body map[string]any, w http.ResponseWriter) (pricing.Usage, int, error) {
	body["model"] = upstreamModel
	stream, _ := body["stream"].(bool)
	if m.Upstream.Protocol == "mock" {
		if b, _ := json.Marshal(body["messages"]); strings.Contains(string(b), "#down:"+m.Provider()) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"type":"overloaded","message":"mock provider ` + m.Provider() + ` is down"}}`))
			return nil, http.StatusServiceUnavailable, fmt.Errorf("upstream 503")
		}
		return mock(upstreamModel, body, stream, w)
	}
	if stream {
		opts, _ := body["stream_options"].(map[string]any)
		if opts == nil {
			opts = map[string]any{}
		}
		opts["include_usage"] = true
		body["stream_options"] = opts
	}
	b, _ := json.Marshal(body)
	url := strings.TrimRight(m.Upstream.URL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := m.Secret("api_key"); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "X-Request-Id"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_, _ = w.Write(raw)
		return nil, resp.StatusCode, fmt.Errorf("upstream %d", resp.StatusCode)
	}
	if !stream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		_, _ = w.Write(raw)
		return usageFrom(raw), resp.StatusCode, nil
	}
	return relay(resp.Body, w), resp.StatusCode, nil
}

// relay copies an SSE stream and captures the usage object from any chunk.
func relay(r io.Reader, w http.ResponseWriter) pricing.Usage {
	fl, _ := w.(http.Flusher)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var u pricing.Usage
	for sc.Scan() {
		line := sc.Bytes()
		_, _ = w.Write(line)
		_, _ = w.Write([]byte("\n"))
		if len(line) == 0 && fl != nil {
			fl.Flush()
		}
		if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok && !bytes.Equal(data, []byte("[DONE]")) {
			if got := usageFrom(data); got != nil {
				u = got
			}
		}
	}
	if fl != nil {
		fl.Flush()
	}
	return u
}

func usageFrom(raw []byte) pricing.Usage {
	var v struct {
		Usage *struct {
			PromptTokens        float64 `json:"prompt_tokens"`
			CompletionTokens    float64 `json:"completion_tokens"`
			PromptTokensDetails struct {
				CachedTokens float64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
			PromptCacheHitTokens float64 `json:"prompt_cache_hit_tokens"` // DeepSeek
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Usage == nil {
		return nil
	}
	cached := v.Usage.PromptTokensDetails.CachedTokens
	if cached == 0 {
		cached = v.Usage.PromptCacheHitTokens
	}
	return pricing.Usage{"input_tokens": v.Usage.PromptTokens - cached, "output_tokens": v.Usage.CompletionTokens, "cache_read_tokens": cached}
}

// mock answers without any upstream, echoing the last user message.
func mock(model string, body map[string]any, stream bool, w http.ResponseWriter) (pricing.Usage, int, error) {
	last := ""
	if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
		if m, ok := msgs[len(msgs)-1].(map[string]any); ok {
			switch c := m["content"].(type) {
			case string:
				last = c
			case []any:
				for _, part := range c {
					if p, ok := part.(map[string]any); ok && p["type"] == "text" {
						last += fmt.Sprint(p["text"])
					}
				}
			}
		}
	}
	if strings.Contains(last, "#tool") {
		if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
			return mockToolCall(model, tools[0], stream, w)
		}
	}
	reply := fmt.Sprintf("[mock %s] You said: %s", model, last)
	in, out := float64(len(strings.Fields(last))+8), float64(len(strings.Fields(reply)))
	u := pricing.Usage{"input_tokens": in, "output_tokens": out}
	id := fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano())
	usage := map[string]any{"prompt_tokens": in, "completion_tokens": out, "total_tokens": in + out}
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": reply}}},
			"usage":   usage,
		})
		return u, 200, nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	for _, word := range strings.SplitAfter(reply, " ") {
		send(map[string]any{"id": id, "object": "chat.completion.chunk", "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": word}}}})
	}
	send(map[string]any{"id": id, "object": "chat.completion.chunk", "model": model,
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}, "usage": usage})
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
	return u, 200, nil
}

// mockToolCall answers with a call to the first offered tool, to exercise tool translation.
func mockToolCall(model string, tool any, stream bool, w http.ResponseWriter) (pricing.Usage, int, error) {
	fn, _ := tool.(map[string]any)["function"].(map[string]any)
	name := fmt.Sprint(fn["name"])
	args := `{"query":"from mock"}`
	u := pricing.Usage{"input_tokens": 12, "output_tokens": 5}
	usage := map[string]any{"prompt_tokens": 12, "completion_tokens": 5, "total_tokens": 17}
	call := map[string]any{"index": 0, "id": "call_mock_1", "type": "function", "function": map[string]any{"name": name, "arguments": args}}
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-mocktool", "object": "chat.completion", "model": model,
			"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls", "message": map[string]any{"role": "assistant", "content": "", "tool_calls": []any{call}}}},
			"usage": usage})
		return u, 200, nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range []map[string]any{
		{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call_mock_1", "function": map[string]any{"name": name, "arguments": ""}}}}}}},
		{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": args}}}}}}},
		{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}, "usage": usage},
	} {
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	return u, 200, nil
}
