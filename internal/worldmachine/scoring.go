package worldmachine

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// ScoreDifference summarizes the R35-R38 self-vs-external score difference on
// one forecast, keyed by desk entity ID (abstracting over model IDs).
type ScoreDifference struct {
	ForecastEventID  string                     `json:"forecast_event_id"`
	DeskEntityID     string                     `json:"desk_entity_id"`
	SelfCount        int                        `json:"self_count"`
	ExternalCount    int                        `json:"external_count"`
	SelfMean         float64                    `json:"self_mean"`
	ExternalMean     float64                    `json:"external_mean"`
	SignedDifference float64                    `json:"signed_difference"` // SelfMean - ExternalMean
	AbsDifference    float64                    `json:"abs_difference"`
	ByDirection      map[ScoreDirection]float64 `json:"by_direction,omitempty"`
	MechanicalBrier  *float64                   `json:"mechanical_brier,omitempty"`
}

type scoreDedupeKey struct {
	scorer     string
	forecastID string
	direction  ScoreDirection
}

// latestValidatedScores returns at most one authenticated score event per
// (scorer, forecast, direction), keeping the chronologically newest (tie-broken
// by event ID). Scorer is always taken from ev.Envelope.AuthorEntityID so no
// payload can impersonate a third-party scorer (Law L8 / B3), and duplicate
// score spam by one scorer on one forecast cannot inflate N (N2).
func latestValidatedScores(snap *Snapshot) []Event {
	if d := snap.derivedFor(); d != nil {
		return d.getScores(snap)
	}
	return computeLatestValidatedScores(snap)
}

func computeLatestValidatedScores(snap *Snapshot) []Event {
	events, _ := computeLatestValidatedScoresWithOrphans(snap)
	return events
}

// computeLatestValidatedScoresWithOrphans also returns the ids that scores
// point at and snap does not hold.
func computeLatestValidatedScoresWithOrphans(snap *Snapshot) ([]Event, map[string]struct{}) {
	if snap == nil {
		return nil, nil
	}
	var orphans map[string]struct{}
	latest := make(map[scoreDedupeKey]Event)
	for _, ev := range snap.Events {
		if ev.Envelope.BackingKind != BackingEvents || ev.Payload == nil || ev.Payload.Score == nil {
			continue
		}
		sc := ev.Payload.Score
		scorer := strings.TrimSpace(ev.Envelope.AuthorEntityID)
		if scorer == "" || strings.TrimSpace(sc.ScorerEntityID) != scorer {
			continue
		}
		fc, ok := snap.Events[sc.ForecastEventID]
		if !ok {
			if orphans == nil {
				orphans = make(map[string]struct{})
			}
			orphans[sc.ForecastEventID] = struct{}{}
			continue
		}
		if fc.Envelope.Stroke != StrokeForecast && fc.Envelope.Stroke != StrokeLesson {
			continue
		}
		if sc.Direction == ScoreSelf && scorer != fc.Envelope.AuthorEntityID {
			continue
		}
		if sc.Direction.IsExternal() {
			if scorer == fc.Envelope.AuthorEntityID || scorer == strings.TrimSpace(sc.SubjectEntityID) {
				continue
			}
		}
		k := scoreDedupeKey{scorer: scorer, forecastID: sc.ForecastEventID, direction: sc.Direction}
		prev, exists := latest[k]
		if !exists || ev.Envelope.CreatedAt.After(prev.Envelope.CreatedAt) ||
			(ev.Envelope.CreatedAt.Equal(prev.Envelope.CreatedAt) && ev.Envelope.ID > prev.Envelope.ID) {
			latest[k] = ev
		}
	}
	out := make([]Event, 0, len(latest))
	for _, ev := range latest {
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Envelope.ID < out[j].Envelope.ID
	})
	return out, orphans
}

// SelfVsExternalDifference computes the R37 self-vs-external difference signal
// on forecastID purely from snap (Law L1, L5).
func SelfVsExternalDifference(snap *Snapshot, forecastID string) (ScoreDifference, error) {
	if snap == nil {
		return ScoreDifference{}, fmt.Errorf("%w: nil snapshot", ErrInvalidInput)
	}
	fc, ok := snap.Events[forecastID]
	if !ok {
		return ScoreDifference{}, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastID)
	}
	out := ScoreDifference{
		ForecastEventID: forecastID,
		DeskEntityID:    fc.Envelope.AuthorEntityID,
		ByDirection:     make(map[ScoreDirection]float64),
	}

	dirSum := make(map[ScoreDirection]float64)
	dirWeight := make(map[ScoreDirection]float64)
	var selfSum, selfW, extSum, extW float64
	for _, ev := range latestValidatedScores(snap) {
		sc := ev.Payload.Score
		if sc.ForecastEventID != forecastID {
			continue
		}
		w := sc.Weight
		if w <= 0 {
			w = 1.0
		}
		if sc.Direction == ScoreSelf {
			dirSum[sc.Direction] += sc.Value * w
			dirWeight[sc.Direction] += w
			selfSum += sc.Value * w
			selfW += w
			out.SelfCount++
		} else if sc.Direction.IsExternal() {
			dirSum[sc.Direction] += sc.Value * w
			dirWeight[sc.Direction] += w
			extSum += sc.Value * w
			extW += w
			out.ExternalCount++
		}
	}
	for dir, sum := range dirSum {
		if dirWeight[dir] > 0 {
			out.ByDirection[dir] = sum / dirWeight[dir]
		}
	}
	if selfW > 0 {
		out.SelfMean = selfSum / selfW
	}
	if extW > 0 {
		out.ExternalMean = extSum / extW
	}
	if out.SelfCount > 0 && out.ExternalCount > 0 {
		out.SignedDifference = out.SelfMean - out.ExternalMean
		out.AbsDifference = math.Abs(out.SignedDifference)
	}

	if st, settled := snap.Settlements[forecastID]; settled && fc.Payload != nil && fc.Payload.Claim != nil {
		y := 0.0
		if st.Verdict == VerdictMet {
			y = 1.0
		}
		d := fc.Payload.Claim.Probability - y
		brier := d * d
		out.MechanicalBrier = &brier
	}
	return out, nil
}

// DeskCalibration aggregates settled mechanical Brier scores and base rate for
// one desk entity ID (abstracting over model IDs per R38).
type DeskCalibration struct {
	DeskEntityID    string  `json:"desk_entity_id"`
	SettledCount    int     `json:"settled_count"`
	MetCount        int     `json:"met_count"`
	BaseRate        float64 `json:"base_rate"`
	MeanBrier       float64 `json:"mean_brier"`
	BaseRateBrier   float64 `json:"base_rate_brier"`
	SkillOverBase   float64 `json:"skill_over_base"` // BaseRateBrier - MeanBrier (>0 beats base rate)
	MeanSelfExtDiff float64 `json:"mean_self_ext_diff"`
	DiffCount       int     `json:"diff_count"`
}

// DeskCalibrationSummary computes desk-level settled Brier skill over running
// base rate and mean self-vs-external difference purely from snap.
func DeskCalibrationSummary(snap *Snapshot, deskEntityID string) DeskCalibration {
	out := DeskCalibration{DeskEntityID: deskEntityID}
	if snap == nil || strings.TrimSpace(deskEntityID) == "" {
		return out
	}

	var brierSum, diffSum float64
	var outcomes []float64
	for id, ev := range snap.Events {
		if ev.Envelope.AuthorEntityID != deskEntityID || ev.Envelope.Stroke != StrokeForecast {
			continue
		}
		if IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) {
			continue
		}
		if diff, err := SelfVsExternalDifference(snap, id); err == nil && diff.SelfCount > 0 && diff.ExternalCount > 0 {
			diffSum += diff.SignedDifference
			out.DiffCount++
		}
		st, settled := snap.Settlements[id]
		if !settled || ev.Payload == nil || ev.Payload.Claim == nil {
			continue
		}
		y := 0.0
		if st.Verdict == VerdictMet {
			y = 1.0
			out.MetCount++
		}
		outcomes = append(outcomes, y)
		d := ev.Payload.Claim.Probability - y
		brierSum += d * d
		out.SettledCount++
	}
	if out.DiffCount > 0 {
		out.MeanSelfExtDiff = diffSum / float64(out.DiffCount)
	}
	if out.SettledCount > 0 {
		out.BaseRate = float64(out.MetCount) / float64(out.SettledCount)
		out.MeanBrier = brierSum / float64(out.SettledCount)
		var baseBrierSum float64
		for _, y := range outcomes {
			d := out.BaseRate - y
			baseBrierSum += d * d
		}
		out.BaseRateBrier = baseBrierSum / float64(out.SettledCount)
		out.SkillOverBase = out.BaseRateBrier - out.MeanBrier
	}
	return out
}

// TrustEstimate is a multiplicative relational trust estimate (strictly > 0)
// from truster to target source/desk entity, computed purely from verifiable
// external scores and settled forecast outcomes (self-scores are EXCLUDED).
type TrustEstimate struct {
	TrusterEntityID string  `json:"truster_entity_id"`
	TargetEntityID  string  `json:"target_entity_id"`
	Score           float64 `json:"score"`   // strictly > 0; neutral prior = 1.0
	Low             float64 `json:"low"`     // lower interval bound (> 0)
	High            float64 `json:"high"`    // upper interval bound (> Low)
	Samples         int     `json:"samples"` // count of external/settled observations
	NTooSmall       bool    `json:"n_too_small"`
	MeanAccuracy    float64 `json:"mean_accuracy"` // in [0,1] across observations
}

// SourceTrust computes multiplicative relational trust from trusterEntityID to
// targetEntityID purely from snap (ratified 2026-12-16: trust is about sources
// and desks as information channels, distinct from world-modeling lessons;
// self-scores NEVER move trust).
//
// Observations included:
//  1. External score events (Direction.IsExternal()) targeting targetEntityID
//     cast by trusterEntityID (or by any non-self external scorer when
//     trusterEntityID == CorpusEntityID; owner-private events are excluded for
//     CorpusEntityID).
//  2. Settled unsealed head-of-chain forecasts authored by targetEntityID
//     (mechanical accuracy 1 - (p - y)^2), included when
//     trusterEntityID == CorpusEntityID or when trusterEntityID != targetEntityID.
//     Superseded intermediate forecasts in an R92 supersession chain are
//     deduplicated to the head-of-chain forecast so revising a belief via
//     supersession cannot double-count observations or inflate Samples; sealed,
//     capture-compression, and (for CorpusEntityID) owner-private forecasts are
//     excluded.
//  3. Decisive attributed claims by the target speaker or reported by the
//     target outlet, once per statement and excluding self-trust.
func SourceTrust(snap *Snapshot, trusterEntityID, targetEntityID string) TrustEstimate {
	trusterEntityID = strings.TrimSpace(trusterEntityID)
	targetEntityID = strings.TrimSpace(targetEntityID)
	est := TrustEstimate{
		TrusterEntityID: trusterEntityID,
		TargetEntityID:  targetEntityID,
		Score:           1.0,
		Low:             0.5,
		High:            2.0,
		NTooSmall:       true,
		MeanAccuracy:    0.5,
	}
	if snap == nil || trusterEntityID == "" || targetEntityID == "" {
		return est
	}

	isCorpus := trusterEntityID == CorpusEntityID
	type weightedObs struct {
		val float64
		w   float64
	}
	var obs []weightedObs

	// 1. Verifiable external score events (ScoreSelf strictly excluded;
	// deduped per (scorer, forecast, direction) via latestValidatedScores).
	for _, ev := range latestValidatedScores(snap) {
		if isCorpus && IsOwnerPrivateEvent(ev) {
			continue
		}
		sc := ev.Payload.Score
		if !sc.Direction.IsExternal() {
			continue
		}
		if sc.SubjectEntityID != targetEntityID {
			continue
		}
		scorer := ev.Envelope.AuthorEntityID
		if !isCorpus && scorer != trusterEntityID {
			continue
		}
		if scorer == targetEntityID {
			continue
		}
		if targetEntityID == NewsroomFrontEntityID {
			if err := isAllowedFrontTeacher(snap, scorer, sc.Direction, sc.Notes, ev.Envelope.TopicTags); err != nil {
				continue
			}
		}
		w := sc.Weight
		if w <= 0 {
			w = 1.0
		}
		obs = append(obs, weightedObs{val: sc.Value, w: w})
	}

	var claimIDs []string
	var evIDs []string
	for id, ev := range snap.Events {
		if trusterEntityID != targetEntityID && strings.HasPrefix(id, claimPrefix) {
			claimIDs = append(claimIDs, id)
		}
		if ev.Envelope.Stroke == StrokeForecast && ev.Envelope.AuthorEntityID == targetEntityID {
			evIDs = append(evIDs, id)
		}
	}
	sort.Strings(claimIDs)
	// Settled public statements contribute once to speaker and outlet trust in
	// deterministic ID order (Law L1/L5 replay determinism).
	for _, id := range claimIDs {
		if value, ok := attributedTrust(snap, snap.Events[id], targetEntityID); ok {
			obs = append(obs, weightedObs{val: value, w: 1})
		}
	}
	sort.Strings(evIDs)

	// Deduplicate R92 superseded intermediate forecasts to head-of-chain only
	// so revising a belief via supersession cannot inflate trust sample counts.
	superseded := buildSupersededMap(snap)

	// 2. Mechanical settled head-of-chain forecast outcomes authored by targetEntityID.
	if trusterEntityID != targetEntityID {
		for _, id := range evIDs {
			ev := snap.Events[id]
			if ev.Envelope.Stroke != StrokeForecast || ev.Envelope.AuthorEntityID != targetEntityID {
				continue
			}
			if ev.Envelope.Sealed || IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) {
				continue
			}
			if isCorpus && IsOwnerPrivateEvent(ev) {
				continue
			}
			if superseded[id] {
				continue
			}
			st, settled := snap.Settlements[id]
			if !settled || st.Superseded || ev.Payload == nil || ev.Payload.Claim == nil {
				continue
			}
			p := ev.Payload.Claim.Probability
			if !validProb(p) {
				continue
			}
			y := 0.0
			if st.Verdict == VerdictMet {
				y = 1.0
			}
			d := p - y
			acc := 1.0 - d*d
			obs = append(obs, weightedObs{val: acc, w: 1.0})
		}
	}

	if len(obs) == 0 {
		return est
	}

	// Empirical-Bayes shrinkage toward neutral accuracy 0.5 with prior weight 2.0,
	// mapped to a strictly positive multiplicative trust factor exp(2*(mu - 0.5))
	// with a log-space standard-error interval so Low < Score < High and Low > 0.
	const priorWeight = 2.0
	var sum, totalW float64
	for _, o := range obs {
		sum += o.val * o.w
		totalW += o.w
	}
	rawMean := sum / totalW
	shrunkMean := (sum + priorWeight*0.5) / (totalW + priorWeight)

	var sqDiff float64
	for _, o := range obs {
		d := o.val - rawMean
		sqDiff += o.w * d * d
	}
	// Minimum variance floor keeps interval non-degenerate even on identical samples.
	variance := (sqDiff + 0.04) / (totalW + priorWeight)
	se := math.Sqrt(variance / (totalW + priorWeight))
	margin := 1.96 * se

	est.Samples = len(obs)
	est.NTooSmall = len(obs) < MinTrustSamples
	est.MeanAccuracy = rawMean
	est.Score = math.Exp(2.0 * (shrunkMean - 0.5))
	est.Low = math.Exp(2.0 * (shrunkMean - margin - 0.5))
	est.High = math.Exp(2.0 * (shrunkMean + margin - 0.5))
	return est
}

// CorpusReputation computes targetEntityID's reputation as trust from the
// perspective of the Choir corpus itself (R95: CorpusReputation(e) ==
// SourceTrust(CorpusEntityID, e)).
func CorpusReputation(snap *Snapshot, targetEntityID string) TrustEstimate {
	return SourceTrust(snap, CorpusEntityID, targetEntityID)
}

// CarryExerciseResult holds the options-space carry-vs-exercise breakdown over
// an R92 superseding forecast chain (R93, R97).
type CarryExerciseResult struct {
	HeadForecastID string   `json:"head_forecast_id"`
	ChainIDs       []string `json:"chain_ids"`
	CarryWeight    float64  `json:"carry_weight"`
	CarryScore     float64  `json:"carry_score"`    // time-weighted accuracy in [0,1]
	ExerciseScore  float64  `json:"exercise_score"` // terminal accuracy in [0,1]
	Combined       float64  `json:"combined"`       // carryWeight*Carry + (1-carryWeight)*Exercise
	Outcome        float64  `json:"outcome"`        // 1.0 if met, 0.0 if lapsed
}

// CarryExerciseScore scores a settled R92 superseding forecast chain ending at
// headForecastID over [spanStart, horizon] using learnable carryWeight in [0,1]
// (R93, R97). Time before the first call in the chain holds the neutral prior
// 0.5 so entering late never beats holding the right call from the start, and
// holding to resolution beats abandoning late.
//
// Exact ordering invariants across carryWeight in [0, 1] (symmetric for y=1 and y=0):
//   - For all carryWeight in (0, 1]: held-to-the-end > held-then-abandoned > wrong-all-along
//     AND held-to-the-end > late-entry strictly.
//   - At the pure-exercise boundary carryWeight == 0.0: Combined == ExerciseScore, so
//     held-to-the-end == late-entry > held-then-abandoned == wrong-all-along.
//   - Combined is continuous and linear in carryWeight over [0, 1] and always finite in [0, 1].
func CarryExerciseScore(snap *Snapshot, headForecastID string, spanStart time.Time, carryWeight float64) (CarryExerciseResult, error) {
	if snap == nil {
		return CarryExerciseResult{}, fmt.Errorf("%w: nil snapshot", ErrInvalidInput)
	}
	if !validProb(carryWeight) {
		return CarryExerciseResult{}, fmt.Errorf("%w: carryWeight must be in [0,1]", ErrInvalidInput)
	}
	head, ok := snap.Events[headForecastID]
	if !ok {
		return CarryExerciseResult{}, fmt.Errorf("%w: forecast %s", ErrNotFound, headForecastID)
	}
	st, settled := snap.Settlements[headForecastID]
	if !settled {
		return CarryExerciseResult{}, fmt.Errorf("%w: forecast %s is not settled", ErrInvalidInput, headForecastID)
	}

	// Reconstruct chain from oldest ancestor to head, cycle-guarded.
	var chain []Event
	visited := make(map[string]bool)
	cur := head
	for {
		if visited[cur.Envelope.ID] {
			return CarryExerciseResult{}, fmt.Errorf("%w: supersession cycle at %s", ErrInvalidInput, cur.Envelope.ID)
		}
		visited[cur.Envelope.ID] = true
		if cur.Envelope.Sealed || cur.Payload == nil || cur.Payload.Claim == nil {
			return CarryExerciseResult{}, fmt.Errorf("%w: sealed or claimless forecast %s cannot be scored", ErrInvalidInput, cur.Envelope.ID)
		}
		if !validProb(cur.Payload.Claim.Probability) {
			return CarryExerciseResult{}, fmt.Errorf("%w: invalid claim probability on forecast %s", ErrInvalidInput, cur.Envelope.ID)
		}
		chain = append(chain, cur)
		prevID := cur.Envelope.SupersedesEventID
		if prevID == "" {
			break
		}
		prev, ok := snap.Events[prevID]
		if !ok {
			return CarryExerciseResult{}, fmt.Errorf("%w: missing superseded forecast %s", ErrNotFound, prevID)
		}
		cur = prev
	}
	// Reverse to chronological oldest -> newest and validate monotone timestamps.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	for i := 1; i < len(chain); i++ {
		if chain[i].Envelope.CreatedAt.Before(chain[i-1].Envelope.CreatedAt) {
			return CarryExerciseResult{}, fmt.Errorf("%w: non-monotone supersession chain timestamps (%s before %s)", ErrInvalidInput, chain[i].Envelope.ID, chain[i-1].Envelope.ID)
		}
	}

	horizon := head.EffectiveHorizon()
	if spanStart.IsZero() || spanStart.After(chain[0].Envelope.CreatedAt) {
		spanStart = chain[0].Envelope.CreatedAt
	} else {
		spanStart = spanStart.UTC()
	}

	y := 0.0
	if st.Verdict == VerdictMet {
		y = 1.0
	}
	accuracy := func(p float64) float64 {
		d := p - y
		return 1.0 - d*d
	}

	totalDur := horizon.Sub(spanStart).Seconds()
	var carry float64
	if totalDur <= 0 {
		carry = accuracy(chain[len(chain)-1].Payload.Claim.Probability)
	} else {
		var weighted float64
		cursor := spanStart
		// Uncalled prefix holds neutral prior 0.5.
		if chain[0].Envelope.CreatedAt.After(cursor) {
			end := chain[0].Envelope.CreatedAt
			if end.After(horizon) {
				end = horizon
			}
			dt := end.Sub(cursor).Seconds()
			if dt > 0 {
				weighted += dt * accuracy(0.5)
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
				weighted += dt * accuracy(ev.Payload.Claim.Probability)
				cursor = segEnd
			}
		}
		carry = weighted / totalDur
	}

	exercise := accuracy(chain[len(chain)-1].Payload.Claim.Probability)
	combined := carryWeight*carry + (1.0-carryWeight)*exercise

	ids := make([]string, len(chain))
	for i, ev := range chain {
		ids[i] = ev.Envelope.ID
	}
	return CarryExerciseResult{
		HeadForecastID: headForecastID,
		ChainIDs:       ids,
		CarryWeight:    carryWeight,
		CarryScore:     carry,
		ExerciseScore:  exercise,
		Combined:       combined,
		Outcome:        y,
	}, nil
}
