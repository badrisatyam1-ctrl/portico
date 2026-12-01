package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Upstream is a client for one remote MCP server, keyed by the credential used,
// so each employee gets their own session.
type Upstream struct {
	URL    string
	client *http.Client
	mu     sync.Mutex
	sess   map[string]string // credential key -> Mcp-Session-Id
	seq    atomic.Int64
}

// NewUpstream returns a client for url.
func NewUpstream(url string) *Upstream {
	return &Upstream{URL: url, client: &http.Client{Timeout: 60 * time.Second}, sess: map[string]string{}}
}

func (u *Upstream) post(ctx context.Context, headers map[string]string, session string, req Request) (*Response, string, error) {
	b, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u.URL, bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json, text/event-stream")
	hr.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	if session != "" {
		hr.Header.Set("Mcp-Session-Id", session)
	}
	for k, v := range headers {
		hr.Header.Set(k, v)
	}
	resp, err := u.client.Do(hr)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	newSess := resp.Header.Get("Mcp-Session-Id")
	if len(req.ID) == 0 { // notification
		return nil, newSess, nil
	}
	if resp.StatusCode == http.StatusNotFound && session != "" {
		return nil, "", errSessionGone
	}
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, "", fmt.Errorf("upstream MCP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out Response
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 8<<20)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data:")
			if !ok {
				continue
			}
			if json.Unmarshal([]byte(strings.TrimSpace(data)), &out) == nil && bytes.Equal(out.ID, req.ID) {
				return &out, newSess, nil
			}
		}
		return nil, "", fmt.Errorf("upstream MCP stream ended without a reply")
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, "", err
	}
	return &out, newSess, nil
}

var errSessionGone = fmt.Errorf("session gone")

func (u *Upstream) id() json.RawMessage { return json.RawMessage(fmt.Sprint(u.seq.Add(1))) }

func (u *Upstream) session(ctx context.Context, credKey string, headers map[string]string) (string, error) {
	u.mu.Lock()
	s, ok := u.sess[credKey]
	u.mu.Unlock()
	if ok {
		return s, nil
	}
	params, _ := json.Marshal(map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "portico", "version": "0"},
	})
	resp, sess, err := u.post(ctx, headers, "", Request{JSONRPC: "2.0", ID: u.id(), Method: "initialize", Params: params})
	if err != nil {
		return "", err
	}
	if resp.Error != nil {
		return "", fmt.Errorf("upstream initialize: %s", resp.Error.Message)
	}
	_, _, _ = u.post(ctx, headers, sess, Request{JSONRPC: "2.0", Method: "notifications/initialized"})
	u.mu.Lock()
	u.sess[credKey] = sess
	u.mu.Unlock()
	return sess, nil
}

// Call sends one request, opening (or reopening) a session first.
func (u *Upstream) Call(ctx context.Context, credKey string, headers map[string]string, method string, params any) (json.RawMessage, error) {
	for attempt := 0; attempt < 2; attempt++ {
		sess, err := u.session(ctx, credKey, headers)
		if err != nil {
			return nil, err
		}
		p, _ := json.Marshal(params)
		resp, _, err := u.post(ctx, headers, sess, Request{JSONRPC: "2.0", ID: u.id(), Method: method, Params: p})
		if err == errSessionGone {
			u.mu.Lock()
			delete(u.sess, credKey)
			u.mu.Unlock()
			continue
		}
		if err != nil {
			return nil, err
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("upstream %s: %s", method, resp.Error.Message)
		}
		b, _ := json.Marshal(resp.Result)
		return b, nil
	}
	return nil, fmt.Errorf("upstream session kept expiring")
}

// ListTools returns the upstream's tools.
func (u *Upstream) ListTools(ctx context.Context, credKey string, headers map[string]string) ([]Tool, error) {
	raw, err := u.Call(ctx, credKey, headers, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []Tool `json:"tools"`
	}
	return out.Tools, json.Unmarshal(raw, &out)
}

// CallTool runs one upstream tool.
func (u *Upstream) CallTool(ctx context.Context, credKey string, headers map[string]string, name string, args map[string]any) (Result, error) {
	raw, err := u.Call(ctx, credKey, headers, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return Result{}, err
	}
	var res Result
	return res, json.Unmarshal(raw, &res)
}
