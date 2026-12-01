// Package skills reads Agent Skills folders referenced by skill plugins and
// packs them for distribution.
package skills

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Skill is one skill folder.
type Skill struct {
	ID          string   `json:"id"`   // plugin id
	Name        string   `json:"name"` // from SKILL.md front matter
	Description string   `json:"description"`
	Dir         string   `json:"-"`
	Files       []string `json:"files"`
}

const maxFile = 1 << 20

// Load reads SKILL.md front matter and lists files under dir.
func Load(id, dir string) (*Skill, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return nil, fmt.Errorf("skill %s: %w", id, err)
	}
	s := &Skill{ID: id, Dir: dir}
	text := string(raw)
	if strings.HasPrefix(text, "---") {
		if end := strings.Index(text[3:], "\n---"); end >= 0 {
			var fm struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			}
			_ = yaml.Unmarshal([]byte(text[3:3+end]), &fm)
			s.Name, s.Description = fm.Name, fm.Description
		}
	}
	if s.Name == "" {
		s.Name = filepath.Base(dir)
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(dir, path)
			s.Files = append(s.Files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(s.Files)
	return s, err
}

// ReadFile returns one file of the skill. Only listed files can be read, so a
// path can never escape the folder.
func (s *Skill) ReadFile(rel string) ([]byte, error) {
	for _, f := range s.Files {
		if f == rel {
			b, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(f)))
			if err == nil && len(b) > maxFile {
				return nil, errors.New("file too large")
			}
			return b, err
		}
	}
	return nil, fs.ErrNotExist
}

// Archive packs skills as <name>/... into a tar.gz.
func Archive(list []*Skill) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, s := range list {
		for _, f := range s.Files {
			b, err := s.ReadFile(f)
			if err != nil {
				continue
			}
			mode := int64(0o644)
			if fi, err := os.Stat(filepath.Join(s.Dir, f)); err == nil && fi.Mode()&0o111 != 0 {
				mode = 0o755
			}
			if err := tw.WriteHeader(&tar.Header{Name: s.Name + "/" + f, Mode: mode, Size: int64(len(b)), ModTime: time.Unix(0, 0)}); err != nil {
				return nil, err
			}
			if _, err := tw.Write(b); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PullScript writes a POSIX sh script that installs the caller's skills into
// ~/.claude/skills and ~/.agents/skills. It replaces only folders it installed.
func PullScript(base string) string {
	return `#!/bin/sh
# Install the skills Portico grants you. Usage: PORTICO_KEY=pk-... sh pull.sh
set -eu
: "${PORTICO_KEY:?set PORTICO_KEY to your gateway key}"
BASE='` + base + `'
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
curl -fsSL -H "Authorization: Bearer $PORTICO_KEY" "$BASE/v1/skills.tar.gz" -o "$TMP/skills.tgz"
mkdir "$TMP/x" && tar -xzf "$TMP/skills.tgz" -C "$TMP/x"
for DEST in "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills" "$HOME/.agents/skills"; do
  mkdir -p "$DEST"
  for d in "$TMP/x"/*/; do
    n=$(basename "$d")
    if [ -e "$DEST/$n" ] && [ ! -f "$DEST/$n/.portico" ]; then
      echo "skip $DEST/$n (not installed by Portico)"; continue
    fi
    rm -rf "$DEST/$n" && cp -R "$d" "$DEST/$n" && echo "$BASE" > "$DEST/$n/.portico"
    echo "installed $DEST/$n"
  done
done
`
}
