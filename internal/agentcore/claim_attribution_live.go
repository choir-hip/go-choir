package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
	wm "github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func (rt *Runtime) commitSubbeatClaims(ctx context.Context, ownerID, computerID string, rec *types.CommitmentRecord) error {
	if rec == nil || rec.Report == nil {
		return nil
	}
	p := rec.Report.SubbeatResearchReport
	if len(p.AttributedClaims)+len(p.ClaimSettlements) == 0 {
		return nil
	}
	if !p.WithinBounds() || slices.ContainsFunc(rec.Provenance.Labels, func(l string) bool { return !types.ValidLabel(l) }) ||
		hasNonCapturePrivateLabel(types.NewLabelSet(rec.Provenance.Labels...)) {
		log.Print("subbeat attribution: refused private or oversized proposals")
		return nil
	}
	store := rt.store.WorldMachine(ownerID, computerID)
	// Only declassify the ordinary capture floor after checking every link.
	// Pass canonical source IDs so a bare ID cannot alias another WM source.
	verified := map[string]bool{}
	captures := func(ids []string) ([]string, error) {
		var out []string
		for _, id := range ids {
			raw := strings.TrimPrefix(id, "capture:")
			if !types.ValidSubbeatClaimID(raw) {
				return nil, wm.ErrInvalidInput
			}
			public, seen := verified[raw]
			if !seen {
				meta, refuse, err := rt.verifySubbeatPublicCapture(ctx, raw)
				if err != nil {
					return nil, err
				}
				public = !refuse && meta.Verified && meta.Public
				verified[raw] = public
			}
			if !public {
				return nil, wm.ErrInvalidInput
			}
			out = append(out, wm.CaptureSourceID(raw))
		}
		return out, nil
	}
	handle := func(err error) error {
		if errors.Is(err, wm.ErrNotFound) || errors.Is(err, wm.ErrInvalidInput) || errors.Is(err, wm.ErrConflict) ||
			errors.Is(err, wm.ErrOwnerPrivateRedacted) || errors.Is(err, wm.ErrAlreadyExists) {
			log.Print("subbeat attribution: skipped invalid, unavailable or conflicting proposal")
			return nil
		}
		return err
	}
	wctx := wmKernelContext(ctx)
	for _, a := range p.AttributedClaims {
		if !a.Valid() {
			log.Print("subbeat attribution: skipped malformed claim")
			continue
		}
		ids, err := captures(a.SourceCaptureIDs)
		if err == nil {
			_, err = wm.RecordAttributedClaim(wctx, store, wm.AttributedClaimInput{
				SpeakerEntityID: a.SpeakerEntityID, SubjectEntityIDs: slices.Clone(a.SubjectEntityIDs),
				SourceCaptureIDs: ids,
				Statement:        a.Statement, DomainTag: a.DomainTag, StatedAt: a.StatedAt, Horizon: a.Horizon,
				ProvenanceLabels: worldReadLabels.Strings()})
		}
		if err = handle(err); err != nil {
			return err
		}
	}
	for _, st := range p.ClaimSettlements {
		if !st.Valid() {
			log.Print("subbeat attribution: skipped malformed settlement")
			continue
		}
		snap, release, err := store.AcquireSharedSnapshot(wctx)
		if err != nil {
			return err
		}
		a, ok := wm.PublicAttribution(snap, st.ClaimID, time.Now())
		release()
		if !ok {
			log.Print("subbeat attribution: skipped unavailable claim")
			continue
		}
		if _, err = captures(a.SourceCaptureIDs); err != nil {
			if err = handle(err); err != nil {
				return err
			}
			continue
		}
		ids, err := captures(st.EvidenceCaptureIDs)
		if err == nil {
			outcome := st.Outcome
			switch outcome {
			case "contradicted":
				outcome = "refuted"
			case "unresolved":
				outcome = "ambiguous"
			}
			_, err = wm.SettleAttributedClaim(wctx, store, wm.ClaimSettlementInput{
				ClaimID: st.ClaimID, Outcome: outcome, ObservedAt: st.ObservedAt,
				EvidenceCaptureIDs: ids, Rationale: st.Rationale})
		}
		if err = handle(err); err != nil {
			return err
		}
	}
	return nil
}

type recentSpeakerClaim struct {
	ID        string    `json:"claim_id"`
	StatedAt  time.Time `json:"stated_at"`
	Statement string    `json:"statement"`
}

func (rt *Runtime) speakerDependabilityRead(ctx context.Context, ownerID, computerID, id string) (json.RawMessage, error) {
	refused := errors.New("speaker unavailable")
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if rt == nil || rt.store == nil || ownerID == "" || computerID == "" || !types.ValidSubbeatClaimID(id) {
		return nil, refused
	}
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(withKernelReader(ctx))
	if err != nil {
		return nil, err
	}
	defer release()
	if ent, ok := snap.Entities[id]; !ok || wm.IsOwnerPrivateEntity(ent) {
		return nil, refused
	}
	now := time.Now()
	part := wm.PublicSpeakerClaims(snap, id, now)[id]
	stats := wm.ComputeSpeakerDependability(part, id, now)
	recent := make([]recentSpeakerClaim, 0, 10)
	if part != nil {
		for key, ev := range part.Events {
			if ev.Envelope.AuthorEntityID != id {
				continue
			}
			a, ok := wm.ProjectedAttribution(ev)
			if !ok {
				continue
			}
			row := recentSpeakerClaim{key, a.StatedAt, clipRunes(a.Statement, 384)}
			i, _ := slices.BinarySearchFunc(recent, row, func(a, b recentSpeakerClaim) int {
				if n := b.StatedAt.Compare(a.StatedAt); n != 0 {
					return n
				}
				return strings.Compare(a.ID, b.ID)
			})
			if i < 10 {
				recent = slices.Insert(recent, i, row)
				recent = recent[:min(10, len(recent))]
			}
		}
	}
	raw, err := json.Marshal(map[string]any{
		"entity_id": id, "confirmed": stats.ConfirmedCount,
		"contradicted": stats.RefutedCount, "unresolved": stats.TotalClaims - stats.EffectiveN,
		"dependability_score": stats.DependabilityScore, "sample_size": stats.EffectiveN,
		"recent_claims": recent, "provenance_labels": worldReadLabels.Strings()})
	if err != nil || len(raw) > deskCastMaxResponseBytes {
		return nil, refused
	}
	return raw, nil
}

func (rt *Runtime) speakerDependabilityBriefSection(ctx context.Context, ownerID, computerID string) string {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ctx.Err() != nil || rt == nil || rt.store == nil || ownerID == "" || computerID == "" {
		return ""
	}
	// Optional opening context must never launch or wait for a scope scan.
	snap, release, ok := rt.store.WorldMachine(ownerID, computerID).TryAcquireSharedSnapshot()
	if !ok {
		return ""
	}
	defer release()
	now := time.Now()
	groups := wm.PublicSpeakerClaims(snap, "", now)
	if len(groups) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Public speaker history (decisive sample only, smoothed score):")
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		d := wm.ComputeSpeakerDependability(groups[id], id, now)
		line := fmt.Sprintf("\n%q confirmed=%d contradicted=%d unresolved=%d n=%d score=%.3f", id, d.ConfirmedCount, d.RefutedCount, d.TotalClaims-d.EffectiveN, d.EffectiveN, d.DependabilityScore)
		if b.Len()+len(line) > 2048 {
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

func (rt *Runtime) textureSpeakerOpening(ctx context.Context, rec *types.RunRecord) string {
	if rt == nil || rt.store == nil || rec == nil {
		return ""
	}
	docID, ok := deskmanifest.DocumentIDFromInbox(agentIDForRun(rec))
	if !ok || !deskmanifest.IsDocumentCustodian(agentProfileForRun(rec)) {
		return ""
	}
	if rt.verifyLiveStoryTarget(ctx, rec.OwnerID, rec.ComputerID, docID) != nil {
		return ""
	}
	if entries, err := rt.store.ListRunMemoryEntries(ctx, rec.OwnerID, rec.RunID); err != nil || len(entries) > 0 {
		return ""
	}
	return rt.speakerDependabilityBriefSection(ctx, rec.OwnerID, rec.ComputerID)
}
