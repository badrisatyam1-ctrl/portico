package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caoergou/portico/internal/auth"
	"github.com/caoergou/portico/internal/catalog"
	"github.com/caoergou/portico/internal/config"
	"github.com/caoergou/portico/internal/meter"
)

func TestOIDCSignInProvisionsAndSelfServiceKeys(t *testing.T) {
	cfg := &config.Config{
		Users:  map[string]config.User{"alice": {Groups: []string{"eng"}}},
		Groups: map[string]config.Group{"eng": {Allow: []string{"model:*"}}},
	}
	ledger, _ := meter.Open("")
	g := New(cfg, nil, ledger, catalog.New())
	g.Access.UseStore(filepath.Join(t.TempDir(), "state.json"))

	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	defer srv.Close()
	mgr, err := auth.New(context.Background(), auth.Config{Issuer: "mock", PublicURL: srv.URL, InternalURL: srv.URL, DefaultGroups: []string{"eng"}})
	if err != nil {
		t.Fatal(err)
	}
	g.Auth = mgr
	cfg.PublicURL = srv.URL
	srv.Config.Handler = g.Handler()

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	get := func(u string) (int, string) {
		resp, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	// Login lands on the mock provider's picker page.
	code, page := get(srv.URL + "/auth/login")
	if code != 200 || !strings.Contains(page, "Dave Newhire") {
		t.Fatalf("picker: %d %s", code, page)
	}
	// Follow dave's link: authorize -> callback -> portal.
	i := strings.Index(page, `href="?`)
	href := page[i+7 : i+7+strings.Index(page[i+7:], `"`)]
	href = strings.ReplaceAll(href, "&amp;", "&")
	if !strings.Contains(href, "user=dave") {
		// pick dave explicitly
		href = strings.Replace(href, "user=alice", "user=dave", 1)
	}
	code, page = get(srv.URL + "/mock-idp/authorize?" + href)
	if code != 200 || !strings.Contains(page, "<title>Portico") {
		t.Fatalf("after callback: %d %.200s", code, page)
	}
	code, me := get(srv.URL + "/portal/api/me")
	if code != 200 || !strings.Contains(me, `"user": "dave"`) || !strings.Contains(me, `"eng"`) {
		t.Fatalf("me: %d %.300s", code, me)
	}
	// Create a key in the session, use it without the cookie, then revoke it.
	req, _ := http.NewRequest("POST", srv.URL+"/portal/api/keys", strings.NewReader(`{"name":"laptop"}`))
	resp, err := c.Do(req)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create key: %v %v", err, resp.StatusCode)
	}
	var created struct {
		Key  string `json:"key"`
		Meta struct {
			ID string `json:"id"`
		} `json:"meta"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	try := func() int {
		r, _ := http.NewRequest("GET", srv.URL+"/v1/models", nil)
		r.Header.Set("Authorization", "Bearer "+created.Key)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := try(); got != 200 {
		t.Fatalf("new key: %d", got)
	}
	req, _ = http.NewRequest("DELETE", srv.URL+"/portal/api/keys/"+created.Meta.ID, nil)
	if resp, _ := c.Do(req); resp.StatusCode != 204 {
		t.Fatalf("revoke: %d", resp.StatusCode)
	}
	if got := try(); got != 401 {
		t.Fatalf("revoked key still works: %d", got)
	}
}

func TestOIDCUnknownUserWithoutDefaultGroupsIsRefused(t *testing.T) {
	cfg := &config.Config{Users: map[string]config.User{}, Groups: map[string]config.Group{}}
	ledger, _ := meter.Open("")
	g := New(cfg, nil, ledger, catalog.New())
	g.Access.UseStore("")
	if g.Access.EnsureUser("mallory", "", "", nil) {
		t.Fatal("unknown user without default groups must be refused")
	}
}
