package agentcore

// Track 2, slice 2 (K14): idempotent K9 hypergraph mirror of the Autoradio
// desk on the listener's own computer.
//
// The calibration ledger stays the only settle authority. The mirror writes
// four-stroke events into the listener's own world-machine store
// (rt.store.WorldMachine(owner, computer), never the paper's) with
// deterministic IDs so a replay or crash restart can only re-assert them:
//
//   - forecast stroke at programme time: wm:autoradio:fc:<claim_id>, horizon
//     at the claim's 12h lapse deadline, tagged kind/clip_band/show/section,
//     joined to the per-claim entity wm:autoradio:entry:<claim_id> under the
//     desk:autoradio entity;
//   - outcome stroke on a listener end-op settlement: wm:autoradio:out:<claim_id>
//     plus an external ScoreHostRule score wm:autoradio:score:<claim_id>;
//   - horizon-sweep lapse for an entry the phone never closes: the forecast's
//     horizon makes the generic SettleDueForecasts sweep stamp VerdictLapsed
//     (a heard outcome carries an owner-private source witness so the sweep
//     stamps VerdictMet instead).
//
// Every mirrored event (and the optional heard-outcome witness source) is
// owner-private (worldmachine.IsOwnerPrivateLabel / IsOwnerPrivateSource), so
// it is excluded from Law L9 corroboration and from WM8 anonymous aggregates
// (privacy.go), and nothing from listener behaviour can teach desk:newsroom:front
// (Law L8).
//
// Mirroring is best-effort relative to the primary ledger write: callers log
// a mirror error and never fail the programme or settle path.

import (
	"context"
	"errors"
	"log"
	"math"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const (
	wmAutoradioDeskEntityID = "desk:autoradio"
	wmAutoradioDeskLabel    = "Autoradio"

	wmAutoradioForecastIDPrefix  = "wm:autoradio:fc:"
	wmAutoradioOutcomeIDPrefix   = "wm:autoradio:out:"
	wmAutoradioScoreIDPrefix     = "wm:autoradio:score:"
	wmAutoradioSourceIDPrefix    = "wm:autoradio:src:"
	wmAutoradioEntryIDPrefix     = "wm:autoradio:entry:"
	wmAutoradioTargetKind        = "autoradio_segment_heard"
	wmAutoradioOwnerPrivateLabel = "owner_private:autoradio"
	wmAutoradioListenerTag       = "autoradio:listener"
)

func wmAutoradioForecastEventID(claimID string) string {
	return wmAutoradioForecastIDPrefix + strings.TrimSpace(claimID)
}

func wmAutoradioOutcomeEventID(claimID string) string {
	return wmAutoradioOutcomeIDPrefix + strings.TrimSpace(claimID)
}

func wmAutoradioScoreEventID(claimID string) string {
	return wmAutoradioScoreIDPrefix + strings.TrimSpace(claimID)
}

func wmAutoradioSourceID(claimID string) string {
	return wmAutoradioSourceIDPrefix + strings.TrimSpace(claimID)
}

// wmAutoradioEntryEntityID is the deterministic per-claim entity joining each
// forecast, outcome and heard witness source of one Autoradio entry. Scoping
// the join to the claim (not desk:autoradio) keeps one entry's heard witness
// from settling a sibling entry programmed in the same 12h window.
func wmAutoradioEntryEntityID(claimID string) string {
	return wmAutoradioEntryIDPrefix + strings.TrimSpace(claimID)
}

// autoradioMirrorStore returns the listener's own-computer world-machine store
// or nil when no store is wired (tests and minimal runtimes).
func autoradioMirrorStore(rt *Runtime, ownerID, computerID string) *worldmachine.Store {
	if rt == nil || rt.store == nil {
		return nil
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil
	}
	return rt.store.WorldMachine(ownerID, computerID)
}

func wmAutoradioClaimTime(claim types.CommitmentRecord, fallback time.Time) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(claim.Provenance.CommittedAt)); err == nil && !t.IsZero() {
		return t.UTC()
	}
	if fallback.IsZero() {
		fallback = time.Now().UTC()
	}
	return fallback.UTC()
}

func wmAutoradioClaimDeadline(claim types.CommitmentRecord, at time.Time) time.Time {
	if claim.Calibration != nil && claim.Calibration.Claim != nil {
		if raw := strings.TrimSpace(claim.Calibration.Claim.Deadline); raw != "" {
			if t, err := time.Parse(time.RFC3339, raw); err == nil && !t.IsZero() {
				return t.UTC()
			}
		}
	}
	return at.Add(calibration.AutoradioLapse)
}

func wmAutoradioClaimTags(claim types.CommitmentRecord, section string) []string {
	tags := []string{wmAutoradioOwnerPrivateLabel, wmAutoradioListenerTag}
	kind := ""
	if claim.Calibration != nil && claim.Calibration.Claim != nil {
		kind = strings.TrimSpace(claim.Calibration.Claim.Project)
		for _, tag := range claim.Calibration.Claim.Tags {
			if strings.HasPrefix(tag, "clip_band:") || strings.HasPrefix(tag, "show:") {
				tags = append(tags, tag)
			}
			if v, ok := strings.CutPrefix(tag, "kind:"); ok && strings.TrimSpace(v) != "" {
				kind = strings.TrimSpace(v)
			}
		}
	}
	if kind != "" {
		tags = append(tags, "kind:"+kind)
	}
	if section = strings.TrimSpace(section); section != "" {
		tags = append(tags, "section:"+section)
	}
	return tags
}

func ensureAutoradioDeskEntity(ctx context.Context, wm *worldmachine.Store, at time.Time) error {
	if wm == nil {
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	ent := worldmachine.Entity{
		ID:        wmAutoradioDeskEntityID,
		Kind:      worldmachine.EntityDesk,
		Label:     wmAutoradioDeskLabel,
		CreatedAt: at.UTC(),
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": wmAutoradioOwnerPrivateLabel,
		},
	}
	err := wm.PutEntity(ctx, ent)
	if err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return err
	}
	return nil
}

// ensureAutoradioEntryEntity idempotently writes the owner-private per-claim
// entity wm:autoradio:entry:<claim_id> under desk:autoradio.
func ensureAutoradioEntryEntity(ctx context.Context, wm *worldmachine.Store, claimID string, at time.Time) error {
	if wm == nil {
		return nil
	}
	claimID = strings.TrimSpace(claimID)
	if claimID == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	ent := worldmachine.Entity{
		ID:             wmAutoradioEntryEntityID(claimID),
		Kind:           worldmachine.EntityTopic,
		Label:          "Autoradio entry",
		ParentEntityID: wmAutoradioDeskEntityID,
		CreatedAt:      at.UTC(),
		Metadata: map[string]string{
			"owner_private":      "true",
			"provenance_labels":  wmAutoradioOwnerPrivateLabel,
			"autoradio_claim_id": claimID,
		},
	}
	err := wm.PutEntity(ctx, ent)
	if err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return err
	}
	return nil
}

// mirrorAutoradioForecast idempotently writes the desk:autoradio entity and the
// owner-private forecast event wm:autoradio:fc:<claim_id> into the listener's
// own-computer world-machine store. No store wired returns nil.
func mirrorAutoradioForecast(ctx context.Context, rt *Runtime, ownerID, computerID string, claim types.CommitmentRecord, section string) error {
	wm := autoradioMirrorStore(rt, ownerID, computerID)
	if wm == nil {
		return nil
	}
	claimID := strings.TrimSpace(claim.RecordID)
	if claimID == "" || claim.Calibration == nil || claim.Calibration.Claim == nil {
		return nil
	}
	at := wmAutoradioClaimTime(claim, time.Time{})
	deadline := wmAutoradioClaimDeadline(claim, at)
	p := claim.Calibration.Claim.Probability
	if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
		return nil
	}
	wmCtx := wmKernelContext(ctx)
	if err := ensureAutoradioDeskEntity(wmCtx, wm, at); err != nil {
		return err
	}
	if err := ensureAutoradioEntryEntity(wmCtx, wm, claimID, at); err != nil {
		return err
	}
	summary := "autoradio p_heard"
	if seg := strings.TrimSpace(claim.SubjectRefs["segment_id"]); seg != "" {
		summary += " " + seg
	}
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmAutoradioForecastEventID(claimID),
			AuthorEntityID:   wmAutoradioDeskEntityID,
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
			Horizon:          deadline,
			JoinedEntities:   []string{wmAutoradioEntryEntityID(claimID)},
			TopicTags:        wmAutoradioClaimTags(claim, section),
			ProvenanceLabels: []string{wmAutoradioOwnerPrivateLabel},
		},
		Payload: &worldmachine.EventPayload{
			Claim: &worldmachine.ClaimSpec{
				Probability: p,
				Horizon:     deadline,
				TargetKind:  wmAutoradioTargetKind,
				Summary:     summary,
			},
		},
	}
	if err := wm.Call(wmCtx, ev); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return err
	}
	return nil
}

// mirrorAutoradioSettlement idempotently mirrors a listener end-op settlement:
// the outcome event wm:autoradio:out:<claim_id> and the external ScoreHostRule
// score wm:autoradio:score:<claim_id>. heard comes from the settlement record's
// own outcome so a replay of the same settlement writes identical bytes. The
// forecast is re-asserted first so a claim written before the mirror existed
// still has its forecast target.
func mirrorAutoradioSettlement(ctx context.Context, rt *Runtime, ownerID, computerID string, claim types.CommitmentRecord, settlement types.CommitmentRecord, opAt time.Time) error {
	wm := autoradioMirrorStore(rt, ownerID, computerID)
	if wm == nil {
		return nil
	}
	claimID := strings.TrimSpace(claim.RecordID)
	if claimID == "" || claim.Calibration == nil || claim.Calibration.Claim == nil {
		return nil
	}
	if err := mirrorAutoradioForecast(ctx, rt, ownerID, computerID, claim, ""); err != nil {
		return err
	}
	at := opAt
	if at.IsZero() {
		if raw := strings.TrimSpace(settlement.Provenance.ResolvedAt); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				at = t
			}
		}
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	claimAt := wmAutoradioClaimTime(claim, at)
	if !at.After(claimAt) {
		at = claimAt.Add(time.Nanosecond)
	}
	heard := settlement.Calibration != nil && settlement.Calibration.Settlement != nil &&
		settlement.Calibration.Settlement.Outcome == types.CalibrationOutcomeTrue
	heardTag := "outcome:not_heard"
	if heard {
		heardTag = "outcome:heard"
	}
	wmCtx := wmKernelContext(ctx)
	if err := ensureAutoradioDeskEntity(wmCtx, wm, claimAt); err != nil {
		return err
	}
	if err := ensureAutoradioEntryEntity(wmCtx, wm, claimID, claimAt); err != nil {
		return err
	}
	outEventID := wmAutoradioOutcomeEventID(claimID)
	outEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               outEventID,
			AuthorEntityID:   wmAutoradioDeskEntityID,
			Stroke:           worldmachine.StrokeOutcome,
			Tense:            worldmachine.TensePast,
			BackingKind:      worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   []string{wmAutoradioEntryEntityID(claimID)},
			TopicTags:        []string{wmAutoradioOwnerPrivateLabel, wmAutoradioListenerTag, "kind:outcome", heardTag},
			ProvenanceLabels: []string{wmAutoradioOwnerPrivateLabel},
		},
	}
	if err := wm.OpenOutcomeEvent(wmCtx, outEv); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return err
	}
	// A heard outcome carries an owner-private witness source (zero external
	// outlets) attached to the outcome event; CheckForecast then sees the
	// listener's heard outcome at horizon settlement (VerdictMet). A skipped
	// outcome has no witness, so its horizon settlement is VerdictLapsed,
	// matching the false forecast.
	if heard {
		src := worldmachine.Source{
			ID:           wmAutoradioSourceID(claimID),
			ArrivedAt:    at,
			BodyRef:      "autoradio:out:" + claimID,
			SourceDeskID: wmAutoradioDeskEntityID,
			Mentions:     []string{wmAutoradioEntryEntityID(claimID)},
			Metadata: map[string]string{
				"owner_private":      "true",
				"provenance_labels":  wmAutoradioOwnerPrivateLabel,
				"autoradio_claim_id": claimID,
			},
		}
		if err := wm.Arrive(wmCtx, src); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
			return err
		}
		if err := wm.Attach(wmCtx, src.ID, outEventID, wmAutoradioDeskEntityID, at); err != nil &&
			!errors.Is(err, worldmachine.ErrAlreadyAttached) && !errors.Is(err, worldmachine.ErrAlreadyExists) {
			return err
		}
	}
	p := claim.Calibration.Claim.Probability
	y := 0.0
	if heard {
		y = 1.0
	}
	value := 1.0 - (p-y)*(p-y)
	expected := p
	observed := y
	scoreEv := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               wmAutoradioScoreEventID(claimID),
			AuthorEntityID:   worldmachine.HostRuleScorerEntityID,
			Stroke:           worldmachine.StrokeTrust,
			Tense:            worldmachine.TenseNowcast,
			BackingKind:      worldmachine.BackingEvents,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   []string{worldmachine.HostRuleScorerEntityID, wmAutoradioDeskEntityID},
			TopicTags:        []string{wmAutoradioOwnerPrivateLabel, wmAutoradioListenerTag, "kind:score"},
			ProvenanceLabels: []string{wmAutoradioOwnerPrivateLabel},
		},
		Payload: &worldmachine.EventPayload{
			Score: &worldmachine.ScoreSpec{
				ForecastEventID: wmAutoradioForecastEventID(claimID),
				Direction:       worldmachine.ScoreHostRule,
				ScorerEntityID:  worldmachine.HostRuleScorerEntityID,
				SubjectEntityID: wmAutoradioDeskEntityID,
				Value:           value,
				ExpectedProb:    &expected,
				ObservedOutcome: &observed,
				Weight:          1,
				Notes:           "autoradio heard rule settlement",
			},
		},
	}
	if err := wm.RecordScore(wmCtx, scoreEv); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return err
	}
	return nil
}

func (c *programmeCall) mirrorForecast(ctx context.Context, claim types.CommitmentRecord, section string) {
	if c == nil || c.rt == nil {
		return
	}
	if err := mirrorAutoradioForecast(ctx, c.rt, c.ownerID, c.rt.cfg.ComputerID, claim, section); err != nil {
		log.Printf("autoradio programme: K9 mirror forecast %s: %v", claim.RecordID, err)
	}
}

func (ls *liveSheet) mirrorSettlement(ctx context.Context, env sheetEnv, claim types.CommitmentRecord, settlement types.CommitmentRecord, opAt time.Time) {
	if ls == nil || env.rt == nil {
		return
	}
	if err := mirrorAutoradioSettlement(ctx, env.rt, ls.ownerID, env.computer, claim, settlement, opAt); err != nil {
		log.Printf("autoradio settle: K9 mirror settlement %s: %v", claim.RecordID, err)
	}
}
