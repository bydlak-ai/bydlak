// Package settings is the host's durable preference file: the small set of
// preferences the Settings tab edits and every door (web, TUI,
// one-shot, serve) reads at assembly. It is deliberately not the browser's
// localStorage settings store (purely cosmetic, per-browser) and not the
// secret vault (write-only values) — these are plain, non-secret preferences
// that must reach the Go host, so they persist as one JSON file in the agent
// config dir and survive restarts on this machine.
package settings

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// Settings is the host preference set. Unknown keys in the file are dropped on
// the next save; missing keys take zero values — the shape can grow without
// migrations, mirroring the web store's defaults-merge discipline.
type Settings struct {
	Focus bool       `json:"focus,omitempty"`
	Juice JuiceLevel `json:"juice,omitempty"`
	// ContextLimits maps catalog endpoint ID, then exact model ID, to capacity in tokens.
	ContextLimits map[string]map[string]int `json:"context_limits,omitempty"`
	// DefaultModel is the model new sessions start on, read by LoadConfig at
	// assembly. Empty falls back to BYDLAK_MODEL / the provider default. The
	// agent's set_model tool writes it (default:true), so the agent can
	// repoint itself durably; an exported BYDLAK_MODEL still wins (env is
	// launch-explicit).
	DefaultModel string `json:"default_model,omitempty"`
	// SubagentModel is the model delegated sub-agents run on. Empty follows
	// the main model.
	SubagentModel string `json:"subagent_model,omitempty"`
	// LLMBaseURL is the chat provider's endpoint, set from the Settings tab.
	// Empty falls back to the environment / provider default. The matching
	// API key is not here — it lives in the secret vault (values are never
	// plaintext on disk); this file carries only non-secret preferences.
	//
	// With multiple configured providers (Providers below) this becomes a
	// DOWNGRADE MIRROR: mutations keep it pointed at the active provider's
	// endpoint, so an older binary that doesn't understand Providers still
	// resolves the active endpoint from this field (ADR-0040). DefaultModel is
	// mirrored the same way.
	LLMBaseURL string `json:"llm_base_url,omitempty"`
	// Providers is the set of configured LLM providers (ADR-0040). Empty on a
	// pre-existing install or a fresh one — LoadConfig then synthesizes a
	// single entry from the legacy fields above, so the file only grows the
	// array once the user saves through the new provider panel (no eager
	// migration). Each entry names its own vault key (KeyVaultName); secrets
	// never live here.
	Providers []ProviderEntry `json:"providers,omitempty"`
	// ActiveProviderID selects which entry in Providers is live. Empty (or an
	// id no longer present) falls back to the first entry. Ignored when
	// Providers is empty.
	ActiveProviderID string `json:"active_provider_id,omitempty"`
	// CodeIntel holds the code intelligence switches (R5). They live here, in
	// the user's settings, never in the repo.
	CodeIntel CodeIntel `json:"code_intel,omitzero"`
}

// CodeIntel is the code intelligence preference set. Its zero value is the
// default: indexing on, inside git repositories only, automatic help on.
// Read it through the methods, which apply those defaults.
type CodeIntel struct {
	// Enabled, when false, turns indexing off everywhere. Nil means on.
	Enabled *bool `json:"enabled,omitempty"`
	// AllFolders also indexes folders outside git repositories.
	AllFolders bool `json:"all_folders,omitempty"`
	// AutoAssist attaches search hits to exploratory grep and find calls.
	// Nil means on.
	AutoAssist *bool `json:"auto_assist,omitempty"`
	// Folders turns indexing on or off for one folder, keyed by FolderKey of
	// its path (the git toplevel inside a repository).
	Folders map[string]bool `json:"folders,omitempty"`
}

// IndexingEnabled reports the global switch (default on).
func (c CodeIntel) IndexingEnabled() bool { return c.Enabled == nil || *c.Enabled }

// AutoAssistEnabled reports the automatic-help switch (default on).
func (c CodeIntel) AutoAssistEnabled() bool { return c.AutoAssist == nil || *c.AutoAssist }

// Folder returns the per-folder switch for dir, and false when none is set.
func (c CodeIntel) Folder(dir string) (on, set bool) {
	on, set = c.Folders[FolderKey(dir)]
	return on, set
}

// FolderKey is the key of dir in CodeIntel.Folders: the hex sha256 of its
// cleaned path, so the settings file does not list the user's folders.
func FolderKey(dir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(sum[:])
}

type JuiceLevel string

const (
	JuiceOff  JuiceLevel = "off"
	JuiceCalm JuiceLevel = "calm"
	JuiceWild JuiceLevel = "wild"
)

func (j JuiceLevel) Valid() bool {
	return j == JuiceOff || j == JuiceCalm || j == JuiceWild
}

// ProviderEntry is one configured LLM provider: where requests go, which
// adapter shapes them, and the vault entry holding its key. All non-secret —
// the key value lives in the vault under KeyVaultName, never in this file.
type ProviderEntry struct {
	// ID is a stable, opaque identifier used by ActiveProviderID and as the
	// basis for KeyVaultName. Assigned on add; never reused.
	ID string `json:"id"`
	// Label is the human name shown in the panel and the composer chip
	// (e.g. "OpenRouter", "gm"). Free text; defaults to the provider name.
	Label string `json:"label,omitempty"`
	// ProviderName is the adapter to build: "openai", "anthropic", or
	// "google" (the providerSpecs keys; ADR-0028).
	ProviderName string `json:"provider_name"`
	// Endpoint is the base URL; empty uses the adapter's default base.
	Endpoint          string `json:"endpoint,omitempty"`
	ModelCatalogQuery string `json:"model_catalog_query,omitempty"`
	// KeyVaultName is the vault entry holding this provider's API key, so
	// multiple providers' keys coexist under distinct names (ADR-0040). Empty
	// means no key configured for this entry yet.
	KeyVaultName string `json:"key_vault_name,omitempty"`
	// DefaultModel is the model this provider starts sessions on; empty falls
	// back to the adapter default.
	DefaultModel  string `json:"default_model,omitempty"`
	AuthMode      string `json:"auth_mode,omitempty"`
	OAuthIssuer   string `json:"oauth_issuer,omitempty"`
	OAuthClientID string `json:"oauth_client_id,omitempty"`
}

// Active returns the selected provider entry and true, or the zero entry and
// false when none is configured. The selection is ActiveProviderID when it
// names a present entry, else the first entry (a stable, predictable fallback
// for a stale or empty id).
func (s Settings) Active() (ProviderEntry, bool) {
	if len(s.Providers) == 0 {
		return ProviderEntry{}, false
	}
	if s.ActiveProviderID != "" {
		for _, p := range s.Providers {
			if p.ID == s.ActiveProviderID {
				return p, true
			}
		}
	}
	return s.Providers[0], true
}

// Store is the file-backed settings holder. It is safe for concurrent use by
// the gateway's handlers and the per-delegation reads on the agent side.
type Store struct {
	mu   sync.Mutex
	path string
	cur  Settings
}

// Open loads the settings file at path. A missing file is an empty store, not
// an error — a fresh install has no preferences yet.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if err := json.Unmarshal(b, &s.cur); err != nil {
		return nil, fmt.Errorf("settings %s: %w", path, err)
	}
	return s, nil
}

// Get returns the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.cur
	if !v.Juice.Valid() {
		v.Juice = JuiceWild
	}
	return v
}

func (s *Store) withFileLock(fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("settings dir: %w", err)
	}
	f, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("settings lock: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("settings flock: %w", err)
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
}

func (s *Store) reloadLocked() (Settings, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("settings: %w", err)
	}
	var v Settings
	if err := json.Unmarshal(b, &v); err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", s.path, err)
	}
	return v, nil
}

func (s *Store) update(mutate func(*Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withFileLock(func() error {
		v, err := s.reloadLocked()
		if err != nil {
			return err
		}
		if err := mutate(&v); err != nil {
			return err
		}
		return s.write(v)
	})
}

// Set persists the new settings and then updates the in-memory copy — the
// same persist-then-cache discipline as the engine's SetModelIntent, so a
// write that fails to land on disk never leaves memory ahead of the file.
func (s *Store) Set(v Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.Juice != "" && !v.Juice.Valid() {
		return fmt.Errorf("settings: invalid juice level %q", v.Juice)
	}
	return s.withFileLock(func() error {
		return s.write(v)
	})
}

// write persists v atomically and updates the cache. Callers hold s.mu and file lock.
func (s *Store) write(v Settings) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("settings encode: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("settings dir: %w", err)
	}
	f, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("settings write: %w", err)
	}
	tmp := f.Name()
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("settings write: %w", err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("settings write: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("settings write: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("settings write: %w", err)
	}
	s.cur = v
	return nil
}

// SetDefaultModel updates just the default-model preference — a
// read-modify-write under the store lock, so the agent's set_model tool and a
// concurrent Settings-tab save cannot clobber each other's other fields.
func (s *Store) SetDefaultModel(model string) error {
	return s.update(func(v *Settings) error {
		v.DefaultModel = model
		return nil
	})
}

// mirrorActive points the legacy LLMBaseURL/DefaultModel fields at the active
// provider entry, so an older binary that predates Providers still resolves the
// active endpoint/model (ADR-0040 downgrade safety). A no-op when no provider
// is configured. Callers hold s.mu.
func mirrorActive(v *Settings) {
	if act, ok := v.Active(); ok {
		v.LLMBaseURL = act.Endpoint
		v.DefaultModel = act.DefaultModel
	}
}

// AddProvider appends a new provider entry and persists. When it is the first
// entry it also becomes active. The active mirror is refreshed so a downgrade
// stays consistent.
func (s *Store) AddProvider(p ProviderEntry) error {
	return s.update(func(v *Settings) error {
		v.Providers = append(append([]ProviderEntry(nil), v.Providers...), p)
		if v.ActiveProviderID == "" {
			v.ActiveProviderID = p.ID
		}
		mirrorActive(v)
		return nil
	})
}

// UpdateProvider replaces the entry with the matching ID in place, preserving
// order. Returns an error when no entry matches. KeyVaultName and DefaultModel
// are preserved when the incoming entry leaves them empty, so an edit that only
// touches one field (e.g. a rename) never orphans the existing vault binding or
// clears the stored default model.
func (s *Store) UpdateProvider(p ProviderEntry) error {
	return s.update(func(v *Settings) error {
		next := append([]ProviderEntry(nil), v.Providers...)
		found := false
		for i := range next {
			if next[i].ID == p.ID {
				p.KeyVaultName = cmp.Or(p.KeyVaultName, next[i].KeyVaultName)
				p.DefaultModel = cmp.Or(p.DefaultModel, next[i].DefaultModel)
				if p.AuthMode == "api_key" {
					p.AuthMode = ""
					p.OAuthIssuer = ""
					p.OAuthClientID = ""
				} else {
					p.AuthMode = cmp.Or(p.AuthMode, next[i].AuthMode)
					p.OAuthIssuer = cmp.Or(p.OAuthIssuer, next[i].OAuthIssuer)
					p.OAuthClientID = cmp.Or(p.OAuthClientID, next[i].OAuthClientID)
				}
				next[i] = p
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("settings: no provider with id %q", p.ID)
		}
		v.Providers = next
		mirrorActive(v)
		return nil
	})
}

// RemoveProvider drops the entry with the given ID and persists. When the
// removed entry was active, the selection falls to the first remaining entry
// (or empty when none remain). Returns an error when no entry matches.
func (s *Store) RemoveProvider(id string) error {
	return s.update(func(v *Settings) error {
		next := make([]ProviderEntry, 0, len(v.Providers))
		found := false
		for _, p := range v.Providers {
			if p.ID == id {
				found = true
				continue
			}
			next = append(next, p)
		}
		if !found {
			return fmt.Errorf("settings: no provider with id %q", id)
		}
		v.Providers = next
		if v.ActiveProviderID == id {
			v.ActiveProviderID = ""
			if len(next) > 0 {
				v.ActiveProviderID = next[0].ID
			}
		}
		mirrorActive(v)
		return nil
	})
}

// SetActiveProvider selects which configured provider is live and persists,
// refreshing the downgrade mirror. Returns an error when no entry matches
// (an empty list, or a stale id).
func (s *Store) SetActiveProvider(id string) error {
	return s.update(func(v *Settings) error {
		found := false
		for _, p := range v.Providers {
			if p.ID == id {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("settings: no provider with id %q", id)
		}
		v.ActiveProviderID = id
		mirrorActive(v)
		return nil
	})
}

// SetCodeIntelFolder sets (on non-nil) or clears (nil) the per-folder
// indexing switch for dir, leaving every other field as it is.
func (s *Store) SetCodeIntelFolder(dir string, on *bool) error {
	return s.update(func(v *Settings) error {
		folders := make(map[string]bool, len(v.CodeIntel.Folders)+1)
		for k, b := range v.CodeIntel.Folders {
			folders[k] = b
		}
		if on == nil {
			delete(folders, FolderKey(dir))
		} else {
			folders[FolderKey(dir)] = *on
		}
		if len(folders) == 0 {
			folders = nil
		}
		v.CodeIntel.Folders = folders
		return nil
	})
}

// SubagentModel is the per-delegation read the pi agent wires as its
// Options.SubagentModel hook: each delegate call sees the latest saved value
// without rebuilding the host.
func (s *Store) SubagentModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.SubagentModel
}
