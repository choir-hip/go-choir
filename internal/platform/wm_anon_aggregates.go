package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM8: Anonymous aggregate statistics ingress on corpusd
// (POST /internal/platform/worldmachine/anon-aggregates).
//
// Host-only ingress (trustedInternalCaller ONLY, matching
// HandleInternalPublishTexture): direct guest calls on :8086 are refused (403)
// so every guest submission MUST pass through proxy:8082, which enforces
// host-authoritative owneract.ActAnonAggregateSubmit verification, per-day
// deduplication, and identity stripping before forwarding here.
//
// Enforces a 16 KiB body bound, DisallowUnknownFields,
// ValidateAnonAggregateReportAt (date window + 0.01 grid + count bounds), and
// int64 overflow protection, storing ONLY anonymous daily bucket totals in
// choir.wm_anon_aggregate (OwnerID="corpusd", ComputerID="").

const (
	ogKindWMAnonAggregate       = objectgraph.ObjectKind("choir.wm_anon_aggregate")
	wmAnonAggregateOwner        = "corpusd"
	maxWMAnonAggregateBodyBytes = 16 << 10
)

// AnonAggregateDeskClassTotals accumulates anonymous calibration metrics for
// one closed AnonDeskClass across all merged reports on one UTC calendar day.
type AnonAggregateDeskClassTotals struct {
	Reports                  int64   `json:"reports"`
	SettledCount             int64   `json:"settled_count"`
	WeightedMeanBrierSum     float64 `json:"weighted_mean_brier_sum"`
	WeightedBaseRateSum      float64 `json:"weighted_base_rate_sum"`
	WeightedBaseRateBrierSum float64 `json:"weighted_base_rate_brier_sum"`
	WeightedSkillOverBaseSum float64 `json:"weighted_skill_over_base_sum"`
}

// AnonAggregateBucketTotals is the strictly zero-PII daily aggregate stored by
// corpusd under kind choir.wm_anon_aggregate (keyed solely by UTC YYYY-MM-DD).
// It carries ZERO owner_id, computer_id, entity_id, URL, or sub-day timestamp.
type AnonAggregateBucketTotals struct {
	SchemaVersion           int                                                         `json:"schema_version"`
	DayBucket               string                                                      `json:"day_bucket"`
	MinK                    int                                                         `json:"min_k"`
	ReportsMerged           int64                                                       `json:"reports_merged"`
	TotalSettledCount       int64                                                       `json:"total_settled_count"`
	SuppressedClassCount    int64                                                       `json:"suppressed_class_count,omitempty"`
	CorpusBrierSkillCount   int64                                                       `json:"corpus_brier_skill_count,omitempty"`
	CorpusBrierSkillSum     float64                                                     `json:"corpus_brier_skill_sum,omitempty"`
	LearnedCarryWeightCount int64                                                       `json:"learned_carry_weight_count,omitempty"`
	LearnedCarryWeightSum   float64                                                     `json:"learned_carry_weight_sum,omitempty"`
	DeskClasses             map[worldmachine.AnonDeskClass]AnonAggregateDeskClassTotals `json:"desk_classes"`
}

// AnonAggregateSubmitResponse acknowledges one accepted anonymous report.
type AnonAggregateSubmitResponse struct {
	Accepted      bool   `json:"accepted"`
	DayBucket     string `json:"day_bucket"`
	ReportsMerged int64  `json:"reports_merged"`
}

// wmAnonAggregateCanonicalID returns the URL-safe canonical ID for one UTC day
// bucket ("day-YYYY-MM-DD"; BuildCanonicalID forbids ':' in suffixes).
func wmAnonAggregateCanonicalID(dayBucket string) (string, error) {
	return objectgraph.BuildCanonicalID(ogKindWMAnonAggregate, wmAnonAggregateOwner, "day-"+dayBucket)
}

func safeAddInt64(a, b int64) (int64, error) {
	if b < 0 {
		return 0, fmt.Errorf("anon aggregates: negative increment %d", b)
	}
	if a > math.MaxInt64-b {
		return 0, fmt.Errorf("anon aggregates: int64 overflow (%d + %d)", a, b)
	}
	return a + b, nil
}

func safeAddFiniteFloat64(a, b float64) (float64, error) {
	sum := a + b
	if math.IsNaN(sum) || math.IsInf(sum, 0) {
		return 0, fmt.Errorf("anon aggregates: non-finite float sum")
	}
	return sum, nil
}

// RecordAnonAggregate merges one validated, zero-PII AnonAggregateReport into
// the corpusd daily choir.wm_anon_aggregate object for report.DayBucket.
func (s *Service) RecordAnonAggregate(ctx context.Context, report worldmachine.AnonAggregateReport) (AnonAggregateBucketTotals, error) {
	return s.RecordAnonAggregateAt(ctx, report, time.Now().UTC())
}

// RecordAnonAggregateAt merges one validated report using now to enforce the
// allowed UTC day_bucket window [now-7d, now+1d].
func (s *Service) RecordAnonAggregateAt(ctx context.Context, report worldmachine.AnonAggregateReport, now time.Time) (AnonAggregateBucketTotals, error) {
	if s == nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: service unavailable")
	}
	if err := worldmachine.ValidateAnonAggregateReportAt(report, now); err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	og := s.ogStore()
	if og == nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: object graph store unavailable")
	}
	cid, err := wmAnonAggregateCanonicalID(report.DayBucket)
	if err != nil {
		return AnonAggregateBucketTotals{}, err
	}

	s.anonAggMu.Lock()
	defer s.anonAggMu.Unlock()

	totals := AnonAggregateBucketTotals{
		SchemaVersion: worldmachine.AnonAggregateSchemaVersion,
		DayBucket:     report.DayBucket,
		MinK:          report.MinK,
		DeskClasses:   make(map[worldmachine.AnonDeskClass]AnonAggregateDeskClassTotals),
	}
	existing, err := og.GetObject(ctx, cid)
	if err == nil && !existing.Tombstone && len(existing.Body) > 0 {
		if err := json.Unmarshal(existing.Body, &totals); err != nil {
			return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: decode existing day %s: %w", report.DayBucket, err)
		}
		if totals.DeskClasses == nil {
			totals.DeskClasses = make(map[worldmachine.AnonDeskClass]AnonAggregateDeskClassTotals)
		}
		if report.MinK < totals.MinK {
			totals.MinK = report.MinK
		}
	} else if err != nil && !errors.Is(err, objectgraph.ErrNotFound) {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: read day %s: %w", report.DayBucket, err)
	}

	if totals.ReportsMerged, err = safeAddInt64(totals.ReportsMerged, 1); err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	if totals.TotalSettledCount, err = safeAddInt64(totals.TotalSettledCount, int64(report.TotalSettledCount)); err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	if totals.SuppressedClassCount, err = safeAddInt64(totals.SuppressedClassCount, int64(report.SuppressedClassCount)); err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	if report.CorpusBrierSkill != nil {
		if totals.CorpusBrierSkillCount, err = safeAddInt64(totals.CorpusBrierSkillCount, 1); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if totals.CorpusBrierSkillSum, err = safeAddFiniteFloat64(totals.CorpusBrierSkillSum, *report.CorpusBrierSkill); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
	}
	if report.LearnedCarryWeight != nil {
		if totals.LearnedCarryWeightCount, err = safeAddInt64(totals.LearnedCarryWeightCount, 1); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if totals.LearnedCarryWeightSum, err = safeAddFiniteFloat64(totals.LearnedCarryWeightSum, *report.LearnedCarryWeight); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
	}
	for _, b := range report.DeskClasses {
		cur := totals.DeskClasses[b.DeskClass]
		if cur.Reports, err = safeAddInt64(cur.Reports, 1); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if cur.SettledCount, err = safeAddInt64(cur.SettledCount, int64(b.SettledCount)); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		w := float64(b.SettledCount)
		if cur.WeightedMeanBrierSum, err = safeAddFiniteFloat64(cur.WeightedMeanBrierSum, b.MeanBrier*w); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if cur.WeightedBaseRateSum, err = safeAddFiniteFloat64(cur.WeightedBaseRateSum, b.BaseRate*w); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if cur.WeightedBaseRateBrierSum, err = safeAddFiniteFloat64(cur.WeightedBaseRateBrierSum, b.BaseRateBrier*w); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		if cur.WeightedSkillOverBaseSum, err = safeAddFiniteFloat64(cur.WeightedSkillOverBaseSum, b.SkillOverBase*w); err != nil {
			return AnonAggregateBucketTotals{}, err
		}
		totals.DeskClasses[b.DeskClass] = cur
	}

	body, err := json.Marshal(totals)
	if err != nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: marshal: %w", err)
	}
	meta, err := json.Marshal(map[string]any{
		"schema_version": totals.SchemaVersion,
		"day_bucket":     totals.DayBucket,
		"min_k":          totals.MinK,
		"reports_merged": totals.ReportsMerged,
	})
	if err != nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: metadata: %w", err)
	}
	// Truncate stored object timestamps strictly to the UTC calendar day so no
	// sub-day submission timing is persisted alongside the aggregate.
	dayTime, _ := time.Parse("2006-01-02", report.DayBucket)
	dayTime = dayTime.UTC()
	obj := objectgraph.Object{
		CanonicalID: cid,
		ObjectKind:  ogKindWMAnonAggregate,
		OwnerID:     wmAnonAggregateOwner,
		ComputerID:  "", // strictly empty: zero computer identity stored
		ContentHash: objectgraph.ContentHash(ogKindWMAnonAggregate, body, meta),
		Body:        body,
		Metadata:    meta,
		CreatedAt:   dayTime,
		UpdatedAt:   dayTime,
	}
	if err := og.PutObject(ctx, obj); err != nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: store day %s: %w", report.DayBucket, err)
	}
	return totals, nil
}

// GetAnonAggregateTotals reads the anonymous daily bucket totals for dayBucket
// (YYYY-MM-DD UTC).
func (s *Service) GetAnonAggregateTotals(ctx context.Context, dayBucket string) (AnonAggregateBucketTotals, error) {
	if s == nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: service unavailable")
	}
	og := s.ogStore()
	if og == nil {
		return AnonAggregateBucketTotals{}, fmt.Errorf("anon aggregates: object graph store unavailable")
	}
	cid, err := wmAnonAggregateCanonicalID(dayBucket)
	if err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	obj, err := og.GetObject(ctx, cid)
	if err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	var totals AnonAggregateBucketTotals
	if err := json.Unmarshal(obj.Body, &totals); err != nil {
		return AnonAggregateBucketTotals{}, err
	}
	return totals, nil
}

// HandleWorldMachineAnonAggregates serves POST types.WorldMachineAnonAggregatesPath
// (K9 Station WM8 rev2): admits trustedInternalCaller ONLY (refusing direct
// guest calls on :8086 so every guest submission passes through proxy:8082's
// owneract opt-in & per-day dedup & identity-stripping gate), enforces a 16 KiB
// body cap, DisallowUnknownFields, and ValidateAnonAggregateReportAt, and folds
// ONLY anonymous daily bucket totals into choir.wm_anon_aggregate.
func (h *Handler) HandleWorldMachineAnonAggregates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "anon aggregate service unavailable"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWMAnonAggregateBodyBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "failed to read aggregate report"})
		return
	}
	if len(raw) > maxWMAnonAggregateBodyBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "aggregate report exceeds 16 KiB limit"})
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var report worldmachine.AnonAggregateReport
	if err := dec.Decode(&report); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid aggregate report JSON: " + err.Error()})
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid aggregate report JSON: trailing data"})
		return
	}
	now := time.Now().UTC()
	if err := worldmachine.ValidateAnonAggregateReportAt(report, now); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	totals, err := h.service.RecordAnonAggregateAt(r.Context(), report, now)
	if err != nil {
		if errors.Is(err, worldmachine.ErrInvalidInput) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record anonymous aggregate"})
		return
	}
	writeJSON(w, http.StatusOK, AnonAggregateSubmitResponse{
		Accepted:      true,
		DayBucket:     totals.DayBucket,
		ReportsMerged: totals.ReportsMerged,
	})
}
