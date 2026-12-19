package worldmachine

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// K9 Station WM8: Personal computer privacy boundary and opt-in anonymous
// aggregate statistics seam (docs/design/world-machine-spec-2026-12-10.md
// §7 ruling #6, Laws L1/L5).
//
// CRITICAL (Laws L1 & L5): AnonAggregate is a 100% pure function of Snapshot.
// It introduces zero persisted tables, excludes all owner-private, sealed, and
// capture-compression events, deduplicates R92 superseded intermediate
// forecasts to head-of-chain so supersession chains cannot inflate k, enforces
// k-anonymity (MinK >= 5) and per-bucket count bounds fail-closed, truncates
// timestamps strictly to UTC YYYY-MM-DD day buckets within [now-7d, now+1d],
// enforces 0.01-grid quantization on wire floats to prevent covert channels,
// and emits ONLY closed-enum desk-class calibration metrics (zero entity IDs,
// doc IDs, URLs, story titles, lesson text, owner IDs, or computer IDs).

const (
	// AnonAggregateSchemaVersion is the wire schema version of AnonAggregateReport.
	AnonAggregateSchemaVersion = 1

	// MinAnonAggregateK is the hard fail-closed k-anonymity floor.
	MinAnonAggregateK = 5

	// DefaultAnonAggregateMinK is used when AnonAggregateParams.MinK == 0.
	DefaultAnonAggregateMinK = 5

	// MaxAnonAggregateBucketCount bounds SettledCount per desk-class bucket to
	// prevent aggregate-weighting poisoning and integer overflow.
	MaxAnonAggregateBucketCount = 100_000

	// MaxAnonAggregatePastDays and MaxAnonAggregateFutureDays bound accepted
	// UTC day_bucket values relative to nowUTC: [nowUTC - 7d, nowUTC + 1d].
	MaxAnonAggregatePastDays   = 7
	MaxAnonAggregateFutureDays = 1

	anonAggregateQuantizeScale = 100.0 // 0.01 bucket resolution
	anonAggregateGridEpsilon   = 1e-6
)

// AnonDeskClass is the CLOSED enum of desk classes permitted in an
// AnonAggregateReport. Specific desk slugs, story doc IDs, entity IDs, and
// custom names are NEVER emitted.
type AnonDeskClass string

const (
	AnonDeskClassNewsroom AnonDeskClass = "newsroom"
	AnonDeskClassCapture  AnonDeskClass = "capture"
	AnonDeskClassMethods  AnonDeskClass = "methods"
	AnonDeskClassCI       AnonDeskClass = "ci"
	AnonDeskClassOther    AnonDeskClass = "other"
)

var allAnonDeskClasses = []AnonDeskClass{
	AnonDeskClassNewsroom,
	AnonDeskClassCapture,
	AnonDeskClassMethods,
	AnonDeskClassCI,
	AnonDeskClassOther,
}

// ValidAnonDeskClass reports whether c is a member of the closed desk-class enum.
func ValidAnonDeskClass(c AnonDeskClass) bool {
	switch c {
	case AnonDeskClassNewsroom, AnonDeskClassCapture, AnonDeskClassMethods, AnonDeskClassCI, AnonDeskClassOther:
		return true
	default:
		return false
	}
}

// AnonAggregateParams configures AnonAggregate.
type AnonAggregateParams struct {
	// Now selects the UTC calendar day bucket (YYYY-MM-DD). Zero defaults to
	// time.Now().UTC(). Timestamps finer than a day are never emitted.
	Now time.Time
	// MinK is the minimum settled sample count required for any bucket or
	// top-level scalar to be emitted. Zero defaults to DefaultAnonAggregateMinK (5).
	// Any non-zero value below MinAnonAggregateK (5) is rejected fail-closed.
	MinK int
}

// AnonDeskClassBucket holds k-anonymous bucketed calibration statistics for one
// closed desk class. Contains zero identifiers, strings, or content.
type AnonDeskClassBucket struct {
	DeskClass     AnonDeskClass `json:"desk_class"`
	SettledCount  int           `json:"settled_count"`
	MeanBrier     float64       `json:"mean_brier"`
	BaseRate      float64       `json:"base_rate"`
	BaseRateBrier float64       `json:"base_rate_brier"`
	SkillOverBase float64       `json:"skill_over_base"`
}

// AnonAggregateReport is the fixed-schema, zero-PII, k-anonymous calibration
// aggregate emitted by an opted-in computer. Every field is a closed enum,
// UTC day string (YYYY-MM-DD), bounded integer count, or 0.01-quantized float.
type AnonAggregateReport struct {
	SchemaVersion        int                   `json:"schema_version"`
	DayBucket            string                `json:"day_bucket"`
	MinK                 int                   `json:"min_k"`
	TotalSettledCount    int                   `json:"total_settled_count"`
	SuppressedClassCount int                   `json:"suppressed_class_count,omitempty"`
	CorpusBrierSkill     *float64              `json:"corpus_brier_skill,omitempty"`
	LearnedCarryWeight   *float64              `json:"learned_carry_weight,omitempty"`
	DeskClasses          []AnonDeskClassBucket `json:"desk_classes"`
}

// ClassifyDeskEntityID maps any desk entity ID strictly into the closed 5-value
// AnonDeskClass enum. When snap is non-nil, registered newsroom descendants
// (e.g., beat and story sub-RLMs parented under the newsroom tree) map to
// AnonDeskClassNewsroom without leaking any story or beat identifier.
func ClassifyDeskEntityID(snap *Snapshot, deskEntityID string) AnonDeskClass {
	id := strings.ToLower(strings.TrimSpace(deskEntityID))
	if id == "" {
		return AnonDeskClassOther
	}
	if id == CaptureDeskEntityID || strings.HasPrefix(id, CaptureDeskEntityID+":") {
		return AnonDeskClassCapture
	}
	if id == NewsroomFrontEntityID || id == NewsroomOffbeatsEntityID ||
		strings.HasPrefix(id, "desk:newsroom:") || strings.HasPrefix(id, "newsroom:") {
		return AnonDeskClassNewsroom
	}
	if id == "desk:methods" || strings.HasPrefix(id, "desk:methods:") || id == "methods" {
		return AnonDeskClassMethods
	}
	if id == "desk:lane-ci" || strings.HasPrefix(id, "desk:lane-ci:") ||
		id == "desk:ci" || strings.HasPrefix(id, "desk:ci:") {
		return AnonDeskClassCI
	}
	// Walk parent entity lineage (bounded to prevent cycles) so story sub-RLMs
	// attached under newsroom beats/offbeats classify as newsroom.
	if snap != nil && len(snap.Entities) > 0 {
		cur := strings.TrimSpace(deskEntityID)
		for depth := 0; depth < 16 && cur != ""; depth++ {
			ent, ok := snap.Entities[cur]
			if !ok {
				break
			}
			parent := strings.ToLower(strings.TrimSpace(ent.ParentEntityID))
			if parent == "" {
				break
			}
			if parent == NewsroomFrontEntityID || parent == NewsroomOffbeatsEntityID ||
				strings.HasPrefix(parent, "desk:newsroom:") {
				return AnonDeskClassNewsroom
			}
			cur = strings.TrimSpace(ent.ParentEntityID)
		}
	}
	return AnonDeskClassOther
}

// SanitizeSnapshotForAnonAggregate exposes the anonymous-aggregate snapshot
// sanitization pass to other packages without duplicating its rules.
func SanitizeSnapshotForAnonAggregate(snap *Snapshot) *Snapshot {
	return sanitizeSnapshotForAnonAggregate(snap)
}

// sanitizeSnapshotForAnonAggregate returns a read-only snapshot stripped of all
// owner-private entities, sources, and events, sealed events, and capture
// compression events so private/sealed material can never influence any
// aggregate statistic.
func sanitizeSnapshotForAnonAggregate(snap *Snapshot) *Snapshot {
	if snap == nil {
		return &Snapshot{
			Entities:      map[string]Entity{},
			Sources:       map[string]Source{},
			Events:        map[string]Event{},
			Backings:      map[string]Backing{},
			Citations:     map[string]Citation{},
			Supersessions: map[string]string{},
			Settlements:   map[string]HorizonSettlement{},
		}
	}
	out := &Snapshot{
		Entities:      make(map[string]Entity, len(snap.Entities)),
		Sources:       make(map[string]Source, len(snap.Sources)),
		Events:        make(map[string]Event, len(snap.Events)),
		Backings:      make(map[string]Backing, len(snap.Backings)),
		Citations:     make(map[string]Citation, len(snap.Citations)),
		Supersessions: make(map[string]string, len(snap.Supersessions)),
		Settlements:   make(map[string]HorizonSettlement, len(snap.Settlements)),
	}
	for id, ent := range snap.Entities {
		if IsOwnerPrivateEntity(ent) {
			continue
		}
		out.Entities[id] = ent
	}
	for id, src := range snap.Sources {
		if IsOwnerPrivateSource(src) {
			continue
		}
		out.Sources[id] = src
	}
	for id, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) || ev.Envelope.Sealed || IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) {
			continue
		}
		out.Events[id] = ev
	}
	for srcID, b := range snap.Backings {
		if _, ok := out.Sources[srcID]; !ok {
			continue
		}
		if _, ok := out.Events[b.EventID]; !ok {
			continue
		}
		out.Backings[srcID] = b
	}
	for k, c := range snap.Citations {
		if _, ok := out.Events[c.FromEventID]; !ok {
			continue
		}
		if _, ok := out.Events[c.ToEventID]; !ok {
			continue
		}
		out.Citations[k] = c
	}
	for target, superseder := range snap.Supersessions {
		if _, okT := out.Events[target]; !okT {
			continue
		}
		if _, okS := out.Events[superseder]; !okS {
			continue
		}
		out.Supersessions[target] = superseder
	}
	for fcID, st := range snap.Settlements {
		if _, ok := out.Events[fcID]; !ok {
			continue
		}
		out.Settlements[fcID] = st
	}
	return out
}

// headOfChainOnlySnapshot returns a read-only view of snap with R92 superseded
// intermediate forecasts removed from Events and Settlements so a single claim
// superseded multiple times counts once (at its head of chain) and cannot
// inflate SettledCount past MinK.
func headOfChainOnlySnapshot(snap *Snapshot) *Snapshot {
	if snap == nil {
		return nil
	}
	superseded := buildSupersededMap(snap)
	if len(superseded) == 0 {
		return snap
	}
	out := &Snapshot{
		Entities:      snap.Entities,
		Sources:       snap.Sources,
		Events:        make(map[string]Event, len(snap.Events)),
		Backings:      snap.Backings,
		Citations:     snap.Citations,
		Supersessions: snap.Supersessions,
		Settlements:   make(map[string]HorizonSettlement, len(snap.Settlements)),
	}
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke == StrokeForecast && superseded[id] {
			continue
		}
		out.Events[id] = ev
	}
	for fcID, st := range snap.Settlements {
		if superseded[fcID] {
			continue
		}
		if _, ok := out.Events[fcID]; !ok {
			continue
		}
		out.Settlements[fcID] = st
	}
	return out
}

func quantizeBounded(v, minVal, maxVal float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < minVal {
		v = minVal
	}
	if v > maxVal {
		v = maxVal
	}
	q := math.Round(v*anonAggregateQuantizeScale) / anonAggregateQuantizeScale
	if q == 0 {
		q = 0 // eliminate -0.0
	}
	if q < minVal {
		q = minVal
	}
	if q > maxVal {
		q = maxVal
	}
	return q
}

// AnonAggregate computes a strictly k-anonymous, zero-PII AnonAggregateReport
// purely from snap (Laws L1/L5). Fails closed if params.MinK is explicitly set
// below MinAnonAggregateK (5) or above MaxAnonAggregateBucketCount.
func AnonAggregate(snap *Snapshot, params AnonAggregateParams) (AnonAggregateReport, error) {
	minK := params.MinK
	if minK == 0 {
		minK = DefaultAnonAggregateMinK
	}
	if minK < MinAnonAggregateK || minK > MaxAnonAggregateBucketCount {
		return AnonAggregateReport{}, fmt.Errorf("%w: min_k %d out of bounds [%d, %d]", ErrInvalidInput, minK, MinAnonAggregateK, MaxAnonAggregateBucketCount)
	}
	now := params.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	dayBucket := now.Format("2006-01-02")

	sanitized := sanitizeSnapshotForAnonAggregate(snap)
	// Deduplicate R92 superseded intermediate forecasts to head-of-chain before
	// computing desk-class settled counts so superseding 1 claim 4 times cannot
	// spoof SettledCount = 5 >= MinK.
	headOnly := headOfChainOnlySnapshot(sanitized)

	deskIDSet := make(map[string]struct{})
	for id, ev := range headOnly.Events {
		if ev.Envelope.Stroke != StrokeForecast {
			continue
		}
		if _, settled := headOnly.Settlements[id]; !settled {
			continue
		}
		if author := strings.TrimSpace(ev.Envelope.AuthorEntityID); author != "" {
			deskIDSet[author] = struct{}{}
		}
	}
	deskIDs := make([]string, 0, len(deskIDSet))
	for id := range deskIDSet {
		deskIDs = append(deskIDs, id)
	}
	sort.Strings(deskIDs)

	type classAccum struct {
		settled  int
		met      int
		brierSum float64
	}
	byClass := make(map[AnonDeskClass]*classAccum, len(allAnonDeskClasses))
	for _, deskID := range deskIDs {
		cal := DeskCalibrationSummary(headOnly, deskID)
		if cal.SettledCount <= 0 {
			continue
		}
		cls := ClassifyDeskEntityID(headOnly, deskID)
		acc := byClass[cls]
		if acc == nil {
			acc = &classAccum{}
			byClass[cls] = acc
		}
		acc.settled += cal.SettledCount
		acc.met += cal.MetCount
		acc.brierSum += cal.MeanBrier * float64(cal.SettledCount)
	}

	report := AnonAggregateReport{
		SchemaVersion: AnonAggregateSchemaVersion,
		DayBucket:     dayBucket,
		MinK:          minK,
		DeskClasses:   []AnonDeskClassBucket{},
	}

	for _, cls := range allAnonDeskClasses {
		acc := byClass[cls]
		if acc == nil || acc.settled == 0 {
			continue
		}
		if acc.settled < minK {
			report.SuppressedClassCount++
			continue
		}
		settledCount := acc.settled
		if settledCount > MaxAnonAggregateBucketCount {
			settledCount = MaxAnonAggregateBucketCount
		}
		baseRate := float64(acc.met) / float64(acc.settled)
		meanBrier := acc.brierSum / float64(acc.settled)
		baseRateBrier := baseRate * (1.0 - baseRate)
		skill := baseRateBrier - meanBrier

		report.DeskClasses = append(report.DeskClasses, AnonDeskClassBucket{
			DeskClass:     cls,
			SettledCount:  settledCount,
			MeanBrier:     quantizeBounded(meanBrier, 0, 1),
			BaseRate:      quantizeBounded(baseRate, 0, 1),
			BaseRateBrier: quantizeBounded(baseRateBrier, 0, 1),
			SkillOverBase: quantizeBounded(skill, -1, 1),
		})
		report.TotalSettledCount += settledCount
	}

	// Reuse WM7 CorpusAggregateSeries (which deduplicates head-of-chain) and
	// LearnCarryWeight (which operates per distinct forecast chain) strictly
	// over the sanitized snapshot, gating both behind >= minK.
	corpusSeries := CorpusAggregateSeries(sanitized, now)
	if corpusSeries.SettledGroups >= minK {
		v := quantizeBounded(corpusSeries.SkillOverBase, -1, 1)
		report.CorpusBrierSkill = &v
	}

	carry := LearnCarryWeight(sanitized, now)
	if carry.SampleCount >= minK {
		v := quantizeBounded(carry.CarryWeight, 0, 1)
		report.LearnedCarryWeight = &v
	}

	if err := ValidateAnonAggregateReportAt(report, now); err != nil {
		return AnonAggregateReport{}, err
	}
	return report, nil
}

// ValidateAnonAggregateReport strictly enforces every structural, privacy,
// quantization, and bound invariant on r (fail closed):
//   - SchemaVersion == AnonAggregateSchemaVersion
//   - DayBucket is an exact UTC calendar date YYYY-MM-DD (never finer than a day)
//   - MinK in [MinAnonAggregateK (5), MaxAnonAggregateBucketCount]
//   - Every emitted DeskClass is in the closed 5-value enum with no duplicates
//   - Every emitted bucket has MinK <= SettledCount <= MaxAnonAggregateBucketCount
//   - All wire floats are finite, within [0, 1] or [-1, 1], and quantized to the
//     0.01 grid (|v*100 - round(v*100)| < 1e-6) to block covert-channel floats
//   - TotalSettledCount equals the exact sum of emitted bucket SettledCounts
func ValidateAnonAggregateReport(r AnonAggregateReport) error {
	if r.SchemaVersion != AnonAggregateSchemaVersion {
		return fmt.Errorf("%w: unsupported schema_version %d", ErrInvalidInput, r.SchemaVersion)
	}
	if _, err := parseAnonAggregateDayBucket(r.DayBucket); err != nil {
		return err
	}
	if r.MinK < MinAnonAggregateK || r.MinK > MaxAnonAggregateBucketCount {
		return fmt.Errorf("%w: min_k %d must be in [%d, %d]", ErrInvalidInput, r.MinK, MinAnonAggregateK, MaxAnonAggregateBucketCount)
	}
	if r.SuppressedClassCount < 0 || r.SuppressedClassCount > len(allAnonDeskClasses) {
		return fmt.Errorf("%w: suppressed_class_count %d out of bounds", ErrInvalidInput, r.SuppressedClassCount)
	}
	if r.TotalSettledCount < 0 {
		return fmt.Errorf("%w: total_settled_count must be non-negative", ErrInvalidInput)
	}
	if r.CorpusBrierSkill != nil {
		if err := validateQuantizedBoundedFloat("corpus_brier_skill", *r.CorpusBrierSkill, -1, 1); err != nil {
			return err
		}
	}
	if r.LearnedCarryWeight != nil {
		if err := validateQuantizedBoundedFloat("learned_carry_weight", *r.LearnedCarryWeight, 0, 1); err != nil {
			return err
		}
	}
	if len(r.DeskClasses) > len(allAnonDeskClasses) {
		return fmt.Errorf("%w: too many desk_classes (%d)", ErrInvalidInput, len(r.DeskClasses))
	}
	seen := make(map[AnonDeskClass]bool, len(r.DeskClasses))
	sumSettled := 0
	for _, b := range r.DeskClasses {
		if !ValidAnonDeskClass(b.DeskClass) {
			return fmt.Errorf("%w: invalid desk_class %q", ErrInvalidInput, b.DeskClass)
		}
		if seen[b.DeskClass] {
			return fmt.Errorf("%w: duplicate desk_class %q", ErrInvalidInput, b.DeskClass)
		}
		seen[b.DeskClass] = true
		if b.SettledCount < r.MinK {
			return fmt.Errorf("%w: desk_class %q settled_count %d is below min_k %d", ErrInvalidInput, b.DeskClass, b.SettledCount, r.MinK)
		}
		if b.SettledCount > MaxAnonAggregateBucketCount {
			return fmt.Errorf("%w: desk_class %q settled_count %d exceeds max %d", ErrInvalidInput, b.DeskClass, b.SettledCount, MaxAnonAggregateBucketCount)
		}
		if err := validateQuantizedBoundedFloat("mean_brier", b.MeanBrier, 0, 1); err != nil {
			return err
		}
		if err := validateQuantizedBoundedFloat("base_rate", b.BaseRate, 0, 1); err != nil {
			return err
		}
		if err := validateQuantizedBoundedFloat("base_rate_brier", b.BaseRateBrier, 0, 1); err != nil {
			return err
		}
		if err := validateQuantizedBoundedFloat("skill_over_base", b.SkillOverBase, -1, 1); err != nil {
			return err
		}
		sumSettled += b.SettledCount
	}
	if r.TotalSettledCount != sumSettled {
		return fmt.Errorf("%w: total_settled_count %d does not match sum of emitted desk_classes %d", ErrInvalidInput, r.TotalSettledCount, sumSettled)
	}
	return nil
}

// ValidateAnonAggregateDayBucketAt validates that dayBucket is a canonical UTC
// YYYY-MM-DD date within [nowUTC - 7d, nowUTC + 1d].
func ValidateAnonAggregateDayBucketAt(dayBucket string, now time.Time) error {
	parsedDay, err := parseAnonAggregateDayBucket(dayBucket)
	if err != nil {
		return err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	todayUTC := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	earliest := todayUTC.AddDate(0, 0, -MaxAnonAggregatePastDays)
	latest := todayUTC.AddDate(0, 0, MaxAnonAggregateFutureDays)
	if parsedDay.Before(earliest) || parsedDay.After(latest) {
		return fmt.Errorf("%w: day_bucket %q outside allowed window [%s, %s]", ErrInvalidInput, dayBucket, earliest.Format("2006-01-02"), latest.Format("2006-01-02"))
	}
	return nil
}

// ValidateAnonAggregateReportAt runs ValidateAnonAggregateReport AND enforces
// that r.DayBucket falls within [nowUTC - 7d, nowUTC + 1d].
func ValidateAnonAggregateReportAt(r AnonAggregateReport, now time.Time) error {
	if err := ValidateAnonAggregateReport(r); err != nil {
		return err
	}
	return ValidateAnonAggregateDayBucketAt(r.DayBucket, now)
}

func parseAnonAggregateDayBucket(dayBucket string) (time.Time, error) {
	if len(dayBucket) != 10 {
		return time.Time{}, fmt.Errorf("%w: day_bucket must be YYYY-MM-DD", ErrInvalidInput)
	}
	parsedDay, err := time.Parse("2006-01-02", dayBucket)
	if err != nil || parsedDay.UTC().Format("2006-01-02") != dayBucket {
		return time.Time{}, fmt.Errorf("%w: invalid day_bucket %q", ErrInvalidInput, dayBucket)
	}
	return parsedDay.UTC(), nil
}

func validateQuantizedBoundedFloat(name string, v, lo, hi float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
		return fmt.Errorf("%w: %s must be finite in [%g, %g]", ErrInvalidInput, name, lo, hi)
	}
	scaled := v * anonAggregateQuantizeScale
	if math.Abs(scaled-math.Round(scaled)) >= anonAggregateGridEpsilon {
		return fmt.Errorf("%w: %s=%g must be quantized to 0.01 grid", ErrInvalidInput, name, v)
	}
	return nil
}
