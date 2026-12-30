package coldpack

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

type RetirePlan struct {
	SchemaVersion  string                                   `json:"schema_version"`
	Manifest       Manifest                                 `json:"manifest"`
	ManifestSHA256 string                                   `json:"manifest_sha256"`
	Batches        []computerevent.ColdPackRetireProjection `json:"batches"`
}

// BuildRetirePlan re-reads both published objects. fetch checks the manifest
// bytes against json.Marshal(m) and verifies the entire ordered pack.
func BuildRetirePlan(ctx context.Context, s Store, computer, kind, packID string) (RetirePlan, error) {
	objects, m, err := fetch(ctx, s, computer, kind, packID)
	if err != nil {
		return RetirePlan{}, err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return RetirePlan{}, err
	}
	plan := RetirePlan{SchemaVersion: "choir.guest_cold_retire_plan.v1", Manifest: m, ManifestSHA256: digest(raw)}
	for chunk := range slices.Chunk(objects, computerevent.ColdPackRetireMaxItems) {
		if err := ctx.Err(); err != nil {
			return RetirePlan{}, err
		}
		p := computerevent.ColdPackRetireProjection{
			OwnerID: m.OwnerID, ComputerID: m.ComputerID, ObjectKind: string(m.ObjectKind),
			PackID: m.PackID, ManifestSHA256: plan.ManifestSHA256, UncompressedSHA256: m.UncompressedSHA256, CanonicalIDsSHA256: m.CanonicalIDsSHA256,
			ProofVersion: computerevent.ColdPackRetireProofVersion, Items: make([]computerevent.ColdPackRetireItem, len(chunk)),
		}
		for i, o := range chunk {
			p.Items[i] = computerevent.ColdPackRetireItem{CanonicalID: o.CanonicalID, VersionID: o.VersionID, ContentHash: o.ContentHash}
		}
		if err := p.Validate(); err != nil {
			return RetirePlan{}, err
		}
		plan.Batches = append(plan.Batches, p)
	}
	return plan, nil
}
