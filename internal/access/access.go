// Package access answers who is calling, what they may use, and how much is left.
package access

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caoergou/portico/internal/config"
)

// Principal is the authenticated caller.
type Principal struct {
	User    string   `json:"user"`
	Name    string   `json:"name"`
	Email   string   `json:"email,omitempty"`
	Groups  []string `json:"groups"`
	KeyName string   `json:"key_name,omitempty"`
	Admin   bool     `json:"admin"`
}

// Errors returned by checks; the HTTP layer maps them to status codes.
var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrNotEntitled     = errors.New("not entitled")
	ErrQuota           = errors.New("quota exhausted")
	ErrBudget          = errors.New("budget exhausted")
)

// Service holds identity, entitlements and quota state.
type Service struct {
	mu     sync.RWMutex
	cfg    *config.Config
	keys   map[string]config.Key
	usage  map[string]float64 // day|user|pattern|dim -> used
	now    func() time.Time
	globRe sync.Map
	store  *store
}

// New builds the service from configuration.
func New(cfg *config.Config) *Service {
	s := &Service{cfg: cfg, usage: map[string]float64{}, now: time.Now}
	s.keys = map[string]config.Key{}
	for _, k := range cfg.Keys {
		if k.Key != "" {
			s.keys[k.Key] = k
		}
	}
	return s
}

// BearerKey extracts a key from Authorization, x-api-key or ?key=.
func BearerKey(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	if k := r.Header.Get("x-api-key"); k != "" {
		return k
	}
	return ""
}

// Authenticate resolves a gateway key to a principal.
func (s *Service) Authenticate(key string) (*Principal, error) {
	if key == "" {
		return nil, ErrUnauthenticated
	}
	s.mu.RLock()
	for k, v := range s.keys {
		if subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
			s.mu.RUnlock()
			return s.principal(v.User, v.Name), nil
		}
	}
	s.mu.RUnlock()
	if sk, ok := s.lookupStored(key); ok {
		if _, known := s.user(sk.User); known {
			return s.principal(sk.User, sk.Name), nil
		}
	}
	return nil, ErrUnauthenticated
}

// PrincipalFor builds a principal for a known user (used after OIDC sign-in).
func (s *Service) PrincipalFor(user string) (*Principal, error) {
	if _, ok := s.user(user); !ok {
		return nil, ErrUnauthenticated
	}
	return s.principal(user, "portal"), nil
}

func (s *Service) principal(user, keyName string) *Principal {
	u, _ := s.user(user)
	p := &Principal{User: user, Name: u.Name, Email: u.Email, Groups: u.Groups, KeyName: keyName}
	if p.Name == "" {
		p.Name = user
	}
	for _, g := range u.Groups {
		if s.cfg.Groups[g].Admin {
			p.Admin = true
		}
	}
	return p
}

func (s *Service) glob(pattern string) *regexp.Regexp {
	if re, ok := s.globRe.Load(pattern); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$")
	s.globRe.Store(pattern, re)
	return re
}

// Entitled reports whether any of the principal's groups allows the capability.
// Capability IDs look like "model:deepseek/deepseek-chat", "tool:web-search", "mcp:mcp-feishu-docs".
func (s *Service) Entitled(p *Principal, capability string) bool {
	for _, g := range p.Groups {
		for _, pat := range s.cfg.Groups[g].Allow {
			if s.glob(pat).MatchString(capability) {
				return true
			}
		}
	}
	return false
}

// ToolGroups returns the MCP tool groups (read, write) a principal holds for a plugin.
func (s *Service) ToolGroups(p *Principal, plugin string) map[string]bool {
	out := map[string]bool{}
	for _, g := range p.Groups {
		for _, tg := range s.cfg.Groups[g].Tools[plugin] {
			out[tg] = true
		}
	}
	return out
}

// Limit is one quota applying to a capability.
type Limit struct {
	Pattern string  `json:"pattern"`
	Dim     string  `json:"dim"`
	PerDay  float64 `json:"per_day"`
	Used    float64 `json:"used"`
}

// Limits lists quotas that apply to a capability for a principal. When several
// groups limit the same dimension, the most generous limit wins.
func (s *Service) Limits(p *Principal, capability string) []Limit {
	best := map[string]Limit{}
	for _, g := range p.Groups {
		for pat, dims := range s.cfg.Groups[g].Quota {
			if !s.glob(pat).MatchString(capability) {
				continue
			}
			for dim, lim := range dims {
				if cur, ok := best[dim]; !ok || lim > cur.PerDay {
					best[dim] = Limit{Pattern: pat, Dim: dim, PerDay: lim}
				}
			}
		}
	}
	day := s.now().UTC().Format("2006-01-02")
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Limit, 0, len(best))
	for _, l := range best {
		l.Used = s.usage[day+"|"+p.User+"|"+l.Pattern+"|"+l.Dim]
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dim < out[j].Dim })
	return out
}

// Budgets returns the monthly spend caps per currency. When several groups set
// one for the same currency, the most generous wins.
func (s *Service) Budgets(p *Principal) map[string]float64 {
	out := map[string]float64{}
	for _, g := range p.Groups {
		for cur, lim := range s.cfg.Groups[g].Budget {
			if lim > out[cur] {
				out[cur] = lim
			}
		}
	}
	return out
}

// Check fails when any applicable quota is already used up.
func (s *Service) Check(p *Principal, capability string) error {
	for _, l := range s.Limits(p, capability) {
		if l.Used >= l.PerDay {
			return fmt.Errorf("%w: %s %.0f/%.0f per day", ErrQuota, l.Dim, l.Used, l.PerDay)
		}
	}
	return nil
}

// Consume records actual usage against every applicable quota.
func (s *Service) Consume(p *Principal, capability string, dims map[string]float64) {
	limits := s.Limits(p, capability)
	day := s.now().UTC().Format("2006-01-02")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range limits {
		if q, ok := dims[l.Dim]; ok {
			s.usage[day+"|"+p.User+"|"+l.Pattern+"|"+l.Dim] += q
		}
	}
}

// VaultToken returns a user's stored token for a plugin (demo vault).
func (s *Service) VaultToken(plugin, user string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Vault[plugin][user]
}

// SetVaultToken stores a user's token for a plugin in memory.
func (s *Service) SetVaultToken(plugin, user, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Vault == nil {
		s.cfg.Vault = map[string]map[string]string{}
	}
	if s.cfg.Vault[plugin] == nil {
		s.cfg.Vault[plugin] = map[string]string{}
	}
	if token == "" {
		delete(s.cfg.Vault[plugin], user)
		return
	}
	s.cfg.Vault[plugin][user] = token
}
