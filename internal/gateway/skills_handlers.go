package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/caoergou/portico/internal/access"
	"github.com/caoergou/portico/internal/mcp"
	"github.com/caoergou/portico/internal/skills"
)

func (g *Gateway) skill(id string) *skills.Skill {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.skills[id]
}

// mySkills lists the skills a principal may read, sorted by name.
func (g *Gateway) mySkills(p *access.Principal) []*skills.Skill {
	g.mu.RLock()
	defer g.mu.RUnlock()
	var out []*skills.Skill
	for id, s := range g.skills {
		if g.Access.Entitled(p, "skill:"+id) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// findSkill resolves a plugin id or a SKILL.md name among the caller's skills.
func (g *Gateway) findSkill(p *access.Principal, name string) *skills.Skill {
	for _, s := range g.mySkills(p) {
		if s.ID == name || s.Name == name {
			return s
		}
	}
	return nil
}

var errNoSkill = errors.New("no such skill")

// readSkill meters one read of a skill file.
func (g *Gateway) readSkill(ctx context.Context, p *access.Principal, name, file string) ([]byte, *skills.Skill, error) {
	s := g.findSkill(p, name)
	if s == nil {
		return nil, nil, fmt.Errorf("%w: %s", errNoSkill, name)
	}
	call, err := g.begin(ctx, p, "skill:"+s.ID)
	if err != nil {
		return nil, nil, err
	}
	if file == "" {
		file = "SKILL.md"
	}
	b, err := s.ReadFile(file)
	g.finish(ctx, call, g.plugin(s.ID), "", map[string]float64{"read": 1}, err)
	return b, s, err
}

func (g *Gateway) handleSkills(w http.ResponseWriter, r *http.Request) {
	list := g.mySkills(principalFrom(r.Context()))
	if list == nil {
		list = []*skills.Skill{}
	}
	writeJSON(w, 200, map[string]any{"skills": list})
}

func (g *Gateway) handleSkill(w http.ResponseWriter, r *http.Request) {
	b, s, err := g.readSkill(r.Context(), principalFrom(r.Context()), r.PathValue("id"), "")
	if err != nil {
		writeSkillErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"skill": s, "content": string(b)})
}

func (g *Gateway) handleSkillFile(w http.ResponseWriter, r *http.Request) {
	b, _, err := g.readSkill(r.Context(), principalFrom(r.Context()), r.PathValue("id"), r.PathValue("path"))
	if err != nil {
		writeSkillErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
}

func (g *Gateway) handleSkillsArchive(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	list := g.mySkills(p)
	b, err := skills.Archive(list)
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, s := range list {
		if call, err := g.begin(r.Context(), p, "skill:"+s.ID); err == nil {
			g.finish(r.Context(), call, g.plugin(s.ID), "", map[string]float64{"pull": 1}, nil)
		}
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="skills.tar.gz"`)
	w.Write(b)
}

// handlePullScript needs no key: the script itself asks for PORTICO_KEY.
func (g *Gateway) handlePullScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Write([]byte(skills.PullScript(g.baseURL(r))))
}

func (g *Gateway) baseURL(r *http.Request) string {
	if g.Cfg.PublicURL != "" {
		return strings.TrimRight(g.Cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func writeSkillErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoSkill) {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"type": "not_found", "message": err.Error()}})
		return
	}
	writeErr(w, err)
}

// --- skills over MCP ---

func (g *Gateway) skillTools(p *access.Principal) []mcp.Tool {
	list := g.mySkills(p)
	if len(list) == 0 {
		return nil
	}
	var b strings.Builder
	for _, s := range list {
		fmt.Fprintf(&b, "\n- %s: %s", s.Name, s.Description)
	}
	return []mcp.Tool{{
		Name: "get_skill",
		Description: "Read a company skill (instructions for a task). Call with a name to get its SKILL.md, add file to read a file it mentions. Skills you can use:" + b.String(),
		InputSchema: map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{
			"name": map[string]any{"type": "string"},
			"file": map[string]any{"type": "string", "description": "path inside the skill, default SKILL.md"},
		}},
		Annotations: map[string]any{"readOnlyHint": true},
	}}
}

func (g *Gateway) callGetSkill(ctx context.Context, p *access.Principal, args map[string]any) mcp.Result {
	name, _ := args["name"].(string)
	file, _ := args["file"].(string)
	b, s, err := g.readSkill(ctx, p, name, file)
	if err != nil {
		return mcp.TextResult(err.Error(), true)
	}
	text := string(b)
	if file == "" || file == "SKILL.md" {
		text += "\n\n---\nFiles in this skill: " + strings.Join(s.Files, ", ")
	}
	return mcp.TextResult(text, false)
}

// --- tool fingerprint pinning ---

// fingerprint covers what the model reads: name, description and input schema.
func fingerprint(t mcp.Tool) string {
	b, _ := json.Marshal(struct {
		N string         `json:"n"`
		D string         `json:"d"`
		S map[string]any `json:"s"`
	}{t.Name, t.Description, t.InputSchema})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func pinKey(plugin, tool string) string { return plugin + "/" + tool }

func (g *Gateway) handleDrift(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"drifted": g.Access.Drifted()})
}

func (g *Gateway) handleApproveDrift(w http.ResponseWriter, r *http.Request) {
	key := pinKey(r.PathValue("plugin"), r.PathValue("tool"))
	if !g.Access.ApprovePin(key) {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"type": "not_found", "message": "no pending change for " + key}})
		return
	}
	g.toolCache.Range(func(k, _ any) bool { g.toolCache.Delete(k); return true })
	writeJSON(w, 200, map[string]any{"approved": key})
}
