// Package manifest loads plugin manifests: one YAML file per plugin.
package manifest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kinds of capability a plugin can provide.
const (
	KindModel   = "model"
	KindTool    = "tool"
	KindMCP     = "mcp"
	KindSkill   = "skill"
	KindSandbox = "sandbox"
)

// Manifest describes one plugin. Unknown fields are kept out of the struct on
// purpose: the format is a draft, and the loader only reads what it uses.
type Manifest struct {
	ID         string              `yaml:"id" json:"id"`
	Kind       string              `yaml:"kind" json:"kind"`
	Name       string              `yaml:"name" json:"name"`
	Category   string              `yaml:"category" json:"category,omitempty"`
	Adapter    string              `yaml:"adapter" json:"adapter,omitempty"`
	Priority   int                 `yaml:"priority" json:"priority,omitempty"`
	Catalog    *Catalog            `yaml:"catalog" json:"catalog,omitempty"`
	Models     []string            `yaml:"models" json:"models,omitempty"`
	Upstream   Upstream            `yaml:"upstream" json:"upstream"`
	Provides   map[string]string   `yaml:"provides" json:"provides,omitempty"`
	Supply     map[string]any      `yaml:"supply" json:"-"`
	Meter      []MeterDim          `yaml:"meter" json:"meter,omitempty"`
	Credential string              `yaml:"credential" json:"credential,omitempty"`
	OAuth      *OAuth              `yaml:"oauth" json:"oauth,omitempty"`
	Tools      map[string][]string `yaml:"tools" json:"tools,omitempty"`
	Post       map[string]string   `yaml:"post" json:"post,omitempty"`
	Path       string              `yaml:"path" json:"path,omitempty"` // skill folder, relative to the manifest
	File       string              `yaml:"-" json:"file"`
}

// Catalog points a model plugin at a model catalog such as models.dev.
type Catalog struct {
	Source   string `yaml:"source" json:"source"`
	Provider string `yaml:"provider" json:"provider"`
	Models   any    `yaml:"models" json:"models,omitempty"` // "*" or a list
}

// Upstream is where the plugin sends requests.
type Upstream struct {
	URL                string            `yaml:"url" json:"url"`
	Model              string            `yaml:"model" json:"model,omitempty"`
	Protocol           string            `yaml:"protocol" json:"protocol,omitempty"`
	Map                map[string]string `yaml:"map" json:"map,omitempty"`
	Fixed              map[string]any    `yaml:"fixed" json:"fixed,omitempty"`
	Headers            map[string]string `yaml:"headers" json:"headers,omitempty"`
	AllowedToolsHeader string            `yaml:"allowed_tools_header" json:"allowed_tools_header,omitempty"`
}

// OAuth describes a per-user credential and where to inject it.
type OAuth struct {
	Provider string            `yaml:"provider" json:"provider"`
	Inject   map[string]string `yaml:"inject" json:"inject"` // {header: X-Name}
}

// MeterDim is one metering dimension.
type MeterDim struct {
	Dim      string `yaml:"dim" json:"dim"`
	Quantity any    `yaml:"quantity" json:"quantity"`
	Price    Price  `yaml:"price" json:"price"`
}

// Price is flat, tiered, per-million-tokens, or taken from the catalog.
type Price struct {
	Currency      string  `yaml:"currency" json:"currency,omitempty"`
	PerUnit       float64 `yaml:"per_unit" json:"per_unit,omitempty"`
	From          string  `yaml:"from" json:"from,omitempty"`
	InputPerMTok  float64 `yaml:"input_per_mtok" json:"input_per_mtok,omitempty"`
	OutputPerMTok float64 `yaml:"output_per_mtok" json:"output_per_mtok,omitempty"`
	Tiers         []Tier  `yaml:"tiers" json:"tiers,omitempty"`
}

// Tier is a price that applies up to MaxPixels per unit.
type Tier struct {
	MaxPixels float64 `yaml:"max_pixels" json:"max_pixels"`
	PerUnit   float64 `yaml:"per_unit" json:"per_unit"`
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Validate checks the fields the loader relies on.
func (m *Manifest) Validate() error {
	if !idRe.MatchString(m.ID) {
		return fmt.Errorf("id %q: want lowercase letters, digits and dashes", m.ID)
	}
	switch m.Kind {
	case KindModel, KindTool, KindMCP, KindSkill, KindSandbox:
	default:
		return fmt.Errorf("%s: unknown kind %q", m.ID, m.Kind)
	}
	if m.Kind == KindTool && m.Category == "" {
		return fmt.Errorf("%s: a tool plugin needs a category", m.ID)
	}
	if m.Kind == KindSkill && m.Path == "" {
		return fmt.Errorf("%s: a skill plugin needs a path to its folder", m.ID)
	}
	return nil
}

// CategoryName strips the version: "web-search@1" -> "web-search".
func (m *Manifest) CategoryName() string {
	name, _, _ := strings.Cut(m.Category, "@")
	return name
}

// Provider is the model ID prefix for a model plugin.
func (m *Manifest) Provider() string {
	if m.Catalog != nil && m.Catalog.Provider != "" {
		return m.Catalog.Provider
	}
	return strings.TrimPrefix(m.ID, "model-")
}

// SecretFields lists supply fields marked {secret: true}, including nested ones
// such as oauth_app.app_secret (returned as "oauth_app_app_secret").
func (m *Manifest) SecretFields() []string {
	var out []string
	var walk func(prefix string, v map[string]any)
	walk = func(prefix string, v map[string]any) {
		for k, x := range v {
			sub, ok := x.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := sub["secret"].(bool); ok && s {
				out = append(out, prefix+k)
				continue
			}
			walk(prefix+k+"_", sub)
		}
	}
	walk("", m.Supply)
	sort.Strings(out)
	return out
}

// SupplyString returns a plain supply value such as egress.
func (m *Manifest) SupplyString(key string) string {
	s, _ := m.Supply[key].(string)
	return s
}

// SecretEnv is the environment variable that holds a secret field.
func (m *Manifest) SecretEnv(field string) string {
	clean := func(s string) string {
		return strings.ToUpper(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(s, "_"))
	}
	return "PORTICO_SECRET_" + clean(m.ID) + "_" + clean(field)
}

// Secret reads a secret field from the environment.
func (m *Manifest) Secret(field string) string { return os.Getenv(m.SecretEnv(field)) }

// MissingSecrets lists secret fields with no value. Mock adapters need none.
func (m *Manifest) MissingSecrets() []string {
	if strings.HasPrefix(m.Adapter, "mock") || m.Upstream.Protocol == "mock" {
		return nil
	}
	var miss []string
	if m.Kind == KindMCP && m.Upstream.URL == "" {
		miss = append(miss, "upstream.url")
	}
	for _, f := range m.SecretFields() {
		if m.Secret(f) == "" {
			miss = append(miss, m.SecretEnv(f))
		}
	}
	return miss
}

// ModelList returns the explicit model IDs (without provider prefix), or nil for "*".
func (m *Manifest) ModelList() []string {
	if len(m.Models) > 0 {
		return m.Models
	}
	if m.Catalog == nil {
		return nil
	}
	if list, ok := m.Catalog.Models.([]any); ok {
		var out []string
		for _, x := range list {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	return nil
}

// LoadDirs reads every *.yaml / *.yml under the given directories.
// A later plugin with the same id replaces an earlier one.
func LoadDirs(dirs []string) ([]*Manifest, error) {
	byID := map[string]*Manifest{}
	var order []string
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !(strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")) {
				return nil
			}
			m, err := LoadFile(path)
			if err != nil {
				return err
			}
			if _, seen := byID[m.ID]; !seen {
				order = append(order, m.ID)
			}
			byID[m.ID] = m
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	out := make([]*Manifest, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

// LoadFile parses and validates one manifest.
func LoadFile(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := yaml.Unmarshal([]byte(expandEnv(string(b))), &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	m.File = path
	if m.Path != "" && !filepath.IsAbs(m.Path) {
		m.Path = filepath.Join(filepath.Dir(path), m.Path)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &m, nil
}

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// expandEnv replaces ${VAR} and ${VAR:-default}; ${secret:...} is left for the gateway.
func expandEnv(s string) string {
	return envRe.ReplaceAllStringFunc(s, func(x string) string {
		p := envRe.FindStringSubmatch(x)
		if v, ok := os.LookupEnv(p[1]); ok && v != "" {
			return v
		}
		return p[3]
	})
}
