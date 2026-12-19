package distribution

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// CalibrationSummary is the owner-authenticated digest served by
// GET /api/distribution/calibration, computed with calibration.Compute per
// platform and source kind. It reports calibration only; it never grants
// autonomy (earned autonomy is a later explicit owner grant).
type CalibrationSummary struct {
	GeneratedAt  string                             `json:"generated_at"`
	Desk         string                             `json:"desk"`
	Overall      types.CalibrationDigest            `json:"overall"`
	ByPlatform   map[string]types.CalibrationDigest `json:"by_platform"`
	BySourceKind map[string]types.CalibrationDigest `json:"by_source_kind"`
	Open         int                                `json:"open"`
	Settled      int                                `json:"settled"`
	Lessons      []Lesson                           `json:"lessons"`
}

// IngestMetric validates and stores an external platform metric snapshot and
// settles every matching open forecast exactly once with a deterministic
// rule settlement and lesson. A repeated metric or an already-settled claim
// never double-settles. Self-reported provenance is refused.
func (s *Service) IngestMetric(ctx context.Context, ownerID string, m MetricSnapshot) (MetricSnapshot, []Lesson, error) {
	var zero MetricSnapshot
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return zero, nil, invalid("owner_id", "is required")
	}
	m.OwnerID = ownerID
	if err := ValidateMetricSnapshot(&m); err != nil {
		return zero, nil, err
	}
	draft, err := s.loadOwnedDraft(ctx, ownerID, m.DraftID)
	if err != nil {
		return zero, nil, err
	}
	var cut *DistributionCut
	for i := range draft.Cuts {
		if draft.Cuts[i].CutID == m.CutID {
			cut = &draft.Cuts[i]
			break
		}
	}
	if cut == nil {
		return zero, nil, invalid("cut_id", "draft has no such cut")
	}
	if draft.State != StatePublished {
		return zero, nil, fmt.Errorf("%w: metrics require a published draft (state is %s)", ErrConflict, draft.State)
	}
	if cut.PublishedRef == nil {
		return zero, nil, fmt.Errorf("%w: cut %s has no published_ref", ErrConflict, m.CutID)
	}
	if cut.Platform != m.Platform {
		return zero, nil, invalid("platform", "cut platform is %s", cut.Platform)
	}
	// Record the forecast threshold when the caller left it empty so the
	// stored metric is self-describing; settlement still reads the claim.
	stored, inserted, err := s.repo.SaveMetric(ctx, m)
	if err != nil {
		return zero, nil, err
	}
	if !inserted {
		return stored, nil, nil
	}
	now := s.nowUTC()
	records, err := s.repo.ListForecastRecords(ctx, ownerID, draft.DraftID)
	if err != nil {
		return stored, nil, err
	}
	versionTag := draft.VersionHash
	if len(versionTag) > 32 {
		versionTag = versionTag[:32]
	}
	var lessons []Lesson
	var settleErrs []error
	for i := range records {
		claim := records[i]
		// Only the current approved version's forecasts settle; a prior
		// edited version's open claims stay as history.
		if claimTagValue(claim, "version_hash:") != versionTag {
			continue
		}
		if claimTagValue(claim, "metric:") != m.Metric {
			continue
		}
		if tagCut := claimTagValue(claim, "cut:"); tagCut != "" && tagCut != m.CutID {
			continue
		}
		if tagPlatform := claimTagValue(claim, "platform:"); tagPlatform != "" && tagPlatform != m.Platform {
			continue
		}
		settled, err := s.repo.SettlementExists(ctx, claim.RecordID)
		if err != nil {
			settleErrs = append(settleErrs, err)
			continue
		}
		if settled || !m.WindowComplete {
			continue
		}
		settlement, outcome, err := NewRuleSettlement(claim, m, now)
		if err != nil {
			// An incomplete or mismatched metric is not a settlement; record
			// the refusal only in the returned error list if it is a real
			// validation failure.
			var inv *InvalidError
			if errors.As(err, &inv) {
				settleErrs = append(settleErrs, err)
			}
			continue
		}
		won, err := s.repo.SaveSettlement(ctx, ownerID, claim.RecordID, settlement, outcome, settlement.Calibration.Settlement.Brier)
		if err != nil {
			settleErrs = append(settleErrs, err)
			continue
		}
		if !won {
			continue
		}
		lesson, err := LessonForSettlement(*draft, claim, settlement, m, now)
		if err != nil {
			settleErrs = append(settleErrs, err)
			continue
		}
		lesson.OwnerID = ownerID
		if _, err := s.repo.SaveLesson(ctx, lesson); err != nil {
			settleErrs = append(settleErrs, err)
			continue
		}
		lessons = append(lessons, lesson)
	}
	if len(settleErrs) > 0 {
		return stored, lessons, errors.Join(settleErrs...)
	}
	return stored, lessons, nil
}

// ListMetrics lists metrics for one owned draft.
func (s *Service) ListMetrics(ctx context.Context, ownerID, draftID string) ([]MetricSnapshot, error) {
	if _, err := s.loadOwnedDraft(ctx, ownerID, draftID); err != nil {
		return nil, err
	}
	return s.repo.ListMetrics(ctx, strings.TrimSpace(ownerID), strings.TrimSpace(draftID))
}

// ListLessons lists lessons for one owned draft (or all the owner's when
// draftID is empty).
func (s *Service) ListLessons(ctx context.Context, ownerID, draftID string) ([]Lesson, error) {
	ownerID = strings.TrimSpace(ownerID)
	if draftID != "" {
		if _, err := s.loadOwnedDraft(ctx, ownerID, draftID); err != nil {
			return nil, err
		}
	}
	return s.repo.ListLessons(ctx, ownerID, strings.TrimSpace(draftID))
}

// CalibrationDigest computes the distribution desk's calibration
// calibration.Compute per platform and source kind. Generic routes cannot
// forge its claims or settlements (reserved namespace).
func (s *Service) CalibrationDigest(ctx context.Context, ownerID string) (CalibrationSummary, error) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return CalibrationSummary{}, invalid("owner_id", "is required")
	}
	claimRecords, err := s.repo.ListClaimRecords(ctx, ownerID)
	if err != nil {
		return CalibrationSummary{}, err
	}
	settlementRecords, err := s.repo.ListSettlementRecords(ctx, ownerID)
	if err != nil {
		return CalibrationSummary{}, err
	}
	lessons, err := s.repo.ListLessons(ctx, ownerID, "")
	if err != nil {
		return CalibrationSummary{}, err
	}
	claims := map[string]types.CommitmentRecord{}
	platforms := map[string]bool{}
	sourceKinds := map[string]bool{}
	for _, c := range claimRecords {
		claims[c.RecordID] = c
		if p := claimTagValue(c, "platform:"); p != "" {
			platforms[p] = true
		}
		if k := sourceKindFromTag(claimTagValue(c, "source:")); k != "" {
			sourceKinds[k] = true
		}
	}
	settledIDs := map[string]bool{}
	for _, st := range settlementRecords {
		if st.Calibration != nil && st.Calibration.Settlement != nil {
			settledIDs[st.Calibration.Settlement.ClaimID] = true
		}
	}
	open := 0
	for id := range claims {
		if !settledIDs[id] {
			open++
		}
	}
	observations := ObservationsForDigest(claims, settlementRecords)
	opts := calibration.DefaultOptions
	summary := CalibrationSummary{
		GeneratedAt:  stamp(s.nowUTC()),
		Desk:         DistributionDesk,
		Overall:      calibration.Compute(DistributionDesk, observations, opts),
		ByPlatform:   map[string]types.CalibrationDigest{},
		BySourceKind: map[string]types.CalibrationDigest{},
		Open:         open,
		Settled:      len(settledIDs),
		Lessons:      lessons,
	}
	if summary.Lessons == nil {
		summary.Lessons = []Lesson{}
	}
	ps := make([]string, 0, len(platforms))
	for p := range platforms {
		ps = append(ps, p)
	}
	sort.Strings(ps)
	for _, p := range ps {
		desk := DistributionDesk + ":platform:" + p
		summary.ByPlatform[p] = calibration.Compute(desk, observations, opts)
	}
	sks := make([]string, 0, len(sourceKinds))
	for k := range sourceKinds {
		sks = append(sks, k)
	}
	sort.Strings(sks)
	for _, k := range sks {
		desk := DistributionDesk + ":source:" + k
		summary.BySourceKind[k] = calibration.Compute(desk, observations, opts)
	}
	return summary, nil
}
