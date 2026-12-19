package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// K9 Station WM7: Corpus-as-entity, trust-weighted aggregate forecasts,
// R94 implicit reputation staking, and pure L1/L5 learnable options-space
// carry-vs-exercise scoring (docs/design/world-machine-spec-2026-12-10.md
// §3 R92-R97, Laws L1/L5/L6).
//
// CRITICAL (Laws L1 & L5): Every aggregate, reputation, implicit-staking, and
// carry-weight view in this file is a 100% pure function of Snapshot. Zero new
// persisted tables or storage kinds are introduced; every output is
// deterministically recomputable offline from /api/worldmachine/replay.

const (
	// DefaultCarryWeight is the neutral carry-vs-exercise blend weight returned
	// when fewer than MinCarryLearnSamples settled chains exist or when loss is
	// flat across the search grid.
	DefaultCarryWeight = 0.5

	// MinCarryLearnSamples is the minimum number of eligible settled forecast
	// chains required before LearnCarryWeight fits a non-default carry weight.
	MinCarryLearnSamples = 6

	carryWeightGridSteps = 20 // 0.00, 0.05, ..., 1.00 (21 deterministic points)

	forecastGroupTagPrefix      = "forecast_group:"
	shortForecastGroupTagPrefix = "group:"
)

// EnsureCorpusEntity idempotently registers the canonical corpus:choir entity
// (EntityCorpus, R95-R96) in wm. Pure entity registration only — never resumes
// or schedules work (Law L6 crash-safe).
func EnsureCorpusEntity(ctx context.Context, wm *Store, at time.Time) (Entity, error) {
	if wm == nil {
		return Entity{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return Entity{}, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	ent := Entity{
		ID:        CorpusEntityID,
		Kind:      EntityCorpus,
		Label:     "Choir Corpus",
		CreatedAt: at,
	}
	err := wm.PutEntity(ctx, ent)
	if err == nil {
		return ent, nil
	}
	if !errors.Is(err, ErrAlreadyExists) && !errors.Is(err, ErrConflict) {
		return Entity{}, err
	}
	// Already registered: return the canonical stored entity when readable.
	if cid, cidErr := wm.canonicalID(KindEntity, CorpusEntityID); cidErr == nil {
		if obj, loadErr := wm.backend.LoadObject(ctx, cid); loadErr == nil && !obj.Tombstone {
			var existing Entity
			if json.Unmarshal(obj.Body, &existing) == nil && existing.ID == CorpusEntityID {
				return existing, nil
			}
		}
	}
	return ent, nil
}

// buildSupersededMap returns the set of all forecast event IDs that have been
// superseded either in snap.Supersessions or via any event's SupersedesEventID.
func buildSupersededMap(snap *Snapshot) map[string]bool {
	if snap == nil {
		return nil
	}
	superseded := make(map[string]bool, len(snap.Supersessions))
	for target := range snap.Supersessions {
		if id := strings.TrimSpace(target); id != "" {
			superseded[id] = true
		}
	}
	for _, ev := range snap.Events {
		if sup := strings.TrimSpace(ev.Envelope.SupersedesEventID); sup != "" {
			superseded[sup] = true
		}
	}
	return superseded
}

// snapshotBefore returns a read-only causal slice of snap containing ONLY
// events with CreatedAt strictly before cutoff and settlements with SettledAt
// strictly before cutoff (zero lookahead, Law L1/L5). Entities are preserved
// for lineage/front-teacher checks without contributing score observations.
func snapshotBefore(snap *Snapshot, cutoff time.Time) *Snapshot {
	if snap == nil {
		return nil
	}
	if cutoff.IsZero() {
		return snap
	}
	cutoffUTC := cutoff.UTC()
	out := &Snapshot{
		Entities:      snap.Entities,
		Sources:       make(map[string]Source, len(snap.Sources)),
		Events:        make(map[string]Event, len(snap.Events)),
		Backings:      snap.Backings,
		Citations:     snap.Citations,
		Supersessions: make(map[string]string, len(snap.Supersessions)),
		Settlements:   make(map[string]HorizonSettlement, len(snap.Settlements)),
	}
	for id, src := range snap.Sources {
		if !src.ArrivedAt.IsZero() && src.ArrivedAt.Before(cutoffUTC) {
			out.Sources[id] = src
		}
	}
	for id, ev := range snap.Events {
		if !ev.Envelope.CreatedAt.IsZero() && ev.Envelope.CreatedAt.Before(cutoffUTC) {
			out.Events[id] = ev
		}
	}
	for target, superseder := range snap.Supersessions {
		if _, ok := out.Events[superseder]; ok {
			out.Supersessions[target] = superseder
		}
	}
	for fcID, st := range snap.Settlements {
		if _, ok := out.Events[fcID]; !ok {
			continue
		}
		if !st.SettledAt.IsZero() && st.SettledAt.Before(cutoffUTC) {
			out.Settlements[fcID] = st
		}
	}
	return out
}

// snapshotAtOrBefore returns a read-only causal slice of snap containing events
// with CreatedAt <= cutoff and settlements with non-zero SettledAt <= cutoff.
func snapshotAtOrBefore(snap *Snapshot, cutoff time.Time) *Snapshot {
	if snap == nil || cutoff.IsZero() {
		return snap
	}
	cutoffUTC := cutoff.UTC()
	out := &Snapshot{
		Entities:      snap.Entities,
		Sources:       make(map[string]Source, len(snap.Sources)),
		Events:        make(map[string]Event, len(snap.Events)),
		Backings:      snap.Backings,
		Citations:     snap.Citations,
		Supersessions: make(map[string]string, len(snap.Supersessions)),
		Settlements:   make(map[string]HorizonSettlement, len(snap.Settlements)),
	}
	for id, src := range snap.Sources {
		if src.ArrivedAt.IsZero() || !src.ArrivedAt.After(cutoffUTC) {
			out.Sources[id] = src
		}
	}
	for id, ev := range snap.Events {
		if ev.Envelope.CreatedAt.IsZero() || !ev.Envelope.CreatedAt.After(cutoffUTC) {
			out.Events[id] = ev
		}
	}
	for target, superseder := range snap.Supersessions {
		if _, ok := out.Events[superseder]; ok {
			out.Supersessions[target] = superseder
		}
	}
	for fcID, st := range snap.Settlements {
		if _, ok := out.Events[fcID]; !ok {
			continue
		}
		if !st.SettledAt.IsZero() && !st.SettledAt.After(cutoffUTC) {
			out.Settlements[fcID] = st
		}
	}
	return out
}

// CorpusReputationAt computes targetEntityID's corpus reputation strictly prior
// to at (zero lookahead: only events created < at and settlements stamped < at
// are visible). Used for R94 implicit reputation staking at forecast issue time
// and causal weighting of settled forecast groups.
func CorpusReputationAt(snap *Snapshot, targetEntityID string, at time.Time) TrustEstimate {
	return CorpusReputation(snapshotBefore(snap, at), targetEntityID)
}

// effectiveCorpusWeight maps a CorpusReputation TrustEstimate into a strictly
// positive aggregation/stake weight, holding NTooSmall authors (Samples <
// MinTrustSamples) at neutral weight 1.0 so uncalibrated newcomers never
// outweigh proven veterans.
func effectiveCorpusWeight(est TrustEstimate) float64 {
	if est.NTooSmall || est.Samples < MinTrustSamples {
		return 1.0
	}
	if math.IsNaN(est.Score) || math.IsInf(est.Score, 0) || est.Score <= 0 {
		return 1.0
	}
	return est.Score
}

// resolveGroupOutcome maps group contributor settlement votes into a unified
// binary outcome (1.0 met, 0.0 lapsed), used consistently by both
// CorpusAggregateForecast/Series and LearnCarryWeight.
func resolveGroupOutcome(metVotes, lapsedVotes int, lastVerdict SettlementVerdict) float64 {
	if metVotes > lapsedVotes || (metVotes == lapsedVotes && lastVerdict == VerdictMet) {
		return 1.0
	}
	return 0.0
}

// --- Linear chronological causal reputation engine (O((|E|+|S|) log |E|)) ---
//
// Exact causal equivalent of CorpusReputationAt(snap, author, at) across many
// query timestamps without O(F * E) snapshot copying.

type causalDeltaKind uint8

const (
	causalDeltaScore causalDeltaKind = iota + 1
	causalDeltaForecastAdd
	causalDeltaForecastRemove
)

type causalRepDelta struct {
	at        time.Time
	kind      causalDeltaKind
	author    string
	evID      string
	evCreated time.Time
	scoreKey  scoreDedupeKey
	val       float64
	w         float64
}

type causalScoreObs struct {
	evCreated time.Time
	evID      string
	val       float64
	w         float64
}

type causalAuthorState struct {
	scores map[scoreDedupeKey]causalScoreObs
	count  int
	sum    float64
	sumSq  float64
	totalW float64
}

func (st *causalAuthorState) addObs(val, w float64) {
	st.count++
	st.sum += val * w
	st.sumSq += val * val * w
	st.totalW += w
}

func (st *causalAuthorState) removeObs(val, w float64) {
	st.count--
	st.sum -= val * w
	st.sumSq -= val * val * w
	st.totalW -= w
	if st.count <= 0 {
		st.count = 0
		st.sum = 0
		st.sumSq = 0
		st.totalW = 0
	}
}

func (st *causalAuthorState) estimate(author string) TrustEstimate {
	est := TrustEstimate{
		TrusterEntityID: CorpusEntityID,
		TargetEntityID:  author,
		Score:           1.0,
		Low:             0.5,
		High:            2.0,
		NTooSmall:       true,
		MeanAccuracy:    0.5,
	}
	if st == nil || st.count == 0 || st.totalW <= 0 {
		return est
	}
	const priorWeight = 2.0
	rawMean := st.sum / st.totalW
	shrunkMean := (st.sum + priorWeight*0.5) / (st.totalW + priorWeight)
	sqDiff := st.sumSq - st.totalW*rawMean*rawMean
	if sqDiff < 0 {
		sqDiff = 0
	}
	variance := (sqDiff + 0.04) / (st.totalW + priorWeight)
	se := math.Sqrt(variance / (st.totalW + priorWeight))
	margin := 1.96 * se

	est.Samples = st.count
	est.NTooSmall = st.count < MinTrustSamples
	est.MeanAccuracy = rawMean
	est.Score = math.Exp(2.0 * (shrunkMean - 0.5))
	est.Low = math.Exp(2.0 * (shrunkMean - margin - 0.5))
	est.High = math.Exp(2.0 * (shrunkMean + margin - 0.5))
	return est
}

type causalRepQuery struct {
	author string
	at     time.Time
}

func buildCausalReputationTimeline(snap *Snapshot) []causalRepDelta {
	if snap == nil {
		return nil
	}

	// Find earliest superseder timestamp for each superseded forecast so any
	// forecast settled before its superseder is added at activeAt and removed at
	// supersededAt (exact match to snapshotBefore + buildSupersededMap).
	earliestSup := make(map[string]time.Time, len(snap.Supersessions))
	recordSup := func(target string, at time.Time) {
		if target == "" || at.IsZero() {
			return
		}
		atUTC := at.UTC()
		if prev, ok := earliestSup[target]; !ok || atUTC.Before(prev) {
			earliestSup[target] = atUTC
		}
	}
	for target, supID := range snap.Supersessions {
		if supEv, ok := snap.Events[supID]; ok {
			recordSup(strings.TrimSpace(target), supEv.Envelope.CreatedAt)
		}
	}
	for _, ev := range snap.Events {
		if target := strings.TrimSpace(ev.Envelope.SupersedesEventID); target != "" {
			recordSup(target, ev.Envelope.CreatedAt)
		}
	}

	deltas := make([]causalRepDelta, 0, len(snap.Settlements)+len(snap.Events)/4)
	for id, ev := range snap.Events {
		if ev.Envelope.CreatedAt.IsZero() {
			continue
		}
		evCreated := ev.Envelope.CreatedAt.UTC()

		// 1. Verifiable external score events for CorpusEntityID.
		if ev.Envelope.BackingKind == BackingEvents && ev.Payload != nil && ev.Payload.Score != nil {
			if IsOwnerPrivateEvent(ev) {
				continue
			}
			sc := ev.Payload.Score
			scorer := strings.TrimSpace(ev.Envelope.AuthorEntityID)
			if scorer == "" || strings.TrimSpace(sc.ScorerEntityID) != scorer {
				continue
			}
			if !sc.Direction.IsExternal() {
				continue
			}
			subject := strings.TrimSpace(sc.SubjectEntityID)
			if subject == "" || scorer == subject {
				continue
			}
			fc, ok := snap.Events[sc.ForecastEventID]
			if !ok || fc.Envelope.CreatedAt.IsZero() {
				continue
			}
			if fc.Envelope.Stroke != StrokeForecast && fc.Envelope.Stroke != StrokeLesson {
				continue
			}
			if scorer == fc.Envelope.AuthorEntityID {
				continue
			}
			if subject == NewsroomFrontEntityID {
				if err := isAllowedFrontTeacher(snap, scorer, sc.Direction, sc.Notes, ev.Envelope.TopicTags); err != nil {
					continue
				}
			}
			w := sc.Weight
			if w <= 0 {
				w = 1.0
			}
			activeAt := evCreated
			if fcCreated := fc.Envelope.CreatedAt.UTC(); fcCreated.After(activeAt) {
				activeAt = fcCreated
			}
			deltas = append(deltas, causalRepDelta{
				at:        activeAt,
				kind:      causalDeltaScore,
				author:    subject,
				evID:      ev.Envelope.ID,
				evCreated: evCreated,
				scoreKey:  scoreDedupeKey{scorer: scorer, forecastID: sc.ForecastEventID, direction: sc.Direction},
				val:       sc.Value,
				w:         w,
			})
			continue
		}

		// 2. Mechanical settled head-of-chain forecasts for CorpusEntityID.
		if ev.Envelope.Stroke != StrokeForecast {
			continue
		}
		author := strings.TrimSpace(ev.Envelope.AuthorEntityID)
		if author == "" || author == CorpusEntityID {
			continue
		}
		if ev.Envelope.Sealed || IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) || IsOwnerPrivateEvent(ev) {
			continue
		}
		if ev.Payload == nil || ev.Payload.Claim == nil || !validProb(ev.Payload.Claim.Probability) {
			continue
		}
		st, settled := snap.Settlements[id]
		if !settled || st.Superseded || st.SettledAt.IsZero() {
			continue
		}
		activeAt := evCreated
		if stAt := st.SettledAt.UTC(); stAt.After(activeAt) {
			activeAt = stAt
		}
		supAt, hasSup := earliestSup[id]
		if hasSup && !supAt.After(activeAt) {
			// Already superseded at or before settlement became visible.
			continue
		}
		y := 0.0
		if st.Verdict == VerdictMet {
			y = 1.0
		}
		d := ev.Payload.Claim.Probability - y
		acc := 1.0 - d*d
		deltas = append(deltas, causalRepDelta{
			at:     activeAt,
			kind:   causalDeltaForecastAdd,
			author: author,
			evID:   id,
			val:    acc,
			w:      1.0,
		})
		if hasSup {
			deltas = append(deltas, causalRepDelta{
				at:     supAt,
				kind:   causalDeltaForecastRemove,
				author: author,
				evID:   id,
				val:    acc,
				w:      1.0,
			})
		}
	}

	sort.Slice(deltas, func(i, j int) bool {
		if !deltas[i].at.Equal(deltas[j].at) {
			return deltas[i].at.Before(deltas[j].at)
		}
		if deltas[i].kind != deltas[j].kind {
			return deltas[i].kind < deltas[j].kind
		}
		return deltas[i].evID < deltas[j].evID
	})
	return deltas
}

// evaluateCausalReputationsBatch evaluates CorpusReputationAt(snap, q.author, q.at)
// for all queries in a single O((|E|+|S|+|Q|) log(|E|+|Q|)) chronological sweep.
func evaluateCausalReputationsBatch(snap *Snapshot, queries []causalRepQuery) map[causalRepQuery]TrustEstimate {
	out := make(map[causalRepQuery]TrustEstimate, len(queries))
	if snap == nil || len(queries) == 0 {
		return out
	}
	// Separate zero-time queries (rare: equivalent to full snap) from causal queries.
	var timed []causalRepQuery
	seen := make(map[causalRepQuery]struct{}, len(queries))
	for _, q := range queries {
		q.author = strings.TrimSpace(q.author)
		if !q.at.IsZero() {
			q.at = q.at.UTC()
		}
		if _, dup := seen[q]; dup {
			continue
		}
		seen[q] = struct{}{}
		if q.at.IsZero() {
			out[q] = CorpusReputation(snap, q.author)
			continue
		}
		timed = append(timed, q)
	}
	if len(timed) == 0 {
		return out
	}

	sort.Slice(timed, func(i, j int) bool {
		if !timed[i].at.Equal(timed[j].at) {
			return timed[i].at.Before(timed[j].at)
		}
		return timed[i].author < timed[j].author
	})

	deltas := buildCausalReputationTimeline(snap)
	states := make(map[string]*causalAuthorState)
	getState := func(author string) *causalAuthorState {
		st := states[author]
		if st == nil {
			st = &causalAuthorState{scores: make(map[scoreDedupeKey]causalScoreObs)}
			states[author] = st
		}
		return st
	}

	dIdx := 0
	for _, q := range timed {
		for dIdx < len(deltas) && deltas[dIdx].at.Before(q.at) {
			d := deltas[dIdx]
			dIdx++
			st := getState(d.author)
			switch d.kind {
			case causalDeltaScore:
				prev, exists := st.scores[d.scoreKey]
				if !exists {
					st.scores[d.scoreKey] = causalScoreObs{
						evCreated: d.evCreated,
						evID:      d.evID,
						val:       d.val,
						w:         d.w,
					}
					st.addObs(d.val, d.w)
				} else if d.evCreated.After(prev.evCreated) || (d.evCreated.Equal(prev.evCreated) && d.evID > prev.evID) {
					st.removeObs(prev.val, prev.w)
					st.scores[d.scoreKey] = causalScoreObs{
						evCreated: d.evCreated,
						evID:      d.evID,
						val:       d.val,
						w:         d.w,
					}
					st.addObs(d.val, d.w)
				}
			case causalDeltaForecastAdd:
				st.addObs(d.val, d.w)
			case causalDeltaForecastRemove:
				st.removeObs(d.val, d.w)
			}
		}
		out[q] = states[q.author].estimate(q.author)
	}
	return out
}

// CorpusAggregateQuery selects one forecast target group to aggregate across
// contributing authors in CorpusAggregateForecast.
type CorpusAggregateQuery struct {
	// ForecastGroup, if non-empty, selects forecasts tagged with
	// "forecast_group:<group>" or "group:<group>".
	ForecastGroup    string        `json:"forecast_group,omitempty"`
	Entities         []string      `json:"entities,omitempty"`
	TargetKind       string        `json:"target_kind,omitempty"`
	Horizon          time.Time     `json:"horizon,omitempty"`
	HorizonTolerance time.Duration `json:"horizon_tolerance,omitempty"`
}

// CorpusForecastContributor holds one author's head-of-chain contribution to a
// corpus aggregate forecast along with its aggregation weight and its R94
// implicit reputation stake computed strictly prior to issue time.
//
// For settled forecast groups, Weight equals StakeAtIssue (issue-time causal
// reputation strictly prior to CreatedAt, zero outcome lookahead). For active
// (unsettled) groups, Weight uses current as-of-now CorpusReputation while
// StakeAtIssue preserves issue-time reputation.
type CorpusForecastContributor struct {
	AuthorEntityID string    `json:"author_entity_id"`
	ForecastID     string    `json:"forecast_id"`
	CreatedAt      time.Time `json:"created_at"`
	Probability    float64   `json:"probability"`
	Weight         float64   `json:"weight"`         // effective trust weight (> 0; 1.0 when NTooSmall)
	StakeAtIssue   float64   `json:"stake_at_issue"` // R94 implicit reputation staked strictly prior to CreatedAt (> 0)
	TrustScore     float64   `json:"trust_score"`    // CorpusReputation.Score used for Weight
	TrustSamples   int       `json:"trust_samples"`  // CorpusReputation.Samples used for Weight
	NTooSmall      bool      `json:"n_too_small"`
	ChainLength    int       `json:"chain_length"`
}

// CorpusAggregateForecastResult is the trust-weighted aggregate forecast for
// one target group from the perspective of corpus:choir (R94-R96).
type CorpusAggregateForecastResult struct {
	CorpusEntityID        string                      `json:"corpus_entity_id"`
	TargetKey             string                      `json:"target_key"`
	ForecastGroup         string                      `json:"forecast_group,omitempty"`
	Entities              []string                    `json:"entities,omitempty"`
	TargetKind            string                      `json:"target_kind,omitempty"`
	Horizon               time.Time                   `json:"horizon,omitempty"`
	WeightedProbability   float64                     `json:"weighted_probability"`
	UnweightedProbability float64                     `json:"unweighted_probability"`
	TotalWeight           float64                     `json:"total_weight"`
	TotalStake            float64                     `json:"total_stake"`
	ContributorCount      int                         `json:"contributor_count"`
	Contributors          []CorpusForecastContributor `json:"contributors,omitempty"`
	Settled               bool                        `json:"settled"`
	SettledAt             time.Time                   `json:"settled_at,omitempty"`
	Outcome               *float64                    `json:"outcome,omitempty"`
	WeightedBrier         *float64                    `json:"weighted_brier,omitempty"`
	UnweightedBrier       *float64                    `json:"unweighted_brier,omitempty"`
}

// CorpusAggregateSeriesSummary holds the corpus-wide trust-weighted aggregate
// forecast series and top-level Corpus Brier Skill over settled outcomes (R95-R96).
type CorpusAggregateSeriesSummary struct {
	CorpusEntityID      string                          `json:"corpus_entity_id"`
	TotalGroups         int                             `json:"total_groups"`
	ActiveGroups        int                             `json:"active_groups"`
	SettledGroups       int                             `json:"settled_groups"`
	ActiveChains        int                             `json:"active_chains"`
	TotalStake          float64                         `json:"total_stake"`
	BaseRate            float64                         `json:"base_rate"`
	CorpusBrier         float64                         `json:"corpus_brier"`
	UnweightedBrier     float64                         `json:"unweighted_brier"`
	BaseRateBrier       float64                         `json:"base_rate_brier"`
	SkillOverBase       float64                         `json:"skill_over_base"`       // BaseRateBrier - CorpusBrier (>0 beats base rate)
	SkillOverUnweighted float64                         `json:"skill_over_unweighted"` // UnweightedBrier - CorpusBrier (>0 beats unweighted mean)
	Groups              []CorpusAggregateForecastResult `json:"groups,omitempty"`
}

func extractForecastGroupTag(tags []string) string {
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, forecastGroupTagPrefix) {
			if v := strings.TrimSpace(strings.TrimPrefix(t, forecastGroupTagPrefix)); v != "" {
				return v
			}
		}
		if strings.HasPrefix(t, shortForecastGroupTagPrefix) {
			if v := strings.TrimSpace(strings.TrimPrefix(t, shortForecastGroupTagPrefix)); v != "" {
				return v
			}
		}
	}
	return ""
}

func forecastTargetKey(ev Event) (key, group string, entities []string, targetKind string, horizon time.Time) {
	entities = normalizeIDs(ev.Envelope.JoinedEntities)
	if ev.Payload != nil && ev.Payload.Claim != nil {
		targetKind = strings.TrimSpace(ev.Payload.Claim.TargetKind)
	}
	horizon = ev.EffectiveHorizon()
	group = extractForecastGroupTag(ev.Envelope.TopicTags)
	if group != "" {
		return "group:" + group, group, entities, targetKind, horizon
	}
	hStr := ""
	if !horizon.IsZero() {
		hStr = horizon.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	key = fmt.Sprintf("entities=%s|kind=%s|horizon=%s", strings.Join(entities, ","), targetKind, hStr)
	return key, "", entities, targetKind, horizon
}

func isEligibleAggregateForecast(ev Event, superseded map[string]bool, snap *Snapshot, now time.Time) bool {
	if ev.Envelope.Stroke != StrokeForecast || ev.Envelope.BackingKind != BackingClaim {
		return false
	}
	if strings.TrimSpace(ev.Envelope.AuthorEntityID) == "" {
		return false
	}
	if ev.Envelope.Sealed || ev.Payload == nil || ev.Payload.Claim == nil {
		return false
	}
	if !validProb(ev.Payload.Claim.Probability) {
		return false
	}
	if IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) {
		return false
	}
	if superseded[ev.Envelope.ID] {
		return false
	}
	if st, settled := snap.Settlements[ev.Envelope.ID]; settled && st.Superseded {
		return false
	}
	if !now.IsZero() && !ev.Envelope.CreatedAt.IsZero() && ev.Envelope.CreatedAt.After(now.UTC()) {
		return false
	}
	return true
}

func forecastChainLength(snap *Snapshot, head Event) int {
	if snap == nil {
		return 1
	}
	visited := map[string]bool{head.Envelope.ID: true}
	length := 1
	cur := head
	for {
		prevID := strings.TrimSpace(cur.Envelope.SupersedesEventID)
		if prevID == "" || visited[prevID] {
			break
		}
		prev, ok := snap.Events[prevID]
		if !ok {
			break
		}
		visited[prevID] = true
		length++
		cur = prev
	}
	return length
}

func queryMatchesForecast(q CorpusAggregateQuery, ev Event) bool {
	if grp := strings.TrimSpace(q.ForecastGroup); grp != "" {
		if extractForecastGroupTag(ev.Envelope.TopicTags) != grp {
			return false
		}
	}
	if len(q.Entities) > 0 {
		want := normalizeIDs(q.Entities)
		got := normalizeIDs(ev.Envelope.JoinedEntities)
		if len(want) != len(got) {
			return false
		}
		for i := range want {
			if want[i] != got[i] {
				return false
			}
		}
	}
	if tk := strings.TrimSpace(q.TargetKind); tk != "" {
		gotTK := ""
		if ev.Payload != nil && ev.Payload.Claim != nil {
			gotTK = strings.TrimSpace(ev.Payload.Claim.TargetKind)
		}
		if gotTK != tk {
			return false
		}
	}
	if !q.Horizon.IsZero() {
		evH := ev.EffectiveHorizon()
		if evH.IsZero() {
			return false
		}
		diff := evH.Sub(q.Horizon.UTC())
		if diff < 0 {
			diff = -diff
		}
		tol := q.HorizonTolerance
		if tol < 0 {
			tol = 0
		}
		if tol == 0 {
			if !evH.Truncate(time.Second).Equal(q.Horizon.UTC().Truncate(time.Second)) {
				return false
			}
		} else if diff > tol {
			return false
		}
	}
	return true
}

func dedupeHeadsByAuthor(heads []Event) ([]string, map[string]Event) {
	byAuthor := make(map[string]Event, len(heads))
	for _, ev := range heads {
		author := strings.TrimSpace(ev.Envelope.AuthorEntityID)
		prev, exists := byAuthor[author]
		if !exists || ev.Envelope.CreatedAt.After(prev.Envelope.CreatedAt) ||
			(ev.Envelope.CreatedAt.Equal(prev.Envelope.CreatedAt) && ev.Envelope.ID > prev.Envelope.ID) {
			byAuthor[author] = ev
		}
	}
	authors := make([]string, 0, len(byAuthor))
	for a := range byAuthor {
		authors = append(authors, a)
	}
	sort.Strings(authors)
	return authors, byAuthor
}

func aggregateGroupForecasts(
	asOfSnap *Snapshot,
	targetKey, forecastGroup string,
	entities []string,
	targetKind string,
	horizon time.Time,
	authors []string,
	byAuthor map[string]Event,
	repNowCache map[string]TrustEstimate,
	repAtIssueLookup func(author string, at time.Time) TrustEstimate,
) CorpusAggregateForecastResult {
	res := CorpusAggregateForecastResult{
		CorpusEntityID: CorpusEntityID,
		TargetKey:      targetKey,
		ForecastGroup:  forecastGroup,
		Entities:       entities,
		TargetKind:     targetKind,
		Horizon:        horizon,
	}
	if len(authors) == 0 {
		return res
	}

	// Determine group settlement first so settled groups strictly use causal
	// issue-time weights (zero outcome lookahead), while active groups use
	// live as-of-now reputation weights.
	allSettled := true
	var latestSettledAt time.Time
	metVotes, lapsedVotes := 0, 0
	var lastVerdict SettlementVerdict
	for _, author := range authors {
		ev := byAuthor[author]
		st, settled := asOfSnap.Settlements[ev.Envelope.ID]
		if !settled {
			allSettled = false
			continue
		}
		if st.SettledAt.After(latestSettledAt) {
			latestSettledAt = st.SettledAt
		}
		if st.Verdict == VerdictMet {
			metVotes++
		} else {
			lapsedVotes++
		}
		lastVerdict = st.Verdict
	}

	var weightedSum, unweightedSum, totalW, totalStake float64
	res.Contributors = make([]CorpusForecastContributor, 0, len(authors))
	for _, author := range authors {
		ev := byAuthor[author]
		p := ev.Payload.Claim.Probability

		// R94 implicit reputation staking: strictly prior to fc.Envelope.CreatedAt.
		repAtIssue := repAtIssueLookup(author, ev.Envelope.CreatedAt)
		stake := effectiveCorpusWeight(repAtIssue)

		var repUsed TrustEstimate
		var w float64
		if allSettled {
			// Settled group: strictly causal issue-time weight (zero outcome lookahead).
			repUsed = repAtIssue
			w = stake
		} else {
			// Active (unsettled) group: current as-of-now CorpusReputation weight.
			repNow, cached := repNowCache[author]
			if !cached {
				repNow = CorpusReputation(asOfSnap, author)
				repNowCache[author] = repNow
			}
			repUsed = repNow
			w = effectiveCorpusWeight(repNow)
		}

		weightedSum += w * p
		unweightedSum += p
		totalW += w
		totalStake += stake

		res.Contributors = append(res.Contributors, CorpusForecastContributor{
			AuthorEntityID: author,
			ForecastID:     ev.Envelope.ID,
			CreatedAt:      ev.Envelope.CreatedAt,
			Probability:    p,
			Weight:         w,
			StakeAtIssue:   stake,
			TrustScore:     repUsed.Score,
			TrustSamples:   repUsed.Samples,
			NTooSmall:      repUsed.NTooSmall,
			ChainLength:    forecastChainLength(asOfSnap, ev),
		})
	}

	res.ContributorCount = len(res.Contributors)
	res.TotalWeight = totalW
	res.TotalStake = totalStake
	if totalW > 0 {
		res.WeightedProbability = weightedSum / totalW
	}
	if res.ContributorCount > 0 {
		res.UnweightedProbability = unweightedSum / float64(res.ContributorCount)
	}

	if allSettled && res.ContributorCount > 0 {
		res.Settled = true
		res.SettledAt = latestSettledAt
		y := resolveGroupOutcome(metVotes, lapsedVotes, lastVerdict)
		wb := (res.WeightedProbability - y) * (res.WeightedProbability - y)
		ub := (res.UnweightedProbability - y) * (res.UnweightedProbability - y)
		res.Outcome = &y
		res.WeightedBrier = &wb
		res.UnweightedBrier = &ub
	}
	return res
}

// CorpusAggregateForecast computes the trust-weighted aggregate forecast for
// one target group identified by query purely from snap as of now (Laws L1/L5,
// R94-R96). Sealed, owner-private, capture-compression, and superseded events
// are excluded; NTooSmall authors are held at neutral weight 1.0; each
// contributor's StakeAtIssue is computed strictly prior to CreatedAt. Settled
// groups weight strictly by causal issue-time reputation (zero lookahead);
// active groups weight by as-of-now CorpusReputation.
func CorpusAggregateForecast(snap *Snapshot, query CorpusAggregateQuery, now time.Time) CorpusAggregateForecastResult {
	asOfSnap := snapshotAtOrBefore(snap, now)
	if asOfSnap == nil {
		return CorpusAggregateForecastResult{CorpusEntityID: CorpusEntityID}
	}
	superseded := buildSupersededMap(asOfSnap)

	var matched []Event
	for _, ev := range asOfSnap.Events {
		if !isEligibleAggregateForecast(ev, superseded, asOfSnap, now) {
			continue
		}
		if !queryMatchesForecast(query, ev) {
			continue
		}
		matched = append(matched, ev)
	}
	if len(matched) == 0 {
		return CorpusAggregateForecastResult{
			CorpusEntityID: CorpusEntityID,
			ForecastGroup:  strings.TrimSpace(query.ForecastGroup),
			Entities:       normalizeIDs(query.Entities),
			TargetKind:     strings.TrimSpace(query.TargetKind),
			Horizon:        query.Horizon.UTC(),
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].Envelope.ID < matched[j].Envelope.ID
	})
	key, grp, ents, tk, h := forecastTargetKey(matched[0])
	if qg := strings.TrimSpace(query.ForecastGroup); qg != "" {
		grp = qg
		key = "group:" + qg
	}
	authors, byAuthor := dedupeHeadsByAuthor(matched)
	queries := make([]causalRepQuery, 0, len(authors))
	for _, a := range authors {
		queries = append(queries, causalRepQuery{author: a, at: byAuthor[a].Envelope.CreatedAt})
	}
	issueReps := evaluateCausalReputationsBatch(snap, queries)
	repNowCache := make(map[string]TrustEstimate)
	return aggregateGroupForecasts(asOfSnap, key, grp, ents, tk, h, authors, byAuthor, repNowCache, func(author string, at time.Time) TrustEstimate {
		q := causalRepQuery{author: strings.TrimSpace(author), at: at}
		if !q.at.IsZero() {
			q.at = q.at.UTC()
		}
		return issueReps[q]
	})
}

// CorpusAggregateSeries groups all eligible head-of-chain forecasts in snap as
// of now by target key in a single linear chronological sweep, computes
// trust-weighted aggregate forecasts and R94 implicit reputation stakes per
// group (using strictly causal issue-time weights for settled groups and
// as-of-now weights for active groups), and computes top-level Corpus Brier
// Skill against both the base rate and the unweighted mean (Laws L1/L5, R94-R96).
func CorpusAggregateSeries(snap *Snapshot, now time.Time) CorpusAggregateSeriesSummary {
	out := CorpusAggregateSeriesSummary{
		CorpusEntityID: CorpusEntityID,
	}
	asOfSnap := snapshotAtOrBefore(snap, now)
	if asOfSnap == nil {
		return out
	}
	superseded := buildSupersededMap(asOfSnap)

	type groupBucket struct {
		key        string
		group      string
		entities   []string
		targetKind string
		horizon    time.Time
		events     []Event
		authors    []string
		byAuthor   map[string]Event
	}
	buckets := make(map[string]*groupBucket)
	for _, ev := range asOfSnap.Events {
		if !isEligibleAggregateForecast(ev, superseded, asOfSnap, now) {
			continue
		}
		key, grp, ents, tk, h := forecastTargetKey(ev)
		b := buckets[key]
		if b == nil {
			b = &groupBucket{
				key:        key,
				group:      grp,
				entities:   ents,
				targetKind: tk,
				horizon:    h,
			}
			buckets[key] = b
		}
		b.events = append(b.events, ev)
	}
	if len(buckets) == 0 {
		return out
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Deduplicate authors per group and collect all causal issue-time reputation
	// queries for a single O((|E|+|S|+|Q|) log(|E|+|Q|)) chronological sweep.
	var repQueries []causalRepQuery
	for _, k := range keys {
		b := buckets[k]
		b.authors, b.byAuthor = dedupeHeadsByAuthor(b.events)
		for _, a := range b.authors {
			repQueries = append(repQueries, causalRepQuery{
				author: a,
				at:     b.byAuthor[a].Envelope.CreatedAt,
			})
		}
	}
	issueReps := evaluateCausalReputationsBatch(snap, repQueries)
	repAtIssueLookup := func(author string, at time.Time) TrustEstimate {
		q := causalRepQuery{author: strings.TrimSpace(author), at: at}
		if !q.at.IsZero() {
			q.at = q.at.UTC()
		}
		return issueReps[q]
	}

	repNowCache := make(map[string]TrustEstimate)
	groups := make([]CorpusAggregateForecastResult, 0, len(keys))
	var weightedBrierSum, unweightedBrierSum float64
	var settledOutcomes []float64
	metCount := 0

	for _, k := range keys {
		b := buckets[k]
		g := aggregateGroupForecasts(asOfSnap, b.key, b.group, b.entities, b.targetKind, b.horizon, b.authors, b.byAuthor, repNowCache, repAtIssueLookup)
		if g.ContributorCount == 0 {
			continue
		}
		groups = append(groups, g)
		out.TotalStake += g.TotalStake
		if g.Settled && g.Outcome != nil && g.WeightedBrier != nil && g.UnweightedBrier != nil {
			out.SettledGroups++
			weightedBrierSum += *g.WeightedBrier
			unweightedBrierSum += *g.UnweightedBrier
			settledOutcomes = append(settledOutcomes, *g.Outcome)
			if *g.Outcome >= 0.5 {
				metCount++
			}
		} else {
			out.ActiveGroups++
			out.ActiveChains += g.ContributorCount
		}
	}

	// Deterministic chronological ordering: earliest horizon first, then target key.
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].Horizon.Equal(groups[j].Horizon) {
			return groups[i].Horizon.Before(groups[j].Horizon)
		}
		return groups[i].TargetKey < groups[j].TargetKey
	})

	out.TotalGroups = len(groups)
	out.Groups = groups
	if out.SettledGroups > 0 {
		n := float64(out.SettledGroups)
		out.BaseRate = float64(metCount) / n
		out.CorpusBrier = weightedBrierSum / n
		out.UnweightedBrier = unweightedBrierSum / n
		var baseBrierSum float64
		for _, y := range settledOutcomes {
			d := out.BaseRate - y
			baseBrierSum += d * d
		}
		out.BaseRateBrier = baseBrierSum / n
		out.SkillOverBase = out.BaseRateBrier - out.CorpusBrier
		out.SkillOverUnweighted = out.UnweightedBrier - out.CorpusBrier
	}
	return out
}

// LearnedCarryWeightResult holds the pure L1/L5 derived carry-vs-exercise
// weight fitted over settled external forecast chains (R93, R97).
//
// HeldOutLoss and DefaultLoss are evaluated strictly out-of-sample via
// chronological prequential online evaluation over the post-warmup suffix
// (for each held-out group g, weight w_g is selected using ONLY groups whose
// non-zero SettledAt is strictly prior to g.earliestCreated, then scored on g).
// CarryWeight is the final grid-fitted weight over all settled groups for use
// on future forecasts.
type LearnedCarryWeightResult struct {
	CarryWeight float64 `json:"carry_weight"`
	Learned     bool    `json:"learned"`
	SampleCount int     `json:"sample_count"`
	GroupCount  int     `json:"group_count"`
	HeldOutLoss float64 `json:"held_out_loss"`
	DefaultLoss float64 `json:"default_loss"`
	GridPoints  int     `json:"grid_points"`
}

// carryChainStats summarizes one valid settled forecast chain plus its
// precomputed weight-independent causal prior sufficient statistics for O(K*C)
// linear grid search in LearnCarryWeight.
type carryChainStats struct {
	headID              string
	author              string
	targetKey           string
	firstCreated        time.Time
	settledAt           time.Time
	horizon             time.Time
	outcome             float64
	carryProb           float64 // time-weighted mean probability over [spanStart, horizon]
	exerciseProb        float64 // terminal probability at head
	carryAcc            float64 // CarryScore in [0,1]
	exerciseAcc         float64 // ExerciseScore in [0,1]
	priorCount          int     // settled prior chains for author with 0 < settledAt < group.earliestCreated
	priorCarryAccSum    float64
	priorExerciseAccSum float64
}

// reconstructEligibleChain walks an R92 supersession chain from head back to
// its oldest ancestor, returning (chain oldest->newest, true) only if every
// link exists, is unsealed, unprivate, non-capture-compression, has a valid
// probability, has monotone timestamps, and is cycle-free.
func reconstructEligibleChain(snap *Snapshot, head Event) ([]Event, bool) {
	var chain []Event
	visited := make(map[string]bool)
	cur := head
	for {
		if visited[cur.Envelope.ID] {
			return nil, false
		}
		visited[cur.Envelope.ID] = true
		if cur.Envelope.Stroke != StrokeForecast || cur.Envelope.BackingKind != BackingClaim {
			return nil, false
		}
		if cur.Envelope.Sealed || cur.Payload == nil || cur.Payload.Claim == nil {
			return nil, false
		}
		if !validProb(cur.Payload.Claim.Probability) {
			return nil, false
		}
		if IsOwnerPrivateEvent(cur) || IsCaptureCompressionEvent(cur) || IsBeatStructuralEvent(cur) {
			return nil, false
		}
		chain = append(chain, cur)
		prevID := strings.TrimSpace(cur.Envelope.SupersedesEventID)
		if prevID == "" {
			break
		}
		prev, ok := snap.Events[prevID]
		if !ok {
			return nil, false
		}
		cur = prev
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	for i := 1; i < len(chain); i++ {
		if chain[i].Envelope.CreatedAt.Before(chain[i-1].Envelope.CreatedAt) {
			return nil, false
		}
	}
	return chain, true
}

func computeChainCarryProb(chain []Event, spanStart, horizon time.Time) float64 {
	if len(chain) == 0 {
		return 0.5
	}
	if spanStart.IsZero() || spanStart.After(chain[0].Envelope.CreatedAt) {
		spanStart = chain[0].Envelope.CreatedAt
	} else {
		spanStart = spanStart.UTC()
	}
	totalDur := horizon.Sub(spanStart).Seconds()
	if totalDur <= 0 {
		return chain[len(chain)-1].Payload.Claim.Probability
	}
	var weighted float64
	cursor := spanStart
	if chain[0].Envelope.CreatedAt.After(cursor) {
		end := chain[0].Envelope.CreatedAt
		if end.After(horizon) {
			end = horizon
		}
		if dt := end.Sub(cursor).Seconds(); dt > 0 {
			weighted += dt * 0.5
			cursor = end
		}
	}
	for i, ev := range chain {
		segEnd := horizon
		if i+1 < len(chain) && chain[i+1].Envelope.CreatedAt.Before(segEnd) {
			segEnd = chain[i+1].Envelope.CreatedAt
		}
		if segEnd.After(cursor) {
			dt := segEnd.Sub(cursor).Seconds()
			weighted += dt * ev.Payload.Claim.Probability
			cursor = segEnd
		}
	}
	return weighted / totalDur
}

func pickBestCarryGridIndex(losses []float64) int {
	const tieEps = 1e-12
	defaultIdx := carryWeightGridSteps / 2
	bestIdx := defaultIdx
	bestLoss := losses[defaultIdx]
	for i, loss := range losses {
		w := float64(i) / float64(carryWeightGridSteps)
		bestW := float64(bestIdx) / float64(carryWeightGridSteps)
		if loss < bestLoss-tieEps {
			bestLoss = loss
			bestIdx = i
		} else if math.Abs(loss-bestLoss) <= tieEps {
			distNew := math.Abs(w - DefaultCarryWeight)
			distBest := math.Abs(bestW - DefaultCarryWeight)
			if distNew < distBest-tieEps || (math.Abs(distNew-distBest) <= tieEps && w < bestW) {
				bestIdx = i
				bestLoss = loss
			}
		}
	}
	return bestIdx
}

// LearnCarryWeight fits the optimal carry-vs-exercise weight in [0, 1] by
// deterministic 21-point grid search (0.00, 0.05, ..., 1.00) over settled
// external forecast chains (R93, R97) in O(C log C + K*C) time. Pure L1/L5
// function of Snapshot: recomputable offline from /api/worldmachine/replay.
//
// Evaluation protocol:
//   - HeldOutLoss and DefaultLoss are genuinely out-of-sample, computed by
//     chronological prequential evaluation over the post-warmup suffix: for each
//     held-out group g, w_g minimizes cumulative Brier loss ONLY over strictly
//     prior settled groups (non-zero SettledAt < g.earliestCreated; zero
//     SettledAt is never treated as prior), and g is scored with w_g vs 0.5.
//   - CarryWeight is fit over all eligible settled groups with deterministic
//     tie-breaking toward 0.5.
//   - Excludes ScoreSelf, capture-compression, owner-private, sealed/claimless,
//     and superseded links. Falls back to 0.5 (Learned=false) when fewer than
//     MinCarryLearnSamples chains or fewer than 2 distinct settled groups exist.
func LearnCarryWeight(snap *Snapshot, now time.Time) LearnedCarryWeightResult {
	gridCount := carryWeightGridSteps + 1
	res := LearnedCarryWeightResult{
		CarryWeight: DefaultCarryWeight,
		Learned:     false,
		GridPoints:  gridCount,
	}
	asOfSnap := snapshotAtOrBefore(snap, now)
	if asOfSnap == nil {
		return res
	}
	superseded := buildSupersededMap(asOfSnap)

	type rawChain struct {
		head      Event
		chain     []Event
		targetKey string
		settledAt time.Time
		horizon   time.Time
		verdict   SettlementVerdict
		outcome   float64
	}
	type settledGroup struct {
		targetKey       string
		earliestCreated time.Time
		settledAt       time.Time
		horizon         time.Time
		outcome         float64
		chains          []carryChainStats
	}

	rawByGroup := make(map[string][]rawChain)
	for id, ev := range asOfSnap.Events {
		if !isEligibleAggregateForecast(ev, superseded, asOfSnap, now) {
			continue
		}
		st, settled := asOfSnap.Settlements[id]
		if !settled || st.Superseded {
			continue
		}
		chain, ok := reconstructEligibleChain(asOfSnap, ev)
		if !ok {
			continue
		}
		key, _, _, _, horizon := forecastTargetKey(ev)
		y := 0.0
		if st.Verdict == VerdictMet {
			y = 1.0
		}
		rawByGroup[key] = append(rawByGroup[key], rawChain{
			head:      ev,
			chain:     chain,
			targetKey: key,
			settledAt: st.SettledAt,
			horizon:   horizon,
			verdict:   st.Verdict,
			outcome:   y,
		})
	}

	var groups []settledGroup
	totalChains := 0
	for key, items := range rawByGroup {
		// Keep latest settled head per author in each group.
		byAuthor := make(map[string]rawChain, len(items))
		for _, item := range items {
			author := strings.TrimSpace(item.head.Envelope.AuthorEntityID)
			prev, exists := byAuthor[author]
			if !exists || item.head.Envelope.CreatedAt.After(prev.head.Envelope.CreatedAt) ||
				(item.head.Envelope.CreatedAt.Equal(prev.head.Envelope.CreatedAt) && item.head.Envelope.ID > prev.head.Envelope.ID) {
				byAuthor[author] = item
			}
		}
		authors := make([]string, 0, len(byAuthor))
		for a := range byAuthor {
			authors = append(authors, a)
		}
		sort.Strings(authors)

		var spanStart, latestSettled, groupHorizon time.Time
		metVotes, lapsedVotes := 0, 0
		var lastVerdict SettlementVerdict
		for _, a := range authors {
			rc := byAuthor[a]
			firstT := rc.chain[0].Envelope.CreatedAt
			if spanStart.IsZero() || (!firstT.IsZero() && firstT.Before(spanStart)) {
				spanStart = firstT
			}
			if rc.settledAt.After(latestSettled) {
				latestSettled = rc.settledAt
			}
			if groupHorizon.IsZero() || rc.horizon.Before(groupHorizon) {
				groupHorizon = rc.horizon
			}
			if rc.verdict == VerdictMet {
				metVotes++
			} else {
				lapsedVotes++
			}
			lastVerdict = rc.verdict
		}

		sg := settledGroup{
			targetKey:       key,
			earliestCreated: spanStart,
			settledAt:       latestSettled,
			horizon:         groupHorizon,
			outcome:         resolveGroupOutcome(metVotes, lapsedVotes, lastVerdict),
		}
		for _, a := range authors {
			rc := byAuthor[a]
			ce, err := CarryExerciseScore(asOfSnap, rc.head.Envelope.ID, spanStart, DefaultCarryWeight)
			if err != nil {
				continue
			}
			sg.chains = append(sg.chains, carryChainStats{
				headID:       rc.head.Envelope.ID,
				author:       a,
				targetKey:    key,
				firstCreated: rc.chain[0].Envelope.CreatedAt,
				settledAt:    rc.settledAt,
				horizon:      rc.horizon,
				outcome:      rc.outcome,
				carryProb:    computeChainCarryProb(rc.chain, spanStart, rc.horizon),
				exerciseProb: rc.head.Payload.Claim.Probability,
				carryAcc:     ce.CarryScore,
				exerciseAcc:  ce.ExerciseScore,
			})
		}
		if len(sg.chains) > 0 {
			totalChains += len(sg.chains)
			groups = append(groups, sg)
		}
	}

	res.SampleCount = totalChains
	res.GroupCount = len(groups)
	if totalChains < MinCarryLearnSamples || len(groups) < 2 {
		return res
	}

	// Sort groups chronologically by settledAt ascending (non-zero settledAt first).
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].settledAt.Equal(groups[j].settledAt) {
			return groups[i].settledAt.Before(groups[j].settledAt)
		}
		if !groups[i].horizon.Equal(groups[j].horizon) {
			return groups[i].horizon.Before(groups[j].horizon)
		}
		return groups[i].targetKey < groups[j].targetKey
	})

	// Build chronological issue order for causal two-pointer sweeps.
	issueOrder := make([]int, len(groups))
	for i := range groups {
		issueOrder[i] = i
	}
	sort.Slice(issueOrder, func(i, j int) bool {
		gi, gj := groups[issueOrder[i]], groups[issueOrder[j]]
		if !gi.earliestCreated.Equal(gj.earliestCreated) {
			return gi.earliestCreated.Before(gj.earliestCreated)
		}
		if !gi.settledAt.Equal(gj.settledAt) {
			return gi.settledAt.Before(gj.settledAt)
		}
		return gi.targetKey < gj.targetKey
	})

	// Step A: Precompute weight-independent causal prior sufficient statistics
	// (priorCount, priorCarryAccSum, priorExerciseAccSum) for every chain in ONE
	// O(C log C) two-pointer sweep. Zero settledAt or zero earliestCreated is
	// NEVER treated as prior (fails closed against lookahead).
	type authorRunning struct {
		count          int
		carryAccSum    float64
		exerciseAccSum float64
	}
	running := make(map[string]*authorRunning)
	priorGroupPtr := 0
	for _, gi := range issueOrder {
		g := &groups[gi]
		if !g.earliestCreated.IsZero() {
			for priorGroupPtr < len(groups) {
				pg := &groups[priorGroupPtr]
				if pg.settledAt.IsZero() {
					priorGroupPtr++
					continue
				}
				if !pg.settledAt.Before(g.earliestCreated) {
					break
				}
				for _, prev := range pg.chains {
					if prev.settledAt.IsZero() {
						continue
					}
					ar := running[prev.author]
					if ar == nil {
						ar = &authorRunning{}
						running[prev.author] = ar
					}
					ar.count++
					ar.carryAccSum += prev.carryAcc
					ar.exerciseAccSum += prev.exerciseAcc
				}
				priorGroupPtr++
			}
			for ci := range g.chains {
				if ar := running[g.chains[ci].author]; ar != nil {
					g.chains[ci].priorCount = ar.count
					g.chains[ci].priorCarryAccSum = ar.carryAccSum
					g.chains[ci].priorExerciseAccSum = ar.exerciseAccSum
				}
			}
		}
	}

	// Step B: Compute per-group Brier loss for all 21 grid weights in O(K * C).
	const priorWeight = 2.0
	groupLoss := make([][]float64, gridCount)
	totalLoss := make([]float64, gridCount)
	for wi := 0; wi < gridCount; wi++ {
		w := float64(wi) / float64(carryWeightGridSteps)
		losses := make([]float64, len(groups))
		var sum float64
		for gi, g := range groups {
			var wProbSum, wTotal float64
			for _, ch := range g.chains {
				repWeight := 1.0
				if ch.priorCount >= MinTrustSamples {
					scoreSum := w*ch.priorCarryAccSum + (1.0-w)*ch.priorExerciseAccSum
					shrunkMean := (scoreSum + priorWeight*0.5) / (float64(ch.priorCount) + priorWeight)
					repWeight = math.Exp(2.0 * (shrunkMean - 0.5))
				}
				pEff := w*ch.carryProb + (1.0-w)*ch.exerciseProb
				wProbSum += repWeight * pEff
				wTotal += repWeight
			}
			pHat := 0.5
			if wTotal > 0 {
				pHat = wProbSum / wTotal
			}
			d := pHat - g.outcome
			l := d * d
			losses[gi] = l
			sum += l
		}
		groupLoss[wi] = losses
		totalLoss[wi] = sum
	}

	// Step C: Genuine out-of-sample chronological prequential evaluation over
	// the post-warmup suffix in O(G log G + K * G). At each held-out group gi,
	// w_gi is chosen strictly from already-settled prior groups (non-zero
	// settledAt < gi.earliestCreated), never peeking at gi or future groups.
	warmup := len(groups) / 3
	if warmup < 1 {
		warmup = 1
	}
	defaultIdx := carryWeightGridSteps / 2
	cumPriorLoss := make([]float64, gridCount)
	priorSettledCount := 0
	settledPtr := 0
	var heldOutLossSum, defaultLossSum float64
	heldOutN := 0

	for pos, gi := range issueOrder {
		g := groups[gi]
		if !g.earliestCreated.IsZero() {
			for settledPtr < len(groups) {
				pg := groups[settledPtr]
				if pg.settledAt.IsZero() {
					settledPtr++
					continue
				}
				if !pg.settledAt.Before(g.earliestCreated) {
					break
				}
				for wi := 0; wi < gridCount; wi++ {
					cumPriorLoss[wi] += groupLoss[wi][settledPtr]
				}
				priorSettledCount++
				settledPtr++
			}
		}
		if pos < warmup {
			continue
		}
		chosenIdx := defaultIdx
		if priorSettledCount > 0 {
			chosenIdx = pickBestCarryGridIndex(cumPriorLoss)
		}
		heldOutLossSum += groupLoss[chosenIdx][gi]
		defaultLossSum += groupLoss[defaultIdx][gi]
		heldOutN++
	}

	bestIdx := pickBestCarryGridIndex(totalLoss)
	res.CarryWeight = float64(bestIdx) / float64(carryWeightGridSteps)
	res.Learned = true
	if heldOutN > 0 {
		res.HeldOutLoss = heldOutLossSum / float64(heldOutN)
		res.DefaultLoss = defaultLossSum / float64(heldOutN)
	}
	return res
}
