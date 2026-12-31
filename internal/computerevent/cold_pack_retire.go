package computerevent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	ColdPackRetireMaxItems     = 256
	ColdPackRetireProofVersion = 1
)

type ColdPackRetireItem struct {
	CanonicalID string `json:"canonical_id"`
	VersionID   string `json:"version_id"`
	ContentHash string `json:"content_hash"`
}

// UnmarshalJSON keeps an explicit empty version distinct from a missing or
// null comparison field. Reject malformed bytes before JSON replaces them.
func (item *ColdPackRetireItem) UnmarshalJSON(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("cold pack retirement: invalid item UTF-8")
	}
	var wire struct {
		CanonicalID string  `json:"canonical_id"`
		VersionID   *string `json:"version_id"`
		ContentHash string  `json:"content_hash"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&wire); err != nil {
		return err
	}
	if wire.VersionID == nil {
		return errors.New("cold pack retirement: missing version_id")
	}
	*item = ColdPackRetireItem{wire.CanonicalID, *wire.VersionID, wire.ContentHash}
	return nil
}

// ColdPackRetireProjection records whole-pack digests and one ordered subset
// of its rows. Replay compares the recorded identities without reading S3.
type ColdPackRetireProjection struct {
	OwnerID            string               `json:"owner_id"`
	ComputerID         string               `json:"computer_id"`
	ObjectKind         string               `json:"object_kind"`
	PackID             string               `json:"pack_id"`
	ManifestSHA256     string               `json:"manifest_sha256"`
	UncompressedSHA256 string               `json:"uncompressed_sha256"`
	CanonicalIDsSHA256 string               `json:"canonical_ids_sha256"`
	ProofVersion       int                  `json:"proof_version"`
	Items              []ColdPackRetireItem `json:"items"`
}

// ColdPackEligibleKind keeps guest export and tape replay in lockstep.
// Export enforces state and reference guards. Replay uses recorded identities.
func ColdPackEligibleKind(kind string) bool {
	switch kind {
	case "choir.source_ref", "choir.source_entity", "choir.wm_backing", "choir.wm_citation", "choir.web_capture",
		"choir.capture_label", "choir.inbox_command", "choir.citation_check", "choir.support_verdict", "choir.decision_record",
		"choir.management_task", "choir.lifecycle_command", "choir.texture_revision", "choir.run":
		return true
	}
	return false
}

func (p ColdPackRetireProjection) Validate() error {
	clean := func(s string) bool { return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s }
	if !clean(p.OwnerID) || !clean(p.ComputerID) || p.ProofVersion != ColdPackRetireProofVersion || len(p.Items) < 1 || len(p.Items) > ColdPackRetireMaxItems {
		return errors.New("cold pack retirement: invalid scope, proof version or item count")
	}
	if !ColdPackEligibleKind(p.ObjectKind) {
		return errors.New("cold pack retirement: ineligible object kind")
	}
	for _, hash := range []string{p.PackID, p.ManifestSHA256, p.UncompressedSHA256, p.CanonicalIDsSHA256} {
		if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
			return errors.New("cold pack retirement: invalid SHA-256")
		}
	}
	// Mirror objectgraph.ParseCanonicalID without importing internal/objectgraph
	// into the guest-floor computerevent package.
	prefix := "obj:" + p.ObjectKind + ":" + base64.RawURLEncoding.EncodeToString([]byte(p.OwnerID)) + ":"
	prev := ""
	for i, item := range p.Items {
		suffix, ok := strings.CutPrefix(item.CanonicalID, prefix)
		if !ok || suffix == "" || strings.Contains(suffix, ":") || item.CanonicalID <= prev ||
			!clean(item.CanonicalID) || (item.VersionID != "" && !clean(item.VersionID)) || !clean(item.ContentHash) {
			return fmt.Errorf("cold pack retirement: invalid or unordered item %d", i)
		}
		prev = item.CanonicalID
	}
	return nil
}

func DecodeColdPackRetire(body json.RawMessage) (ColdPackRetireProjection, error) {
	var p ColdPackRetireProjection
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return p, errors.New("cold pack retirement: trailing data")
	}
	return p, p.Validate()
}
