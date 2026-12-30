package newsroomfreeze

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const holdoutWindowDuration = 7 * 24 * time.Hour

// allowedPublicLabels is a strict allowlist matching platform.CaptureReadResponse:
// verified public world captures carry no labels or only verified public labels.
// Any private, unverified, or unknown label fails closed.
var allowedPublicLabels = map[string]bool{
	"world_untrusted": true,
	"public":          true,
}

var validVerifiedAttributionStatuses = map[string]bool{
	"resolved": true,
	"unknown":  true,
	"own":      true,
}

var validHoldoutSourceStatuses = map[string]bool{
	"registered":    true,
	"owner_claimed": true,
	"read":          true,
}

// validRelayKinds matches internal/sources/types.go RelayKind.
var validRelayKinds = map[string]bool{
	"original":   true,
	"aggregator": true,
	"relay":      true,
	"mixed":      true,
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func captureVisibilityDigest(scope FreezeScope, captureID string) string {
	h := sha256.New()
	h.Write([]byte("k27-n0-visible-capture-v1"))
	h.Write([]byte{0})
	h.Write([]byte(scope.Environment))
	h.Write([]byte{0})
	h.Write([]byte(scope.ComputerID))
	h.Write([]byte{0})
	h.Write([]byte(scope.OwnerScope))
	h.Write([]byte{0})
	h.Write([]byte(captureID))
	return hex.EncodeToString(h.Sum(nil))
}

func parseStrictTime(raw string) (time.Time, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return time.Time{}, fmt.Errorf("timestamp must be non-empty RFC3339 without padding: %q", raw)
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid RFC3339 timestamp %q: %w", raw, err)
	}
	return t.UTC(), nil
}

func canonicalTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

const readinessOwnerDomain = "choir.readiness.owner.v1"

// ReadinessOwnerScope constructs the versioned single-owner boundary for
// host readiness. The digest is a comparison key, not anonymization.
func ReadinessOwnerScope(owner string) string {
	return readinessOwnerDomain + ":" + ReadinessOwnerDigest(owner)
}

func ReadinessOwnerDigest(owner string) string {
	return objectgraph.SHA256([]byte(readinessOwnerDomain + "\x00" + owner))
}

func ReadinessComputerDigest(computer string) string {
	return objectgraph.SHA256([]byte("choir.readiness.computer.v1\x00" + computer))
}

func validReadinessCapture(id, scope string) bool {
	kind, owner, suffix, err := objectgraph.ParseCanonicalID(id)
	if err != nil || kind != objectgraph.WebCaptureObjectKind || strings.TrimSpace(owner) != owner || scope != ReadinessOwnerScope(owner) {
		return false
	}
	canonical, err := objectgraph.BuildCanonicalID(kind, owner, suffix)
	return err == nil && canonical == id
}

func validateScope(s FreezeScope) (FreezeScope, error) {
	out := FreezeScope{
		Environment: strings.TrimSpace(s.Environment),
		ComputerID:  strings.TrimSpace(s.ComputerID),
		OwnerScope:  strings.TrimSpace(s.OwnerScope),
	}
	if out.Environment == "" || out.ComputerID == "" || out.OwnerScope == "" {
		return FreezeScope{}, fmt.Errorf("scope requires non-empty environment, computer_id, and owner_scope")
	}
	if strings.HasPrefix(out.OwnerScope, "choir.readiness.") {
		digest, ok := strings.CutPrefix(out.OwnerScope, readinessOwnerDomain+":sha256:")
		if !ok || !isValidHexSHA(digest, 64) {
			return FreezeScope{}, fmt.Errorf("invalid readiness owner scope")
		}
	}
	return out, nil
}

func validatePublicURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("url %q must be an http or https URL with host", raw)
	}
	if u.User != nil {
		return fmt.Errorf("url %q must not embed credentials", raw)
	}
	return nil
}

func isValidHexSHA(s string, hexLen int) bool {
	if len(s) != hexLen {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func decodeStrictJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}

// ParseIntakeJSON strictly decodes a canonical K27 N0 intake JSON payload.
func ParseIntakeJSON(raw []byte) (IntakeStream, error) {
	var stream IntakeStream
	if err := decodeStrictJSON(raw, &stream); err != nil {
		return IntakeStream{}, fmt.Errorf("decode intake stream: %w", err)
	}
	return stream, nil
}

// ParseManifestJSON strictly decodes a Manifest JSON payload.
func ParseManifestJSON(raw []byte) (Manifest, error) {
	var m Manifest
	if err := decodeStrictJSON(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	return m, nil
}

// ParseUsageLedgerJSON strictly decodes a UsageLedger JSON payload.
func ParseUsageLedgerJSON(raw []byte) (UsageLedger, error) {
	var l UsageLedger
	if err := decodeStrictJSON(raw, &l); err != nil {
		return UsageLedger{}, fmt.Errorf("decode usage ledger: %w", err)
	}
	return l, nil
}

// ParseArmsJSON strictly decodes an []ArmEditionOutput JSON array.
func ParseArmsJSON(raw []byte) ([]ArmEditionOutput, error) {
	var arms []ArmEditionOutput
	if err := decodeStrictJSON(raw, &arms); err != nil {
		return nil, fmt.Errorf("decode arm outputs: %w", err)
	}
	return arms, nil
}

// ParseBlindPacketJSON strictly decodes a BlindPacket JSON payload.
func ParseBlindPacketJSON(raw []byte) (BlindPacket, error) {
	var p BlindPacket
	if err := decodeStrictJSON(raw, &p); err != nil {
		return BlindPacket{}, fmt.Errorf("decode blind packet: %w", err)
	}
	return p, nil
}

// ParseUnblindKeyJSON strictly decodes an UnblindKey JSON payload.
func ParseUnblindKeyJSON(raw []byte) (UnblindKey, error) {
	var k UnblindKey
	if err := decodeStrictJSON(raw, &k); err != nil {
		return UnblindKey{}, fmt.Errorf("decode unblind key: %w", err)
	}
	return k, nil
}

// ParseBlindCommitmentJSON strictly decodes a BlindCustodyCommitment JSON payload.
func ParseBlindCommitmentJSON(raw []byte) (BlindCustodyCommitment, error) {
	var c BlindCustodyCommitment
	if err := decodeStrictJSON(raw, &c); err != nil {
		return BlindCustodyCommitment{}, fmt.Errorf("decode blind custody commitment: %w", err)
	}
	return c, nil
}

// ParseLabelCustodyReceiptJSON strictly decodes a BlindLabelCustodyReceipt JSON payload.
func ParseLabelCustodyReceiptJSON(raw []byte) (BlindLabelCustodyReceipt, error) {
	var r BlindLabelCustodyReceipt
	if err := decodeStrictJSON(raw, &r); err != nil {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("decode blind label custody receipt: %w", err)
	}
	return r, nil
}

// ParseExternalCustodyAnchorJSON strictly decodes an ExternalCustodyAnchor JSON payload.
func ParseExternalCustodyAnchorJSON(raw []byte) (ExternalCustodyAnchor, error) {
	var a ExternalCustodyAnchor
	if err := decodeStrictJSON(raw, &a); err != nil {
		return ExternalCustodyAnchor{}, fmt.Errorf("decode external custody anchor: %w", err)
	}
	return a, nil
}

// ParseAcceptanceReportJSON strictly decodes an AcceptanceReport JSON payload.
func ParseAcceptanceReportJSON(raw []byte) (AcceptanceReport, error) {
	var r AcceptanceReport
	if err := decodeStrictJSON(raw, &r); err != nil {
		return AcceptanceReport{}, fmt.Errorf("decode acceptance report: %w", err)
	}
	return r, nil
}

// ParseLabelAuditJSON strictly decodes a LabelAuditReport JSON payload.
func ParseLabelAuditJSON(raw []byte) (LabelAuditReport, error) {
	var r LabelAuditReport
	if err := decodeStrictJSON(raw, &r); err != nil {
		return LabelAuditReport{}, fmt.Errorf("decode label audit report: %w", err)
	}
	return r, nil
}

func isPlaceholderOrDevMarker(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return true
	}
	if strings.Contains(s, "development_fixture") || strings.Contains(s, "development-fixture") || strings.Contains(s, "development-wiring-only") {
		return true
	}
	switch s {
	case "none", "unknown", "unpinned", "tbd", "todo", "placeholder":
		return true
	default:
		return false
	}
}

func validateHoldoutVersions(field string, m map[string]string) error {
	if len(m) == 0 {
		return fmt.Errorf("holdout_7d requires pinned %s", field)
	}
	for k, v := range m {
		if isPlaceholderOrDevMarker(k) || isPlaceholderOrDevMarker(v) {
			return fmt.Errorf("holdout_7d %s contains placeholder or development_fixture entry %q=%q", field, k, v)
		}
	}
	return nil
}

func normalizeRubric(r LabelRubric, isHoldout bool) (LabelRubric, error) {
	ver := strings.TrimSpace(r.RubricVersion)
	if ver == "" {
		return LabelRubric{}, fmt.Errorf("rubric_version is required")
	}
	if isHoldout && isPlaceholderOrDevMarker(ver) {
		return LabelRubric{}, fmt.Errorf("holdout_7d rubric_version %q cannot be a placeholder or development marker", ver)
	}
	if r.MinInformativeSample < 1 {
		return LabelRubric{}, fmt.Errorf("rubric min_informative_sample must be >= 1")
	}
	if r.MinLabelersPerItem < 2 {
		return LabelRubric{}, fmt.Errorf("rubric min_labelers_per_item must be >= 2 for independent dispute detection")
	}
	unc := strings.TrimSpace(r.UncertaintyMethod)
	if isHoldout && isPlaceholderOrDevMarker(unc) {
		return LabelRubric{}, fmt.Errorf("holdout_7d rubric requires real uncertainty_method, got %q", unc)
	}
	if len(r.AllowedSections) == 0 {
		return LabelRubric{}, fmt.Errorf("rubric allowed_sections must be non-empty")
	}
	seen := map[string]bool{}
	secs := make([]string, 0, len(r.AllowedSections))
	for _, s := range r.AllowedSections {
		sn := strings.ToLower(strings.TrimSpace(s))
		if sn == "" {
			return LabelRubric{}, fmt.Errorf("rubric allowed_sections contains empty section")
		}
		if !seen[sn] {
			seen[sn] = true
			secs = append(secs, sn)
		}
	}
	sort.Strings(secs)
	return LabelRubric{
		RubricVersion:        ver,
		MinInformativeSample: r.MinInformativeSample,
		MinLabelersPerItem:   r.MinLabelersPerItem,
		AllowedSections:      secs,
		UncertaintyMethod:    unc,
	}, nil
}

func normalizeDayMonitoring(in []DayMonitoringStatus, wantDays []string) ([]DayMonitoringStatus, map[string]string, error) {
	byDay := map[string]DayMonitoringStatus{}
	for i, dm := range in {
		day := strings.TrimSpace(dm.Day)
		st := strings.TrimSpace(dm.Status)
		if day == "" {
			return nil, nil, fmt.Errorf("day_monitoring[%d]: day is required", i)
		}
		if _, dup := byDay[day]; dup {
			return nil, nil, fmt.Errorf("day_monitoring: duplicate day %q", day)
		}
		if st != MonitoringObserved && st != MonitoringMissing {
			return nil, nil, fmt.Errorf("day_monitoring[%s]: invalid status %q (want %q or %q)", day, st, MonitoringObserved, MonitoringMissing)
		}
		byDay[day] = DayMonitoringStatus{Day: day, Status: st, Notes: strings.TrimSpace(dm.Notes)}
	}
	if len(byDay) != len(wantDays) {
		return nil, nil, fmt.Errorf("day_monitoring covers %d day(s), window requires exactly %d UTC day(s)", len(byDay), len(wantDays))
	}
	out := make([]DayMonitoringStatus, 0, len(wantDays))
	statusMap := make(map[string]string, len(wantDays))
	for _, d := range wantDays {
		dm, ok := byDay[d]
		if !ok {
			return nil, nil, fmt.Errorf("day_monitoring missing required UTC day %s", d)
		}
		if dm.Status != MonitoringObserved {
			return nil, nil, fmt.Errorf("monitoring missing on UTC day %s (distinguished from observed quiet day)", d)
		}
		out = append(out, dm)
		statusMap[d] = dm.Status
	}
	return out, statusMap, nil
}

type legacyScenario struct {
	Schema     string `json:"schema"`
	OwnerID    string `json:"owner_id"`
	ComputerID string `json:"computer_id"`
	Start      string `json:"start"`
	Beats      []struct {
		Slug  string `json:"slug"`
		Label string `json:"label"`
	} `json:"beats"`
	Batches []struct {
		ID      string `json:"id"`
		At      string `json:"at"`
		Edition *struct {
			ID    string `json:"id"`
			Clock string `json:"clock"`
		} `json:"edition"`
		Deliveries []struct {
			DeliveryID  string   `json:"delivery_id"`
			CaptureID   string   `json:"capture_id"`
			Publisher   string   `json:"publisher"`
			URL         string   `json:"url"`
			Title       string   `json:"title"`
			Body        string   `json:"body"`
			Entities    []string `json:"entities"`
			AvailableAt string   `json:"available_at"`
			DeliveredAt string   `json:"delivered_at"`
		} `json:"deliveries"`
	} `json:"batches"`
}

// LoadIntakeFromNewsroomScenario converts a development fixture in
// choir.newsroom-offline-scenario.v2 format into a WindowDevelopment IntakeStream.
// It intentionally strips fixture inquiries, policies, answers, and kind tags,
// preserves original clock strings, and marks the stream as WindowDevelopment
// so it can never certify as a seven-day holdout.
func LoadIntakeFromNewsroomScenario(raw []byte) (IntakeStream, error) {
	var sc legacyScenario
	if err := json.Unmarshal(raw, &sc); err != nil {
		return IntakeStream{}, fmt.Errorf("decode development scenario: %w", err)
	}
	if sc.Schema != "choir.newsroom-offline-scenario.v2" {
		return IntakeStream{}, fmt.Errorf("unsupported development scenario schema %q", sc.Schema)
	}
	start, err := parseStrictTime(sc.Start)
	if err != nil {
		return IntakeStream{}, fmt.Errorf("scenario start: %w", err)
	}
	compID := strings.TrimSpace(sc.ComputerID)
	if compID == "" {
		compID = "development-fixture"
	}
	ownerScope := strings.TrimSpace(sc.OwnerID)
	if ownerScope == "" {
		ownerScope = "development-owner"
	}
	beats := make([]BeatSpec, 0, len(sc.Beats))
	sections := make([]string, 0, len(sc.Beats))
	for _, b := range sc.Beats {
		slug := strings.TrimSpace(b.Slug)
		beats = append(beats, BeatSpec{Slug: slug, Label: strings.TrimSpace(b.Label)})
		if slug != "" {
			sections = append(sections, slug)
		}
	}

	var arrivals []ArrivalRecord
	var editions []EditionCutoff
	prevBatch := start
	maxTime := start
	maxTimeRaw := sc.Start
	for _, batch := range sc.Batches {
		batchAt, err := parseStrictTime(batch.At)
		if err != nil {
			return IntakeStream{}, fmt.Errorf("batch %q clock: %w", batch.ID, err)
		}
		if batchAt.Before(prevBatch) {
			return IntakeStream{}, fmt.Errorf("batch %q out of order", batch.ID)
		}
		prevBatch = batchAt
		if batchAt.After(maxTime) {
			maxTime = batchAt
			maxTimeRaw = batch.At
		}
		for _, d := range batch.Deliveries {
			arrivedRaw := batch.At
			arrived := batchAt
			if d.DeliveredAt != "" {
				dt, err := parseStrictTime(d.DeliveredAt)
				if err != nil {
					return IntakeStream{}, fmt.Errorf("delivery %q delivered_at: %w", d.DeliveryID, err)
				}
				if dt.After(arrived) {
					arrived = dt
					arrivedRaw = d.DeliveredAt
				}
			}
			availRaw := arrivedRaw
			avail := arrived
			if d.AvailableAt != "" {
				at, err := parseStrictTime(d.AvailableAt)
				if err != nil {
					return IntakeStream{}, fmt.Errorf("delivery %q available_at: %w", d.DeliveryID, err)
				}
				avail = at
				availRaw = d.AvailableAt
			}
			if arrived.After(maxTime) {
				maxTime = arrived
				maxTimeRaw = arrivedRaw
			}
			if avail.After(maxTime) {
				maxTime = avail
				maxTimeRaw = availRaw
			}
			entities := append([]string{}, d.Entities...)
			arrivals = append(arrivals, ArrivalRecord{
				DeliveryID:            d.DeliveryID,
				CaptureID:             d.CaptureID,
				SourceID:              "fixture:" + strings.TrimSpace(d.Publisher),
				PublisherKey:          d.Publisher,
				URL:                   d.URL,
				Title:                 d.Title,
				Body:                  d.Body,
				Entities:              entities,
				Labels:                []string{"world_untrusted"},
				EvidenceVerified:      true,
				AttributionStatus:     "resolved",
				RelayKind:             "original",
				SourceStatus:          "registered",
				SearchProvenanceKnown: true,
				ArrivedAt:             arrivedRaw,
				AvailableAt:           availRaw,
			})
		}
		if batch.Edition != nil {
			edClock, err := parseStrictTime(batch.Edition.Clock)
			if err != nil {
				return IntakeStream{}, fmt.Errorf("edition %q clock: %w", batch.Edition.ID, err)
			}
			if edClock.Before(batchAt) {
				return IntakeStream{}, fmt.Errorf("edition %q clock precedes batch %q", batch.Edition.ID, batch.ID)
			}
			if edClock.After(maxTime) {
				maxTime = edClock
				maxTimeRaw = batch.Edition.Clock
			}
			editions = append(editions, EditionCutoff{
				EditionID: batch.Edition.ID,
				Clock:     batch.Edition.Clock,
			})
		}
	}
	days, err := windowUTCDays(start, maxTime, false)
	if err != nil {
		return IntakeStream{}, err
	}
	monitoring := make([]DayMonitoringStatus, 0, len(days))
	for _, d := range days {
		monitoring = append(monitoring, DayMonitoringStatus{Day: d, Status: MonitoringObserved})
	}
	return IntakeStream{
		Schema: IntakeSchema,
		Scope: FreezeScope{
			Environment: "development_fixture",
			ComputerID:  compID,
			OwnerScope:  ownerScope,
		},
		WindowClass:   WindowDevelopment,
		WindowStart:   sc.Start,
		WindowEnd:     maxTimeRaw,
		PrivacyStatus: PrivacySanitizedPublic,
		JudgeVersions: map[string]string{"development_fixture": "none"},
		ModelVersions: map[string]string{"development_fixture": "none"},
		Beats:         beats,
		CostSchedule:  DefaultAuthorizedCostSchedule(),
		Rubric: LabelRubric{
			RubricVersion:        "dev-fixture-rubric-v1",
			MinInformativeSample: 1,
			MinLabelersPerItem:   2,
			AllowedSections:      sections,
			UncertaintyMethod:    "development-wiring-only",
		},
		DayMonitoring: monitoring,
		Arrivals:      arrivals,
		Editions:      editions,
	}, nil
}

type captureProvenanceIdentity struct {
	CaptureID         string
	SourceID          string
	PublisherKey      string
	URL               string
	Title             string
	Body              string
	Entities          []string
	Labels            []string
	EvidenceVerified  bool
	AttributionStatus string
	RelayKind         string
	SourceStatus      string
	SearchDiscovered  bool
	SearchLineageID   string
	PublishedAt       string
}

func identityOf(a ArrivalRecord) captureProvenanceIdentity {
	entities := append([]string{}, a.Entities...)
	labels := append([]string{}, a.Labels...)
	return captureProvenanceIdentity{
		CaptureID:         a.CaptureID,
		SourceID:          a.SourceID,
		PublisherKey:      a.PublisherKey,
		URL:               a.URL,
		Title:             a.Title,
		Body:              a.Body,
		Entities:          entities,
		Labels:            labels,
		EvidenceVerified:  a.EvidenceVerified,
		AttributionStatus: a.AttributionStatus,
		RelayKind:         a.RelayKind,
		SourceStatus:      a.SourceStatus,
		SearchDiscovered:  a.SearchDiscovered,
		SearchLineageID:   a.SearchLineageID,
		PublishedAt:       a.PublishedAt,
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalIdentity(a, b captureProvenanceIdentity) bool {
	return a.CaptureID == b.CaptureID &&
		a.SourceID == b.SourceID &&
		a.PublisherKey == b.PublisherKey &&
		a.URL == b.URL &&
		a.Title == b.Title &&
		a.Body == b.Body &&
		equalStringSlices(a.Entities, b.Entities) &&
		equalStringSlices(a.Labels, b.Labels) &&
		a.EvidenceVerified == b.EvidenceVerified &&
		a.AttributionStatus == b.AttributionStatus &&
		a.RelayKind == b.RelayKind &&
		a.SourceStatus == b.SourceStatus &&
		a.SearchDiscovered == b.SearchDiscovered &&
		a.SearchLineageID == b.SearchLineageID &&
		a.PublishedAt == b.PublishedAt
}

func normalizeCostSchedule(cs CostSchedule) (CostSchedule, error) {
	out := CostSchedule{
		ScheduleID: strings.TrimSpace(cs.ScheduleID),
		Entries:    make([]PriceEntry, 0, len(cs.Entries)),
	}
	seen := map[string]bool{}
	for _, e := range cs.Entries {
		prov := strings.ToLower(strings.TrimSpace(e.Provider))
		mod := strings.ToLower(strings.TrimSpace(e.Model))
		if prov == "" || mod == "" {
			return CostSchedule{}, fmt.Errorf("cost schedule entry requires provider and model")
		}
		if e.InputPerMillion < 0 || e.CachedInputPerMillion < 0 || e.CacheWrite5mPerMillion < 0 || e.CacheWrite1hPerMillion < 0 || e.OutputPerMillion < 0 {
			return CostSchedule{}, fmt.Errorf("cost schedule %s/%s has negative price", prov, mod)
		}
		key := prov + "\x00" + mod
		if seen[key] {
			return CostSchedule{}, fmt.Errorf("duplicate cost schedule entry %s/%s", prov, mod)
		}
		seen[key] = true
		out.Entries = append(out.Entries, PriceEntry{
			Provider:               prov,
			Model:                  mod,
			InputPerMillion:        e.InputPerMillion,
			CachedInputPerMillion:  e.CachedInputPerMillion,
			CacheWrite5mPerMillion: e.CacheWrite5mPerMillion,
			CacheWrite1hPerMillion: e.CacheWrite1hPerMillion,
			OutputPerMillion:       e.OutputPerMillion,
			BillingBasis:           strings.TrimSpace(e.BillingBasis),
		})
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		if out.Entries[i].Provider != out.Entries[j].Provider {
			return out.Entries[i].Provider < out.Entries[j].Provider
		}
		return out.Entries[i].Model < out.Entries[j].Model
	})
	if len(cs.UnresolvedActiveModels) > 0 {
		seenUnres := map[string]bool{}
		unres := make([]UnresolvedCatalogModel, 0, len(cs.UnresolvedActiveModels))
		for _, u := range cs.UnresolvedActiveModels {
			prov := strings.ToLower(strings.TrimSpace(u.Provider))
			mod := strings.ToLower(strings.TrimSpace(u.ModelID))
			reason := strings.TrimSpace(u.Reason)
			if prov == "" || mod == "" || reason == "" {
				return CostSchedule{}, fmt.Errorf("unresolved_active_models entry requires provider, model_id, and reason")
			}
			key := prov + "\x00" + mod
			if seenUnres[key] {
				return CostSchedule{}, fmt.Errorf("duplicate unresolved_active_models entry %s/%s", prov, mod)
			}
			seenUnres[key] = true
			unres = append(unres, UnresolvedCatalogModel{
				Provider:    prov,
				ModelID:     mod,
				DisplayName: strings.TrimSpace(u.DisplayName),
				Reason:      reason,
			})
		}
		sort.Slice(unres, func(i, j int) bool {
			if unres[i].Provider != unres[j].Provider {
				return unres[i].Provider < unres[j].Provider
			}
			return unres[i].ModelID < unres[j].ModelID
		})
		out.UnresolvedActiveModels = unres
	}
	return out, nil
}

func validateHoldoutPinsInSchedule(field string, cs CostSchedule, pins map[string]string) error {
	for role, spec := range pins {
		parts := strings.SplitN(strings.TrimSpace(spec), "/", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return fmt.Errorf("holdout_7d %s[%q]=%q must use provider/model format", field, role, spec)
		}
		// Holdout identities cannot use the billing lookup's prefix fallback.
		// The Jev intake spelling includes a leading tilde.
		pin := spec
		if strings.HasPrefix(spec, "~typesafe/jev-") {
			pin = spec[1:]
		}
		exact := false
		for _, entry := range cs.Entries {
			if pin == entry.Provider+"/"+entry.Model && !strings.Contains(entry.Model, "latest") {
				exact = true
				break
			}
		}
		if !exact {
			return fmt.Errorf("holdout_7d %s[%q]=%q has no approved exact-provider rate in authorized cost_schedule", field, role, spec)
		}
	}
	return nil
}

func verifyAuthorizedHoldoutCostSchedule(cs CostSchedule) error {
	norm, err := normalizeCostSchedule(cs)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(norm)
	if err != nil {
		return err
	}
	wantSHA := DefaultAuthorizedCostScheduleSHA256()
	if got := sha256Hex(raw); got != wantSHA {
		return fmt.Errorf("holdout_7d cost_schedule digest %s does not match repository authorized exact-provider schedule %s (custom rates or omitted unresolved_active_models are refused)", got, wantSHA)
	}
	return nil
}

func windowUTCDays(start, end time.Time, holdout bool) ([]string, error) {
	if holdout {
		if start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 {
			return nil, fmt.Errorf("holdout_7d window_start must align to UTC midnight, got %s", canonicalTime(start))
		}
		if end.Sub(start) != holdoutWindowDuration {
			return nil, fmt.Errorf("holdout_7d window must span exactly 7 consecutive UTC days (168h), got %s", end.Sub(start))
		}
		days := make([]string, 7)
		for i := 0; i < 7; i++ {
			days[i] = start.Add(time.Duration(i) * 24 * time.Hour).Format("2006-01-02")
		}
		return days, nil
	}
	var days []string
	cur := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	last := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	for !cur.After(last) {
		days = append(days, cur.Format("2006-01-02"))
		cur = cur.Add(24 * time.Hour)
	}
	return days, nil
}

func validateRelayKindForSource(sourceStatus, attributionStatus, relayKind string, isHoldout bool) error {
	rk := strings.TrimSpace(relayKind)
	if rk != "" {
		if !validRelayKinds[rk] {
			return fmt.Errorf("invalid relay_kind %q", relayKind)
		}
		return nil
	}
	// Empty relay_kind matches internal/sourcegraph/attribution.go:163-191 for
	// owner_claimed, read, and registered rows with ReasonRelayKindMissing (unknown).
	if !isHoldout {
		return nil
	}
	switch sourceStatus {
	case "owner_claimed", "read":
		return nil
	case "registered":
		if attributionStatus == "unknown" {
			return nil
		}
		return fmt.Errorf("registered source with resolved/own attribution requires relay_kind")
	default:
		return fmt.Errorf("unexpected source_status %q with empty relay_kind", sourceStatus)
	}
}

func validateAndNormalizeIntake(in IntakeStream) (IntakeStream, []time.Time, []time.Time, []time.Time, []string, time.Time, time.Time, error) {
	if in.Schema != IntakeSchema {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("intake schema = %q, want %q", in.Schema, IntakeSchema)
	}
	scope, err := validateScope(in.Scope)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
	}
	if in.WindowClass != WindowHoldout7D && in.WindowClass != WindowDevelopment {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("unknown window_class %q", in.WindowClass)
	}
	if in.PrivacyStatus != PrivacySanitizedPublic {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("privacy_status = %q, want %q", in.PrivacyStatus, PrivacySanitizedPublic)
	}
	start, err := parseStrictTime(in.WindowStart)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("window_start: %w", err)
	}
	end, err := parseStrictTime(in.WindowEnd)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("window_end: %w", err)
	}
	if !end.After(start) {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("window_end must be after window_start")
	}
	isHoldout := in.WindowClass == WindowHoldout7D
	days, err := windowUTCDays(start, end, isHoldout)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
	}

	normMonitoring, _, err := normalizeDayMonitoring(in.DayMonitoring, days)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
	}

	if isHoldout {
		if isPlaceholderOrDevMarker(scope.Environment) || isPlaceholderOrDevMarker(scope.ComputerID) || isPlaceholderOrDevMarker(scope.OwnerScope) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("holdout_7d scope %+v cannot contain placeholder or development_fixture markers", scope)
		}
		if !isValidHexSHA(in.BaselineSHA, 40) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("holdout_7d requires a 40-char lowercase hex baseline_sha")
		}
		if err := validateHoldoutVersions("judge_versions", in.JudgeVersions); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
		}
		if err := validateHoldoutVersions("model_versions", in.ModelVersions); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
		}
	}
	for k, v := range in.JudgeVersions {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("judge_versions entries must be non-empty")
		}
	}
	for k, v := range in.ModelVersions {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("model_versions entries must be non-empty")
		}
	}

	normRubric, err := normalizeRubric(in.Rubric, isHoldout)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
	}

	if len(in.Beats) == 0 {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("at least one beat is required")
	}
	beatSlugs := map[string]bool{}
	normBeats := make([]BeatSpec, 0, len(in.Beats))
	for _, b := range in.Beats {
		slug := strings.TrimSpace(b.Slug)
		label := strings.TrimSpace(b.Label)
		if slug == "" || label == "" || slug == "front" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("invalid beat spec %+v", b)
		}
		if beatSlugs[slug] {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("duplicate beat slug %q", slug)
		}
		beatSlugs[slug] = true
		normBeats = append(normBeats, BeatSpec{Slug: slug, Label: label})
	}

	cs, err := normalizeCostSchedule(in.CostSchedule)
	if err != nil {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
	}
	if len(cs.Entries) == 0 {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("cost_schedule must contain at least one authorized rate")
	}
	if isHoldout {
		if err := verifyAuthorizedHoldoutCostSchedule(cs); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
		}
		if err := validateHoldoutPinsInSchedule("judge_versions", cs, in.JudgeVersions); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
		}
		if err := validateHoldoutPinsInSchedule("model_versions", cs, in.ModelVersions); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, err
		}
	}

	if len(in.Editions) == 0 {
		return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("intake stream contains zero edition cutoffs")
	}

	seenDelivery := map[string]bool{}
	seenCapture := map[string]captureProvenanceIdentity{}
	normArrivals := make([]ArrivalRecord, 0, len(in.Arrivals))
	arrivedTimes := make([]time.Time, 0, len(in.Arrivals))
	availTimes := make([]time.Time, 0, len(in.Arrivals))
	var prevArrived time.Time

	for i, a := range in.Arrivals {
		if strings.HasPrefix(scope.OwnerScope, readinessOwnerDomain+":") && !validReadinessCapture(a.CaptureID, scope.OwnerScope) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %d: capture outside readiness scope", i)
		}
		if strings.TrimSpace(a.DeliveryID) == "" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %d: missing delivery_id", i)
		}
		if seenDelivery[a.DeliveryID] {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %d: duplicate delivery_id %q", i, a.DeliveryID)
		}
		seenDelivery[a.DeliveryID] = true

		if strings.TrimSpace(a.CaptureID) == "" ||
			strings.TrimSpace(a.SourceID) == "" ||
			strings.TrimSpace(a.PublisherKey) == "" ||
			strings.TrimSpace(a.URL) == "" ||
			strings.TrimSpace(a.Title) == "" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: missing required capture provenance", a.DeliveryID)
		}
		if err := validatePublicURL(a.URL); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: %w", a.DeliveryID, err)
		}
		if !a.EvidenceVerified {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: unverified evidence refused (evidence_verified must be true)", a.DeliveryID)
		}
		if a.Labels == nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: labels must be explicitly present (fail closed on null/omitted labels)", a.DeliveryID)
		}
		for _, lbl := range a.Labels {
			normLbl := strings.ToLower(strings.TrimSpace(lbl))
			if !allowedPublicLabels[normLbl] {
				return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: non-public or unverified label %q refused (fail closed)", a.DeliveryID, lbl)
			}
		}
		if !a.SearchProvenanceKnown {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: search_provenance_known must be true (fail closed)", a.DeliveryID)
		}
		if a.AttributionStatus != "" && !validVerifiedAttributionStatuses[a.AttributionStatus] {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: unverified or invalid attribution_status %q", a.DeliveryID, a.AttributionStatus)
		}
		if isHoldout {
			if !validVerifiedAttributionStatuses[a.AttributionStatus] {
				return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: holdout_7d requires verified attribution_status (resolved|unknown|own), got %q", a.DeliveryID, a.AttributionStatus)
			}
			if !validHoldoutSourceStatuses[a.SourceStatus] {
				return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: holdout_7d requires verified source_status (registered|owner_claimed|read), got %q", a.DeliveryID, a.SourceStatus)
			}
		}
		if err := validateRelayKindForSource(a.SourceStatus, a.AttributionStatus, a.RelayKind, isHoldout); err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: %w", a.DeliveryID, err)
		}

		// ArrivedAt and AvailableAt are strictly required; PublishedAt NEVER substitutes for either.
		arrivedAt, err := parseStrictTime(a.ArrivedAt)
		if err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q arrived_at: %w", a.DeliveryID, err)
		}
		availableAt, err := parseStrictTime(a.AvailableAt)
		if err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q available_at: %w", a.DeliveryID, err)
		}
		if arrivedAt.Before(start) || arrivedAt.After(end) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q arrived_at %s outside window [%s, %s]", a.DeliveryID, a.ArrivedAt, in.WindowStart, in.WindowEnd)
		}
		if isHoldout && !arrivedAt.Before(end) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q arrived_at %s must be strictly before holdout window_end %s", a.DeliveryID, a.ArrivedAt, in.WindowEnd)
		}
		if i > 0 && arrivedAt.Before(prevArrived) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q out of order: %s < %s", a.DeliveryID, a.ArrivedAt, canonicalTime(prevArrived))
		}
		prevArrived = arrivedAt

		if a.PublishedAt != "" {
			if _, err := parseStrictTime(a.PublishedAt); err != nil {
				return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q published_at: %w", a.DeliveryID, err)
			}
		}

		// Preserve original validated clock strings verbatim in canonical intake.
		normA := a
		if normA.Entities == nil {
			normA.Entities = []string{}
		}

		ident := identityOf(normA)
		if prior, exists := seenCapture[normA.CaptureID]; exists {
			if !equalIdentity(prior, ident) {
				return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("arrival %q: conflicting content or provenance for capture %q", a.DeliveryID, a.CaptureID)
			}
		} else {
			seenCapture[normA.CaptureID] = ident
		}
		normArrivals = append(normArrivals, normA)
		arrivedTimes = append(arrivedTimes, arrivedAt)
		availTimes = append(availTimes, availableAt)
	}

	seenEdition := map[string]bool{}
	normEditions := make([]EditionCutoff, 0, len(in.Editions))
	editionTimes := make([]time.Time, 0, len(in.Editions))
	for i, ed := range in.Editions {
		id := strings.TrimSpace(ed.EditionID)
		if id == "" {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("edition %d: missing edition_id", i)
		}
		if seenEdition[id] {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("duplicate edition_id %q", id)
		}
		seenEdition[id] = true
		clock, err := parseStrictTime(ed.Clock)
		if err != nil {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("edition %q clock: %w", id, err)
		}
		if clock.Before(start) || clock.After(end) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("edition %q clock %s outside window [%s, %s]", id, ed.Clock, in.WindowStart, in.WindowEnd)
		}
		if isHoldout && !clock.Before(end) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("edition %q clock %s must be strictly before holdout window_end %s", id, ed.Clock, in.WindowEnd)
		}
		if i > 0 && !clock.After(editionTimes[i-1]) {
			return IntakeStream{}, nil, nil, nil, nil, time.Time{}, time.Time{}, fmt.Errorf("edition %q clock %s is not strictly after previous edition %s", id, ed.Clock, normEditions[i-1].Clock)
		}
		// Preserve original validated edition clock verbatim.
		normEditions = append(normEditions, EditionCutoff{EditionID: id, Clock: ed.Clock})
		editionTimes = append(editionTimes, clock)
	}

	norm := IntakeStream{
		Schema:        in.Schema,
		Scope:         scope,
		WindowClass:   in.WindowClass,
		WindowStart:   in.WindowStart,
		WindowEnd:     in.WindowEnd,
		BaselineSHA:   in.BaselineSHA,
		PrivacyStatus: in.PrivacyStatus,
		JudgeVersions: cloneStringMap(in.JudgeVersions),
		ModelVersions: cloneStringMap(in.ModelVersions),
		Beats:         normBeats,
		CostSchedule:  cs,
		Rubric:        normRubric,
		DayMonitoring: normMonitoring,
		Arrivals:      normArrivals,
		Editions:      normEditions,
	}
	return norm, arrivedTimes, availTimes, editionTimes, days, start, end, nil
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func buildCutFromNormalized(norm IntakeStream, arrivedTimes, availTimes, editionTimes []time.Time, index int) (DeskCut, []byte, error) {
	if index < 0 || index >= len(norm.Editions) {
		return DeskCut{}, nil, fmt.Errorf("unknown edition index %d", index)
	}
	ed := norm.Editions[index]
	clock := editionTimes[index]

	seen := map[string]bool{}
	captures := make([]CutCapture, 0)
	redeliveries := 0
	for i, a := range norm.Arrivals {
		// Visibility strictly requires max(arrived_at, available_at) <= cutoff.clock.
		// PublishedAt is NEVER used to admit a capture early.
		eff := maxTime(arrivedTimes[i], availTimes[i])
		if eff.After(clock) {
			continue
		}
		if seen[a.CaptureID] {
			redeliveries++
			continue
		}
		seen[a.CaptureID] = true
		captures = append(captures, CutCapture{
			CaptureID:         a.CaptureID,
			SourceID:          a.SourceID,
			PublisherKey:      a.PublisherKey,
			URL:               a.URL,
			Title:             a.Title,
			Body:              a.Body,
			Entities:          append([]string{}, a.Entities...),
			AttributionStatus: a.AttributionStatus,
			RelayKind:         a.RelayKind,
			PublishedAt:       a.PublishedAt,
			ArrivedAt:         a.ArrivedAt,
			AvailableAt:       a.AvailableAt,
		})
	}
	cut := DeskCut{
		Schema:       DeskCutSchema,
		Scope:        norm.Scope,
		EditionIndex: index,
		EditionID:    ed.EditionID,
		Clock:        ed.Clock,
		Redeliveries: redeliveries,
		Captures:     captures,
	}
	raw, err := json.Marshal(cut)
	if err != nil {
		return DeskCut{}, nil, fmt.Errorf("marshal desk cut %d: %w", index, err)
	}
	return cut, raw, nil
}

// FreezeIntake validates, normalizes, and seals an IntakeStream into a hashed
// Manifest and canonical intake JSON bytes. Original clocks, scope, rubric,
// and cost schedule are preserved in the hashes without exposing capture
// content in Manifest. Late-available arrivals remain in the arrival log and
// are counted separately from cutoff-visible captures.
func FreezeIntake(in IntakeStream) (Manifest, []byte, error) {
	norm, arrivedTimes, availTimes, editionTimes, days, _, winEnd, err := validateAndNormalizeIntake(in)
	if err != nil {
		return Manifest{}, nil, err
	}

	lastEditionClock := editionTimes[len(editionTimes)-1]
	dayArrivalCounts := map[string]int{}
	dayVisibleArrivalCounts := map[string]int{}
	dayEditionCounts := map[string]int{}
	distinctCaptures := map[string]bool{}
	availAfterLastEdition := 0
	lateAfterEnd := 0

	for i, a := range norm.Arrivals {
		distinctCaptures[a.CaptureID] = true
		dayKey := arrivedTimes[i].UTC().Format("2006-01-02")
		dayArrivalCounts[dayKey]++
		eff := maxTime(arrivedTimes[i], availTimes[i])
		afterEnd := (norm.WindowClass == WindowHoldout7D && !eff.Before(winEnd)) ||
			(norm.WindowClass != WindowHoldout7D && eff.After(winEnd))
		switch {
		case !eff.After(lastEditionClock):
			dayVisibleArrivalCounts[dayKey]++
		case afterEnd:
			lateAfterEnd++
		default:
			availAfterLastEdition++
		}
	}
	for _, t := range editionTimes {
		dayEditionCounts[t.UTC().Format("2006-01-02")]++
	}

	coverage := make([]DayCoverage, 0, len(days))
	for _, d := range days {
		ac := dayArrivalCounts[d]
		vac := dayVisibleArrivalCounts[d]
		ec := dayEditionCounts[d]
		if norm.WindowClass == WindowHoldout7D && ec == 0 {
			return Manifest{}, nil, fmt.Errorf("holdout_7d incomplete: day %s has zero edition cutoffs", d)
		}
		coverage = append(coverage, DayCoverage{
			Day:                 d,
			MonitoringStatus:    MonitoringObserved,
			QuietDay:            ac == 0,
			ArrivalCount:        ac,
			VisibleArrivalCount: vac,
			EditionCount:        ec,
		})
	}

	canonIntake, err := json.Marshal(norm)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("marshal canonical intake: %w", err)
	}
	scheduleRaw, err := json.Marshal(norm.CostSchedule)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("marshal cost schedule: %w", err)
	}
	rubricRaw, err := json.Marshal(norm.Rubric)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("marshal rubric: %w", err)
	}

	manifestEditions := make([]ManifestEdition, 0, len(norm.Editions))
	alreadyVisible := map[string]bool{}
	for i, ed := range norm.Editions {
		cut, cutRaw, err := buildCutFromNormalized(norm, arrivedTimes, availTimes, editionTimes, i)
		if err != nil {
			return Manifest{}, nil, err
		}
		newDigests := make([]string, 0)
		for _, c := range cut.Captures {
			if !alreadyVisible[c.CaptureID] {
				alreadyVisible[c.CaptureID] = true
				newDigests = append(newDigests, captureVisibilityDigest(norm.Scope, c.CaptureID))
			}
		}
		manifestEditions = append(manifestEditions, ManifestEdition{
			Index:                    i,
			EditionID:                ed.EditionID,
			Clock:                    ed.Clock,
			VisibleCaptureCount:      len(cut.Captures),
			RedeliveryCount:          cut.Redeliveries,
			NewVisibleCaptureDigests: newDigests,
			CutSHA256:                sha256Hex(cutRaw),
		})
	}

	m := Manifest{
		Schema:                      ManifestSchema,
		Scope:                       norm.Scope,
		WindowClass:                 norm.WindowClass,
		WindowStart:                 norm.WindowStart,
		WindowEnd:                   norm.WindowEnd,
		BaselineSHA:                 norm.BaselineSHA,
		PrivacyStatus:               norm.PrivacyStatus,
		JudgeVersions:               cloneStringMap(norm.JudgeVersions),
		ModelVersions:               cloneStringMap(norm.ModelVersions),
		Beats:                       append([]BeatSpec{}, norm.Beats...),
		CostSchedule:                norm.CostSchedule,
		CostScheduleSHA256:          sha256Hex(scheduleRaw),
		Rubric:                      norm.Rubric,
		RubricSHA256:                sha256Hex(rubricRaw),
		InputSHA256:                 sha256Hex(canonIntake),
		TotalDeliveries:             len(norm.Arrivals),
		DistinctCaptures:            len(distinctCaptures),
		TotalVisibleCaptures:        len(alreadyVisible),
		AvailableAfterLastEdition:   availAfterLastEdition,
		LateAvailableAfterWindowEnd: lateAfterEnd,
		DayCoverage:                 coverage,
		Editions:                    manifestEditions,
	}
	mRaw, err := json.Marshal(m)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("marshal manifest: %w", err)
	}
	m.ManifestSHA256 = sha256Hex(mRaw)
	return m, canonIntake, nil
}

// VerifyManifest recomputes all hashes from canonicalIntake and verifies that
// manifest matches the reconstructed canonical intake byte-for-byte.
func VerifyManifest(manifest Manifest, canonicalIntake []byte) error {
	if manifest.Schema != ManifestSchema {
		return fmt.Errorf("manifest schema = %q, want %q", manifest.Schema, ManifestSchema)
	}
	if _, err := validateScope(manifest.Scope); err != nil {
		return err
	}
	if !isValidHexSHA(manifest.ManifestSHA256, 64) {
		return fmt.Errorf("manifest_sha256 is missing or malformed")
	}
	unsigned := manifest
	unsigned.ManifestSHA256 = ""
	unsignedRaw, err := json.Marshal(unsigned)
	if err != nil {
		return fmt.Errorf("marshal manifest for digest check: %w", err)
	}
	if got := sha256Hex(unsignedRaw); got != manifest.ManifestSHA256 {
		return fmt.Errorf("manifest digest mismatch: computed %s, manifest claims %s", got, manifest.ManifestSHA256)
	}
	if got := sha256Hex(canonicalIntake); got != manifest.InputSHA256 {
		return fmt.Errorf("intake digest mismatch: computed %s, manifest expects %s", got, manifest.InputSHA256)
	}
	stream, err := ParseIntakeJSON(canonicalIntake)
	if err != nil {
		return fmt.Errorf("parse canonical intake: %w", err)
	}
	recomputed, recomputedCanon, err := FreezeIntake(stream)
	if err != nil {
		return fmt.Errorf("recompute manifest: %w", err)
	}
	if !bytes.Equal(recomputedCanon, canonicalIntake) {
		return fmt.Errorf("intake bytes are not canonical")
	}
	if recomputed.ManifestSHA256 != manifest.ManifestSHA256 {
		return fmt.Errorf("recomputed manifest digest %s differs from %s", recomputed.ManifestSHA256, manifest.ManifestSHA256)
	}
	return nil
}

// CertifyHoldoutManifest reconstructs and verifies manifest against
// canonicalIntake via VerifyManifest, then enforces complete seven-day holdout
// invariants (rejecting development fixtures, unmonitored days, missing daily
// editions, missing rubric/versions, or zero visible captures across editions).
func CertifyHoldoutManifest(manifest Manifest, canonicalIntake []byte) error {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return err
	}
	if manifest.WindowClass != WindowHoldout7D {
		return fmt.Errorf("manifest window_class %q cannot certify as %s (development fixtures prove wiring only)", manifest.WindowClass, WindowHoldout7D)
	}
	if isPlaceholderOrDevMarker(manifest.Scope.Environment) || isPlaceholderOrDevMarker(manifest.Scope.ComputerID) || isPlaceholderOrDevMarker(manifest.Scope.OwnerScope) {
		return fmt.Errorf("holdout_7d cannot certify placeholder or development_fixture scope %+v", manifest.Scope)
	}
	if manifest.PrivacyStatus != PrivacySanitizedPublic {
		return fmt.Errorf("manifest privacy_status %q is not %s", manifest.PrivacyStatus, PrivacySanitizedPublic)
	}
	if !isValidHexSHA(manifest.BaselineSHA, 40) {
		return fmt.Errorf("manifest baseline_sha is missing or invalid")
	}
	if !isValidHexSHA(manifest.ManifestSHA256, 64) || !isValidHexSHA(manifest.InputSHA256, 64) || !isValidHexSHA(manifest.CostScheduleSHA256, 64) || !isValidHexSHA(manifest.RubricSHA256, 64) {
		return fmt.Errorf("manifest hashes are incomplete")
	}
	if len(manifest.CostSchedule.Entries) == 0 {
		return fmt.Errorf("manifest is missing cost_schedule")
	}
	if err := verifyAuthorizedHoldoutCostSchedule(manifest.CostSchedule); err != nil {
		return err
	}
	if err := validateHoldoutVersions("judge_versions", manifest.JudgeVersions); err != nil {
		return err
	}
	if err := validateHoldoutVersions("model_versions", manifest.ModelVersions); err != nil {
		return err
	}
	if err := validateHoldoutPinsInSchedule("judge_versions", manifest.CostSchedule, manifest.JudgeVersions); err != nil {
		return err
	}
	if err := validateHoldoutPinsInSchedule("model_versions", manifest.CostSchedule, manifest.ModelVersions); err != nil {
		return err
	}
	if _, err := normalizeRubric(manifest.Rubric, true); err != nil {
		return fmt.Errorf("holdout_7d rubric: %w", err)
	}
	if len(manifest.Editions) == 0 {
		return fmt.Errorf("holdout_7d manifest contains zero editions")
	}
	if manifest.TotalVisibleCaptures == 0 {
		return fmt.Errorf("holdout_7d manifest has zero visible captures across all edition cutoffs")
	}
	if len(manifest.DayCoverage) != 7 {
		return fmt.Errorf("holdout_7d manifest must cover 7 consecutive UTC days, got %d", len(manifest.DayCoverage))
	}
	editionSum := 0
	for _, d := range manifest.DayCoverage {
		if d.MonitoringStatus != MonitoringObserved {
			return fmt.Errorf("holdout_7d day %s monitoring_status = %q, want %q", d.Day, d.MonitoringStatus, MonitoringObserved)
		}
		if d.EditionCount == 0 {
			return fmt.Errorf("holdout_7d day %s has zero edition cutoffs", d.Day)
		}
		editionSum += d.EditionCount
	}
	if editionSum != len(manifest.Editions) {
		return fmt.Errorf("holdout_7d edition count mismatch: day coverage sum %d != editions %d", editionSum, len(manifest.Editions))
	}
	return nil
}

// ProjectCut verifies the sealed manifest and intake bytes, then returns ONLY
// the isolated DeskCut visible at editionIndex.
func ProjectCut(manifest Manifest, canonicalIntake []byte, editionIndex int) (DeskCut, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return DeskCut{}, err
	}
	stream, err := ParseIntakeJSON(canonicalIntake)
	if err != nil {
		return DeskCut{}, err
	}
	norm, arrivedTimes, availTimes, editionTimes, _, _, _, err := validateAndNormalizeIntake(stream)
	if err != nil {
		return DeskCut{}, err
	}
	cut, cutRaw, err := buildCutFromNormalized(norm, arrivedTimes, availTimes, editionTimes, editionIndex)
	if err != nil {
		return DeskCut{}, err
	}
	if got := sha256Hex(cutRaw); got != manifest.Editions[editionIndex].CutSHA256 {
		return DeskCut{}, fmt.Errorf("edition %d cut digest mismatch", editionIndex)
	}
	return cut, nil
}

// ProjectCutByID projects the isolated DeskCut for the named edition_id.
func ProjectCutByID(manifest Manifest, canonicalIntake []byte, editionID string) (DeskCut, error) {
	for _, ed := range manifest.Editions {
		if ed.EditionID == editionID {
			return ProjectCut(manifest, canonicalIntake, ed.Index)
		}
	}
	return DeskCut{}, fmt.Errorf("unknown edition_id %q", editionID)
}

func manifestVisibleCaptureDigestsAt(manifest Manifest, editionID string) (int, map[string]bool, string, error) {
	visible := map[string]bool{}
	for _, ed := range manifest.Editions {
		for _, dig := range ed.NewVisibleCaptureDigests {
			visible[dig] = true
		}
		if ed.EditionID == editionID {
			return ed.Index, visible, ed.Clock, nil
		}
	}
	return -1, nil, "", fmt.Errorf("unknown edition_id %q in manifest", editionID)
}
