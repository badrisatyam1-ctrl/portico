package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// MockIDP is a minimal OIDC provider for demos: pick a person, get signed in.
// Never use it in production.
type MockIDP struct {
	Issuer   string
	ClientID string
	key      *rsa.PrivateKey
	mu       sync.Mutex
	codes    map[string]mockPerson
	People   []mockPerson
}

type mockPerson struct {
	User, Name, Email string
}

// NewMockIDP creates a provider with a fresh signing key.
func NewMockIDP(issuer, clientID string) *MockIDP {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	return &MockIDP{Issuer: issuer, ClientID: clientID, key: k, codes: map[string]mockPerson{}, People: []mockPerson{
		{"alice", "Alice Admin", "alice@example.com"},
		{"bob", "Bob Builder", "bob@example.com"},
		{"carol", "Carol Design", "carol@example.com"},
		{"dave", "Dave Newhire", "dave@example.com"},
	}}
}

// KeySet verifies tokens signed by this provider without HTTP discovery.
func (p *MockIDP) KeySet() oidc.KeySet { return staticKeySet{&p.key.PublicKey} }

type staticKeySet struct{ pub *rsa.PublicKey }

func (s staticKeySet) VerifySignature(_ context.Context, jwt string) ([]byte, error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed jwt")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(s.pub, crypto.SHA256, h[:], sig); err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(parts[1])
}

func b64(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (p *MockIDP) sign(claims map[string]any) string {
	head := b64(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "mock"})
	body := b64(claims)
	h := sha256.Sum256([]byte(head + "." + body))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, h[:])
	return head + "." + body + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// Handler serves discovery, JWKS, an authorize page and the token endpoint.
// Mount it at the issuer path (e.g. /mock-idp/).
func (p *MockIDP) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": p.Issuer, "authorization_endpoint": p.Issuer + "/authorize",
			"token_endpoint": p.Issuer + "/token", "jwks_uri": p.Issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		pub := p.key.PublicKey
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "mock",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if who := q.Get("user"); who != "" {
			for _, person := range p.People {
				if person.User == who {
					code := randString()
					p.mu.Lock()
					p.codes[code] = person
					p.mu.Unlock()
					u, _ := url.Parse(q.Get("redirect_uri"))
					v := u.Query()
					v.Set("code", code)
					v.Set("state", q.Get("state"))
					u.RawQuery = v.Encode()
					http.Redirect(w, r, u.String(), http.StatusFound)
					return
				}
			}
		}
		var b strings.Builder
		b.WriteString(`<!doctype html><meta name=viewport content="width=device-width"><title>Mock sign-in</title><body style="font:16px system-ui;max-width:420px;margin:60px auto;padding:0 16px"><h2>Mock identity provider</h2><p style="color:#666">Demo only. Pick who you are.</p>`)
		for _, person := range p.People {
			v := r.URL.Query()
			v.Set("user", person.User)
			fmt.Fprintf(&b, `<p><a style="display:block;padding:12px;border:1px solid #ccc;border-radius:8px;text-decoration:none;color:#222" href="?%s"><b>%s</b> · %s</a></p>`,
				html.EscapeString(v.Encode()), html.EscapeString(person.Name), html.EscapeString(person.Email))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		person, ok := p.codes[r.Form.Get("code")]
		delete(p.codes, r.Form.Get("code"))
		p.mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		now := time.Now()
		idt := p.sign(map[string]any{"iss": p.Issuer, "sub": "mock-" + person.User, "aud": p.ClientID, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
			"email": person.Email, "name": person.Name, "preferred_username": person.User})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": randString(), "token_type": "Bearer", "expires_in": 3600, "id_token": idt})
	})
	return mux
}

func randString() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
