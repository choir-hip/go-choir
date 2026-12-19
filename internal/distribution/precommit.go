package distribution

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The four-stroke K9 learning loop for the Distribution desk. Forecasts are
// calibration claims in the reserved "distribution" namespace; settlements
// are deterministic rule settlements from externally ingested platform
// metrics, never the desk's own claims or self-reported numbers.
const (
	// DistributionAgent is the reserved calibration claimant slug
	// (Slug == "distribution-media-team", beginning "distribution").
	DistributionAgent = "distribution-media-team"
	// DistributionDesk is the project/subject of every distribution record.
	DistributionDesk = "distribution"
	// DefaultForecastModel names deterministic template forecasts.
	DefaultForecastModel = "distribution-template-v1"
	// DistributionForecastKind and DistributionSettlementKind are the
	// record_kind subject refs.
	DistributionForecastKind   = "distribution.forecast"
	DistributionSettlementKind = "distribution.settlement"
	// DistributionLessonKind is the lesson record kind.
	DistributionLessonKind = "distribution.lesson"
)

var criterionThresholdRe = regexp.MustCompile(`>=\s*([0-9]+(?:\.[0-9]+)?)`)

// EngagementThreshold returns the deterministic engagement_rate threshold of
// one platform cut.
func EngagementThreshold(platform string) float64 {
	switch platform {
	case PlatformLinkedIn, PlatformNewsletter:
		return 0.02
	default:
		return 0.015
	}
}

// EngagementProbability returns the deterministic prior probability for an
// engagement forecast (template drafting; a model may state another p).
func EngagementProbability(platform string) float64 {
	switch platform {
	case PlatformLinkedIn, PlatformNewsletter:
		return 0.55
	default:
		return 0.60
	}
}

func forecastTag(prefix, value string) string {
	tag := prefix + value
	if len(tag) <= 64 {
		return tag
	}
	// Trim at a rune boundary to 64 bytes.
	cut := 64
	for cut > len(prefix) && !utf8.RuneStart(tag[cut]) {
		cut--
	}
	return tag[:cut]
}

// ForecastRecordsForDraft builds one calibration forecast claim per cut plus
// a click forecast when the cut links out and a listen-completion forecast
// when it carries audio. It is idempotent in claim ids for the same
// (draft, version_hash, cut, metric).
func ForecastRecordsForDraft(d DistributionDraft, model string, now time.Time) ([]types.CommitmentRecord, []ForecastClaim, error) {
	if !ValidDraftID(d.DraftID) {
		return nil, nil, invalid("draft_id", "must be draft-<32 hex>")
	}
	if !ValidSHA256(d.VersionHash) {
		return nil, nil, invalid("version_hash", "must be 64 lower-case hex digits")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = DefaultForecastModel
	}
	deadline := now.UTC().Add(metricSettlementWindow).Format(time.RFC3339)
	sourceTag := d.Source.Kind
	if d.Source.ID != "" {
		sourceTag = d.Source.Kind + ":" + d.Source.ID
	}
	versionTag := d.VersionHash
	if len(versionTag) > 32 {
		versionTag = versionTag[:32]
	}
	baseTags := []string{DistributionDesk, forecastTag("draft:", d.DraftID), forecastTag("source:", sourceTag), forecastTag("version_hash:", versionTag)}

	var records []types.CommitmentRecord
	var summary []ForecastClaim
	for _, cut := range d.Cuts {
		if !ValidPlatform(cut.Platform) || cut.CutID == "" {
			return nil, nil, invalid("cuts", "invalid cut for forecast")
		}
		type spec struct {
			metric    string
			threshold float64
			p         float64
			unit      string
		}
		specs := []spec{{MetricEngagementRate, EngagementThreshold(cut.Platform), EngagementProbability(cut.Platform), ""}}
		if strings.TrimSpace(cut.LinkURL) != "" || cut.Platform == PlatformNewsletter {
			specs = append(specs, spec{MetricClicks, 25, 0.5, ""})
		}
		if cut.AudioClip != nil {
			specs = append(specs, spec{MetricListensComplete, 0.5, 0.5, ""})
		}
		for _, sp := range specs {
			p := sp.p
			criterion := fmt.Sprintf("%s >= %s within 24h", sp.metric, trimFloat(sp.threshold))
			text := fmt.Sprintf("The %s cut %s reaches %s.", cut.Platform, cut.CutID, criterion)
			tags := append([]string{}, baseTags...)
			tags = append(tags,
				forecastTag("cut:", cut.CutID),
				forecastTag("platform:", cut.Platform),
				forecastTag("metric:", sp.metric),
			)
			rec, err := calibration.NewClaimRecord(calibration.ClaimRequest{
				Agent:          calibration.AgentIdentity{Name: DistributionAgent, Model: model, SessionID: d.DraftID},
				Claim:          text,
				Type:           types.CalibrationClaimForecast,
				P:              &p,
				Criterion:      criterion,
				Deadline:       deadline,
				Project:        DistributionDesk,
				Tags:           tags,
				IdempotencyKey: d.DraftID + "/" + d.VersionHash + "/" + cut.CutID + "/" + sp.metric,
				SourceRef:      "distribution:" + d.DraftID + "/" + cut.CutID + "/" + sp.metric,
			}, now, "")
			if err != nil {
				return nil, nil, err
			}
			rec.SubjectRefs = map[string]string{"desk": DistributionDesk, "record_kind": DistributionForecastKind}
			records = append(records, rec)
			summary = append(summary, ForecastClaim{
				ClaimID: rec.RecordID, CutID: cut.CutID, Metric: sp.metric, Platform: cut.Platform,
				Threshold: sp.threshold, P: p, Deadline: deadline,
			})
		}
	}
	return records, summary, nil
}

func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// claimTagValue returns the value after prefix in the claim's tags.
func claimTagValue(claim types.CommitmentRecord, prefix string) string {
	if claim.Calibration == nil || claim.Calibration.Claim == nil {
		return ""
	}
	for _, tag := range claim.Calibration.Claim.Tags {
		if v, ok := strings.CutPrefix(tag, prefix); ok {
			return v
		}
	}
	return ""
}

// ClaimThreshold parses the threshold from a distribution forecast claim's
// criterion. The criterion is the source of truth at settlement.
func ClaimThreshold(claim types.CommitmentRecord) (float64, bool) {
	if claim.Calibration == nil || claim.Calibration.Claim == nil {
		return 0, false
	}
	m := criterionThresholdRe.FindStringSubmatch(claim.Calibration.Claim.Criterion)
	if len(m) != 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func checkDistributionForecast(claim types.CommitmentRecord) error {
	if !calibration.IsClaim(&claim) || claim.Calibration.Agent != DistributionAgent ||
		claim.Calibration.Claim.Type != types.CalibrationClaimForecast ||
		claim.Calibration.Claim.Project != DistributionDesk {
		return invalid("claim", "is not a distribution forecast claim")
	}
	if !calibration.IsReservedAgent(claim.Calibration.Agent) {
		return invalid("claim", "is outside the reserved distribution namespace")
	}
	return nil
}

// NewRuleSettlement builds the deterministic rule settlement for one
// distribution forecast from an externally ingested metric. It refuses a
// non-external provenance, an incomplete window, a metric mismatch, or a
// claim that is not a distribution forecast. The outcome is true when the
// complete-window metric meets or beats the claim's threshold, else false.
func NewRuleSettlement(claim types.CommitmentRecord, metric MetricSnapshot, now time.Time) (types.CommitmentRecord, string, error) {
	var rec types.CommitmentRecord
	if err := checkDistributionForecast(claim); err != nil {
		return rec, "", err
	}
	if !ExternalMetricSource(metric.Provenance.Source) || strings.TrimSpace(metric.Provenance.Ref) == "" {
		return rec, "", invalid("provenance", "rule settlement requires external metric provenance")
	}
	if !metric.WindowComplete {
		return rec, "", invalid("window_complete", "metric window is not closed")
	}
	if got := claimTagValue(claim, "metric:"); got != metric.Metric {
		return rec, "", invalid("metric", "metric %q does not match claim metric %q", metric.Metric, got)
	}
	if got := claimTagValue(claim, "cut:"); got != "" && got != metric.CutID {
		return rec, "", invalid("cut_id", "metric cut does not match the claim")
	}
	if got := claimTagValue(claim, "platform:"); got != "" && got != metric.Platform {
		return rec, "", invalid("platform", "metric platform does not match the claim")
	}
	threshold, ok := ClaimThreshold(claim)
	if !ok {
		return rec, "", invalid("criterion", "distribution forecast criterion has no numeric threshold")
	}
	outcome := types.CalibrationOutcomeFalse
	if metric.Value >= threshold {
		outcome = types.CalibrationOutcomeTrue
	}
	evidence := []string{
		"metric:" + metric.MetricID,
		"provenance:" + metric.Provenance.Source + ":" + metric.Provenance.Ref,
	}
	ruleName := "distribution_" + metric.Metric + "_rule"
	rec, err := calibration.NewSettlementRecord(claim, calibration.SettlementRequest{
		Outcome:  outcome,
		Evidence: evidence,
		Scorer:   calibration.ScorerIdentity{Method: types.CalibrationScorerRule, Name: ruleName},
		Note:     fmt.Sprintf("value %s threshold %s from %s", trimFloat(metric.Value), trimFloat(threshold), metric.Provenance.Source),
	}, now)
	if err != nil {
		return rec, "", err
	}
	rec.SubjectRefs = map[string]string{"desk": DistributionDesk, "record_kind": DistributionSettlementKind}
	return rec, outcome, nil
}

// LessonForSettlement builds the third-stroke lesson record of one settled
// forecast. Lessons carry the exact metric, threshold, outcome and Brier; no
// uniform confidence-shift lesson is ever produced.
func LessonForSettlement(d DistributionDraft, claim types.CommitmentRecord, settlement types.CommitmentRecord, metric MetricSnapshot, now time.Time) (Lesson, error) {
	if settlement.Calibration == nil || settlement.Calibration.Settlement == nil {
		return Lesson{}, invalid("settlement", "is not a calibration settlement")
	}
	s := settlement.Calibration.Settlement
	threshold, _ := ClaimThreshold(claim)
	idSeed := d.DraftID + "/" + claim.RecordID
	sum := sha256HexBytes([]byte(idSeed))
	text := fmt.Sprintf("Draft %s (%s, %s cut %s) forecast %s >= %s at p=%.2f; the external %s metric for %s gave %s, settling %s%s.",
		d.DraftID, d.Source.Kind, metric.Platform, metric.CutID, metric.Metric, trimFloat(threshold),
		claim.Calibration.Claim.Probability, metric.Provenance.Source, metric.Metric, trimFloat(metric.Value), s.Outcome,
		brierSuffix(s.Brier))
	lesson := Lesson{
		LessonID: "lesson-" + sum[:24], DraftID: d.DraftID, CutID: metric.CutID, Platform: metric.Platform,
		ClaimID: claim.RecordID, Metric: metric.Metric, Outcome: s.Outcome, Value: metric.Value,
		Threshold: threshold, Brier: s.Brier, Text: text, Evidence: settlement.EvidenceRefs,
		CreatedAt: now.UTC().Format(time.RFC3339Nano),
	}
	return lesson, nil
}

func brierSuffix(b *float64) string {
	if b == nil {
		return ""
	}
	return fmt.Sprintf(" (brier %.3f)", *b)
}

// ObservationsForDigest converts settled claims and settlements into
// calibration observations. Each settled forecast becomes one observation;
// unresolvable settlements have no Brier and are excluded.
func ObservationsForDigest(claims map[string]types.CommitmentRecord, settlements []types.CommitmentRecord) []calibration.Observation {
	var out []calibration.Observation
	for _, s := range settlements {
		if s.Calibration == nil || s.Calibration.Settlement == nil {
			continue
		}
		st := s.Calibration.Settlement
		claim, ok := claims[st.ClaimID]
		if !ok || claim.Calibration == nil || claim.Calibration.Claim == nil {
			continue
		}
		var y float64
		switch st.Outcome {
		case types.CalibrationOutcomeTrue:
			y = 1
		case types.CalibrationOutcomeFalse:
			y = 0
		case types.CalibrationOutcomePartial:
			y = 0.5
		default:
			continue
		}
		platform := claimTagValue(claim, "platform:")
		sourceKind := sourceKindFromTag(claimTagValue(claim, "source:"))
		metric := claimTagValue(claim, "metric:")
		if metric == "" {
			metric = MetricEngagementRate
		}
		base := calibration.Observation{
			ClaimType:   metric,
			Story:       claimTagValue(claim, "draft:"),
			ModelID:     claim.Provenance.ModelID,
			RecordID:    claim.RecordID,
			Key:         claim.RecordID,
			P:           claim.Calibration.Claim.Probability,
			Y:           y,
			Scorers:     []string{st.ScorerMethod + ":" + st.ScorerName},
			CommittedAt: claim.Provenance.CommittedAt,
		}
		o := base
		o.Desk = DistributionDesk
		out = append(out, o)
		if platform != "" {
			op := base
			op.Desk = DistributionDesk + ":platform:" + platform
			out = append(out, op)
		}
		if sourceKind != "" {
			os := base
			os.Desk = DistributionDesk + ":source:" + sourceKind
			out = append(out, os)
		}
	}
	return out
}

func sourceKindFromTag(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if kind, _, ok := strings.Cut(value, ":"); ok {
		return kind
	}
	return value
}
