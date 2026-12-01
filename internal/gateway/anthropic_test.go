package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func (e *env) anthropic(key string, body map[string]any) (int, string) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1/messages", bytes.NewReader(b))
	req.Header.Set("x-api-key", key) // Claude Code with ANTHROPIC_API_KEY
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	e.g.Bus.Wait()
	return resp.StatusCode, string(raw)
}

func TestMessagesAliasAndTranslation(t *testing.T) {
	e := setup(t)
	e.g.Cfg.ModelAliases = map[string]string{"claude-*": "mock/echo"}
	code, raw := e.anthropic("kb", map[string]any{"model": "claude-sonnet-4-5", "max_tokens": 100,
		"system": "be brief", "messages": []any{map[string]any{"role": "user", "content": "hi from claude code"}}})
	if code != 200 || !strings.Contains(raw, `"type":"message"`) || !strings.Contains(raw, "You said: hi from claude code") || !strings.Contains(raw, `"stop_reason":"end_turn"`) {
		t.Fatalf("%d %s", code, raw)
	}
	if row := e.g.Ledger.Recent("bob", 1)[0]; row.Capability != "model:mock/echo" || row.Dims[0].Quantity == 0 {
		t.Fatalf("ledger %+v", row)
	}
}

func TestMessagesStreamAndToolUse(t *testing.T) {
	e := setup(t)
	e.g.Cfg.ModelAliases = map[string]string{"claude-*": "mock/echo"}
	code, raw := e.anthropic("kb", map[string]any{"model": "claude-haiku", "max_tokens": 50, "stream": true,
		"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "stream please"}}}}})
	for _, want := range []string{"event: message_start", "event: content_block_delta", "text_delta", "event: message_delta", "event: message_stop"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %s (%d):\n%s", want, code, raw)
		}
	}
	tools := []any{map[string]any{"name": "lookup", "description": "look up", "input_schema": map[string]any{"type": "object"}}}
	_, raw = e.anthropic("kb", map[string]any{"model": "claude-x", "max_tokens": 50, "tools": tools,
		"messages": []any{map[string]any{"role": "user", "content": "please #tool"}}})
	if !strings.Contains(raw, `"type":"tool_use"`) || !strings.Contains(raw, `"name":"lookup"`) || !strings.Contains(raw, `"stop_reason":"tool_use"`) {
		t.Fatalf("tool_use: %s", raw)
	}
	_, raw = e.anthropic("kb", map[string]any{"model": "claude-x", "max_tokens": 50, "stream": true, "tools": tools,
		"messages": []any{map[string]any{"role": "user", "content": "please #tool"}}})
	if !strings.Contains(raw, "input_json_delta") || !strings.Contains(raw, `"stop_reason":"tool_use"`) {
		t.Fatalf("stream tool_use: %s", raw)
	}
	// tool_result round trip is accepted
	code, raw = e.anthropic("kb", map[string]any{"model": "claude-x", "max_tokens": 50, "messages": []any{
		map[string]any{"role": "user", "content": "q"},
		map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "t1", "name": "lookup", "input": map[string]any{"a": 1}}}},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "42"}}},
	}})
	if code != 200 {
		t.Fatalf("tool_result: %d %s", code, raw)
	}
}

func TestMessagesErrorsUseAnthropicEnvelope(t *testing.T) {
	e := setup(t)
	code, raw := e.anthropic("nope", map[string]any{"model": "claude-x"})
	if code != 401 || !strings.Contains(raw, `"type": "error"`) || !strings.Contains(raw, "authentication_error") {
		t.Fatalf("%d %s", code, raw)
	}
	code, raw = e.anthropic("kc", map[string]any{"model": "mock/echo", "messages": []any{}})
	if code != 403 || !strings.Contains(raw, `"permission_error"`) {
		t.Fatalf("%d %s", code, raw)
	}
}
