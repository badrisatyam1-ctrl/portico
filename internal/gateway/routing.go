package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/caoergou/portico/internal/access"
	"github.com/caoergou/portico/internal/category"
	"github.com/caoergou/portico/internal/manifest"
	"github.com/caoergou/portico/internal/model"
)

// ProviderPrefs is the request's "provider" object, following OpenRouter's
// shape (also close to Vercel AI Gateway's providerOptions.gateway).
type ProviderPrefs struct {
	Order          []string `json:"order"`
	Only           []string `json:"only"`
	Ignore         []string `json:"ignore"`
	AllowFallbacks *bool    `json:"allow_fallbacks"`
}

type candidate struct {
	m        *manifest.Manifest
	id       string // provider/model, the capability Portico meters
	upstream string // model name sent upstream
}

func providerPrefs(body map[string]any) ProviderPrefs {
	var pp ProviderPrefs
	if v, ok := body["provider"]; ok {
		remarshal(v, &pp)
		delete(body, "provider") // Portico's field, never sent upstream
	}
	return pp
}

func in(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// candidates resolves a model to the providers that may serve it, in order.
// A provider/model ID names one provider. A bare name ("deepseek-chat") is
// served by every provider that lists it, ordered by prefs.order, then by
// plugin priority. Providers the caller is not entitled to are skipped.
func (g *Gateway) candidates(p *access.Principal, asked string, pp ProviderPrefs) ([]candidate, error) {
	id := g.resolveAlias(asked)
	if strings.Contains(id, "/") {
		m, up, err := g.findModel(id)
		if err != nil {
			return nil, err
		}
		return []candidate{{m, id, up}}, nil
	}
	var out []candidate
	unconfigured := false
	for _, m := range g.Plugins() {
		if m.Kind != manifest.KindModel {
			continue
		}
		prov := m.Provider()
		if (len(pp.Only) > 0 && !in(pp.Only, prov)) || in(pp.Ignore, prov) {
			continue
		}
		for _, mid := range g.modelIDs(m) {
			_, name, _ := model.Split(mid)
			if name != id || !g.Access.Entitled(p, "model:"+mid) {
				continue
			}
			if len(m.MissingSecrets()) > 0 {
				unconfigured = true
				continue
			}
			out = append(out, candidate{m, mid, name})
		}
	}
	rank := func(c candidate) int {
		for i, o := range pp.Order {
			if o == c.m.Provider() {
				return i
			}
		}
		return len(pp.Order)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		return out[i].m.Priority > out[j].m.Priority
	})
	if len(out) == 0 {
		if unconfigured {
			return nil, fmt.Errorf("%w: no configured provider serves %q", category.ErrNoVendor, id)
		}
		return nil, fmt.Errorf("%w: unknown model %q, or none of its providers is granted to you", errBadRequest, id)
	}
	if pp.AllowFallbacks != nil && !*pp.AllowFallbacks {
		out = out[:1]
	}
	return out, nil
}

// attemptWriter holds back an upstream failure (429 or 5xx, or nothing written
// at all) so the next provider can be tried. Anything else is passed through
// as soon as the status is known, so streams are not buffered.
type attemptWriter struct {
	w         http.ResponseWriter
	hdr       http.Header
	status    int
	buf       bytes.Buffer
	committed bool
}

func newAttempt(w http.ResponseWriter) *attemptWriter {
	return &attemptWriter{w: w, hdr: http.Header{}}
}

func retryable(status int) bool { return status == 429 || status >= 500 }

func (a *attemptWriter) Header() http.Header { return a.hdr }

func (a *attemptWriter) WriteHeader(code int) {
	if a.status != 0 {
		return
	}
	a.status = code
	if !retryable(code) {
		a.commit()
	}
}

func (a *attemptWriter) commit() {
	for k, v := range a.hdr {
		a.w.Header()[k] = v
	}
	a.w.WriteHeader(a.status)
	a.committed = true
}

func (a *attemptWriter) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.WriteHeader(http.StatusOK)
	}
	if a.committed {
		return a.w.Write(b)
	}
	return a.buf.Write(b)
}

func (a *attemptWriter) Flush() {
	if f, ok := a.w.(http.Flusher); ok && a.committed {
		f.Flush()
	}
}

// release sends a held-back failure to the client as is.
func (a *attemptWriter) release() {
	if a.committed || a.status == 0 {
		return
	}
	a.commit()
	_, _ = a.w.Write(a.buf.Bytes())
}
