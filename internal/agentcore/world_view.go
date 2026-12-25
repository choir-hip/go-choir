package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// K9 Station WM3b: bounded WorldView host-served egress verb for the
// read-bounded Methods desk (docs/design/world-machine-spec-2026-12-10.md §3.1).
//
// WorldView reads ONLY the owner's computer's append-once world-machine
// hypergraph via (*store.Store).WorldMachine(ownerID, computerID).Snapshot and
// derives structured numeric summaries (calibration, chronological lane-CI
// Brier skill, self-vs-external score differences, source trust, corpus
// reputation, clipped active world-model lessons, and aggregate collision
// counts). It NEVER reads raw captures, raw private document bodies, or raw
// mail, enforces strict count and byte caps, and propagates IFC provenance
// labels from every included world-model lesson into the calling run's taint.

const (
	worldViewDefaultLimit     = 25
	worldViewMaxLimit         = 100
	worldViewMaxLessonBytes   = 400
	worldViewMaxResponseBytes = 64 << 10
)

type worldViewSnapshotCounts struct {
	Entities      int `json:"entities"`
	Sources       int `json:"sources"`
	Events        int `json:"events"`
	Backings      int `json:"backings"`
	Citations     int `json:"citations"`
	Settlements   int `json:"settlements"`
	Supersessions int `json:"supersessions"`
	Forecasts     int `json:"forecasts"`
	Outcomes      int `json:"outcomes"`
	Lessons       int `json:"lessons"`
	Scores        int `json:"scores"`
	Collisions    int `json:"collisions"`
}

type worldViewDeskSummary struct {
	DeskEntityID     string                       `json:"desk_entity_id"`
	Calibration      worldmachine.DeskCalibration `json:"calibration"`
	CorpusReputation worldmachine.TrustEstimate   `json:"corpus_reputation"`
}

type worldViewLessonSummary struct {
	EventID          string   `json:"event_id"`
	ScopeDeskID      string   `json:"scope_desk_id"`
	FromDesk         string   `json:"from_desk"`
	Inherited        bool     `json:"inherited,omitempty"`
	Text             string   `json:"text"`
	Rule             string   `json:"rule,omitempty"`
	TargetEntities   []string `json:"target_entities,omitempty"`
	ClaimProbability *float64 `json:"claim_probability,omitempty"`
	Settled          bool     `json:"settled"`
	EffectiveMet     bool     `json:"effective_met"`
	ProvenanceLabels []string `json:"provenance_labels,omitempty"`
}

type worldViewCollisionSummary struct {
	Total           int            `json:"total"`
	ByRelation      map[string]int `json:"by_relation"`
	MeanUncertainty float64        `json:"mean_uncertainty,omitempty"`
}

type worldViewCaptureDialingSummary struct {
	RecommendedRawShare float64 `json:"recommended_raw_share"`
	RawReadFloor        float64 `json:"raw_read_floor"`
	TrustScore          float64 `json:"trust_score"`
	CompressionAccuracy float64 `json:"compression_accuracy"`
	SampleCount         int     `json:"sample_count"`
	AuditCount          int     `json:"audit_count"`
	NTooSmall           bool    `json:"n_too_small"`
	RawReadAuditRatio   float64 `json:"raw_read_audit_ratio,omitempty"`
}

type worldViewCorpusAggregateSummary struct {
	CorpusEntityID      string  `json:"corpus_entity_id"`
	TotalGroups         int     `json:"total_groups"`
	ActiveGroups        int     `json:"active_groups"`
	SettledGroups       int     `json:"settled_groups"`
	ActiveChains        int     `json:"active_chains"`
	TotalStake          float64 `json:"total_stake"`
	BaseRate            float64 `json:"base_rate,omitempty"`
	CorpusBrier         float64 `json:"corpus_brier,omitempty"`
	UnweightedBrier     float64 `json:"unweighted_brier,omitempty"`
	BaseRateBrier       float64 `json:"base_rate_brier,omitempty"`
	SkillOverBase       float64 `json:"skill_over_base,omitempty"`
	SkillOverUnweighted float64 `json:"skill_over_unweighted,omitempty"`
}

type worldViewCarryExerciseSummary struct {
	CarryWeight float64 `json:"carry_weight"`
	Learned     bool    `json:"learned"`
	SampleCount int     `json:"sample_count"`
	GroupCount  int     `json:"group_count"`
	HeldOutLoss float64 `json:"held_out_loss,omitempty"`
	DefaultLoss float64 `json:"default_loss,omitempty"`
}

type worldViewResponse struct {
	ComputerID       string                                `json:"computer_id"`
	GeneratedAt      time.Time                             `json:"generated_at"`
	Counts           worldViewSnapshotCounts               `json:"counts"`
	Desks            []worldViewDeskSummary                `json:"desks,omitempty"`
	LaneCIBrier      *laneci.BaselineStats                 `json:"lane_ci_brier,omitempty"`
	ScoreDifferences []worldmachine.ScoreDifference        `json:"score_differences,omitempty"`
	SourceTrust      []worldmachine.TrustEstimate          `json:"source_trust,omitempty"`
	Lessons          []worldViewLessonSummary              `json:"lessons,omitempty"`
	Collisions       worldViewCollisionSummary             `json:"collisions"`
	SelfCitation     *worldmachine.SelfCitationStats       `json:"self_citation,omitempty"`
	TopProminence    []worldmachine.StoryProminenceSummary `json:"top_prominence,omitempty"`
	CaptureDialing   *worldViewCaptureDialingSummary       `json:"capture_dialing,omitempty"`
	CorpusAggregate  *worldViewCorpusAggregateSummary      `json:"corpus_aggregate,omitempty"`
	CarryExercise    *worldViewCarryExerciseSummary        `json:"carry_exercise,omitempty"`
	Labels           []string                              `json:"labels,omitempty"`
	Truncated        bool                                  `json:"truncated,omitempty"`
}

func resolveWorldViewDesk(deskRole string) (deskmanifest.Desk, bool) {
	role := strings.TrimSpace(deskRole)
	if role == "" {
		return deskmanifest.Desk{}, false
	}
	if d, ok := deskmanifest.Lookup(role); ok {
		return d, true
	}
	if !strings.HasPrefix(role, "app:") {
		if d, ok := deskmanifest.Lookup("app:" + role); ok {
			return d, true
		}
	}
	return deskmanifest.Desk{}, false
}

func clampWorldViewLimit(v int) int {
	if v <= 0 {
		return worldViewDefaultLimit
	}
	if v > worldViewMaxLimit {
		return worldViewMaxLimit
	}
	return v
}

func worldViewHasTopicFilter(tags []string, filter map[string]bool) bool {
	if len(filter) == 0 {
		return true
	}
	for _, t := range tags {
		if filter[strings.ToLower(strings.TrimSpace(t))] {
			return true
		}
	}
	return false
}

func worldViewEgress(rt *Runtime, ctx context.Context, deskRole string, exec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	d, ok := resolveWorldViewDesk(deskRole)
	if !ok || !d.FirstParty || !d.HasGrant("world.view") {
		return nil, fmt.Errorf("choir.WorldView: desk %q is not authorized for read-bounded world.view", strings.TrimSpace(deskRole))
	}
	var req yaegikernel.WorldViewPayload
	if len(payload) > 0 && string(payload) != "null" {
		if err := decodeStrict(payload, &req); err != nil {
			return nil, fmt.Errorf("choir.WorldView: decode the call: %w", err)
		}
	}
	if rt == nil || rt.store == nil {
		return nil, errors.New("choir.WorldView: no store on this computer")
	}
	ownerID := strings.TrimSpace(exec.OwnerID)
	computerID := strings.TrimSpace(exec.ComputerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return nil, errors.New("choir.WorldView: owner and computer scope are required")
	}

	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("choir.WorldView: load snapshot: %w", err)
	}
	defer release()

	resp := buildWorldViewSummary(snap, computerID, req, time.Now().UTC())
	return marshalBoundedWorldView(resp)
}

func buildWorldViewSummary(snap *worldmachine.Snapshot, computerID string, req yaegikernel.WorldViewPayload, now time.Time) worldViewResponse {
	maxEntities := clampWorldViewLimit(req.MaxEntities)
	maxDiffs := clampWorldViewLimit(req.MaxDiffs)
	maxLessons := clampWorldViewLimit(req.MaxLessons)
	deskFilter := strings.TrimSpace(req.DeskID)

	topicFilter := make(map[string]bool, len(req.TopicTags))
	for _, t := range req.TopicTags {
		if norm := strings.ToLower(strings.TrimSpace(t)); norm != "" {
			topicFilter[norm] = true
		}
	}

	resp := worldViewResponse{
		ComputerID:  computerID,
		GeneratedAt: now.UTC(),
		Collisions: worldViewCollisionSummary{
			ByRelation: map[string]int{
				string(worldmachine.CollisionConfirms):    0,
				string(worldmachine.CollisionAdds):        0,
				string(worldmachine.CollisionRepeats):     0,
				string(worldmachine.CollisionContradicts): 0,
			},
		},
	}
	if snap == nil {
		return resp
	}

	resp.Counts = worldViewSnapshotCounts{
		Entities:      len(snap.Entities),
		Sources:       len(snap.Sources),
		Events:        len(snap.Events),
		Backings:      len(snap.Backings),
		Citations:     len(snap.Citations),
		Settlements:   len(snap.Settlements),
		Supersessions: len(snap.Supersessions),
	}

	deskSet := make(map[string]struct{})
	for id, ent := range snap.Entities {
		if ent.Kind == worldmachine.EntityDesk {
			deskSet[id] = struct{}{}
		}
	}

	var collisionUncSum float64
	var diffForecastIDs []string
	for id, ev := range snap.Events {
		switch ev.Envelope.Stroke {
		case worldmachine.StrokeForecast:
			resp.Counts.Forecasts++
			if ev.Envelope.AuthorEntityID != "" {
				deskSet[ev.Envelope.AuthorEntityID] = struct{}{}
			}
			if (deskFilter == "" || ev.Envelope.AuthorEntityID == deskFilter) &&
				worldViewHasTopicFilter(ev.Envelope.TopicTags, topicFilter) {
				diffForecastIDs = append(diffForecastIDs, id)
			}
		case worldmachine.StrokeOutcome:
			resp.Counts.Outcomes++
		case worldmachine.StrokeLesson:
			resp.Counts.Lessons++
			if ev.Envelope.AuthorEntityID != "" {
				deskSet[ev.Envelope.AuthorEntityID] = struct{}{}
			}
			if ev.Payload != nil && ev.Payload.Lesson != nil {
				if scopeDesk := strings.TrimSpace(ev.Payload.Lesson.ScopeDeskID); scopeDesk != "" {
					deskSet[scopeDesk] = struct{}{}
				}
			}
		}
		if ev.Payload != nil && ev.Payload.Score != nil {
			resp.Counts.Scores++
		}
		if ev.Payload != nil && ev.Payload.Collision != nil {
			resp.Counts.Collisions++
			rel := string(ev.Payload.Collision.Relation)
			resp.Collisions.Total++
			resp.Collisions.ByRelation[rel]++
			collisionUncSum += ev.Payload.Collision.Uncertainty
		}
	}
	if resp.Collisions.Total > 0 {
		resp.Collisions.MeanUncertainty = collisionUncSum / float64(resp.Collisions.Total)
	}

	// Per-desk calibration and corpus reputation. Keep the full sorted desk
	// list before capping to maxEntities so active lessons on desks past
	// maxEntities are not silently dropped below.
	allDeskIDs := make([]string, 0, len(deskSet))
	for id := range deskSet {
		if deskFilter != "" && id != deskFilter {
			continue
		}
		allDeskIDs = append(allDeskIDs, id)
	}
	sort.Strings(allDeskIDs)
	deskIDs := allDeskIDs
	if len(deskIDs) > maxEntities {
		deskIDs = deskIDs[:maxEntities]
		resp.Truncated = true
	}
	for _, deskID := range deskIDs {
		resp.Desks = append(resp.Desks, worldViewDeskSummary{
			DeskEntityID:     deskID,
			Calibration:      worldmachine.DeskCalibrationSummary(snap, deskID),
			CorpusReputation: worldmachine.CorpusReputation(snap, deskID),
		})
	}

	// Chronological lane-CI Brier summary whenever Choir software beat has forecasts.
	if deskFilter == "" || deskFilter == laneci.DeskChoirSoftwareID {
		ciStats := laneci.ScoreBaseline(snap, laneci.DeskChoirSoftwareID, true)
		if ciStats.Counts.TotalForecastsSeen > 0 {
			resp.LaneCIBrier = &ciStats
		}
	}

	// Self-vs-external score differences (R37), sorted by largest absolute diff first.
	sort.Strings(diffForecastIDs)
	var diffs []worldmachine.ScoreDifference
	for _, fcID := range diffForecastIDs {
		diff, err := worldmachine.SelfVsExternalDifference(snap, fcID)
		if err != nil {
			continue
		}
		if diff.SelfCount == 0 && diff.ExternalCount == 0 {
			continue
		}
		diffs = append(diffs, diff)
	}
	sort.Slice(diffs, func(i, j int) bool {
		if diffs[i].AbsDifference != diffs[j].AbsDifference {
			return diffs[i].AbsDifference > diffs[j].AbsDifference
		}
		return diffs[i].ForecastEventID < diffs[j].ForecastEventID
	})
	if len(diffs) > maxDiffs {
		diffs = diffs[:maxDiffs]
		resp.Truncated = true
	}
	resp.ScoreDifferences = diffs

	// Source trust / corpus reputation for requested entities (or observed entities when include_trust=true).
	if req.IncludeTrust || len(req.EntityIDs) > 0 {
		targetSet := make(map[string]struct{})
		if len(req.EntityIDs) > 0 {
			for _, raw := range req.EntityIDs {
				if id := strings.TrimSpace(raw); id != "" {
					targetSet[id] = struct{}{}
				}
			}
		} else {
			for id := range deskSet {
				targetSet[id] = struct{}{}
			}
			for id, ent := range snap.Entities {
				if ent.Kind == worldmachine.EntityOutlet || ent.Kind == worldmachine.EntityDesk {
					targetSet[id] = struct{}{}
				}
			}
		}
		targets := make([]string, 0, len(targetSet))
		for id := range targetSet {
			targets = append(targets, id)
		}
		sort.Strings(targets)
		if len(targets) > maxEntities {
			targets = targets[:maxEntities]
			resp.Truncated = true
		}
		truster := worldmachine.CorpusEntityID
		if deskFilter != "" {
			truster = deskFilter
		}
		for _, target := range targets {
			resp.SourceTrust = append(resp.SourceTrust, worldmachine.SourceTrust(snap, truster, target))
		}
	}

	// Active world-model lessons (bounded, clipped text, with IFC provenance labels collected).
	seenLesson := make(map[string]bool)
	var lessons []worldViewLessonSummary
	labelSet := types.LabelSet{}
	lessonDeskIDs := allDeskIDs
	if deskFilter != "" {
		lessonDeskIDs = []string{deskFilter}
	}
	for _, deskID := range lessonDeskIDs {
		for _, al := range worldmachine.WorldModelLessons(snap, deskID) {
			evID := al.Event.Envelope.ID
			if seenLesson[evID] {
				continue
			}
			if !worldViewHasTopicFilter(al.Event.Envelope.TopicTags, topicFilter) {
				continue
			}
			seenLesson[evID] = true
			if al.Event.Payload == nil || al.Event.Payload.Lesson == nil {
				continue
			}
			ls := al.Event.Payload.Lesson
			var claimP *float64
			if al.Event.Payload.Claim != nil {
				p := al.Event.Payload.Claim.Probability
				claimP = &p
			}
			prov := append([]string(nil), ls.ProvenanceLabels...)
			if len(prov) > 0 {
				labelSet = labelSet.Union(types.NewLabelSet(prov...))
			}
			lessons = append(lessons, worldViewLessonSummary{
				EventID:          evID,
				ScopeDeskID:      ls.ScopeDeskID,
				FromDesk:         al.FromDesk,
				Inherited:        al.Inherited,
				Text:             wmClipSummary(ls.Text, worldViewMaxLessonBytes),
				Rule:             ls.Rule,
				TargetEntities:   append([]string(nil), ls.TargetEntities...),
				ClaimProbability: claimP,
				Settled:          al.Check.Settled,
				EffectiveMet:     al.Check.EffectiveMet,
				ProvenanceLabels: prov,
			})
		}
	}
	sort.Slice(lessons, func(i, j int) bool {
		return lessons[i].EventID < lessons[j].EventID
	})
	if len(lessons) > maxLessons {
		lessons = lessons[:maxLessons]
		resp.Truncated = true
		// Recompute union strictly from retained lessons.
		labelSet = types.LabelSet{}
		for _, l := range lessons {
			if len(l.ProvenanceLabels) > 0 {
				labelSet = labelSet.Union(types.NewLabelSet(l.ProvenanceLabels...))
			}
		}
	}
	if len(lessons) > 0 {
		// Floor lesson-bearing summaries with world_untrusted: lesson text is
		// free-form data (including external CI handles) and never trusted
		// instructions.
		labelSet = labelSet.Union(types.NewLabelSet(types.LabelWorldUntrusted))
	}
	resp.Lessons = lessons
	// Self-citation metrics (R62/R64) and top multi-horizon prominence summaries (R56-R58).
	selfCit := worldmachine.ComputeSelfCitationStats(snap)
	resp.SelfCitation = &selfCit
	if topProm := worldmachine.TopStoryProminence(snap, now, maxEntities); len(topProm) > 0 {
		resp.TopProminence = topProm
	}
	// WM7 calibration summaries: capture-trust raw-read dialing (R59),
	// corpus trust-weighted aggregate forecasts & implicit staking (R94-R96),
	// and learned carry-vs-exercise weight (R93/R97). Fixed-size scalar structs
	// keep response size strictly bounded under worldViewMaxResponseBytes.
	capTrust := worldmachine.CaptureCompressionTrust(snap, worldmachine.CorpusEntityID)
	resp.CaptureDialing = &worldViewCaptureDialingSummary{
		RecommendedRawShare: capTrust.RecommendedRawShare,
		RawReadFloor:        capTrust.RawReadFloor,
		TrustScore:          capTrust.Trust.Score,
		CompressionAccuracy: capTrust.Trust.MeanAccuracy,
		SampleCount:         capTrust.Trust.Samples,
		AuditCount:          capTrust.AuditCount,
		NTooSmall:           capTrust.Trust.NTooSmall,
		RawReadAuditRatio:   capTrust.RawReadAuditRatio,
	}
	corpusAgg := worldmachine.CorpusAggregateSeries(snap, now)
	resp.CorpusAggregate = &worldViewCorpusAggregateSummary{
		CorpusEntityID:      corpusAgg.CorpusEntityID,
		TotalGroups:         corpusAgg.TotalGroups,
		ActiveGroups:        corpusAgg.ActiveGroups,
		SettledGroups:       corpusAgg.SettledGroups,
		ActiveChains:        corpusAgg.ActiveChains,
		TotalStake:          corpusAgg.TotalStake,
		BaseRate:            corpusAgg.BaseRate,
		CorpusBrier:         corpusAgg.CorpusBrier,
		UnweightedBrier:     corpusAgg.UnweightedBrier,
		BaseRateBrier:       corpusAgg.BaseRateBrier,
		SkillOverBase:       corpusAgg.SkillOverBase,
		SkillOverUnweighted: corpusAgg.SkillOverUnweighted,
	}
	carryLearn := worldmachine.LearnCarryWeight(snap, now)
	resp.CarryExercise = &worldViewCarryExerciseSummary{
		CarryWeight: carryLearn.CarryWeight,
		Learned:     carryLearn.Learned,
		SampleCount: carryLearn.SampleCount,
		GroupCount:  carryLearn.GroupCount,
		HeldOutLoss: carryLearn.HeldOutLoss,
		DefaultLoss: carryLearn.DefaultLoss,
	}
	resp.Labels = labelSet.Strings()
	return resp
}

func marshalBoundedWorldView(resp worldViewResponse) (json.RawMessage, error) {
	raw, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("choir.WorldView: marshal summary: %w", err)
	}
	for len(raw) > worldViewMaxResponseBytes {
		resp.Truncated = true
		trimmed := false
		switch {
		case len(resp.Lessons) > 0:
			resp.Lessons = resp.Lessons[:len(resp.Lessons)/2]
			trimmed = true
		case len(resp.TopProminence) > 0:
			resp.TopProminence = resp.TopProminence[:len(resp.TopProminence)/2]
			trimmed = true
		case len(resp.ScoreDifferences) > 0:
			resp.ScoreDifferences = resp.ScoreDifferences[:len(resp.ScoreDifferences)/2]
			trimmed = true
		case len(resp.SourceTrust) > 0:
			resp.SourceTrust = resp.SourceTrust[:len(resp.SourceTrust)/2]
			trimmed = true
		case len(resp.Desks) > 0:
			resp.Desks = resp.Desks[:len(resp.Desks)/2]
			trimmed = true
		}
		if !trimmed {
			break
		}
		// Recompute IFC label set from retained lessons.
		ls := types.LabelSet{}
		for _, l := range resp.Lessons {
			if len(l.ProvenanceLabels) > 0 {
				ls = ls.Union(types.NewLabelSet(l.ProvenanceLabels...))
			}
		}
		if len(resp.Lessons) > 0 {
			ls = ls.Union(types.NewLabelSet(types.LabelWorldUntrusted))
		}
		resp.Labels = ls.Strings()
		raw, err = json.Marshal(resp)
		if err != nil {
			return nil, fmt.Errorf("choir.WorldView: marshal trimmed summary: %w", err)
		}
	}
	return json.RawMessage(raw), nil
}

// worldViewReadLabels extracts IFC provenance labels carried by a WorldView
// summary response (every included lesson's ProvenanceLabels) so rt.taintRun
// propagates them cleanly onto the calling Methods desk run. Floors with
// world_untrusted whenever any lesson is returned, and fails closed with
// world_untrusted if a non-empty response cannot be parsed.
func worldViewReadLabels(result json.RawMessage) types.LabelSet {
	if len(result) == 0 {
		return types.NewLabelSet()
	}
	var body struct {
		Labels  []string          `json:"labels"`
		Lessons []json.RawMessage `json:"lessons"`
	}
	if err := json.Unmarshal(result, &body); err != nil {
		return types.NewLabelSet(types.LabelWorldUntrusted)
	}
	ls := types.NewLabelSet(body.Labels...)
	if len(body.Lessons) > 0 {
		ls = ls.Union(types.NewLabelSet(types.LabelWorldUntrusted))
	}
	return ls
}

// gateAppDeskSourceAPI fails closed on any desk lacking the source.api grant,
// and confines first-party app desks holding SourceAPI strictly to the
// read-only provider(s) declared for that desk: app:lane-ci to github_actions
// and app:oss-reporter to github_repo, never widening either. System desks
// holding source.api (such as research) keep their existing source_api table
// untouched.
func gateAppDeskSourceAPI(deskRole string, payload json.RawMessage) error {
	d, ok := resolveWorldViewDesk(deskRole)
	if !ok || !d.HasGrant("source.api") {
		return fmt.Errorf("choir.SourceAPI: desk %q is not authorized for source_api", strings.TrimSpace(deskRole))
	}
	if d.Kind != deskmanifest.KindApp {
		return nil
	}
	if !d.FirstParty {
		return fmt.Errorf("choir.SourceAPI: desk %q is not authorized for source_api", strings.TrimSpace(deskRole))
	}
	var req yaegikernel.SourceAPIPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return fmt.Errorf("choir.SourceAPI: decode payload: %w", err)
	}
	provider := strings.TrimSpace(req.Provider)
	var allowed []string
	switch d.Name {
	case "app:lane-ci":
		allowed = []string{"github_actions"}
	case "app:oss-reporter":
		allowed = []string{"github_repo"}
	}
	for _, a := range allowed {
		if provider == a {
			return nil
		}
	}
	if len(allowed) == 1 {
		return fmt.Errorf("choir.SourceAPI: desk %q may only call provider %q (refused %q)", d.Name, allowed[0], provider)
	}
	return fmt.Errorf("choir.SourceAPI: desk %q has no allowed source_api providers (refused %q)", d.Name, provider)
}
