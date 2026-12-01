// Package config loads the gateway configuration file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the whole gateway configuration.
type Config struct {
	Listen     string                       `yaml:"listen"`
	PublicURL  string                       `yaml:"public_url"`
	PluginDirs []string                     `yaml:"plugin_dirs"`
	Ledger     string                       `yaml:"ledger"`
	State      string                       `yaml:"state"` // self-service keys and provisioned users (JSON); default next to the ledger
	CatalogURL string                       `yaml:"catalog_url"` // models.dev api.json; "off" to disable
	Users      map[string]User              `yaml:"users"`
	Keys       []Key                        `yaml:"keys"`
	Groups     map[string]Group             `yaml:"groups"`
	Vault      map[string]map[string]string `yaml:"vault"` // plugin -> user -> token (demo vault)
	OIDC       *OIDC                        `yaml:"oidc"`
	// ModelAliases maps model names without a provider (what Claude Code or an
	// OpenAI SDK sends, e.g. "claude-sonnet-4-5") to provider/model IDs. Keys may use *.
	ModelAliases map[string]string `yaml:"model_aliases"`
}

// User is a person known to Portico.
type User struct {
	Name   string   `yaml:"name"`
	Email  string   `yaml:"email"`
	Groups []string `yaml:"groups"`
}

// Key is a gateway key that belongs to a user.
type Key struct {
	Key  string `yaml:"key"`
	User string `yaml:"user"`
	Name string `yaml:"name"`
}

// Group grants capabilities, tool groups and daily quotas.
type Group struct {
	Admin bool                          `yaml:"admin"`
	Allow []string                      `yaml:"allow"` // capability patterns, e.g. "model:*", "tool:web-search", "mcp:mcp-feishu-docs"
	Tools map[string][]string           `yaml:"tools"` // mcp plugin -> tool groups (read, write)
	Quota map[string]map[string]float64 `yaml:"quota"` // capability pattern -> dim -> per-day limit
	// Budget caps what one person in the group may spend per calendar month
	// (UTC), per currency, e.g. {USD: 20, CNY: 100}. Exceeding it returns 402.
	Budget map[string]float64 `yaml:"budget"`
}

// OIDC enables sign-in to the portal with an identity provider. Optional in the demo.
type OIDC struct {
	Issuer       string `yaml:"issuer"`
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	UserClaim     string   `yaml:"user_claim"`
	DefaultGroups []string `yaml:"default_groups"` // groups for people signing in for the first time
	SessionSecret string   `yaml:"session_secret"`
}

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// expand replaces ${VAR} and ${VAR:-default}.
func expand(s string) string {
	return envRe.ReplaceAllStringFunc(s, func(m string) string {
		p := envRe.FindStringSubmatch(m)
		if v, ok := os.LookupEnv(p[1]); ok && v != "" {
			return v
		}
		return p[3]
	})
}

// Load reads a YAML file with ${ENV} expansion.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal([]byte(expand(string(b))), &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.defaults()
	return &c, c.validate()
}

func (c *Config) defaults() {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if len(c.PluginDirs) == 0 {
		c.PluginDirs = []string{"plugins"}
	}
	if c.CatalogURL == "" {
		c.CatalogURL = "https://models.dev/api.json"
	}
	if c.PublicURL == "" {
		c.PublicURL = "http://localhost" + c.Listen
		if strings.HasPrefix(c.Listen, ":") {
			c.PublicURL = "http://localhost" + c.Listen
		}
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if c.State == "" && c.Ledger != "" {
		c.State = filepath.Join(filepath.Dir(c.Ledger), "state.json")
	}
}

func (c *Config) validate() error {
	seen := map[string]bool{}
	for _, k := range c.Keys {
		if k.Key == "" {
			continue
		}
		if seen[k.Key] {
			return fmt.Errorf("duplicate gateway key for user %s", k.User)
		}
		seen[k.Key] = true
		if _, ok := c.Users[k.User]; !ok {
			return fmt.Errorf("key %q belongs to unknown user %q", k.Name, k.User)
		}
	}
	for name, u := range c.Users {
		for _, g := range u.Groups {
			if _, ok := c.Groups[g]; !ok {
				return fmt.Errorf("user %s is in unknown group %s", name, g)
			}
		}
	}
	return nil
}
