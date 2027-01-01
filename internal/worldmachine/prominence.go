package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// K9 Station WM6: Multi-horizon prominence forecasts (replacing subjective 1-10
// importance; R56-R58), count-aware ProminenceCheck (Laws L1/L3/L4/L5), generic
// horizon-settlement sweep, overlapping beat stories & retrievable Choir
// prediction retrieval (R62/R64/R73/R83-R84), and Choir self-citation metrics.

const (
	// ProminenceTargetKind identifies multi-horizon prominence ClaimSpec events
	// across past, nowcast, and forecast tenses.
	ProminenceTargetKind = "prominence"

	// ProminenceTopicTag tags multi-horizon prominence events in TopicTags.
	ProminenceTopicTag = "prominence"

	// ProminenceDefaultGraceBuffer is the default Law L3 grace buffer applied
	// to prominence forecasts when the caller omits one.
	ProminenceDefaultGraceBuffer = 15 * time.Minute

	// prominenceDocTagPrefix links a prominence event to its story document in
	// TopicTags so StoryProminenceScore can look it up without polluting
	// JoinedEntities with non-topical doc: entities.
	prominenceDocTagPrefix = "doc:"

	// prominenceHorizonTagPrefix records the canonical horizon bucket tag.
	prominenceHorizonTagPrefix = "horizon:"

	// textureRevEventPrefix identifies Texture revision events in snap.Events.
	textureRevEventPrefix = "wm:texture_rev:"

	// laneCITargetKind and laneCITopicTag identify lane-CI's specialized
	// forecasts so the generic horizon sweep preserves lane-CI's own settler.
	laneCITargetKind = "lane_ci_failure"
	laneCITopicTag   = "lane-ci"

	// ProminenceValueProvenanceTagPrefix tags a prominence forecast with how
	// its probability was produced: declared by the writer or the automatic
	// default ladder. It is persisted on the event's existing TopicTags and is
	// read only as provenance; the numeric probability is never used to guess.
	ProminenceValueProvenanceTagPrefix = "prominence_value:"
	ProminenceValueDeclared            = "declared"
	ProminenceValueDefault             = "default"
	ProminenceValueMissing             = "missing"
	ProminenceValueUnknown             = "unknown"

	// ProminenceWitness* are the class labels for met witness provenance.
	// Historical snapshot outcomes have only the earliest stored settlement
	// witness, so they stay unknown; new met transitions classify all matched
	// sources seen by the existing settlement-time check. Non-search means the
	// matched sources are proven not search-discovered, not that their
	// publishers are independent.
	ProminenceWitnessOwnSearchOnly = "own_search_only"
	ProminenceWitnessNonSearch     = "non_search"
	ProminenceWitnessUnknown       = "unknown"

	// ProminenceSweepScopePreSettle labels the aggregate as a snapshot taken
	// from the sweep's existing snapshot before this call settles due forecasts.
	ProminenceSweepScopePreSettle = "pre_settle_snapshot"
)

// ProminenceHorizonsHours is the canonical multi-horizon ladder (1h, 24h, 7d, 30d)
// from world-machine-spec-2026-12-10.md §3 (R56-R58): short horizons give fast
// feedback; long horizons measure lasting significance.
var ProminenceHorizonsHours = []int{1, 24, 168, 720}

// nonTopicalEntityPrefixes are internal scaffolding prefixes stripped from
// prominence JoinedEntities so post-call world captures mentioning topical
// entities actually resolve prominence mechanically.
var nonTopicalEntityPrefixes = []string{
	"doc:",
	"desk:",
	"record:",
	"capture:",
	"egress_check:",
	"kind:",
	"grant:",
	"read:",
	OwnerPrivateLabelPrefix,
}

// IsProminenceEvent reports whether ev carries a multi-horizon prominence claim.
func IsProminenceEvent(ev Event) bool {
	return ev.Payload != nil && ev.Payload.Claim != nil && strings.TrimSpace(ev.Payload.Claim.TargetKind) == ProminenceTargetKind
}

// ProminenceValueProvenance returns the forecast probability's recorded
// provenance from its emitted tag only: declared or default when exactly one
// recognised tag is present, missing when none is present, and unknown when
// tags conflict or are not recognised. It never inspects the numeric
// probability, so 0.5 alone is never called a default.
func ProminenceValueProvenance(ev Event) string {
	seen := make(map[string]struct{}, 1)
	for _, tag := range ev.Envelope.TopicTags {
		tag = strings.TrimSpace(tag)
		if !strings.HasPrefix(tag, ProminenceValueProvenanceTagPrefix) {
			continue
		}
		seen[strings.TrimSpace(strings.TrimPrefix(tag, ProminenceValueProvenanceTagPrefix))] = struct{}{}
	}
	if len(seen) == 0 {
		return ProminenceValueMissing
	}
	if len(seen) != 1 {
		return ProminenceValueUnknown
	}
	for value := range seen {
		switch value {
		case ProminenceValueDeclared, ProminenceValueDefault:
			return value
		default:
			return ProminenceValueUnknown
		}
	}
	return ProminenceValueUnknown
}

// isTopicalEntity reports whether entityID is a real topical entity rather than
// internal document/desk/egress/private scaffolding.
func isTopicalEntity(entityID string) bool {
	s := strings.TrimSpace(entityID)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	for _, pref := range nonTopicalEntityPrefixes {
		if strings.HasPrefix(lower, pref) {
			return false
		}
	}
	return true
}

// FilterTopicalEntities returns the sorted, deduplicated topical entities from
// entities, stripping non-topical doc:/desk:/record:/capture:/owner_private: IDs.
func FilterTopicalEntities(entities []string) []string {
	if len(entities) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]struct{}, len(entities))
	for _, raw := range entities {
		id := strings.TrimSpace(raw)
		if !isTopicalEntity(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ProminenceForecastEventID returns a deterministic event ID for one story's
// prominence commitment at horizonHours.
func ProminenceForecastEventID(storyDocID, revKey string, horizonHours int) string {
	doc := strings.TrimSpace(storyDocID)
	rev := strings.TrimSpace(revKey)
	if rev == "" {
		rev = "head"
	}
	return fmt.Sprintf("wm:prominence:%s:%s:%dh", doc, rev, horizonHours)
}

// ProminenceForecastItem specifies one horizon entry when recording multi-horizon
// prominence commitments for a story.
type ProminenceForecastItem struct {
	HorizonHours int      `json:"horizon_hours"`
	Probability  float64  `json:"probability"`
	RangeMin     *float64 `json:"range_min,omitempty"`
	RangeMax     *float64 `json:"range_max,omitempty"`
	Tense        Tense    `json:"tense,omitempty"`
	Summary      string   `json:"summary,omitempty"`
}

// StoryProminenceInput specifies a batch of multi-horizon prominence commitments
// authored by a desk for a story over its topical entities.
type StoryProminenceInput struct {
	StoryDocID        string
	RevisionKey       string
	AuthorEntityID    string
	TopicalEntities   []string
	TopicTags         []string
	ProvenanceLabels  []string
	CreatedAt         time.Time
	GraceBuffer       time.Duration
	Items             []ProminenceForecastItem
	SupersedePrevious bool
	// CandidateRevisionKeys bounds cold target lookups to this story's
	// revisions. Omit when revision history is unavailable.
	CandidateRevisionKeys []string
	// ValueProvenance is ProminenceValueDeclared when the writer declared the
	// horizons, or ProminenceValueDefault for the automatic 0.5 ladder. Empty
	// preserves an untagged legacy event (classified missing, not default).
	ValueProvenance string
}

// RecordStoryProminenceForecasts persists multi-horizon prominence commitments
// across past, nowcast, and forecast tenses, joining ONLY topical entities
// (never doc: entities) and linking the story via TopicTags ("doc:<storyDocID>").
func RecordStoryProminenceForecasts(ctx context.Context, wm *Store, in StoryProminenceInput) ([]Event, error) {
	if wm == nil {
		return nil, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	docID := strings.TrimSpace(in.StoryDocID)
	authorID := strings.TrimSpace(in.AuthorEntityID)
	if docID == "" || authorID == "" {
		return nil, fmt.Errorf("%w: story_doc_id and author_entity_id are required", ErrInvalidInput)
	}
	if len(in.Items) == 0 {
		return nil, fmt.Errorf("%w: at least one prominence item is required", ErrInvalidInput)
	}
	valueProv := strings.TrimSpace(in.ValueProvenance)
	if valueProv != "" && valueProv != ProminenceValueDeclared && valueProv != ProminenceValueDefault {
		return nil, fmt.Errorf("%w: invalid prominence value provenance %q", ErrInvalidInput, in.ValueProvenance)
	}
	topical := FilterTopicalEntities(in.TopicalEntities)
	if len(topical) == 0 {
		return nil, fmt.Errorf("%w: prominence forecasts require at least one topical entity (doc: and desk: entities are excluded)", ErrInvalidInput)
	}
	now := in.CreatedAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	grace := in.GraceBuffer
	if grace <= 0 {
		grace = ProminenceDefaultGraceBuffer
	}

	// The forecasts a new one may supersede are read out before any write, so
	// nothing holds the snapshot while this call commits.
	var active []Event
	var cold *Snapshot
	if in.SupersedePrevious {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if snap, release, ok := wm.TryAcquireSharedSnapshot(); ok {
			active = activeProminenceForecasts(snap, docID, authorID, now)
			release()
		} else {
			var err error
			if len(in.CandidateRevisionKeys) > 0 {
				cold, err = wm.coldProminenceTargetsByRevisions(ctx, docID, authorID, in.CandidateRevisionKeys, in.Items, now)
			} else {
				cold, err = wm.coldProminenceTargets(ctx, docID, authorID, now)
			}
			if err != nil {
				return nil, err
			}
			active = activeProminenceForecasts(cold, docID, authorID, now)
		}
	}

	out := make([]Event, 0, len(in.Items))
	for _, item := range in.Items {
		if item.HorizonHours <= 0 || item.HorizonHours > 87600 {
			return nil, fmt.Errorf("%w: invalid prominence horizon_hours %d", ErrInvalidInput, item.HorizonHours)
		}
		if !validProb(item.Probability) {
			return nil, fmt.Errorf("%w: prominence probability %v out of [0,1]", ErrInvalidInput, item.Probability)
		}
		if item.RangeMin != nil && (math.IsNaN(*item.RangeMin) || math.IsInf(*item.RangeMin, 0) || *item.RangeMin < 0) {
			return nil, fmt.Errorf("%w: invalid prominence range_min", ErrInvalidInput)
		}
		if item.RangeMax != nil && (math.IsNaN(*item.RangeMax) || math.IsInf(*item.RangeMax, 0) || *item.RangeMax < 0) {
			return nil, fmt.Errorf("%w: invalid prominence range_max", ErrInvalidInput)
		}
		if item.RangeMin != nil && item.RangeMax != nil && *item.RangeMax < *item.RangeMin {
			return nil, fmt.Errorf("%w: prominence range_max < range_min", ErrInvalidInput)
		}

		tense := item.Tense
		if tense == "" {
			tense = TenseForecast
		}
		if !validTense(tense) {
			return nil, fmt.Errorf("%w: invalid prominence tense %q", ErrInvalidInput, tense)
		}
		stroke := StrokeForecast
		horizon := now.Add(time.Duration(item.HorizonHours) * time.Hour)
		span := TimeSpan{Start: now, End: horizon}
		if tense == TensePast {
			stroke = StrokeOutcome
			span = TimeSpan{Start: now.Add(-time.Duration(item.HorizonHours) * time.Hour), End: now}
			horizon = time.Time{}
		}

		evID := ProminenceForecastEventID(docID, in.RevisionKey, item.HorizonHours)
		provLabels := normalizeIDs(in.ProvenanceLabels)
		tags := []string{
			ProminenceTopicTag,
			prominenceDocTagPrefix + docID,
			fmt.Sprintf("%s%dh", prominenceHorizonTagPrefix, item.HorizonHours),
			"tense:" + string(tense),
		}
		if valueProv != "" {
			tags = append(tags, ProminenceValueProvenanceTagPrefix+valueProv)
		}
		for _, t := range in.TopicTags {
			if nt := strings.TrimSpace(t); nt != "" {
				tags = append(tags, nt)
			}
		}
		for _, lbl := range provLabels {
			if IsOwnerPrivateLabel(lbl) {
				tags = append(tags, lbl)
			}
		}

		var supID string
		if in.SupersedePrevious && stroke == StrokeForecast && !HasOwnerPrivateLabel(provLabels) && !HasOwnerPrivateLabel(tags) {
			supID = latestProminenceForecast(active, item.HorizonHours, evID)
		}

		var rangeMinCopy, rangeMaxCopy *float64
		if item.RangeMin != nil {
			v := *item.RangeMin
			rangeMinCopy = &v
		}
		if item.RangeMax != nil {
			v := *item.RangeMax
			rangeMaxCopy = &v
		}

		ev := Event{
			Envelope: EventEnvelope{
				ID:                evID,
				AuthorEntityID:    authorID,
				Stroke:            stroke,
				Tense:             tense,
				Span:              span,
				BackingKind:       BackingClaim,
				InterventionMode:  InterventionBaseline,
				CreatedAt:         now,
				Horizon:           horizon,
				GraceBuffer:       grace,
				JoinedEntities:    topical,
				SupersedesEventID: supID,
				TopicTags:         tags,
				ProvenanceLabels:  provLabels,
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability: item.Probability,
					Horizon:     horizon,
					GraceBuffer: grace,
					RangeMin:    rangeMinCopy,
					RangeMax:    rangeMaxCopy,
					TargetKind:  ProminenceTargetKind,
					Summary:     strings.TrimSpace(item.Summary),
				},
			},
		}
		if stroke == StrokeOutcome {
			ev.Envelope.GraceBuffer = 0
			ev.Payload.Claim.GraceBuffer = 0
		}
		out = append(out, ev)
	}
	if len(out) == 0 {
		return out, nil
	}
	if len(out) == 1 {
		if err := wm.callBatchWithTargets(ctx, out, cold); err != nil && !errors.Is(err, ErrAlreadyExists) {
			return nil, err
		}
		return out, nil
	}
	if err := wm.callBatchWithTargets(ctx, out, cold); err != nil {
		if !errors.Is(err, ErrAlreadyExists) && !errors.Is(err, ErrConflict) {
			return nil, err
		}
		// Preserve exact per-item Call semantics when an item already exists
		// with different content or raced against another writer.
		for _, ev := range out {
			if itemErr := wm.callBatchWithTargets(ctx, []Event{ev}, cold); itemErr != nil && !errors.Is(itemErr, ErrAlreadyExists) {
				return nil, itemErr
			}
		}
	}
	return out, nil
}

// coldProminenceTargets keeps every forecast by this author, including
// superseders without a prominence tag. Only candidate targets need their
// deterministic settlement and supersession slots read. Forecasts are
// immutable and buildSupersessionWrite fences both slots against races.
func (s *Store) coldProminenceTargets(ctx context.Context, docID, authorID string, at time.Time) (*Snapshot, error) {
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	rows, err := s.backend.LoadWMForecastsByAuthor(ctx, s.scope.OwnerID, s.scope.ComputerID, authorID)
	if err != nil {
		return nil, err
	}
	snap := newWorldSnapshot()
	for _, obj := range rows {
		apply, _, err := decodeSnapshotObject(obj)
		if err != nil {
			return nil, err
		}
		apply(snap)
	}
	return s.loadProminenceSlots(ctx, snap, docID, authorID, at)
}

func (s *Store) coldProminenceTargetsByRevisions(ctx context.Context, docID, authorID string, keys []string, items []ProminenceForecastItem, at time.Time) (*Snapshot, error) {
	snap := newWorldSnapshot()
	seen := make(map[string]bool)
	for _, key := range keys {
		for _, item := range items {
			id := ProminenceForecastEventID(docID, key, item.HorizonHours)
			if seen[id] {
				continue
			}
			seen[id] = true
			ev, ok, err := s.GetEvent(ctx, id)
			if err != nil {
				return nil, err
			}
			if ok {
				snap.Events[id] = ev
			}
		}
	}
	if _, err := s.loadProminenceSlots(ctx, snap, docID, authorID, at); err != nil {
		return nil, err
	}
	// supersederOf verifies the author and backlink on the citing event.
	// A non-prominence forecast can occupy this slot too. Use it as a
	// witness only, never as a new candidate lacking its own slot checks.
	for _, id := range snap.Supersessions {
		if _, ok := snap.Events[id]; ok {
			continue
		}
		ev, ok, err := s.GetEvent(ctx, id)
		if err != nil {
			return nil, err
		}
		if ok {
			snap.Events[id] = ev
		}
	}
	// Decide all exclusions before pruning, so a chain A <- B <- C
	// still excludes A even when C is outside the requested revisions.
	var exclude []string
	for id := range snap.Events {
		if !seen[id] || supersederOf(snap, id) != "" {
			exclude = append(exclude, id)
		}
	}
	for _, id := range exclude {
		delete(snap.Events, id)
	}
	return snap, nil
}

func (s *Store) loadProminenceSlots(ctx context.Context, snap *Snapshot, docID, authorID string, at time.Time) (*Snapshot, error) {
	for _, target := range activeProminenceForecasts(snap, docID, authorID, at) {
		id := target.Envelope.ID
		for _, slot := range []struct {
			kind objectgraph.ObjectKind
			key  string
		}{{KindSettlement, id}, {KindCitation, supersessionSlotKey(id)}} {
			cid, err := s.canonicalID(slot.kind, slot.key)
			if err != nil {
				return nil, err
			}
			obj, err := s.backend.LoadObject(ctx, cid)
			if errors.Is(err, objectgraph.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if obj.Tombstone {
				continue
			}
			apply, _, err := decodeSnapshotObject(obj)
			if err != nil {
				return nil, err
			}
			apply(snap)
		}
	}
	return snap, nil
}

// activeProminenceForecasts lists docID's unsettled, unsuperseded, non-private
// prominence forecasts by authorID created at or before at.
func activeProminenceForecasts(snap *Snapshot, docID, authorID string, at time.Time) []Event {
	docTag := prominenceDocTagPrefix + docID
	var out []Event
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke != StrokeForecast || ev.Envelope.AuthorEntityID != authorID {
			continue
		}
		if !IsProminenceEvent(ev) || IsOwnerPrivateEvent(ev) {
			continue
		}
		if _, settled := snap.Settlements[id]; settled {
			continue
		}
		if supersederOf(snap, id) != "" {
			continue
		}
		if ev.Envelope.CreatedAt.After(at) || !eventHasTag(ev, docTag) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// latestProminenceForecast picks from active the newest forecast of
// horizonHours other than excludeID, or "".
func latestProminenceForecast(active []Event, horizonHours int, excludeID string) string {
	hTag := fmt.Sprintf("%s%dh", prominenceHorizonTagPrefix, horizonHours)
	var bestID string
	var bestAt time.Time
	for _, ev := range active {
		id := ev.Envelope.ID
		if id == excludeID || (!eventHasTag(ev, hTag) && prominenceHorizonHours(ev) != horizonHours) {
			continue
		}
		if bestID == "" || ev.Envelope.CreatedAt.After(bestAt) || (ev.Envelope.CreatedAt.Equal(bestAt) && id > bestID) {
			bestID = id
			bestAt = ev.Envelope.CreatedAt
		}
	}
	return bestID
}

// ProminenceCheckResult is the pure count-aware evaluation of a prominence
// forecast under strict per-source Law L4 and Law L3 grace-buffered settlement.
type ProminenceCheckResult struct {
	ForecastID      string             `json:"forecast_id"`
	HorizonHours    int                `json:"horizon_hours"`
	ObservedCount   int                `json:"observed_count"`
	RangeMin        *float64           `json:"range_min,omitempty"`
	RangeMax        *float64           `json:"range_max,omitempty"`
	Probability     float64            `json:"probability"`
	Settled         bool               `json:"settled"`
	Settlement      *HorizonSettlement `json:"settlement,omitempty"`
	LiveMet         bool               `json:"live_met"`
	EffectiveMet    bool               `json:"effective_met"`
	BrierError      float64            `json:"brier_error"`
	CountError      float64            `json:"count_error"`
	WitnessSourceID string             `json:"witness_source_id,omitempty"`
	WitnessEventID  string             `json:"witness_event_id,omitempty"`
	Superseded      bool               `json:"superseded"`
	SupersededBy    string             `json:"superseded_by,omitempty"`
}

// ProminenceCheck evaluates a multi-horizon prominence forecast purely from
// snap (Laws L1, L3, L4, L5). It counts post-call non-owner-private external
// sources (src.ArrivedAt > fc.Envelope.CreatedAt strictly per Law L4, within
// [span.Start, horizon] and <= now when now is non-zero) mentioning any joined
// topical entity, compares against RangeMin/RangeMax when set (or >= 1 binary
// fallback), and computes BrierError and CountError.
func ProminenceCheck(snap *Snapshot, forecastEventID string, now time.Time) (ProminenceCheckResult, error) {
	res, _, err := prominenceCheckWithSummary(snap, forecastEventID, now, false)
	return res, err
}

type prominenceWitnessSummary struct {
	search    int
	nonSearch int
	unknown   int
}

func (s *prominenceWitnessSummary) addSource(src Source) {
	if strings.EqualFold(strings.TrimSpace(src.Metadata["search_provenance_unknown"]), "true") {
		s.unknown++
		return
	}
	switch strings.ToLower(strings.TrimSpace(src.Metadata["search_discovered"])) {
	case "true":
		s.search++
	case "false":
		s.nonSearch++
	default:
		s.unknown++
	}
}

func (s prominenceWitnessSummary) class() string {
	total := s.search + s.nonSearch + s.unknown
	switch {
	case total == 0 || s.unknown > 0:
		return ProminenceWitnessUnknown
	case s.search == total:
		return ProminenceWitnessOwnSearchOnly
	case s.nonSearch == total:
		return ProminenceWitnessNonSearch
	default:
		return ProminenceWitnessUnknown
	}
}

// prominenceCheckWithWitnessSummary returns the same check plus the provenance
// summary of every matched source collected during the existing matching
// traversal; it never performs a second source pass.
func prominenceCheckWithWitnessSummary(snap *Snapshot, forecastEventID string, now time.Time) (ProminenceCheckResult, prominenceWitnessSummary, error) {
	return prominenceCheckWithSummary(snap, forecastEventID, now, true)
}

func prominenceCheckWithSummary(snap *Snapshot, forecastEventID string, now time.Time, collectWitnessSummary bool) (ProminenceCheckResult, prominenceWitnessSummary, error) {
	res, fc, topical, err := prominenceCheckStart(snap, forecastEventID)
	if err != nil {
		return ProminenceCheckResult{}, prominenceWitnessSummary{}, err
	}
	horizon := fc.EffectiveHorizon()
	var witnessSource Source
	var witnessEventID string
	found := false
	observed := 0
	var summary prominenceWitnessSummary

	if len(topical) > 0 {
		for srcID, b := range snap.Backings {
			src, exists := snap.Sources[srcID]
			if !exists {
				continue
			}
			// Exclude owner-private sources and internal Choir desk artifacts
			// so Choir cannot self-inflate prominence counts.
			if IsOwnerPrivateSource(src) {
				continue
			}
			if strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			// Strict per-source Law L4: strictly after forecast CreatedAt.
			if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
				continue
			}
			if !fc.Envelope.Span.Start.IsZero() && src.ArrivedAt.Before(fc.Envelope.Span.Start) {
				continue
			}
			if !horizon.IsZero() && src.ArrivedAt.After(horizon) {
				continue
			}
			if !fc.Envelope.Span.End.IsZero() && src.ArrivedAt.After(fc.Envelope.Span.End) {
				continue
			}
			if !now.IsZero() && src.ArrivedAt.After(now.UTC()) {
				continue
			}
			if !hasIntersection(topical, src.Mentions) {
				continue
			}
			observed++
			if collectWitnessSummary {
				summary.addSource(src)
			}
			if !found || src.ArrivedAt.Before(witnessSource.ArrivedAt) ||
				(src.ArrivedAt.Equal(witnessSource.ArrivedAt) && src.ID < witnessSource.ID) {
				found = true
				witnessSource = src
				witnessEventID = b.EventID
			}
		}
	}

	if found {
		res.WitnessSourceID = witnessSource.ID
		res.WitnessEventID = witnessEventID
	}
	prominenceCheckFinish(snap, &res, observed)
	return res, summary, nil
}

// prominenceCheckStart fills the parts of a check that do not depend on
// sources, and returns the forecast and its topical entities.
func prominenceCheckStart(snap *Snapshot, forecastEventID string) (ProminenceCheckResult, Event, []string, error) {
	if snap == nil {
		return ProminenceCheckResult{}, Event{}, nil, fmt.Errorf("%w: nil snapshot", ErrInvalidInput)
	}
	fc, ok := snap.Events[forecastEventID]
	if !ok {
		return ProminenceCheckResult{}, Event{}, nil, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastEventID)
	}
	res := ProminenceCheckResult{
		ForecastID:   forecastEventID,
		HorizonHours: prominenceHorizonHours(fc),
	}
	if supBy := supersederOf(snap, forecastEventID); supBy != "" {
		res.Superseded = true
		res.SupersededBy = supBy
	}
	if fc.Payload != nil && fc.Payload.Claim != nil {
		res.Probability = fc.Payload.Claim.Probability
		if fc.Payload.Claim.RangeMin != nil {
			v := *fc.Payload.Claim.RangeMin
			res.RangeMin = &v
		}
		if fc.Payload.Claim.RangeMax != nil {
			v := *fc.Payload.Claim.RangeMax
			res.RangeMax = &v
		}
	}
	return res, fc, FilterTopicalEntities(fc.Envelope.JoinedEntities), nil
}

// prominenceCheckFinish scores an observed source count against the forecast.
func prominenceCheckFinish(snap *Snapshot, res *ProminenceCheckResult, observed int) {
	res.ObservedCount = observed
	if res.RangeMin != nil || res.RangeMax != nil {
		met := true
		if res.RangeMin != nil && float64(observed) < *res.RangeMin {
			met = false
		}
		if res.RangeMax != nil && float64(observed) > *res.RangeMax {
			met = false
		}
		res.LiveMet = met
	} else {
		res.LiveMet = observed >= 1
	}

	if st, settled := snap.Settlements[res.ForecastID]; settled {
		stCopy := st
		res.Settled = true
		res.Settlement = &stCopy
		res.EffectiveMet = st.Verdict == VerdictMet
	} else {
		res.EffectiveMet = res.LiveMet
	}

	y := 0.0
	if res.EffectiveMet {
		y = 1.0
	}
	d := res.Probability - y
	res.BrierError = d * d
	res.CountError = prominenceCountError(observed, res.RangeMin, res.RangeMax, res.EffectiveMet)
}

// prominenceCheckIndexed is ProminenceCheck reading a source index built from
// the same snapshot instead of scanning every backing.
func prominenceCheckIndexed(snap *Snapshot, forecastEventID string, now time.Time, idx *prominenceSourceIndex) (ProminenceCheckResult, error) {
	res, fc, topical, err := prominenceCheckStart(snap, forecastEventID)
	if err != nil {
		return ProminenceCheckResult{}, err
	}
	observed, witness := idx.observe(fc, topical, now)
	if witness != nil {
		res.WitnessSourceID = witness.id
		res.WitnessEventID = witness.eventID
	}
	prominenceCheckFinish(snap, &res, observed)
	return res, nil
}

// prominenceSource is one source that may count toward a prominence forecast.
type prominenceSource struct {
	arrivedAt time.Time
	id        string
	eventID   string
}

type prominenceEntitySources struct {
	sorted bool
	ords   []int32
}

// prominenceSourceIndex maps an entity to the backed sources mentioning it
// that ProminenceCheck may count: not owner-private and not written by a Choir
// desk. Lists are ordered by (arrival, ID) when first read. It belongs to one
// goroutine and one snapshot.
type prominenceSourceIndex struct {
	sources  []prominenceSource
	byEntity map[string]*prominenceEntitySources
	// seen[ord] == pass marks a source already counted for this forecast
	// under another of its entities.
	seen []uint32
	pass uint32
}

func newProminenceSourceIndex(snap *Snapshot) *prominenceSourceIndex {
	idx := &prominenceSourceIndex{byEntity: make(map[string]*prominenceEntitySources)}
	for srcID, b := range snap.Backings {
		src, ok := snap.Sources[srcID]
		if !ok || len(src.Mentions) == 0 || strings.TrimSpace(src.SourceDeskID) != "" || IsOwnerPrivateSource(src) {
			continue
		}
		ord := int32(len(idx.sources))
		idx.sources = append(idx.sources, prominenceSource{arrivedAt: src.ArrivedAt, id: src.ID, eventID: b.EventID})
		for _, ent := range src.Mentions {
			list := idx.byEntity[ent]
			if list == nil {
				list = &prominenceEntitySources{}
				idx.byEntity[ent] = list
			}
			// A source naming an entity twice is listed once.
			if n := len(list.ords); n == 0 || list.ords[n-1] != ord {
				list.ords = append(list.ords, ord)
			}
		}
	}
	idx.seen = make([]uint32, len(idx.sources))
	return idx
}

// window returns ent's sources that arrived inside fc's bounds, the bounds of
// ProminenceCheck: strictly after CreatedAt, from Span.Start, and no later
// than the horizon, Span.End and now (each only when set).
func (idx *prominenceSourceIndex) window(ent string, fc Event, horizon, now time.Time) []int32 {
	list := idx.byEntity[ent]
	if list == nil {
		return nil
	}
	if !list.sorted {
		slices.SortFunc(list.ords, func(a, b int32) int {
			x, y := &idx.sources[a], &idx.sources[b]
			if c := x.arrivedAt.Compare(y.arrivedAt); c != 0 {
				return c
			}
			return strings.Compare(x.id, y.id)
		})
		list.sorted = true
	}
	lo := sort.Search(len(list.ords), func(i int) bool {
		at := idx.sources[list.ords[i]].arrivedAt
		return at.After(fc.Envelope.CreatedAt) &&
			(fc.Envelope.Span.Start.IsZero() || !at.Before(fc.Envelope.Span.Start))
	})
	rest := list.ords[lo:]
	hi := sort.Search(len(rest), func(i int) bool {
		at := idx.sources[rest[i]].arrivedAt
		return (!horizon.IsZero() && at.After(horizon)) ||
			(!fc.Envelope.Span.End.IsZero() && at.After(fc.Envelope.Span.End)) ||
			(!now.IsZero() && at.After(now))
	})
	return rest[:hi]
}

// observe counts the distinct sources inside fc's bounds that mention any of
// topical, and returns the earliest of them (nil when none).
func (idx *prominenceSourceIndex) observe(fc Event, topical []string, now time.Time) (int, *prominenceSource) {
	if !now.IsZero() {
		now = now.UTC()
	}
	horizon := fc.EffectiveHorizon()
	idx.pass++
	observed := 0
	var witness *prominenceSource
	for _, ent := range topical {
		ords := idx.window(ent, fc, horizon, now)
		if len(ords) == 0 {
			continue
		}
		first := &idx.sources[ords[0]]
		if witness == nil || first.arrivedAt.Before(witness.arrivedAt) ||
			(first.arrivedAt.Equal(witness.arrivedAt) && first.id < witness.id) {
			witness = first
		}
		if len(topical) == 1 {
			return len(ords), witness
		}
		for _, ord := range ords {
			if idx.seen[ord] != idx.pass {
				idx.seen[ord] = idx.pass
				observed++
			}
		}
	}
	return observed, witness
}

func prominenceCountError(observed int, rangeMin, rangeMax *float64, effectiveMet bool) float64 {
	obs := float64(observed)
	if rangeMin != nil || rangeMax != nil {
		if rangeMin != nil && obs < *rangeMin {
			return *rangeMin - obs
		}
		if rangeMax != nil && obs > *rangeMax {
			return obs - *rangeMax
		}
		return 0
	}
	if effectiveMet {
		return 0
	}
	return 1
}

// HorizonProminenceEntry summarizes one horizon bucket in a story's multi-horizon
// prominence ladder.
type HorizonProminenceEntry struct {
	HorizonHours  int      `json:"horizon_hours"`
	EventID       string   `json:"event_id"`
	Tense         Tense    `json:"tense"`
	Probability   float64  `json:"probability"`
	RangeMin      *float64 `json:"range_min,omitempty"`
	RangeMax      *float64 `json:"range_max,omitempty"`
	ObservedCount int      `json:"observed_count"`
	Settled       bool     `json:"settled"`
	EffectiveMet  bool     `json:"effective_met"`
	BrierError    float64  `json:"brier_error"`
	Surprise      float64  `json:"surprise"`
}

// StoryProminenceSummary is the pure normalized multi-horizon prominence view
// for one story document, combining latest-chain multi-horizon forecasts across
// the canonical ladder plus live surprise and settled calibration (excluding
// owner-private events; Laws L1 & L5).
type StoryProminenceSummary struct {
	StoryDocID      string                   `json:"story_doc_id"`
	Score           float64                  `json:"score"` // normalized in [0, 1]
	HasProminence   bool                     `json:"has_prominence"`
	Horizons        []HorizonProminenceEntry `json:"horizons,omitempty"`
	SettledCount    int                      `json:"settled_count"`
	MeanBrier       float64                  `json:"mean_brier,omitempty"`
	SurpriseBoost   float64                  `json:"surprise_boost,omitempty"`
	LatestUpdatedAt time.Time                `json:"latest_updated_at,omitempty"`
}

func horizonWeight(hours int) float64 {
	switch {
	case hours <= 1:
		return 0.20
	case hours <= 24:
		return 0.35
	case hours <= 168:
		return 0.30
	default:
		return 0.15
	}
}

func prominenceHorizonHours(ev Event) int {
	for _, tag := range ev.Envelope.TopicTags {
		if strings.HasPrefix(tag, prominenceHorizonTagPrefix) && strings.HasSuffix(tag, "h") {
			raw := strings.TrimSuffix(strings.TrimPrefix(tag, prominenceHorizonTagPrefix), "h")
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				return n
			}
		}
	}
	h := ev.EffectiveHorizon()
	if !h.IsZero() && !ev.Envelope.CreatedAt.IsZero() && h.After(ev.Envelope.CreatedAt) {
		hrs := int(math.Round(h.Sub(ev.Envelope.CreatedAt).Hours()))
		if hrs < 1 {
			hrs = 1
		}
		return hrs
	}
	if !ev.Envelope.Span.Start.IsZero() && !ev.Envelope.Span.End.IsZero() && ev.Envelope.Span.End.After(ev.Envelope.Span.Start) {
		hrs := int(math.Round(ev.Envelope.Span.End.Sub(ev.Envelope.Span.Start).Hours()))
		if hrs < 1 {
			hrs = 1
		}
		return hrs
	}
	return 24
}

func eventHasTag(ev Event, want string) bool {
	for _, t := range ev.Envelope.TopicTags {
		if t == want {
			return true
		}
	}
	return false
}

func storyDocIDOfEvent(ev Event) string {
	for _, tag := range ev.Envelope.TopicTags {
		if strings.HasPrefix(tag, prominenceDocTagPrefix) {
			if id := strings.TrimSpace(strings.TrimPrefix(tag, prominenceDocTagPrefix)); id != "" {
				return id
			}
		}
	}
	for _, ent := range ev.Envelope.JoinedEntities {
		if strings.HasPrefix(ent, prominenceDocTagPrefix) {
			if id := strings.TrimSpace(strings.TrimPrefix(ent, prominenceDocTagPrefix)); id != "" {
				return id
			}
		}
	}
	if doc := NewsroomStoryDocID(ev.Envelope.AuthorEntityID); doc != "" {
		return doc
	}
	return ""
}

// StoryProminenceScore computes the pure multi-horizon prominence summary for
// storyDocID from snap at time now, excluding owner-private events (Laws L1/L5)
// and excluding synthetic automatic 0.5 default forecasts (ProminenceValueDefault)
// while preserving genuine writer-declared 0.5 forecasts.
func StoryProminenceScore(snap *Snapshot, storyDocID string, now time.Time) StoryProminenceSummary {
	return storyProminenceScoreFiltered(snap, storyDocID, "", now)
}

// StoryRevisionProminenceScoreCold reads only this revision's forecasts and
// settlements. Source arrivals and other revisions' calibration require the
// full snapshot and are unavailable while it warms.
func (s *Store) StoryRevisionProminenceScoreCold(ctx context.Context, storyDocID, revisionKey string, candidateHorizons []int, now time.Time) (StoryProminenceSummary, error) {
	if err := s.checkReady(); err != nil {
		return StoryProminenceSummary{}, err
	}
	if err := ctx.Err(); err != nil {
		return StoryProminenceSummary{}, err
	}
	storyDocID, revisionKey = strings.TrimSpace(storyDocID), strings.TrimSpace(revisionKey)
	if storyDocID == "" || revisionKey == "" {
		return StoryProminenceSummary{StoryDocID: storyDocID}, nil
	}

	hours := slices.Clone(ProminenceHorizonsHours)
	for _, h := range candidateHorizons {
		if h >= 1 && h <= 87600 {
			hours = append(hours, h)
		}
	}
	slices.Sort(hours)
	coldSnap := newWorldSnapshot()
	for _, h := range slices.Compact(hours) {
		id := ProminenceForecastEventID(storyDocID, revisionKey, h)
		ev, ok, err := s.GetEvent(ctx, id)
		if err != nil {
			return StoryProminenceSummary{}, err
		}
		if !ok {
			continue
		}
		coldSnap.Events[id] = ev
		cid, err := s.canonicalID(KindSettlement, id)
		if err != nil {
			return StoryProminenceSummary{}, err
		}
		obj, live, err := s.loadEgressLiveObject(ctx, cid)
		if err != nil {
			return StoryProminenceSummary{}, err
		}
		if !live {
			continue
		}
		apply, _, err := decodeSnapshotObject(obj)
		if err != nil {
			return StoryProminenceSummary{}, err
		}
		apply(coldSnap)
	}
	return StoryRevisionProminenceScore(coldSnap, storyDocID, revisionKey, now), nil
}

// StoryRevisionProminenceScore computes the multi-horizon prominence summary
// strictly for the forecasts declared on revisionKey of storyDocID, so a newer
// revision that omitted prominence declarations never silently inherits an
// older revision's score. When revisionKey is empty, it falls back to
// StoryProminenceScore.
func StoryRevisionProminenceScore(snap *Snapshot, storyDocID, revisionKey string, now time.Time) StoryProminenceSummary {
	return storyProminenceScoreFiltered(snap, storyDocID, strings.TrimSpace(revisionKey), now)
}

func storyProminenceScoreFiltered(snap *Snapshot, storyDocID, revisionKey string, now time.Time) StoryProminenceSummary {
	storyDocID = strings.TrimSpace(storyDocID)
	out := StoryProminenceSummary{StoryDocID: storyDocID}
	if snap == nil || storyDocID == "" {
		return out
	}

	storyDeskID := NewsroomStoryEntityID(storyDocID)
	docTag := prominenceDocTagPrefix + storyDocID

	// Keep the latest unsuperseded prominence event per horizon bucket, plus
	// settled calibration across all settled prominence forecasts for this story.
	latestByHorizon := make(map[int]Event)
	var settledBrierSum float64
	settledCount := 0

	for id, ev := range snap.Events {
		if !IsProminenceEvent(ev) || IsOwnerPrivateEvent(ev) || ev.Envelope.Sealed {
			continue
		}
		if ProminenceValueProvenance(ev) == ProminenceValueDefault {
			continue
		}
		if !eventHasTag(ev, docTag) && ev.Envelope.AuthorEntityID != storyDeskID {
			continue
		}
		if st, settled := snap.Settlements[id]; settled && ev.Payload != nil && ev.Payload.Claim != nil {
			y := 0.0
			if st.Verdict == VerdictMet {
				y = 1.0
			}
			d := ev.Payload.Claim.Probability - y
			settledBrierSum += d * d
			settledCount++
		}
		h := prominenceHorizonHours(ev)
		if revisionKey != "" {
			if id != ProminenceForecastEventID(storyDocID, revisionKey, h) {
				continue
			}
		} else if supersederOf(snap, id) != "" {
			continue
		}
		prev, exists := latestByHorizon[h]
		if !exists || ev.Envelope.CreatedAt.After(prev.Envelope.CreatedAt) ||
			(ev.Envelope.CreatedAt.Equal(prev.Envelope.CreatedAt) && id > prev.Envelope.ID) {
			latestByHorizon[h] = ev
		}
	}

	if len(latestByHorizon) == 0 {
		return out
	}

	horizons := make([]int, 0, len(latestByHorizon))
	for h := range latestByHorizon {
		horizons = append(horizons, h)
	}
	sort.Ints(horizons)

	var weightedSum, weightTotal, surpriseSum float64
	entries := make([]HorizonProminenceEntry, 0, len(horizons))
	for _, h := range horizons {
		ev := latestByHorizon[h]
		if ev.Envelope.CreatedAt.After(out.LatestUpdatedAt) {
			out.LatestUpdatedAt = ev.Envelope.CreatedAt
		}
		chk, err := ProminenceCheck(snap, ev.Envelope.ID, now)
		if err != nil {
			continue
		}
		// Compute normalized signal for this horizon in [0, 1].
		sig := chk.Probability
		// Modest lift when expected source count (RangeMin/RangeMax) is high.
		if chk.RangeMin != nil && *chk.RangeMin > 1 {
			density := math.Min(1.0, math.Log1p(*chk.RangeMin)/math.Log1p(10.0))
			sig = 0.75*sig + 0.25*density
		}
		// Surprise drives attention (R56-R58): unexpected post-call arrivals
		// lift unsettled horizons; settled misses dampen.
		var surprise float64
		if chk.Settled {
			if chk.EffectiveMet {
				surprise = 1.0 - chk.Probability
				sig = math.Max(sig, 0.5+0.5*sig)
			} else {
				surprise = -chk.Probability
				sig *= 0.5
			}
		} else if chk.ObservedCount > 0 {
			expected := chk.Probability
			if chk.RangeMin != nil && *chk.RangeMin > expected {
				expected = *chk.RangeMin
			}
			excess := float64(chk.ObservedCount) - expected
			if excess > 0 {
				surprise = math.Min(0.25, 0.08*math.Log1p(excess))
				sig = math.Min(1.0, sig+surprise)
			}
		}
		w := horizonWeight(h)
		weightedSum += w * sig
		weightTotal += w
		if surprise > 0 {
			surpriseSum += w * surprise
		}
		entries = append(entries, HorizonProminenceEntry{
			HorizonHours:  h,
			EventID:       ev.Envelope.ID,
			Tense:         ev.Envelope.Tense,
			Probability:   chk.Probability,
			RangeMin:      chk.RangeMin,
			RangeMax:      chk.RangeMax,
			ObservedCount: chk.ObservedCount,
			Settled:       chk.Settled,
			EffectiveMet:  chk.EffectiveMet,
			BrierError:    chk.BrierError,
			Surprise:      surprise,
		})
	}
	if weightTotal == 0 {
		return out
	}

	rawScore := weightedSum / weightTotal
	// Calibration factor from settled prominence forecasts on this story:
	// perfect Brier (0) keeps 1.0x; poor Brier (1.0) gently damps to 0.8x.
	if settledCount > 0 {
		out.SettledCount = settledCount
		out.MeanBrier = settledBrierSum / float64(settledCount)
		calibFactor := 1.0 - 0.2*math.Min(1.0, math.Max(0.0, out.MeanBrier))
		rawScore *= calibFactor
	}
	if rawScore < 0 {
		rawScore = 0
	}
	if rawScore > 1 {
		rawScore = 1
	}

	out.HasProminence = true
	out.Score = rawScore
	out.Horizons = entries
	out.SurpriseBoost = surpriseSum / weightTotal
	return out
}

// TopStoryProminence computes multi-horizon prominence summaries for every
// story with prominence events in snap, sorted by descending Score (tie-broken
// by StoryDocID) and capped at limit (when limit > 0).
func TopStoryProminence(snap *Snapshot, now time.Time, limit int) []StoryProminenceSummary {
	if snap == nil {
		return nil
	}
	docSet := make(map[string]struct{})
	for _, ev := range snap.Events {
		if !IsProminenceEvent(ev) || IsOwnerPrivateEvent(ev) || ev.Envelope.Sealed {
			continue
		}
		if docID := storyDocIDOfEvent(ev); docID != "" {
			docSet[docID] = struct{}{}
		}
	}
	if len(docSet) == 0 {
		return nil
	}
	out := make([]StoryProminenceSummary, 0, len(docSet))
	for docID := range docSet {
		sum := StoryProminenceScore(snap, docID, now)
		if sum.HasProminence {
			out = append(out, sum)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].StoryDocID < out[j].StoryDocID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ProminenceStatusCounts is a status bucket split by emitted value provenance.
type ProminenceStatusCounts struct {
	Total    int `json:"total"`
	Declared int `json:"declared"`
	Default  int `json:"default"`
	Missing  int `json:"missing"`
	Unknown  int `json:"unknown"`
}

func (c *ProminenceStatusCounts) add(provenance string) {
	c.Total++
	switch provenance {
	case ProminenceValueDeclared:
		c.Declared++
	case ProminenceValueDefault:
		c.Default++
	case ProminenceValueMissing:
		c.Missing++
	default:
		c.Unknown++
	}
}

// ProminenceWitnessCounts is the historical snapshot's met witness summary.
// Without re-observing history it stays unknown; non-search is not a claim of
// publisher independence.
type ProminenceWitnessCounts struct {
	OwnSearchOnly int `json:"own_search_only"`
	NonSearch     int `json:"non_search"`
	Unknown       int `json:"unknown"`
}

// ProminenceMetTransitionWitness is the separate breakdown for measured met
// prominence forecasts settled by this sweep. It comes from the existing
// settlement-time matching traversal. Mixed, incomplete or absent provenance
// stays unknown; non-search means not search-discovered, not publisher
// independence.
type ProminenceMetTransitionWitness struct {
	Met           int `json:"met"`
	OwnSearchOnly int `json:"own_search_only"`
	NonSearch     int `json:"non_search"`
	Unknown       int `json:"unknown"`
}

func (w *ProminenceMetTransitionWitness) add(class string) {
	w.Met++
	switch class {
	case ProminenceWitnessOwnSearchOnly:
		w.OwnSearchOnly++
	case ProminenceWitnessNonSearch:
		w.NonSearch++
	default:
		w.Unknown++
	}
}

// ProminenceHorizonAggregate is one horizon's slice of the sweep snapshot.
type ProminenceHorizonAggregate struct {
	HorizonHours int                     `json:"horizon_hours"`
	Total        int                     `json:"total"`
	Pending      ProminenceStatusCounts  `json:"pending"`
	Met          ProminenceStatusCounts  `json:"met"`
	Lapsed       ProminenceStatusCounts  `json:"lapsed"`
	Superseded   ProminenceStatusCounts  `json:"superseded"`
	MetWitness   ProminenceWitnessCounts `json:"met_witness"`
}

// ProminenceSweepAggregate is the privacy-safe aggregate measured from the
// snapshot SettleDueForecasts already holds. Every measured prominence
// forecast is in exactly one status (pending, met, lapsed or superseded
// unsettled) and one provenance bucket; the settled denominator is met+lapsed.
// Status counts are the pre-settle snapshot, not transitions settled by the
// call (ProminenceSettled carries those separately).
type ProminenceSweepAggregate struct {
	Scope                      string                       `json:"scope"`
	ObservedTextureStories     int                          `json:"observed_texture_stories"`
	StoryDocsWithForecast      int                          `json:"story_docs_with_forecast"`
	CoveredStories             int                          `json:"covered_stories"`
	NewStoryCoverageObservable bool                         `json:"new_story_coverage_observable"`
	NewStoryDocsObserved       int                          `json:"new_story_docs_observed"`
	NewStoryDocsWithForecast   int                          `json:"new_story_docs_with_forecast"`
	Forecasts                  int                          `json:"forecasts"`
	Settled                    int                          `json:"settled"`
	Horizons                   []ProminenceHorizonAggregate `json:"horizons,omitempty"`
}

// LogLine renders the aggregate as one privacy-safe key=value line: counts,
// horizon buckets and explicit denominators only, with no IDs, raw text or
// entity names. transitions is separate from the pre-settle status buckets.
func (a ProminenceSweepAggregate) LogLine(transitions int, metTransitions ProminenceMetTransitionWitness) string {
	var b strings.Builder
	fmt.Fprintf(&b, "prominence sweep scope=%s observed_texture_stories=%d story_docs_with_forecast=%d covered_stories=%d forecasts=%d settled=%d",
		a.Scope, a.ObservedTextureStories, a.StoryDocsWithForecast, a.CoveredStories, a.Forecasts, a.Settled)
	if a.NewStoryCoverageObservable {
		fmt.Fprintf(&b, " new_story_coverage_observable=true new_stories_observed=%d new_stories_with_forecast=%d",
			a.NewStoryDocsObserved, a.NewStoryDocsWithForecast)
	} else {
		b.WriteString(" new_story_coverage_observable=false new_stories_observed=unknown new_stories_with_forecast=unknown")
	}
	fmt.Fprintf(&b, " transitions_settled_this_call=%d met_transitions=%d met_transition_witness_own_search_only=%d met_transition_witness_non_search=%d met_transition_witness_unknown=%d horizons=%d",
		transitions, metTransitions.Met, metTransitions.OwnSearchOnly, metTransitions.NonSearch, metTransitions.Unknown, len(a.Horizons))
	writeStatus := func(prefix string, c ProminenceStatusCounts) {
		fmt.Fprintf(&b, " %s=%d %s_declared=%d %s_default=%d %s_missing=%d %s_unknown=%d",
			prefix, c.Total,
			prefix, c.Declared,
			prefix, c.Default,
			prefix, c.Missing,
			prefix, c.Unknown)
	}
	for _, h := range a.Horizons {
		declared := h.Pending.Declared + h.Met.Declared + h.Lapsed.Declared + h.Superseded.Declared
		def := h.Pending.Default + h.Met.Default + h.Lapsed.Default + h.Superseded.Default
		missing := h.Pending.Missing + h.Met.Missing + h.Lapsed.Missing + h.Superseded.Missing
		unknown := h.Pending.Unknown + h.Met.Unknown + h.Lapsed.Unknown + h.Superseded.Unknown
		fmt.Fprintf(&b, " h%dh{total=%d declared=%d default=%d missing=%d unknown=%d",
			h.HorizonHours, h.Total, declared, def, missing, unknown)
		writeStatus("pending", h.Pending)
		writeStatus("met", h.Met)
		fmt.Fprintf(&b, " met_witness_own_search_only=%d met_witness_non_search=%d met_witness_unknown=%d",
			h.MetWitness.OwnSearchOnly, h.MetWitness.NonSearch, h.MetWitness.Unknown)
		writeStatus("lapsed", h.Lapsed)
		writeStatus("superseded", h.Superseded)
		b.WriteByte('}')
	}
	return b.String()
}

// isMeasuredProminenceForecast is the one measurement universe shared by the
// snapshot aggregate and transition counts. Settlement behavior is unchanged;
// owner-private and sealed events are excluded only from measurement.
func isMeasuredProminenceForecast(ev Event) bool {
	return ev.Envelope.Stroke == StrokeForecast && IsProminenceEvent(ev) &&
		!IsOwnerPrivateEvent(ev) && !ev.Envelope.Sealed &&
		!isLaneCISpecializedForecast(ev) && !IsCaptureCompressionEvent(ev)
}

type prominenceHorizonBucket struct {
	total      int
	pending    ProminenceStatusCounts
	met        ProminenceStatusCounts
	lapsed     ProminenceStatusCounts
	superseded ProminenceStatusCounts
}

type prominenceSweepBuilder struct {
	now             time.Time
	storyRevs       map[string]time.Time
	forecastDocs    map[string]struct{}
	horizons        map[int]*prominenceHorizonBucket
	taggedFloor     time.Time
	taggedFloorSeen bool
	forecasts       int
	settled         int
	eventsObserved  int
}

func newProminenceSweepBuilder(now time.Time) *prominenceSweepBuilder {
	return &prominenceSweepBuilder{
		now:          now,
		storyRevs:    make(map[string]time.Time),
		forecastDocs: make(map[string]struct{}),
		horizons:     make(map[int]*prominenceHorizonBucket),
	}
}

func (b *prominenceSweepBuilder) observeEvent(snap *Snapshot, ev Event) {
	b.eventsObserved++
	if IsOwnerPrivateEvent(ev) || ev.Envelope.Sealed {
		return
	}
	if isTextureRevisionEvent(ev) {
		if doc := storyDocIDOfEvent(ev); doc != "" {
			created := ev.Envelope.CreatedAt
			if earliest, ok := b.storyRevs[doc]; !ok || created.Before(earliest) {
				b.storyRevs[doc] = created
			}
		}
	}
	if !isMeasuredProminenceForecast(ev) {
		return
	}
	id := ev.Envelope.ID
	prov := ProminenceValueProvenance(ev)
	if (prov == ProminenceValueDeclared || prov == ProminenceValueDefault) && !ev.Envelope.CreatedAt.IsZero() {
		if !b.taggedFloorSeen || ev.Envelope.CreatedAt.Before(b.taggedFloor) {
			b.taggedFloor = ev.Envelope.CreatedAt
			b.taggedFloorSeen = true
		}
	}
	h := prominenceHorizonHours(ev)
	bucket := b.horizons[h]
	if bucket == nil {
		bucket = &prominenceHorizonBucket{}
		b.horizons[h] = bucket
	}
	bucket.total++
	b.forecasts++
	if doc := storyDocIDOfEvent(ev); doc != "" {
		b.forecastDocs[doc] = struct{}{}
	}
	if st, settled := snap.Settlements[id]; settled {
		b.settled++
		if st.Verdict == VerdictMet {
			bucket.met.add(prov)
		} else {
			bucket.lapsed.add(prov)
		}
		return
	}
	if supersederOf(snap, id) != "" {
		bucket.superseded.add(prov)
		return
	}
	bucket.pending.add(prov)
}

func (b *prominenceSweepBuilder) finish() ProminenceSweepAggregate {
	agg := ProminenceSweepAggregate{
		Scope:                  ProminenceSweepScopePreSettle,
		Forecasts:              b.forecasts,
		Settled:                b.settled,
		ObservedTextureStories: len(b.storyRevs),
		StoryDocsWithForecast:  len(b.forecastDocs),
	}
	for doc := range b.storyRevs {
		if _, covered := b.forecastDocs[doc]; covered {
			agg.CoveredStories++
		}
	}
	if b.taggedFloorSeen {
		agg.NewStoryCoverageObservable = true
		for doc, earliest := range b.storyRevs {
			if earliest.IsZero() || earliest.Before(b.taggedFloor) {
				continue
			}
			agg.NewStoryDocsObserved++
			if _, covered := b.forecastDocs[doc]; covered {
				agg.NewStoryDocsWithForecast++
			}
		}
	}
	hours := make([]int, 0, len(b.horizons))
	for h := range b.horizons {
		hours = append(hours, h)
	}
	sort.Ints(hours)
	for _, h := range hours {
		bucket := b.horizons[h]
		agg.Horizons = append(agg.Horizons, ProminenceHorizonAggregate{
			HorizonHours: h,
			Total:        bucket.total,
			Pending:      bucket.pending,
			Met:          bucket.met,
			Lapsed:       bucket.lapsed,
			Superseded:   bucket.superseded,
			// Only the earliest settlement witness is stored. Without a full
			// source pass (a new scan) the provenance of all matched witnesses
			// cannot be established, so every met outcome stays unknown rather
			// than claiming own-search-only or independent.
			MetWitness: ProminenceWitnessCounts{Unknown: bucket.met.Total},
		})
	}
	return agg
}

// HorizonSweepResult summarizes one pass of SettleDueForecasts.
type HorizonSweepResult struct {
	Evaluated         int                            `json:"evaluated"`
	Settled           []HorizonSettlement            `json:"settled,omitempty"`
	Skipped           int                            `json:"skipped"`
	Errors            []string                       `json:"errors,omitempty"`
	Aggregate         ProminenceSweepAggregate       `json:"aggregate"`
	ProminenceSettled int                            `json:"prominence_settled,omitempty"`
	MetTransitions    ProminenceMetTransitionWitness `json:"met_transitions"`
}

func isLaneCISpecializedForecast(ev Event) bool {
	if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == laneCITargetKind {
		return true
	}
	return eventHasTag(ev, laneCITopicTag)
}

// SettleDueForecasts settles every unsettled, non-superseded, non-sealed
// forecast (and lesson forecast) whose horizon + grace_buffer has strictly
// elapsed at now (Law L3), using ProminenceCheck for TargetKind=="prominence"
// and CheckForecast otherwise while preserving lane-CI's specialized settler.
func SettleDueForecasts(ctx context.Context, wm *Store, now time.Time) (HorizonSweepResult, error) {
	var res HorizonSweepResult
	if wm == nil {
		return res, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return res, err
	}
	defer release()

	evIDs := make([]string, 0, len(snap.Events))
	for id := range snap.Events {
		evIDs = append(evIDs, id)
	}
	sort.Strings(evIDs)

	builder := newProminenceSweepBuilder(now)
	var due []string
	var dueProminence map[string]struct{}
	for _, id := range evIDs {
		ev := snap.Events[id]
		builder.observeEvent(snap, ev)
		if ev.Envelope.Stroke != StrokeForecast && ev.Envelope.Stroke != StrokeLesson {
			continue
		}
		if IsCaptureCompressionEvent(ev) || ev.Envelope.Sealed || isLaneCISpecializedForecast(ev) {
			res.Skipped++
			continue
		}
		if _, settled := snap.Settlements[id]; settled {
			continue
		}
		if supersederOf(snap, id) != "" {
			res.Skipped++
			continue
		}
		horizon := ev.EffectiveHorizon()
		if horizon.IsZero() {
			res.Skipped++
			continue
		}
		if !now.After(horizon.Add(ev.EffectiveGrace())) {
			continue
		}
		due = append(due, id)
		// Reuse the existing due-selection traversal for the measured prominence
		// transition flag; private/sealed events stay excluded here too, and no
		// separate pass or map over all forecasts remains.
		if isMeasuredProminenceForecast(ev) {
			if dueProminence == nil {
				dueProminence = make(map[string]struct{})
			}
			dueProminence[id] = struct{}{}
		}
	}
	res.Aggregate = builder.finish()

	// Let go before settling so each settlement updates the cache in place.
	release()
	for _, id := range due {
		res.Evaluated++
		_, measured := dueProminence[id]
		var st HorizonSettlement
		var witnessClass string
		var err error
		if measured {
			var summary prominenceWitnessSummary
			st, summary, err = wm.settleAtHorizonMeasured(ctx, id, now)
			witnessClass = summary.class()
		} else {
			st, err = wm.SettleAtHorizon(ctx, id, now)
		}
		if err != nil {
			if errors.Is(err, ErrBeforeGrace) {
				res.Skipped++
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		res.Settled = append(res.Settled, st)
		if measured {
			res.ProminenceSettled++
			if st.Verdict == VerdictMet {
				res.MetTransitions.add(witnessClass)
			}
		}
	}
	return res, nil
}

// RelatedStorySummary describes one overlapping or late-citing Choir story
// surfaced into a Texture frame (R62/R64/R84).
type RelatedStorySummary struct {
	DocID            string    `json:"doc_id"`
	EventID          string    `json:"event_id"`
	AuthorDeskID     string    `json:"author_desk_id"`
	Relation         string    `json:"relation"` // "overlap" or "cited_by"
	SharedEntities   []string  `json:"shared_entities,omitempty"`
	CitationKind     string    `json:"citation_kind,omitempty"`
	Summary          string    `json:"summary,omitempty"`
	ProvenanceLabels []string  `json:"provenance_labels,omitempty"`
	RankScore        float64   `json:"rank_score"`
	CreatedAt        time.Time `json:"created_at"`
}

// RetrievablePrediction describes one ranked Choir prediction bearing on a
// story's topical entities for citation/transclusion (R73).
type RetrievablePrediction struct {
	EventID          string    `json:"event_id"`
	AuthorDeskID     string    `json:"author_desk_id"`
	TargetKind       string    `json:"target_kind,omitempty"`
	Tense            Tense     `json:"tense"`
	Probability      float64   `json:"probability"`
	Horizon          time.Time `json:"horizon,omitempty"`
	RangeMin         *float64  `json:"range_min,omitempty"`
	RangeMax         *float64  `json:"range_max,omitempty"`
	SharedEntities   []string  `json:"shared_entities,omitempty"`
	Summary          string    `json:"summary,omitempty"`
	Settled          bool      `json:"settled"`
	EffectiveMet     bool      `json:"effective_met"`
	RankScore        float64   `json:"rank_score"`
	ProvenanceLabels []string  `json:"provenance_labels,omitempty"`
}

func eventProvenanceLabels(ev Event) []string {
	labels := []string{WorldUntrustedLabel}
	for _, lbl := range ev.Envelope.ProvenanceLabels {
		if s := strings.TrimSpace(lbl); s != "" {
			labels = append(labels, s)
		}
	}
	for _, tag := range ev.Envelope.TopicTags {
		if IsOwnerPrivateLabel(tag) {
			labels = append(labels, strings.TrimSpace(tag))
		}
	}
	if ev.Payload != nil && ev.Payload.Lesson != nil {
		for _, lbl := range ev.Payload.Lesson.ProvenanceLabels {
			if s := strings.TrimSpace(lbl); s != "" {
				labels = append(labels, s)
			}
		}
	}
	return normalizeIDs(labels)
}

func isTextureRevisionEvent(ev Event) bool {
	return strings.HasPrefix(ev.Envelope.ID, textureRevEventPrefix) ||
		eventHasTag(ev, "document:write")
}

// StoryRelatedAndPredictions computes bounded, non-owner-private overlapping
// Choir stories (from Neighborhood + lazy late citations via CitedBy) and
// ranked retrievable Choir predictions bearing on storyDocID's topical entities
// (Laws L1, L5, L7; R62, R64, R73, R84).
func StoryRelatedAndPredictions(snap *Snapshot, storyDocID string, extraTopical []string, maxRelated, maxPredictions int) ([]RelatedStorySummary, []RetrievablePrediction) {
	if snap == nil {
		return nil, nil
	}
	storyDocID = strings.TrimSpace(storyDocID)
	storyDeskID := NewsroomStoryEntityID(storyDocID)
	docTag := prominenceDocTagPrefix + storyDocID

	if maxRelated <= 0 {
		maxRelated = 10
	}
	if maxPredictions <= 0 {
		maxPredictions = 10
	}

	// Collect this story's own Texture rev events and union their topical entities.
	ownRevIDs := make([]string, 0)
	ownEventSet := make(map[string]bool)
	entPool := append([]string(nil), extraTopical...)
	for id, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) {
			continue
		}
		belongs := false
		if storyDocID != "" {
			if ev.Envelope.AuthorEntityID == storyDeskID || eventHasTag(ev, docTag) {
				belongs = true
			} else {
				for _, je := range ev.Envelope.JoinedEntities {
					if je == docTag || je == storyDeskID {
						belongs = true
						break
					}
				}
			}
		}
		if belongs {
			ownEventSet[id] = true
			if isTextureRevisionEvent(ev) {
				ownRevIDs = append(ownRevIDs, id)
			}
			entPool = append(entPool, ev.Envelope.JoinedEntities...)
		}
	}
	sort.Strings(ownRevIDs)
	topical := FilterTopicalEntities(entPool)

	relatedByDoc := make(map[string]RelatedStorySummary)
	upsertRelated := func(cand RelatedStorySummary) {
		key := cand.DocID
		if key == "" {
			key = cand.EventID
		}
		prev, exists := relatedByDoc[key]
		if !exists || cand.RankScore > prev.RankScore ||
			(cand.RankScore == prev.RankScore && cand.CreatedAt.After(prev.CreatedAt)) ||
			(cand.RankScore == prev.RankScore && cand.CreatedAt.Equal(prev.CreatedAt) && cand.EventID < prev.EventID) {
			relatedByDoc[key] = cand
		}
	}

	// 1. Lazy late citations pointing to this story's rev events (CitedBy, R84).
	lateKinds := []string{CiteTranscludes, CiteDefault, CitePrediction}
	for _, revID := range ownRevIDs {
		for _, c := range CitedBy(snap, revID, lateKinds) {
			if ownEventSet[c.FromEventID] {
				continue
			}
			fromEv, ok := snap.Events[c.FromEventID]
			if !ok || IsOwnerPrivateEvent(fromEv) || fromEv.Envelope.Sealed {
				continue
			}
			otherDoc := storyDocIDOfEvent(fromEv)
			if storyDocID != "" && otherDoc == storyDocID {
				continue
			}
			summary := ""
			if fromEv.Payload != nil && fromEv.Payload.Claim != nil {
				summary = fromEv.Payload.Claim.Summary
			}
			shared := intersection(topical, FilterTopicalEntities(fromEv.Envelope.JoinedEntities))
			upsertRelated(RelatedStorySummary{
				DocID:            otherDoc,
				EventID:          fromEv.Envelope.ID,
				AuthorDeskID:     fromEv.Envelope.AuthorEntityID,
				Relation:         "cited_by",
				SharedEntities:   shared,
				CitationKind:     c.Kind,
				Summary:          summary,
				ProvenanceLabels: eventProvenanceLabels(fromEv),
				RankScore:        5.0 + float64(len(shared))*2.0,
				CreatedAt:        c.CreatedAt,
			})
		}
	}

	// 2. Overlapping stories and retrievable predictions via unified Neighborhood.
	var predictions []RetrievablePrediction
	// Built for the first unsettled prominence forecast and shared by the rest.
	var sourceIdx *prominenceSourceIndex
	if len(topical) > 0 {
		backingsByEvent := buildBackingsByEvent(snap)
		items := neighborhoodFiltered(snap, NeighborhoodQuery{
			Entities: topical,
		}, func(ev Event) bool {
			return !IsOwnerPrivateEvent(ev) && !ev.Envelope.Sealed && !IsCaptureCompressionEvent(ev) && !IsBeatStructuralEvent(ev)
		}, backingsByEvent)

		for _, it := range items {
			ev := it.Event
			if ownEventSet[ev.Envelope.ID] {
				continue
			}
			sharedTopical := FilterTopicalEntities(it.SharedEntities)
			if len(sharedTopical) == 0 {
				continue
			}
			otherDoc := storyDocIDOfEvent(ev)
			if isTextureRevisionEvent(ev) && (storyDocID == "" || otherDoc != storyDocID) {
				summary := ""
				if ev.Payload != nil && ev.Payload.Claim != nil {
					summary = ev.Payload.Claim.Summary
				}
				upsertRelated(RelatedStorySummary{
					DocID:            otherDoc,
					EventID:          ev.Envelope.ID,
					AuthorDeskID:     ev.Envelope.AuthorEntityID,
					Relation:         "overlap",
					SharedEntities:   sharedTopical,
					Summary:          summary,
					ProvenanceLabels: eventProvenanceLabels(ev),
					RankScore:        float64(len(sharedTopical))*2.0 + it.VectorSimilarity,
					CreatedAt:        ev.Envelope.CreatedAt,
				})
			}

			if ev.Envelope.Stroke == StrokeForecast &&
				ev.Payload != nil && ev.Payload.Claim != nil &&
				supersederOf(snap, ev.Envelope.ID) == "" {
				settled := false
				effectiveMet := false
				if it.Check != nil {
					settled = it.Check.Settled
					effectiveMet = it.Check.EffectiveMet
				}
				if IsProminenceEvent(ev) {
					// Only the verdict is used here, and a settled forecast's
					// is stamped: no source is read for it.
					if st, ok := snap.Settlements[ev.Envelope.ID]; ok {
						settled = true
						effectiveMet = st.Verdict == VerdictMet
					} else {
						if sourceIdx == nil {
							sourceIdx = newProminenceSourceIndex(snap)
						}
						if pchk, err := prominenceCheckIndexed(snap, ev.Envelope.ID, time.Time{}, sourceIdx); err == nil {
							settled = pchk.Settled
							effectiveMet = pchk.EffectiveMet
						}
					}
				}
				score := float64(len(sharedTopical))*2.0 + it.VectorSimilarity
				if !settled {
					score += 1.0 // prioritize active open predictions bearing on the story
				}
				var rMin, rMax *float64
				if ev.Payload.Claim.RangeMin != nil {
					v := *ev.Payload.Claim.RangeMin
					rMin = &v
				}
				if ev.Payload.Claim.RangeMax != nil {
					v := *ev.Payload.Claim.RangeMax
					rMax = &v
				}
				predictions = append(predictions, RetrievablePrediction{
					EventID:          ev.Envelope.ID,
					AuthorDeskID:     ev.Envelope.AuthorEntityID,
					TargetKind:       ev.Payload.Claim.TargetKind,
					Tense:            ev.Envelope.Tense,
					Probability:      ev.Payload.Claim.Probability,
					Horizon:          ev.EffectiveHorizon(),
					RangeMin:         rMin,
					RangeMax:         rMax,
					SharedEntities:   sharedTopical,
					Summary:          ev.Payload.Claim.Summary,
					Settled:          settled,
					EffectiveMet:     effectiveMet,
					RankScore:        score,
					ProvenanceLabels: eventProvenanceLabels(ev),
				})
			}
		}
	}

	related := make([]RelatedStorySummary, 0, len(relatedByDoc))
	for _, r := range relatedByDoc {
		related = append(related, r)
	}
	sort.Slice(related, func(i, j int) bool {
		if related[i].RankScore != related[j].RankScore {
			return related[i].RankScore > related[j].RankScore
		}
		if !related[i].CreatedAt.Equal(related[j].CreatedAt) {
			return related[i].CreatedAt.After(related[j].CreatedAt)
		}
		return related[i].EventID < related[j].EventID
	})
	if len(related) > maxRelated {
		related = related[:maxRelated]
	}

	sort.Slice(predictions, func(i, j int) bool {
		if predictions[i].RankScore != predictions[j].RankScore {
			return predictions[i].RankScore > predictions[j].RankScore
		}
		return predictions[i].EventID < predictions[j].EventID
	})
	if len(predictions) > maxPredictions {
		predictions = predictions[:maxPredictions]
	}
	return related, predictions
}

// SelfCitationStats summarizes Choir self-citation (CiteTranscludes +
// CitePrediction) versus capture citation (CiteSupports / capture-outcome
// citations) across the hypergraph (excluding owner-private events).
type SelfCitationStats struct {
	TranscludeCount     int     `json:"transclude_count"`
	PredictionCiteCount int     `json:"prediction_cite_count"`
	CaptureCiteCount    int     `json:"capture_cite_count"`
	TotalContentCites   int     `json:"total_content_cites"`
	SelfCitationRatio   float64 `json:"self_citation_ratio"`
}

// ComputeSelfCitationStats computes Choir self-citation vs. capture citation
// counts purely from snap, excluding owner-private events (Laws L1 & L5).
func ComputeSelfCitationStats(snap *Snapshot) SelfCitationStats {
	var stats SelfCitationStats
	if snap == nil {
		return stats
	}
	for _, c := range snap.Citations {
		fromEv, ok := snap.Events[c.FromEventID]
		if !ok || IsOwnerPrivateEvent(fromEv) {
			continue
		}
		toEv, toOK := snap.Events[c.ToEventID]
		if toOK && IsOwnerPrivateEvent(toEv) {
			continue
		}
		switch strings.TrimSpace(c.Kind) {
		case CiteTranscludes:
			stats.TranscludeCount++
		case CitePrediction:
			stats.PredictionCiteCount++
		case CiteSupports:
			stats.CaptureCiteCount++
		case "", CiteDefault:
			if toOK && toEv.Envelope.BackingKind == BackingSources {
				stats.CaptureCiteCount++
			} else if toOK && isTextureRevisionEvent(toEv) {
				stats.TranscludeCount++
			}
		}
	}
	selfTotal := stats.TranscludeCount + stats.PredictionCiteCount
	stats.TotalContentCites = selfTotal + stats.CaptureCiteCount
	if stats.TotalContentCites > 0 {
		stats.SelfCitationRatio = float64(selfTotal) / float64(stats.TotalContentCites)
	}
	return stats
}
