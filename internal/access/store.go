package access

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/caoergou/portico/internal/config"
)

// StoredKey is a self-service gateway key. Only its hash is kept.
type StoredKey struct {
	ID      string    `json:"id"`
	User    string    `json:"user"`
	Name    string    `json:"name"`
	Prefix  string    `json:"prefix"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
	LastUse time.Time `json:"last_used,omitempty"`
}

type state struct {
	Keys  []StoredKey            `json:"keys"`
	Users map[string]config.User `json:"users"` // people provisioned on first OIDC sign-in
	Pins  map[string]*Pin        `json:"pins"`  // "plugin/tool" -> pinned description hash
}

// Pin is the approved fingerprint of an upstream MCP tool (name, description,
// input schema). When the upstream changes it, the tool is hidden until an
// admin approves the new version.
type Pin struct {
	Hash        string    `json:"hash"`
	Desc        string    `json:"description"`
	Pending     string    `json:"pending,omitempty"`
	PendingDesc string    `json:"pending_description,omitempty"`
	PendingAt time.Time `json:"pending_at,omitempty"`
	Pinned    time.Time `json:"pinned"`
}

// store persists self-service keys and provisioned users to a JSON file.
type store struct {
	mu   sync.Mutex
	path string
	st   state
}

func openStore(path string) *store {
	s := &store{path: path, st: state{Users: map[string]config.User{}, Pins: map[string]*Pin{}}}
	if path == "" {
		return s
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s.st)
		if s.st.Users == nil {
			s.st.Users = map[string]config.User{}
		}
		if s.st.Pins == nil {
			s.st.Pins = map[string]*Pin{}
		}
	}
	return s
}

func (s *store) save() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	b, _ := json.MarshalIndent(s.st, "", "  ")
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func hashKey(k string) string {
	h := sha256.Sum256([]byte(k))
	return hex.EncodeToString(h[:])
}

// UseStore enables self-service keys and user provisioning backed by path.
func (s *Service) UseStore(path string) { s.store = openStore(path) }

// EnsureUser adds a person seen for the first time with the given groups.
// It returns false when the person is unknown and no default groups exist.
func (s *Service) EnsureUser(user, name, email string, defaultGroups []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cfg.Users[user]; ok {
		return true
	}
	if s.store == nil {
		return false
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if _, ok := s.store.st.Users[user]; ok {
		return true
	}
	if len(defaultGroups) == 0 {
		return false
	}
	s.store.st.Users[user] = config.User{Name: name, Email: email, Groups: defaultGroups}
	s.store.save()
	return true
}

func (s *Service) user(name string) (config.User, bool) {
	if u, ok := s.cfg.Users[name]; ok {
		return u, true
	}
	if s.store != nil {
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		u, ok := s.store.st.Users[name]
		return u, ok
	}
	return config.User{}, false
}

// CreateKey issues a new key for a user. The plaintext is returned once.
func (s *Service) CreateKey(user, name string) (string, StoredKey, error) {
	if s.store == nil {
		return "", StoredKey{}, errors.New("self-service keys are disabled (no state file)")
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	plain := "pk-" + hex.EncodeToString(b)
	idb := make([]byte, 6)
	_, _ = rand.Read(idb)
	k := StoredKey{ID: hex.EncodeToString(idb), User: user, Name: name, Prefix: plain[:10] + "…", Hash: hashKey(plain), Created: time.Now().UTC()}
	s.store.mu.Lock()
	s.store.st.Keys = append(s.store.st.Keys, k)
	s.store.save()
	s.store.mu.Unlock()
	return plain, k, nil
}

// ListKeys returns a user's self-service keys.
func (s *Service) ListKeys(user string) []StoredKey {
	if s.store == nil {
		return nil
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	var out []StoredKey
	for _, k := range s.store.st.Keys {
		if k.User == user {
			k.Hash = ""
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// RevokeKey deletes one of a user's keys.
func (s *Service) RevokeKey(user, id string) bool {
	if s.store == nil {
		return false
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for i, k := range s.store.st.Keys {
		if k.ID == id && k.User == user {
			s.store.st.Keys = append(s.store.st.Keys[:i], s.store.st.Keys[i+1:]...)
			s.store.save()
			return true
		}
	}
	return false
}

func (s *Service) lookupStored(key string) (StoredKey, bool) {
	if s.store == nil {
		return StoredKey{}, false
	}
	h := hashKey(key)
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for i, k := range s.store.st.Keys {
		if k.Hash == h {
			s.store.st.Keys[i].LastUse = time.Now().UTC()
			return k, true
		}
	}
	return StoredKey{}, false
}

// CheckPin pins a tool fingerprint on first sight (trust on first use) and
// reports whether hash matches the pinned one. A mismatch is recorded as
// pending for an admin to review. Without a store every tool passes.
func (s *Service) CheckPin(key, hash, desc string) bool {
	if s.store == nil {
		return true
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	p := s.store.st.Pins[key]
	switch {
	case p == nil:
		s.store.st.Pins[key] = &Pin{Hash: hash, Desc: desc, Pinned: time.Now().UTC()}
		s.store.save()
		return true
	case p.Hash == hash:
		if p.Pending != "" {
			p.Pending, p.PendingDesc, p.PendingAt = "", "", time.Time{}
			s.store.save()
		}
		return true
	case p.Pending != hash:
		p.Pending, p.PendingDesc, p.PendingAt = hash, desc, time.Now().UTC()
		s.store.save()
	}
	return false
}

// ApprovePin accepts the pending fingerprint of a tool.
func (s *Service) ApprovePin(key string) bool {
	if s.store == nil {
		return false
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	p := s.store.st.Pins[key]
	if p == nil || p.Pending == "" {
		return false
	}
	p.Hash, p.Desc, p.Pending, p.PendingDesc, p.PendingAt, p.Pinned = p.Pending, p.PendingDesc, "", "", time.Time{}, time.Now().UTC()
	s.store.save()
	return true
}

// Drifted lists tools whose upstream fingerprint changed and awaits review.
func (s *Service) Drifted() map[string]Pin {
	out := map[string]Pin{}
	if s.store == nil {
		return out
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for k, p := range s.store.st.Pins {
		if p.Pending != "" {
			out[k] = *p
		}
	}
	return out
}
