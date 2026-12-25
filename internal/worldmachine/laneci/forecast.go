package laneci

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const (
	// DefaultForecastHorizon is the standard pre-completion horizon for a
	// queued lane/* CI run forecast (covers typical 10-30m runs and long shards).
	DefaultForecastHorizon = 2 * time.Hour

	// DefaultForecastGrace is the Law L3 grace buffer after Horizon before
	// SettleAtHorizon stamps horizon_settlement once.
	DefaultForecastGrace = 2 * time.Minute

	// DefaultLessonMinFailures is the minimum number of substantive settled
	// failures on one operational handle (gate:/job:/test:/host:) before a
	// recurring world-model lesson is emitted automatically.
	DefaultLessonMinFailures = 2

	// HostRuleScorerID is the external scorer entity ID for mechanical CI
	// outcome scoring (Law L8: distinct from desk:choir-software).
	HostRuleScorerID = "system:host_rule"

	// staleUnobservedCutoff lets abandoned runs with no GitHub outcome settle
	// after 24 hours past horizon so forecasts never hang forever.
	staleUnobservedCutoff = 24 * time.Hour
)

// ForecastEventID returns the canonical initial pre-completion forecast ID for
// runID (idempotent across repeated polls and restarts).
func ForecastEventID(runID int64) string {
	if runID <= 0 {
		return ""
	}
	return "ci_forecast:" + strconv.FormatInt(runID, 10)
}

// HostScoreEventID returns the canonical external host-rule score event ID for
// a settled forecast.
func HostScoreEventID(forecastID string) string {
	forecastID = strings.TrimSpace(forecastID)
	if forecastID == "" {
		return ""
	}
	return "wm:ci_score:" + forecastID
}

// HandleLessonEventID returns the canonical recurring-failure world-model
// lesson event ID for one operational handle.
func HandleLessonEventID(handle string) string {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return ""
	}
	return "wm:ci_lesson:" + handle
}

// ExtractRunIDFromEntities extracts the numeric run ID from a ci_fail:<id>
// handle in entities, or 0 if none is present.
func ExtractRunIDFromEntities(entities []string) int64 {
	for _, raw := range entities {
		s := strings.TrimSpace(raw)
		if !strings.HasPrefix(s, "ci_fail:") {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(s, "ci_fail:"), 10, 64)
		if err == nil && id > 0 {
			return id
		}
	}
	return 0
}

// ScoredRun is one chronologically scored lane CI forecast row.
type ScoredRun struct {
	ForecastID  string                         `json:"forecast_id"`
	RunID       int64                          `json:"run_id"`
	Lane        string                         `json:"lane,omitempty"`
	CreatedAt   time.Time                      `json:"created_at"`
	Probability float64                        `json:"probability"`
	Outcome     float64                        `json:"outcome"`
	Verdict     worldmachine.SettlementVerdict `json:"verdict"`
	Handles     []string                       `json:"handles,omitempty"`
}

// BaselineCounts tracks exclusions during chronological scoring (matching the
// replay proof's exclusion accounting).
type BaselineCounts struct {
	TotalForecastsSeen               int `json:"total_forecasts_seen"`
	ExcludedUnsettled                int `json:"excluded_unsettled"`
	ExcludedSuperseded               int `json:"excluded_superseded"`
	ExcludedSealedOrClaimless        int `json:"excluded_sealed_or_claimless"`
	ExcludedNoOutcome                int `json:"excluded_no_outcome"`
	ExcludedVoid                     int `json:"excluded_void"`
	ExcludedMechanicalMissingTrailer int `json:"excluded_mechanical_missing_trailer"`
	ExcludedL4Backdated              int `json:"excluded_l4_backdated"`
	ExcludedLaterLaneRun             int `json:"excluded_later_lane_run"`
	ExcludedDuplicateRun             int `json:"excluded_duplicate_run"`
}

// BaselineStats holds the chronological Laplace running base rate, Brier skill,
// and per-handle empirical failure counts computed purely from a Snapshot.
type BaselineStats struct {
	DeskID           string         `json:"desk_id"`
	FirstPerLane     bool           `json:"first_per_lane"`
	N                int            `json:"n"`
	Failures         int            `json:"failures"`
	LaplaceBaseRate  float64        `json:"laplace_base_rate"`
	BeatBrier        float64        `json:"beat_brier,omitempty"`
	LaplaceBaseBrier float64        `json:"laplace_base_brier,omitempty"`
	Margin           float64        `json:"margin,omitempty"`
	FirstHalfN       int            `json:"first_half_n"`
	SecondHalfN      int            `json:"second_half_n"`
	FirstHalfBrier   float64        `json:"first_half_brier,omitempty"`
	SecondHalfBrier  float64        `json:"second_half_brier,omitempty"`
	Counts           BaselineCounts `json:"counts"`
	HandleFailures   map[string]int `json:"-"`
	HandleRuns       map[string]int `json:"-"`
}

func sourceHasMention(src worldmachine.Source, target string) bool {
	for _, m := range src.Mentions {
		if strings.TrimSpace(m) == target {
			return true
		}
	}
	return false
}

func hasPassOutcome(runID int64, src worldmachine.Source) bool {
	if strings.EqualFold(strings.TrimSpace(src.Metadata["outcome"]), string(OutcomePass)) {
		return true
	}
	return sourceHasMention(src, CIPassID(runID))
}

func hasFailOutcome(runID int64, src worldmachine.Source) bool {
	if strings.EqualFold(strings.TrimSpace(src.Metadata["outcome"]), string(OutcomeFail)) {
		return true
	}
	return sourceHasMention(src, CIFailID(runID))
}

func extractLaneForScoring(tags []string, src worldmachine.Source) string {
	if hb := strings.TrimSpace(src.Metadata["head_branch"]); hb != "" {
		if lid := LaneID(hb); lid != "" {
			return lid
		}
	}
	for _, t := range tags {
		s := strings.ToLower(strings.TrimSpace(t))
		if strings.HasPrefix(s, "lane:") {
			return s
		}
	}
	for _, m := range src.Mentions {
		s := strings.ToLower(strings.TrimSpace(m))
		if strings.HasPrefix(s, "lane:") {
			return s
		}
	}
	return ""
}

// ScoreBaseline evaluates settled lane/* CI forecasts authored by deskID in
// strict chronological order against the Laplace running base rate
// (1 + fails_so_far) / (2 + seen_so_far), enforcing strict per-source Law L4,
// R92 terminal supersession, and void / mechanical-missing-trailer exclusions.
func ScoreBaseline(snap *worldmachine.Snapshot, deskID string, firstPerLane bool) BaselineStats {
	deskID = strings.TrimSpace(deskID)
	if deskID == "" {
		deskID = DeskChoirSoftwareID
	}
	stats := BaselineStats{
		DeskID:          deskID,
		FirstPerLane:    firstPerLane,
		LaplaceBaseRate: 0.5,
		HandleFailures:  make(map[string]int),
		HandleRuns:      make(map[string]int),
	}
	if snap == nil {
		return stats
	}

	superseded := make(map[string]bool, len(snap.Supersessions))
	for target := range snap.Supersessions {
		superseded[target] = true
	}
	for _, ev := range snap.Events {
		if sup := strings.TrimSpace(ev.Envelope.SupersedesEventID); sup != "" {
			superseded[sup] = true
		}
	}

	var candidates []ScoredRun
	for evKey, ev := range snap.Events {
		if ev.Envelope.Stroke != worldmachine.StrokeForecast {
			continue
		}
		if ev.Envelope.AuthorEntityID != deskID {
			continue
		}
		runID := ExtractRunIDFromEntities(ev.Envelope.JoinedEntities)
		if runID <= 0 {
			continue
		}
		evID := strings.TrimSpace(ev.Envelope.ID)
		if evID == "" {
			evID = evKey
		}
		stats.Counts.TotalForecastsSeen++

		if superseded[evID] {
			stats.Counts.ExcludedSuperseded++
			continue
		}
		st, ok := snap.Settlements[evID]
		if !ok {
			stats.Counts.ExcludedUnsettled++
			continue
		}
		if st.Superseded {
			stats.Counts.ExcludedSuperseded++
			continue
		}
		if ev.Envelope.Sealed || ev.Payload == nil || ev.Payload.Claim == nil {
			stats.Counts.ExcludedSealedOrClaimless++
			continue
		}
		p := ev.Payload.Claim.Probability
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
			stats.Counts.ExcludedSealedOrClaimless++
			continue
		}
		if IsRunVoided(snap, runID) {
			stats.Counts.ExcludedVoid++
			continue
		}
		if IsRunMechanicalMissingTrailer(snap, runID) {
			stats.Counts.ExcludedMechanicalMissingTrailer++
			continue
		}
		outcomeSrcID := OutcomeSourceID(runID)
		outcomeSrc, ok := snap.Sources[outcomeSrcID]
		if !ok || outcomeSrc.ArrivedAt.IsZero() {
			stats.Counts.ExcludedNoOutcome++
			continue
		}
		// Strict per-source Law L4: forecast must precede outcome arrival.
		if !ev.Envelope.CreatedAt.Before(outcomeSrc.ArrivedAt) {
			stats.Counts.ExcludedL4Backdated++
			continue
		}
		var y float64
		switch st.Verdict {
		case worldmachine.VerdictLapsed:
			if !hasPassOutcome(runID, outcomeSrc) {
				stats.Counts.ExcludedNoOutcome++
				continue
			}
			y = 0.0
		case worldmachine.VerdictMet:
			if st.WitnessSourceID != outcomeSrcID || !hasFailOutcome(runID, outcomeSrc) {
				stats.Counts.ExcludedNoOutcome++
				continue
			}
			y = 1.0
		default:
			stats.Counts.ExcludedUnsettled++
			continue
		}

		// Collect non-marker handles from both queued and outcome sources.
		handleSet := make(map[string]struct{})
		if qSrc, ok := snap.Sources[QueuedSourceID(runID)]; ok {
			for _, m := range qSrc.Mentions {
				if isPredictableHandle(m) {
					handleSet[m] = struct{}{}
				}
			}
		}
		for _, m := range outcomeSrc.Mentions {
			if isPredictableHandle(m) {
				handleSet[m] = struct{}{}
			}
		}
		lane := extractLaneForScoring(ev.Envelope.TopicTags, outcomeSrc)
		if lane != "" {
			handleSet[lane] = struct{}{}
		}
		candidates = append(candidates, ScoredRun{
			ForecastID:  evID,
			RunID:       runID,
			Lane:        lane,
			CreatedAt:   ev.Envelope.CreatedAt.UTC(),
			Probability: p,
			Outcome:     y,
			Verdict:     st.Verdict,
			Handles:     sortedKeys(handleSet),
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
		}
		if candidates[i].RunID != candidates[j].RunID {
			return candidates[i].RunID < candidates[j].RunID
		}
		return candidates[i].ForecastID < candidates[j].ForecastID
	})

	seenRuns := make(map[int64]bool)
	seenLanes := make(map[string]bool)
	var scored []ScoredRun
	for _, r := range candidates {
		if seenRuns[r.RunID] {
			stats.Counts.ExcludedDuplicateRun++
			continue
		}
		seenRuns[r.RunID] = true
		if firstPerLane && r.Lane != "" {
			if seenLanes[r.Lane] {
				stats.Counts.ExcludedLaterLaneRun++
				continue
			}
			seenLanes[r.Lane] = true
		}
		scored = append(scored, r)
	}

	stats.N = len(scored)
	if stats.N == 0 {
		return stats
	}

	beatBriers := make([]float64, 0, stats.N)
	var beatSum, baseSum float64
	failsSoFar := 0
	for i, row := range scored {
		pBase := float64(1+failsSoFar) / float64(2+i)
		y := row.Outcome
		bBeat := (row.Probability - y) * (row.Probability - y)
		bBase := (pBase - y) * (pBase - y)
		beatBriers = append(beatBriers, bBeat)
		beatSum += bBeat
		baseSum += bBase
		if y >= 0.5 {
			failsSoFar++
		}
		for _, h := range row.Handles {
			stats.HandleRuns[h]++
			if y >= 0.5 {
				stats.HandleFailures[h]++
			}
		}
	}

	stats.Failures = failsSoFar
	stats.LaplaceBaseRate = float64(1+failsSoFar) / float64(2+stats.N)
	stats.BeatBrier = beatSum / float64(stats.N)
	stats.LaplaceBaseBrier = baseSum / float64(stats.N)
	stats.Margin = stats.LaplaceBaseBrier - stats.BeatBrier

	mid := stats.N / 2
	stats.FirstHalfN = mid
	stats.SecondHalfN = stats.N - mid
	if mid > 0 {
		var s float64
		for _, b := range beatBriers[:mid] {
			s += b
		}
		stats.FirstHalfBrier = s / float64(mid)
	}
	if stats.SecondHalfN > 0 {
		var s float64
		for _, b := range beatBriers[mid:] {
			s += b
		}
		stats.SecondHalfBrier = s / float64(stats.SecondHalfN)
	}
	return stats
}

func isPredictableHandle(h string) bool {
	h = strings.TrimSpace(h)
	return h != "" &&
		!strings.HasPrefix(h, "ci_fail:") &&
		!strings.HasPrefix(h, "ci_pass:") &&
		!strings.HasPrefix(h, "ci_void:")
}

func isRecurringLessonHandle(h string) bool {
	return strings.HasPrefix(h, "gate:") ||
		strings.HasPrefix(h, "job:") ||
		strings.HasPrefix(h, "test:") ||
		strings.HasPrefix(h, "host:") ||
		strings.HasPrefix(h, "path-class:")
}

// PredictRunFailureProb computes a strictly causal, deterministic pre-completion
// failure probability in [0.05, 0.95] for run from prior settled runs and active
// world-model lessons on snap (zero model calls required).
func PredictRunFailureProb(snap *worldmachine.Snapshot, deskID string, run WorkflowRun, extraHandles []string) (float64, string) {
	deskID = strings.TrimSpace(deskID)
	if deskID == "" {
		deskID = DeskChoirSoftwareID
	}
	stats := ScoreBaseline(snap, deskID, false)
	base := stats.LaplaceBaseRate

	handleSet := make(map[string]struct{})
	if lid := LaneID(run.HeadBranch); lid != "" {
		handleSet[lid] = struct{}{}
	}
	for _, h := range extraHandles {
		if isPredictableHandle(h) {
			handleSet[strings.TrimSpace(h)] = struct{}{}
		}
	}
	handles := sortedKeys(handleSet)

	// Empirical-Bayes conditional blend over matching handles with prior weight 2.0.
	const priorW = 2.0
	var rateSum float64
	matched := 0
	for _, h := range handles {
		n := stats.HandleRuns[h]
		if n <= 0 {
			continue
		}
		f := stats.HandleFailures[h]
		shrunk := (float64(f) + priorW*base) / (float64(n) + priorW)
		rateSum += shrunk
		matched++
	}
	prob := base
	if matched > 0 {
		prob = rateSum / float64(matched)
	}

	// Factor in active world-model lessons matching any handle on this run.
	// Include companion desk lessons (desk:lane-ci <-> desk:choir-software) so
	// wake-end lessons authored by app:lane-ci inform PredictRunFailureProb,
	// while skipping any lesson whose own forecast has already settled lapsed.
	lessonCount := 0
	if snap != nil && len(handles) > 0 {
		lessonDesks := []string{deskID}
		if deskID == DeskChoirSoftwareID {
			lessonDesks = append(lessonDesks, DeskLaneCIID)
		} else if deskID == DeskLaneCIID {
			lessonDesks = append(lessonDesks, DeskChoirSoftwareID)
		}
		seenLesson := make(map[string]bool)
		var lSum float64
		for _, lDesk := range lessonDesks {
			for _, al := range worldmachine.WorldModelLessons(snap, lDesk) {
				evID := al.Event.Envelope.ID
				if seenLesson[evID] {
					continue
				}
				seenLesson[evID] = true
				if al.Check.Settled && !al.Check.EffectiveMet {
					continue
				}
				if al.Event.Payload == nil || al.Event.Payload.Lesson == nil || al.Event.Payload.Claim == nil {
					continue
				}
				for _, te := range al.Event.Payload.Lesson.TargetEntities {
					if _, ok := handleSet[te]; ok {
						lSum += al.Event.Payload.Claim.Probability
						lessonCount++
						break
					}
				}
			}
		}
		if lessonCount > 0 {
			lessonMean := lSum / float64(lessonCount)
			prob = 0.7*prob + 0.3*lessonMean
		}
	}

	if prob < 0.05 {
		prob = 0.05
	}
	if prob > 0.95 {
		prob = 0.95
	}
	summary := fmt.Sprintf("pre-completion lane CI failure forecast (base=%.3f n=%d matched_handles=%d lessons=%d)", base, stats.N, matched, lessonCount)
	return prob, summary
}

// SettleReport summarizes one pass of SettleCompletedRuns.
type SettleReport struct {
	Settled        []worldmachine.HorizonSettlement
	ScoresRecorded int
	LessonsWritten int
}

// SettleCompletedRuns settles every eligible forecast authored by deskID whose
// Law L3 horizon + grace buffer has elapsed and whose outcome source has arrived
// (or is past the 24h stale cutoff), records external mechanical host-rule
// scores (Law L8), and writes world-model lessons for recurring operational
// failure handles. Completely idempotent across repeated invocations.
func SettleCompletedRuns(ctx context.Context, st *worldmachine.Store, deskID string, now time.Time) (SettleReport, error) {
	var rep SettleReport
	if st == nil {
		return rep, fmt.Errorf("%w: nil worldmachine store", worldmachine.ErrInvalidInput)
	}
	deskID = strings.TrimSpace(deskID)
	if deskID == "" {
		deskID = DeskChoirSoftwareID
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	snap, release, err := st.AcquireSharedSnapshot(ctx)
	if err != nil {
		return rep, err
	}
	defer release()

	// Deterministic forecast order.
	fcIDs := make([]string, 0, len(snap.Events))
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke != worldmachine.StrokeForecast || ev.Envelope.AuthorEntityID != deskID {
			continue
		}
		if ExtractRunIDFromEntities(ev.Envelope.JoinedEntities) <= 0 {
			continue
		}
		if _, alreadySettled := snap.Settlements[id]; alreadySettled {
			continue
		}
		fcIDs = append(fcIDs, id)
	}
	sort.Strings(fcIDs)

	var due []string
	for _, fcID := range fcIDs {
		fc := snap.Events[fcID]
		horizon := fc.EffectiveHorizon()
		if horizon.IsZero() {
			continue
		}
		grace := fc.EffectiveGrace()
		if !now.After(horizon.Add(grace)) {
			// Law L3: never settle before horizon + grace_buffer.
			continue
		}
		runID := ExtractRunIDFromEntities(fc.Envelope.JoinedEntities)
		_, hasOutcome := snap.Sources[OutcomeSourceID(runID)]
		if !hasOutcome && !now.After(horizon.Add(staleUnobservedCutoff)) {
			// Wait for the GitHub outcome source to arrive rather than falsely
			// lapsing an unobserved run during a transient outage.
			continue
		}
		due = append(due, fcID)
	}

	// Let go before settling so each settlement updates the cache in place.
	release()
	for _, fcID := range due {
		settled, err := st.SettleAtHorizon(ctx, fcID, now)
		if err != nil {
			if errors.Is(err, worldmachine.ErrBeforeGrace) {
				continue
			}
			return rep, err
		}
		rep.Settled = append(rep.Settled, settled)
	}

	// Refresh snapshot so scores and recurring lessons reflect all settlements.
	// Held across the writes below, which keep reading this one view.
	snap, releaseAfter, err := st.AcquireSharedSnapshot(ctx)
	if err != nil {
		return rep, err
	}
	defer releaseAfter()

	// Record idempotent external ScoreHostRule events for all settled substantive
	// unsuperseded forecasts that do not yet have a host score.
	if err := EnsureEntities(ctx, st, []string{HostRuleScorerID, deskID}, now); err != nil {
		return rep, err
	}
	settledIDs := make([]string, 0, len(snap.Settlements))
	for fcID := range snap.Settlements {
		settledIDs = append(settledIDs, fcID)
	}
	sort.Strings(settledIDs)

	for _, fcID := range settledIDs {
		settled := snap.Settlements[fcID]
		if settled.Superseded {
			continue
		}
		fc, ok := snap.Events[fcID]
		if !ok || fc.Envelope.Stroke != worldmachine.StrokeForecast || fc.Envelope.AuthorEntityID != deskID {
			continue
		}
		if fc.Envelope.Sealed || fc.Payload == nil || fc.Payload.Claim == nil {
			continue
		}
		runID := ExtractRunIDFromEntities(fc.Envelope.JoinedEntities)
		if runID <= 0 || IsRunVoided(snap, runID) || IsRunMechanicalMissingTrailer(snap, runID) {
			continue
		}
		outcomeSrc, ok := snap.Sources[OutcomeSourceID(runID)]
		if !ok || !fc.Envelope.CreatedAt.Before(outcomeSrc.ArrivedAt) {
			continue
		}
		scoreID := HostScoreEventID(fcID)
		if _, exists := snap.Events[scoreID]; exists {
			continue
		}
		p := fc.Payload.Claim.Probability
		y := 0.0
		if settled.Verdict == worldmachine.VerdictMet {
			y = 1.0
		}
		acc := 1.0 - (p-y)*(p-y)
		if acc < 0 {
			acc = 0
		}
		if acc > 1 {
			acc = 1
		}
		expP := p
		obsY := y
		scoreEv := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:               scoreID,
				AuthorEntityID:   HostRuleScorerID,
				Stroke:           worldmachine.StrokeOutcome,
				Tense:            worldmachine.TensePast,
				BackingKind:      worldmachine.BackingEvents,
				InterventionMode: worldmachine.InterventionBaseline,
				CreatedAt:        now,
				JoinedEntities:   []string{deskID, CIFailID(runID)},
				TopicTags:        []string{"lane-ci", "host-rule-score"},
			},
			Payload: &worldmachine.EventPayload{
				Score: &worldmachine.ScoreSpec{
					ForecastEventID: fcID,
					Direction:       worldmachine.ScoreHostRule,
					ScorerEntityID:  HostRuleScorerID,
					SubjectEntityID: deskID,
					Value:           acc,
					ExpectedProb:    &expP,
					ObservedOutcome: &obsY,
					Weight:          1.0,
					Notes:           fmt.Sprintf("lane-ci mechanical Brier accuracy for run %d (verdict=%s)", runID, settled.Verdict),
				},
			},
		}
		if err := st.RecordScore(ctx, scoreEv); err != nil {
			if errors.Is(err, worldmachine.ErrAlreadyExists) {
				continue
			}
			return rep, err
		}
		rep.ScoresRecorded++
	}

	// Emit world-model lessons for recurring operational failure handles that
	// reach DefaultLessonMinFailures across substantive settled failures.
	written, err := recordRecurringHandleLessons(ctx, st, snap, deskID, now, DefaultLessonMinFailures)
	if err != nil {
		return rep, err
	}
	rep.LessonsWritten = written
	return rep, nil
}

func recordRecurringHandleLessons(ctx context.Context, st *worldmachine.Store, snap *worldmachine.Snapshot, deskID string, now time.Time, minFailures int) (int, error) {
	if snap == nil || minFailures <= 0 {
		return 0, nil
	}
	activeTargets := make(map[string]bool)
	for _, al := range worldmachine.WorldModelLessons(snap, deskID) {
		if al.Check.Settled && !al.Check.EffectiveMet {
			continue
		}
		if al.Event.Payload == nil || al.Event.Payload.Lesson == nil {
			continue
		}
		for _, te := range al.Event.Payload.Lesson.TargetEntities {
			activeTargets[te] = true
		}
	}

	// Collect run IDs that have at least one settled forecast authored by deskID
	// so recurring lessons are strictly grounded in settled outcomes.
	settledRuns := make(map[int64]bool)
	for fcID := range snap.Settlements {
		fc, ok := snap.Events[fcID]
		if !ok || fc.Envelope.Stroke != worldmachine.StrokeForecast || fc.Envelope.AuthorEntityID != deskID {
			continue
		}
		if rid := ExtractRunIDFromEntities(fc.Envelope.JoinedEntities); rid > 0 {
			settledRuns[rid] = true
		}
	}

	// Group substantive settled failed outcome events by operational handle.
	handleOutcomes := make(map[string][]string)
	for srcID, src := range snap.Sources {
		if !strings.HasPrefix(srcID, "gh_run_outcome:") {
			continue
		}
		runID, err := strconv.ParseInt(strings.TrimPrefix(srcID, "gh_run_outcome:"), 10, 64)
		if err != nil || runID <= 0 || !settledRuns[runID] {
			continue
		}
		if IsRunVoided(snap, runID) || IsRunMechanicalMissingTrailer(snap, runID) {
			continue
		}
		if !hasFailOutcome(runID, src) {
			continue
		}
		outEvID := OutcomeEventID(runID)
		if _, ok := snap.Events[outEvID]; !ok {
			continue
		}
		for _, m := range src.Mentions {
			if isRecurringLessonHandle(m) {
				handleOutcomes[m] = append(handleOutcomes[m], outEvID)
			}
		}
	}

	handles := make([]string, 0, len(handleOutcomes))
	for h := range handleOutcomes {
		handles = append(handles, h)
	}
	sort.Strings(handles)

	written := 0
	for _, h := range handles {
		evIDs := handleOutcomes[h]
		sort.Strings(evIDs)
		if len(evIDs) < minFailures || activeTargets[h] {
			continue
		}
		lessonID := HandleLessonEventID(h)
		if _, exists := snap.Events[lessonID]; exists {
			continue
		}
		if err := EnsureEntities(ctx, st, []string{deskID, h}, now); err != nil {
			return written, err
		}
		horizon := now.Add(7 * 24 * time.Hour)
		// Empirical failure risk associated with this handle (Laplace-smoothed).
		p := float64(len(evIDs)+1) / float64(len(evIDs)+2)
		if p > 0.90 {
			p = 0.90
		}
		lessonEv := worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:               lessonID,
				AuthorEntityID:   deskID,
				Stroke:           worldmachine.StrokeLesson,
				Tense:            worldmachine.TenseForecast,
				BackingKind:      worldmachine.BackingEvents,
				InterventionMode: worldmachine.InterventionBaseline,
				CreatedAt:        now,
				Horizon:          horizon,
				GraceBuffer:      DefaultForecastGrace,
				JoinedEntities:   []string{h},
				TopicTags:        []string{"lane-ci", "world-model-lesson"},
			},
			Payload: &worldmachine.EventPayload{
				Lesson: &worldmachine.LessonSpec{
					Text:             fmt.Sprintf("Recurring substantive lane CI failure on %s (%d settled failures); elevate pre-completion failure probability on lanes touching this surface.", h, len(evIDs)),
					ScopeDeskID:      deskID,
					TargetEntities:   []string{h},
					Rule:             "recurring_ci_handle_failure",
					ProvenanceLabels: []string{"world_untrusted"},
				},
				Claim: &worldmachine.ClaimSpec{
					Probability: p,
					Horizon:     horizon,
					GraceBuffer: DefaultForecastGrace,
					TargetKind:  "lesson_handle_recurrence",
					Summary:     fmt.Sprintf("%s recurs in substantive lane CI failures within 7 days", h),
				},
			},
		}
		if err := st.Learn(ctx, lessonEv, evIDs); err != nil {
			if errors.Is(err, worldmachine.ErrAlreadyExists) {
				continue
			}
			return written, err
		}
		written++
	}
	return written, nil
}
