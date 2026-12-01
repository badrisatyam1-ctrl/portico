package gateway

import (
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"time"
)

func (g *Gateway) handleAuthInfo(w http.ResponseWriter, _ *http.Request) {
	info := map[string]any{"oidc": g.Auth != nil}
	if g.Auth != nil {
		info["mock"] = g.Auth.IsMock()
	}
	writeJSON(w, 200, info)
}

func (g *Gateway) handleLogin(w http.ResponseWriter, r *http.Request) {
	if g.Auth == nil {
		http.Error(w, "OIDC sign-in is not configured", http.StatusNotFound)
		return
	}
	g.Auth.Login(w, r)
}

func (g *Gateway) handleCallback(w http.ResponseWriter, r *http.Request) {
	if g.Auth == nil {
		http.Error(w, "OIDC sign-in is not configured", http.StatusNotFound)
		return
	}
	id, err := g.Auth.Callback(w, r)
	if err != nil {
		slog.Warn("sign-in failed", "err", err)
		http.Error(w, "sign-in failed: "+err.Error(), http.StatusUnauthorized)
		return
	}
	if !g.Access.EnsureUser(id.User, id.Name, id.Email, g.Auth.DefaultGroups()) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, "<p>%s signed in, but has no access to Portico. Ask an admin to add you.</p>", html.EscapeString(id.User))
		return
	}
	g.Auth.SetSession(w, id.User, 12*time.Hour)
	slog.Info("signed in", "user", id.User)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (g *Gateway) handleLogout(w http.ResponseWriter, _ *http.Request) {
	if g.Auth != nil {
		g.Auth.ClearSession(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *Gateway) handleListKeys(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"keys": g.Access.ListKeys(principalFrom(r.Context()).User)})
}

func (g *Gateway) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.Name == "" {
		body.Name = "key-" + time.Now().Format("0102-1504")
	}
	plain, k, err := g.Access.CreateKey(principalFrom(r.Context()).User, body.Name)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	k.Hash = ""
	writeJSON(w, 201, map[string]any{"key": plain, "meta": k, "note": "Copy the key now; Portico keeps only its hash."})
}

func (g *Gateway) handleRevokeKey(w http.ResponseWriter, r *http.Request) {
	if !g.Access.RevokeKey(principalFrom(r.Context()).User, r.PathValue("id")) {
		writeErr(w, fmt.Errorf("%w: no such key", errBadRequest))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
