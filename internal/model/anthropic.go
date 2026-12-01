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

// ProxyAnthropic passes an Anthropic Messages request through to an upstream
// that speaks the same protocol, and reads usage from the reply or stream.
func ProxyAnthropic(ctx context.Context, m *manifest.Manifest, upstreamModel string, body map[string]any, in http.Header, w http.ResponseWriter) (pricing.Usage, int, error) {
	body["model"] = upstreamModel
	b, _ := json.Marshal(body)
	url := strings.TrimRight(m.Upstream.URL, "/") + "/v1/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", m.Secret("api_key"))
	req.Header.Set("anthropic-version", firstNonEmpty(in.Get("anthropic-version"), "2023-06-01"))
	if beta := in.Get("anthropic-beta"); beta != "" {
		req.Header.Set("anthropic-beta", beta) // Claude Code relies on betas being passed through
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_, _ = w.Write(raw)
		return nil, resp.StatusCode, fmt.Errorf("upstream %d", resp.StatusCode)
	}
	if stream, _ := body["stream"].(bool); !stream {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		_, _ = w.Write(raw)
		var v struct {
			Usage anthropicUsage `json:"usage"`
		}
		_ = json.Unmarshal(raw, &v)
		return v.Usage.toUsage(), resp.StatusCode, nil
	}
	fl, _ := w.(http.Flusher)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var u anthropicUsage
	for sc.Scan() {
		line := sc.Bytes()
		_, _ = w.Write(append(line, '\n'))
		if len(line) == 0 && fl != nil {
			fl.Flush()
		}
		if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			var ev struct {
				Type    string          `json:"type"`
				Message struct{ Usage anthropicUsage } `json:"message"`
				Usage   anthropicUsage  `json:"usage"`
			}
			if json.Unmarshal(data, &ev) == nil {
				switch ev.Type {
				case "message_start":
					u = ev.Message.Usage
				case "message_delta":
					u.OutputTokens = ev.Usage.OutputTokens
				}
			}
		}
	}
	return u.toUsage(), resp.StatusCode, nil
}

type anthropicUsage struct {
	InputTokens         float64 `json:"input_tokens"`
	OutputTokens        float64 `json:"output_tokens"`
	CacheReadTokens     float64 `json:"cache_read_input_tokens"`
	CacheCreationTokens float64 `json:"cache_creation_input_tokens"`
}

func (a anthropicUsage) toUsage() pricing.Usage {
	return pricing.Usage{"input_tokens": a.InputTokens + a.CacheCreationTokens, "output_tokens": a.OutputTokens, "cache_read_tokens": a.CacheReadTokens}
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// --- Anthropic Messages <-> OpenAI Chat Completions translation ---

func textOf(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var b strings.Builder
		for _, part := range c {
			if p, ok := part.(map[string]any); ok && p["type"] == "text" {
				b.WriteString(fmt.Sprint(p["text"]))
			}
		}
		return b.String()
	}
	return ""
}

// AnthropicToOpenAI converts a Messages request body to a Chat Completions body.
func AnthropicToOpenAI(in map[string]any) map[string]any {
	var msgs []any
	if s := textOf(in["system"]); s != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": s})
	}
	list, _ := in["messages"].([]any)
	for _, raw := range list {
		m, _ := raw.(map[string]any)
		role, _ := m["role"].(string)
		blocks, isBlocks := m["content"].([]any)
		if !isBlocks {
			msgs = append(msgs, map[string]any{"role": role, "content": textOf(m["content"])})
			continue
		}
		var text strings.Builder
		var toolCalls []any
		for _, rb := range blocks {
			b, _ := rb.(map[string]any)
			switch b["type"] {
			case "text":
				text.WriteString(fmt.Sprint(b["text"]))
			case "tool_use":
				args, _ := json.Marshal(b["input"])
				toolCalls = append(toolCalls, map[string]any{"id": b["id"], "type": "function",
					"function": map[string]any{"name": b["name"], "arguments": string(args)}})
			case "tool_result":
				content := textOf(b["content"])
				if content == "" {
					if s, ok := b["content"].(string); ok {
						content = s
					}
				}
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": b["tool_use_id"], "content": content})
			}
		}
		if text.Len() > 0 || len(toolCalls) > 0 {
			out := map[string]any{"role": role, "content": text.String()}
			if len(toolCalls) > 0 {
				out["tool_calls"] = toolCalls
			}
			msgs = append(msgs, out)
		}
	}
	out := map[string]any{"messages": msgs}
	for _, k := range []string{"max_tokens", "temperature", "top_p", "stream"} {
		if v, ok := in[k]; ok {
			out[k] = v
		}
	}
	if stops, ok := in["stop_sequences"]; ok {
		out["stop"] = stops
	}
	if tools, ok := in["tools"].([]any); ok && len(tools) > 0 {
		var fns []any
		for _, rt := range tools {
			t, _ := rt.(map[string]any)
			if t["input_schema"] == nil {
				continue // server tools such as web_search are not translated
			}
			fns = append(fns, map[string]any{"type": "function", "function": map[string]any{
				"name": t["name"], "description": t["description"], "parameters": t["input_schema"]}})
		}
		if len(fns) > 0 {
			out["tools"] = fns
		}
	}
	if tc, ok := in["tool_choice"].(map[string]any); ok {
		switch tc["type"] {
		case "any":
			out["tool_choice"] = "required"
		case "tool":
			out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": tc["name"]}}
		case "none":
			out["tool_choice"] = "none"
		}
	}
	return out
}

func stopReason(finish string) string {
	switch finish {
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	default:
		return "end_turn"
	}
}

// OpenAIToAnthropic converts a Chat Completions response to a Messages response.
func OpenAIToAnthropic(raw []byte, model string) ([]byte, error) {
	var r struct {
		ID      string `json:"id"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	u := usageFrom(raw)
	var content []any
	finish := "stop"
	if len(r.Choices) > 0 {
		c := r.Choices[0]
		finish = c.FinishReason
		if c.Message.Content != "" {
			content = append(content, map[string]any{"type": "text", "text": c.Message.Content})
		}
		for _, tc := range c.Message.ToolCalls {
			var input any = map[string]any{}
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &input)
			content = append(content, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": input})
		}
	}
	if content == nil {
		content = []any{}
	}
	return json.Marshal(map[string]any{
		"id": "msg_" + strings.TrimPrefix(r.ID, "chatcmpl-"), "type": "message", "role": "assistant", "model": model,
		"content": content, "stop_reason": stopReason(finish), "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": u["input_tokens"], "output_tokens": u["output_tokens"], "cache_read_input_tokens": u["cache_read_tokens"]},
	})
}

// SSETranslator is a ResponseWriter that turns an OpenAI chat stream into an
// Anthropic Messages stream on the way out.
type SSETranslator struct {
	w        http.ResponseWriter
	model    string
	buf      bytes.Buffer
	started  bool
	textOpen bool
	index    int
	tools    map[int]int // openai tool index -> anthropic block index
	finish   string
	usage    pricing.Usage
	status   int
	errBody  bytes.Buffer
}

// NewSSETranslator wraps w.
func NewSSETranslator(w http.ResponseWriter, model string) *SSETranslator {
	return &SSETranslator{w: w, model: model, tools: map[int]int{}, status: 200}
}

// Header implements http.ResponseWriter.
func (t *SSETranslator) Header() http.Header { return t.w.Header() }

// WriteHeader records the status; errors are passed through as JSON at Finish.
func (t *SSETranslator) WriteHeader(code int) { t.status = code }

// Flush implements http.Flusher.
func (t *SSETranslator) Flush() {
	if f, ok := t.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (t *SSETranslator) event(name string, v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(t.w, "event: %s\ndata: %s\n\n", name, b)
}

func (t *SSETranslator) start() {
	if t.started {
		return
	}
	t.started = true
	t.w.Header().Set("Content-Type", "text/event-stream")
	t.w.Header().Set("Cache-Control", "no-cache")
	t.w.WriteHeader(200)
	t.event("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": fmt.Sprintf("msg_portico_%d", time.Now().UnixNano()), "type": "message", "role": "assistant", "model": t.model,
		"content": []any{}, "stop_reason": nil, "usage": map[string]any{"input_tokens": 0, "output_tokens": 0}}})
}

func (t *SSETranslator) closeText() {
	if t.textOpen {
		t.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": t.index})
		t.textOpen = false
		t.index++
	}
}

// Write receives OpenAI SSE bytes.
func (t *SSETranslator) Write(p []byte) (int, error) {
	if t.status >= 300 {
		return t.errBody.Write(p)
	}
	t.buf.Write(p)
	for {
		line, err := t.buf.ReadBytes('\n')
		if err != nil {
			t.buf.Write(line) // incomplete line: keep for next write
			return len(p), nil
		}
		t.line(bytes.TrimRight(line, "\r\n"))
	}
}

func (t *SSETranslator) line(line []byte) {
	data, ok := bytes.CutPrefix(line, []byte("data: "))
	if !ok || bytes.Equal(data, []byte("[DONE]")) {
		return
	}
	if u := usageFrom(data); u != nil {
		t.usage = u
	}
	var chunk struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Delta        struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &chunk) != nil || len(chunk.Choices) == 0 {
		return
	}
	t.start()
	c := chunk.Choices[0]
	if c.Delta.Content != "" {
		if !t.textOpen {
			t.event("content_block_start", map[string]any{"type": "content_block_start", "index": t.index, "content_block": map[string]any{"type": "text", "text": ""}})
			t.textOpen = true
		}
		t.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": t.index, "delta": map[string]any{"type": "text_delta", "text": c.Delta.Content}})
	}
	for _, tc := range c.Delta.ToolCalls {
		idx, seen := t.tools[tc.Index]
		if !seen {
			t.closeText()
			if len(t.tools) > 0 {
				t.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": t.index})
				t.index++
			}
			idx = t.index
			t.tools[tc.Index] = idx
			t.event("content_block_start", map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{
				"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": map[string]any{}}})
		}
		if tc.Function.Arguments != "" {
			t.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Function.Arguments}})
		}
	}
	if c.FinishReason != "" {
		t.finish = c.FinishReason
	}
}

// Finish closes the Anthropic stream and returns usage.
func (t *SSETranslator) Finish() pricing.Usage {
	if t.status >= 300 {
		t.w.Header().Set("Content-Type", "application/json")
		t.w.WriteHeader(t.status)
		_, _ = t.w.Write(t.errBody.Bytes())
		return nil
	}
	t.start()
	if t.textOpen || len(t.tools) > 0 {
		t.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": t.index})
	}
	out := 0.0
	if t.usage != nil {
		out = t.usage["output_tokens"]
	}
	t.event("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stopReason(t.finish), "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": out}})
	t.event("message_stop", map[string]any{"type": "message_stop"})
	t.Flush()
	return t.usage
}

// Recorder captures a non-stream response for translation.
type Recorder struct {
	H      http.Header
	Status int
	Body   bytes.Buffer
}

// NewRecorder returns an empty recorder.
func NewRecorder() *Recorder { return &Recorder{H: http.Header{}, Status: 200} }

// Header implements http.ResponseWriter.
func (r *Recorder) Header() http.Header { return r.H }

// Write implements http.ResponseWriter.
func (r *Recorder) Write(p []byte) (int, error) { return r.Body.Write(p) }

// WriteHeader implements http.ResponseWriter.
func (r *Recorder) WriteHeader(code int) { r.Status = code }
