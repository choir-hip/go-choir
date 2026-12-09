package sources

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// registryJSON is the source list Autopaper polls (formerly
// configs/sources.json). It is embedded so a guest computer carries it.
//
//go:embed registry.json
var registryJSON []byte

// DefaultRegistry returns the embedded source registry.
func DefaultRegistry() (Registry, error) {
	var reg Registry
	if err := json.Unmarshal(registryJSON, &reg); err != nil {
		return Registry{}, fmt.Errorf("decode embedded source registry: %w", err)
	}
	return reg, nil
}

// Lookup returns the source with the given id.
func (r Registry) Lookup(id string) (Source, bool) {
	id = strings.TrimSpace(id)
	for _, source := range r.Sources {
		if source.ID == id {
			return source, true
		}
	}
	return Source{}, false
}

// RegistryHash is the sha256 of the embedded registry.json, hex. The G2a
// attribution writer records it in every resolution, so a later change of the
// file is visible beside the decision it did not rewrite.
func RegistryHash() string {
	registryHashOnce.Do(func() {
		sum := sha256.Sum256(registryJSON)
		registryHash = hex.EncodeToString(sum[:])
	})
	return registryHash
}

var (
	registryHashOnce sync.Once
	registryHash     string
)

// Hash is the sha256 of the registry's JSON encoding, hex: the hash of a
// registry that is not the embedded file (a test registry).
func (r Registry) Hash() string {
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
