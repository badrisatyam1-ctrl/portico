// Package auth handles portal sign-in with OIDC, signed session cookies, and a
// built-in mock identity provider for demos.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Config is the OIDC configuration.
type Config struct {
	Issuer        string   // "mock" for the built-in demo provider
	ClientID      string
	ClientSecret  string
	UserClaim     string   // claim used as the Portico user name; default preferred_username, then email
	DefaultGroups []string // groups for people seen for the first time
	PublicURL     string
	InternalURL   string // how the gateway reaches itself (mock provider token endpoint)
	SessionSecret string
}

// Identity is what sign-in yields.
type Identity struct {
	User  string
	Name  string
	Email string
}

// Manager runs the sign-in flow.
type Manager struct {
	cfg      Config
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	secret   []byte
	Mock     *MockIDP
}

const cookieName = "portico_session"

// New prepares the OIDC client. For Issuer "mock" it mounts nothing itself;
// the caller serves m.Mock under /mock-idp.
func New(ctx context.Context, cfg Config) (*Manager, error) {
	m := &Manager{cfg: cfg}
	if cfg.SessionSecret != "" {
		m.secret = []byte(cfg.SessionSecret)
	} else {
		m.secret = make([]byte, 32)
		_, _ = rand.Read(m.secret)
	}
	if cfg.UserClaim == "" {
		cfg.UserClaim = "preferred_username"
		m.cfg.UserClaim = cfg.UserClaim
	}
	redirect := strings.TrimRight(cfg.PublicURL, "/") + "/auth/callback"
	if cfg.Issuer == "mock" {
		issuer := strings.TrimRight(cfg.PublicURL, "/") + "/mock-idp"
		m.Mock = NewMockIDP(issuer, "portico")
		m.cfg.ClientID = "portico"
		m.oauth = oauth2.Config{ClientID: "portico", ClientSecret: "mock", RedirectURL: redirect, Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
			Endpoint: oauth2.Endpoint{AuthURL: issuer + "/authorize", TokenURL: strings.TrimRight(cfg.InternalURL, "/") + "/mock-idp/token"}}
		m.verifier = oidc.NewVerifier(issuer, m.Mock.KeySet(), &oidc.Config{ClientID: "portico"})
		return m, nil
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery for %s: %w", cfg.Issuer, err)
	}
	m.oauth = oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: redirect,
		Scopes: []string{oidc.ScopeOpenID, "profile", "email"}, Endpoint: provider.Endpoint()}
	m.verifier = provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	return m, nil
}

// DefaultGroups returns groups for newly seen people.
func (m *Manager) DefaultGroups() []string { return m.cfg.DefaultGroups }

// IsMock reports whether the built-in provider is in use.
func (m *Manager) IsMock() bool { return m.Mock != nil }

func (m *Manager) sign(v string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(v))
	return hex.EncodeToString(mac.Sum(nil))
}

// Login redirects to the identity provider.
func (m *Manager) Login(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: "portico_state", Value: state, Path: "/auth", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, m.oauth.AuthCodeURL(state), http.StatusFound)
}

// Callback finishes sign-in and returns the identity.
func (m *Manager) Callback(w http.ResponseWriter, r *http.Request) (*Identity, error) {
	c, err := r.Cookie("portico_state")
	if err != nil || c.Value == "" || c.Value != r.URL.Query().Get("state") {
		return nil, errors.New("sign-in state mismatch; start again")
	}
	tok, err := m.oauth.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		return nil, fmt.Errorf("code exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("no id_token in token response")
	}
	idt, err := m.verifier.Verify(r.Context(), raw)
	if err != nil {
		return nil, fmt.Errorf("id_token: %w", err)
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	str := func(k string) string { s, _ := claims[k].(string); return s }
	user := str(m.cfg.UserClaim)
	if user == "" {
		user = strings.SplitN(str("email"), "@", 2)[0]
	}
	if user == "" {
		user = idt.Subject
	}
	return &Identity{User: user, Name: str("name"), Email: str("email")}, nil
}

// SetSession issues the session cookie for a user.
func (m *Manager) SetSession(w http.ResponseWriter, user string, ttl time.Duration) {
	exp := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	v := user + "|" + exp
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: base64.RawURLEncoding.EncodeToString([]byte(v)) + "." + m.sign(v),
		Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
}

// ClearSession removes the cookie.
func (m *Manager) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
}

// SessionUser returns the signed-in user, if any.
func (m *Manager) SessionUser(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || !hmac.Equal([]byte(sig), []byte(m.sign(string(raw)))) {
		return ""
	}
	user, exp, _ := strings.Cut(string(raw), "|")
	if t, err := strconv.ParseInt(exp, 10, 64); err != nil || time.Now().Unix() > t {
		return ""
	}
	return user
}
