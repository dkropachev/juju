package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
)

// SecretStore holds secrets that must be masked before persisting session data.
//
// Two kinds of secrets are supported:
//
//   - Named secrets have a human-readable label (e.g. "gh_token", "jira_token").
//     Their placeholder is «SECRET:name» so you can reconstruct the value later
//     by knowing the name-to-value mapping.
//
//   - Unnamed secrets have no label. Their placeholder is «SECRET:sha256_prefix»
//     where sha256_prefix is the first 12 hex chars of SHA-256(value).
//     This is stable (same value → same placeholder) and safe (cannot reverse
//     the hash to recover the value, but you can verify a candidate value
//     against the hash prefix).
//
// Thread-safe: all methods can be called concurrently.
type SecretStore struct {
	mu      sync.RWMutex
	named   map[string]string // name → value
	unnamed map[string]string // sha256_prefix → value
	// sorted by value length descending so longer secrets are replaced first
	// (prevents partial replacements when one secret is a substring of another)
	sorted []secretEntry
	dirty  bool // true when sorted needs rebuild
}

type secretEntry struct {
	value       string
	placeholder string
}

// NewSecretStore creates an empty secret store.
func NewSecretStore() *SecretStore {
	return &SecretStore{
		named:   make(map[string]string),
		unnamed: make(map[string]string),
	}
}

// AddNamed registers a secret with a human-readable name.
// The value will be replaced with «SECRET:name» in masked output.
// If the value is empty or too short (< 4 chars), it is ignored.
func (s *SecretStore) AddNamed(name, value string) {
	if len(value) < 4 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.named[name] = value
	s.dirty = true
}

// AddUnnamed registers a secret without a name.
// The value will be replaced with «SECRET:sha256_prefix» in masked output.
// If the value is empty or too short (< 4 chars), it is ignored.
func (s *SecretStore) AddUnnamed(value string) {
	if len(value) < 4 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := hashPrefix(value)
	s.unnamed[prefix] = value
	s.dirty = true
}

// Mask replaces all registered secret values in text with their placeholders.
// Longer values are replaced first to avoid partial matches.
func (s *SecretStore) Mask(text string) string {
	if text == "" {
		return text
	}
	s.mu.RLock()
	if s.dirty {
		// Need write lock to rebuild sorted list
		s.mu.RUnlock()
		s.mu.Lock()
		s.rebuildSorted()
		s.mu.Unlock()
		s.mu.RLock()
	}
	entries := s.sorted
	s.mu.RUnlock()

	for _, e := range entries {
		text = strings.ReplaceAll(text, e.value, e.placeholder)
	}
	return text
}

// Unmask replaces all placeholders in text with their original values.
// This requires the same SecretStore that was used to mask.
func (s *SecretStore) Unmask(text string) string {
	if text == "" {
		return text
	}
	s.mu.RLock()
	if s.dirty {
		s.mu.RUnlock()
		s.mu.Lock()
		s.rebuildSorted()
		s.mu.Unlock()
		s.mu.RLock()
	}
	entries := s.sorted
	s.mu.RUnlock()

	for _, e := range entries {
		text = strings.ReplaceAll(text, e.placeholder, e.value)
	}
	return text
}

// UnmaskWith replaces placeholders using a provided mapping of name/hash → value.
// This allows reconstruction without the original SecretStore:
//
//	mapping := map[string]string{
//	    "gh_token":  "ghp_abc123...",
//	    "a1b2c3d4e5f6": "some-unnamed-secret",
//	}
//	original := UnmaskWith(masked, mapping)
func UnmaskWith(text string, mapping map[string]string) string {
	if text == "" || len(mapping) == 0 {
		return text
	}
	for key, value := range mapping {
		placeholder := formatPlaceholder(key)
		text = strings.ReplaceAll(text, placeholder, value)
	}
	return text
}

// Placeholders returns a map of placeholder key → whether it's named.
// Useful for understanding what secrets a masked text might contain.
func (s *SecretStore) Placeholders() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]bool, len(s.named)+len(s.unnamed))
	for name := range s.named {
		result[name] = true
	}
	for prefix := range s.unnamed {
		result[prefix] = false
	}
	return result
}

// Count returns the number of registered secrets.
func (s *SecretStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.named) + len(s.unnamed)
}

// rebuildSorted rebuilds the sorted entry list. Must be called under write lock.
func (s *SecretStore) rebuildSorted() {
	entries := make([]secretEntry, 0, len(s.named)+len(s.unnamed))
	for name, value := range s.named {
		entries = append(entries, secretEntry{
			value:       value,
			placeholder: formatPlaceholder(name),
		})
	}
	for prefix, value := range s.unnamed {
		entries = append(entries, secretEntry{
			value:       value,
			placeholder: formatPlaceholder(prefix),
		})
	}
	// Sort by value length descending - longer secrets replaced first
	sort.Slice(entries, func(i, j int) bool {
		return len(entries[i].value) > len(entries[j].value)
	})
	s.sorted = entries
	s.dirty = false
}

func formatPlaceholder(key string) string {
	return "\u00abSECRET:" + key + "\u00bb"
}

func hashPrefix(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:6]) // 12 hex chars
}
