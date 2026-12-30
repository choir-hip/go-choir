package agentcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	wm "github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Called only after readDeskCastEgress authorizes the desk and strictly
// decodes the shared action. Never load a snapshot on behalf of a cell.
func (rt *Runtime) hypergraphRead(exec toolregistry.ExecutionContext, req yaegikernel.ReadDeskCastPayload, raw json.RawMessage) (json.RawMessage, error) {
	o, c := strings.TrimSpace(exec.OwnerID), strings.TrimSpace(exec.ComputerID)
	n, err := strconv.Atoi(req.RevisionRef)
	if err != nil || !json.Valid(raw) || req.DeskID != "" ||
		req.EntityID != "" && !types.ValidSubbeatClaimID(req.EntityID) ||
		rt == nil || rt.store == nil || o == "" || c == "" {
		return nil, errors.New("invalid hypergraph read")
	}
	limit := yaegikernel.HypergraphLimit(n)
	snap, release, warm := rt.store.WorldMachine(o, c).TryAcquireSharedSnapshot()
	if warm {
		defer release()
	}
	result := map[string]any{"warm": warm, "provenance_labels": worldReadLabels.Strings()}
	if req.Factor == "ClaimLedger" {
		return boundedHypergraphJSON(result, "claims", claimLedger(snap, req.EntityID, limit, time.Now()))
	}
	return boundedHypergraphJSON(result, "concepts", conceptHistory(snap, req.EntityID, limit))
}

// Drop whole trailing records so JSON and evidence references stay intact.
func boundedHypergraphJSON[T any](result map[string]any, key string, rows []T) (json.RawMessage, error) {
	result[key] = []json.RawMessage{}
	base, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	left := min(deskCastMaxResponseBytes, yaegikernel.FrameItemBudget) - len(base)
	encoded := make([]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		b, err := json.Marshal(row)
		if err != nil || bytes.Contains(bytes.ToLower(b), []byte(types.LabelOwnerPrivatePrefix)) {
			return nil, errors.New("invalid public hypergraph row")
		}
		if len(b)+1 > left {
			break
		}
		encoded = append(encoded, b)
		left -= len(b) + 1
	}
	result[key] = encoded
	return json.Marshal(result)
}

func insertRecent[T any](rows []T, row T, limit int, compare func(T, T) int) []T {
	i, _ := slices.BinarySearchFunc(rows, row, compare)
	if i >= limit {
		return rows
	}
	if len(rows) == limit {
		rows = rows[:limit-1]
	}
	return slices.Insert(rows, i, row)
}

type ledgerClaim struct {
	ID string `json:"claim_id"`
	wm.AttributedClaimInput
	Settlement *wm.ClaimSettlementInput `json:"settlement,omitempty"`
	Score      float64                  `json:"dependability_score"`
	Samples    int                      `json:"sample_size"`
}

func (r ledgerClaim) updated() time.Time {
	if r.Settlement != nil {
		return r.Settlement.ObservedAt
	}
	return r.StatedAt
}

func claimLedger(snap *wm.Snapshot, id string, limit int, at time.Time) []ledgerClaim {
	rows := make([]ledgerClaim, 0, limit)
	for speaker, part := range wm.PublicSpeakerClaims(snap, id, at) {
		stats := wm.ComputeSpeakerDependability(part, speaker, at)
		for key, ev := range part.Events {
			a, ok := wm.ProjectedAttribution(ev)
			if !ok {
				continue
			}
			a.ProvenanceLabels = nil
			row := ledgerClaim{ID: key, AttributedClaimInput: a, Score: stats.DependabilityScore, Samples: stats.EffectiveN}
			// PublicSpeakerClaims retains only verified verdicts, keyed by the
			// statement digest in the immutable wm:verdict slot.
			if verdict, ok := part.Events["wm:verdict:"+strings.TrimPrefix(key, "wm:attributed:")]; ok {
				var st wm.ClaimSettlementInput
				if json.Unmarshal([]byte(verdict.Payload.Claim.Summary), &st) != nil || st.ClaimID != key {
					continue
				}
				row.Settlement = &st
			} else if id == "" {
				continue
			}
			rows = insertRecent(rows, row, limit, func(a, b ledgerClaim) int {
				if n := b.updated().Compare(a.updated()); n != 0 {
					return n
				}
				return strings.Compare(a.ID, b.ID)
			})
		}
	}
	return rows
}

type conceptRecord struct {
	ID         string                     `json:"concept_id"`
	Kind       string                     `json:"kind"`
	Slug       string                     `json:"slug"`
	Label      string                     `json:"label"`
	State      string                     `json:"state"`
	Parent     string                     `json:"parent_slug,omitempty"`
	Supersedes string                     `json:"supersedes_concept_id,omitempty"`
	Evidence   int                        `json:"evidence_count"`
	Stats      *types.OntologyShadowStats `json:"shadow_stats,omitempty"`
	Created    time.Time                  `json:"created_at"`
	Updated    time.Time                  `json:"updated_at"`
	rank       int
}

func conceptHistory(snap *wm.Snapshot, id string, limit int) []conceptRecord {
	if snap == nil {
		return nil
	}
	rows := make([]conceptRecord, 0, limit)
	add := func(c types.OntologyConcept, rank int) {
		if wm.IsOwnerPrivateEntity(snap.Entities[c.ProposedByDesk]) {
			return
		}
		row := conceptRecord{
			ID: c.ConceptID, Kind: c.Kind, Slug: c.Slug, Label: c.Label, State: c.State,
			Parent: c.ParentSlug, Supersedes: c.SupersedesConceptID,
			Evidence: len(c.EvidenceRefs), Stats: c.ShadowStats,
			Created: c.CreatedAt, Updated: c.UpdatedAt, rank: rank,
		}
		rows = insertRecent(rows, row, limit, func(a, b conceptRecord) int {
			if n := b.Updated.Compare(a.Updated); n != 0 {
				return n
			}
			if a.ID != b.ID {
				return strings.Compare(a.ID, b.ID)
			}
			return b.rank - a.rank
		})
	}
	if id == "" {
		for _, c := range wm.LearningOntologyConcepts(snap) {
			add(c, 0)
		}
		return rows
	}
	// The public learning projection folds away older states. Read just the
	// three v1 lifecycle slots defined by worldmachine.conceptSlot for history.
	digest := sha256.Sum256([]byte(id))
	for i, state := range []string{"candidate", "active", "retired"} {
		key := fmt.Sprintf("wm:ontology:%x:%d", digest, i+1)
		ev, ok := snap.Events[key]
		if !ok || ev.Envelope.ID != key || ev.Envelope.Stroke != wm.StrokeOutcome ||
			ev.Envelope.BackingKind != wm.BackingClaim || wm.IsOwnerPrivateEvent(ev) ||
			ev.Payload == nil || ev.Payload.Claim == nil || ev.Payload.Claim.TargetKind != types.OntologyConceptSchemaV1 {
			continue
		}
		var c types.OntologyConcept
		if json.Unmarshal([]byte(ev.Payload.Claim.Summary), &c) == nil &&
			types.ValidateOntologyConcept(c) == nil && c.ConceptID == id && c.State == state &&
			ev.Envelope.AuthorEntityID == c.ProposedByDesk && ev.Envelope.CreatedAt.Equal(c.UpdatedAt) {
			add(c, i+1)
		}
	}
	return rows
}
