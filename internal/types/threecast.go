package types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode"
)

// Unified 3-cast structure shared by every desk in Choir (Capture, Subbeat
// Research, Story/Texture, Beat, Front, Management, App desks). Stored as a
// structured field on existing Texture revisions and commitment records (zero
// SQL DDL, atomically revision-pinned for replay), with each individual cast
// factor (pastcast, nowcast, forecast) retrievable across desks via
// choir.ReadDeskCast.
const ThreeCastSchemaV1 = "choir.three_cast.v1"

// ThreeCastFactor names one individually retrievable factor of a desk's 3-cast.
type ThreeCastFactor string

const (
	ThreeCastFactorPastcast ThreeCastFactor = "pastcast"
	ThreeCastFactorNowcast  ThreeCastFactor = "nowcast"
	ThreeCastFactorForecast ThreeCastFactor = "forecast"
)

// ThreeCastScale names the desk scale that produced a ThreeCast.
type ThreeCastScale string

const (
	ThreeCastScaleCapture    ThreeCastScale = "capture"
	ThreeCastScaleResearch   ThreeCastScale = "subbeat_research"
	ThreeCastScaleStory      ThreeCastScale = "story"
	ThreeCastScaleBeat       ThreeCastScale = "beat"
	ThreeCastScaleFront      ThreeCastScale = "front"
	ThreeCastScaleManagement ThreeCastScale = "computer_management"
	ThreeCastScaleApp        ThreeCastScale = "app"
)

// CastFactor holds a desk's structured Pastcast or Nowcast summary and links.
type CastFactor struct {
	Summary           string   `json:"summary,omitempty"`
	Delta             string   `json:"delta,omitempty"`
	CompetingAccounts []string `json:"competing_accounts,omitempty"`
	Omissions         []string `json:"omissions,omitempty"`
	Disputes          []string `json:"disputes,omitempty"`
	PriorRevisionRefs []string `json:"prior_revision_refs,omitempty"`
}

// UnmarshalJSON accepts either the full structured CastFactor JSON object
// (with strict unknown-field rejection) or a plain JSON string shorthand
// mapped to CastFactor{Summary: s}.
func (c *CastFactor) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = CastFactor{}
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*c = CastFactor{Summary: s}
		return nil
	}
	type wire CastFactor
	var w wire
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("trailing data after cast factor object")
	}
	*c = CastFactor(w)
	return nil
}

// ThreeCastForecastClaim is one precommitted, falsifiable prediction in a
// desk's Forecast factor.
type ThreeCastForecastClaim struct {
	ClaimID        string   `json:"claim_id,omitempty"`
	Claim          string   `json:"claim"`
	HorizonHours   int      `json:"horizon_hours,omitempty"`
	Probability    float64  `json:"probability"`
	RangeMin       *float64 `json:"range_min,omitempty"`
	RangeMax       *float64 `json:"range_max,omitempty"`
	SettlementRule string   `json:"settlement_rule,omitempty"`
	Falsifier      string   `json:"falsifier,omitempty"`
}

// ThreeCast is the uniform Pastcast / Nowcast / Forecast structure carried by
// every desk in Choir.
type ThreeCast struct {
	SchemaVersion   string                   `json:"schema_version"`
	DeskID          string                   `json:"desk_id,omitempty"`
	Scale           ThreeCastScale           `json:"scale,omitempty"`
	CutoffAt        string                   `json:"cutoff_at,omitempty"`
	RevisionRef     string                   `json:"revision_ref,omitempty"`
	Pastcast        *CastFactor              `json:"pastcast,omitempty"`
	Nowcast         *CastFactor              `json:"nowcast,omitempty"`
	ForecastSummary string                   `json:"forecast_summary,omitempty"`
	Forecast        []ThreeCastForecastClaim `json:"forecast,omitempty"`
	EvidenceRefs    []string                 `json:"evidence_refs,omitempty"`
	Dependencies    []string                 `json:"dependencies,omitempty"`
}

// DeskCastView is the single-factor cross-desk view returned by
// choir.ReadDeskCast(deskID, factor). Exactly the requested factor is
// populated so desks can read another desk's pastcast, nowcast, or forecast
// individually without pulling its full context.
type DeskCastView struct {
	SchemaVersion    string                   `json:"schema_version"`
	DeskID           string                   `json:"desk_id"`
	Scale            ThreeCastScale           `json:"scale,omitempty"`
	Factor           ThreeCastFactor          `json:"factor"`
	CutoffAt         string                   `json:"cutoff_at,omitempty"`
	RevisionRef      string                   `json:"revision_ref,omitempty"`
	RecordID         string                   `json:"record_id,omitempty"`
	Pastcast         *CastFactor              `json:"pastcast,omitempty"`
	Nowcast          *CastFactor              `json:"nowcast,omitempty"`
	ForecastSummary  string                   `json:"forecast_summary,omitempty"`
	Forecast         []ThreeCastForecastClaim `json:"forecast,omitempty"`
	EvidenceRefs     []string                 `json:"evidence_refs,omitempty"`
	Dependencies     []string                 `json:"dependencies,omitempty"`
	ProvenanceLabels []string                 `json:"provenance_labels,omitempty"`
}

// ParseThreeCastFactor validates and normalizes a single cast factor selector.
func ParseThreeCastFactor(raw string) (ThreeCastFactor, error) {
	switch ThreeCastFactor(strings.ToLower(strings.TrimSpace(raw))) {
	case ThreeCastFactorPastcast:
		return ThreeCastFactorPastcast, nil
	case ThreeCastFactorNowcast:
		return ThreeCastFactorNowcast, nil
	case ThreeCastFactorForecast:
		return ThreeCastFactorForecast, nil
	default:
		return "", fmt.Errorf("three_cast factor %q must be %q, %q, or %q",
			raw, ThreeCastFactorPastcast, ThreeCastFactorNowcast, ThreeCastFactorForecast)
	}
}

func cleanThreeCastList(in []string, maxItems int) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if maxItems > 0 && len(out) >= maxItems {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeCastFactor(in *CastFactor) *CastFactor {
	if in == nil {
		return nil
	}
	f := &CastFactor{
		Summary:           strings.TrimSpace(in.Summary),
		Delta:             strings.TrimSpace(in.Delta),
		CompetingAccounts: cleanThreeCastList(in.CompetingAccounts, 16),
		Omissions:         cleanThreeCastList(in.Omissions, 16),
		Disputes:          cleanThreeCastList(in.Disputes, 16),
		PriorRevisionRefs: cleanThreeCastList(in.PriorRevisionRefs, 32),
	}
	if f.Summary == "" && f.Delta == "" && len(f.CompetingAccounts) == 0 &&
		len(f.Omissions) == 0 && len(f.Disputes) == 0 && len(f.PriorRevisionRefs) == 0 {
		return nil
	}
	return f
}

// NormalizeThreeCast trims and normalizes a ThreeCast, returning nil when all
// factors are empty.
func NormalizeThreeCast(in *ThreeCast) *ThreeCast {
	if in == nil {
		return nil
	}
	out := &ThreeCast{
		SchemaVersion:   strings.TrimSpace(in.SchemaVersion),
		DeskID:          strings.TrimSpace(in.DeskID),
		Scale:           ThreeCastScale(strings.ToLower(strings.TrimSpace(string(in.Scale)))),
		CutoffAt:        strings.TrimSpace(in.CutoffAt),
		RevisionRef:     strings.TrimSpace(in.RevisionRef),
		Pastcast:        normalizeCastFactor(in.Pastcast),
		Nowcast:         normalizeCastFactor(in.Nowcast),
		ForecastSummary: strings.TrimSpace(in.ForecastSummary),
		EvidenceRefs:    cleanThreeCastList(in.EvidenceRefs, 64),
		Dependencies:    cleanThreeCastList(in.Dependencies, 64),
	}
	if out.SchemaVersion == "" {
		out.SchemaVersion = ThreeCastSchemaV1
	}
	if len(in.Forecast) > 0 {
		claims := make([]ThreeCastForecastClaim, 0, len(in.Forecast))
		for _, c := range in.Forecast {
			c.ClaimID = strings.TrimSpace(c.ClaimID)
			c.Claim = strings.TrimSpace(c.Claim)
			c.SettlementRule = strings.TrimSpace(c.SettlementRule)
			c.Falsifier = strings.TrimSpace(c.Falsifier)
			if c.Claim == "" {
				continue
			}
			claims = append(claims, c)
		}
		if len(claims) > 0 {
			out.Forecast = claims
		}
	}
	if out.Pastcast == nil && out.Nowcast == nil && out.ForecastSummary == "" && len(out.Forecast) == 0 {
		return nil
	}
	return out
}

func checkThreeCastText(label, val string, maxRunes int) error {
	if val == "" {
		return nil
	}
	if strings.IndexFunc(val, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
		return fmt.Errorf("%s must not contain control characters", label)
	}
	if len([]rune(val)) > maxRunes {
		return fmt.Errorf("%s is too long (at most %d characters)", label, maxRunes)
	}
	return nil
}

func validateCastFactor(name string, f *CastFactor) error {
	if f == nil {
		return nil
	}
	if err := checkThreeCastText(name+".summary", f.Summary, 4000); err != nil {
		return err
	}
	if err := checkThreeCastText(name+".delta", f.Delta, 2000); err != nil {
		return err
	}
	for i, s := range f.CompetingAccounts {
		if err := checkThreeCastText(fmt.Sprintf("%s.competing_accounts[%d]", name, i), s, 500); err != nil {
			return err
		}
	}
	for i, s := range f.Omissions {
		if err := checkThreeCastText(fmt.Sprintf("%s.omissions[%d]", name, i), s, 500); err != nil {
			return err
		}
	}
	for i, s := range f.Disputes {
		if err := checkThreeCastText(fmt.Sprintf("%s.disputes[%d]", name, i), s, 500); err != nil {
			return err
		}
	}
	for i, s := range f.PriorRevisionRefs {
		if err := checkThreeCastText(fmt.Sprintf("%s.prior_revision_refs[%d]", name, i), s, 300); err != nil {
			return err
		}
	}
	return nil
}

// ValidateThreeCast verifies schema, bounds, probability range, and cutoff format.
func ValidateThreeCast(in *ThreeCast) error {
	if in == nil {
		return nil
	}
	if strings.TrimSpace(in.SchemaVersion) != ThreeCastSchemaV1 {
		return fmt.Errorf("three_cast schema_version must be %q", ThreeCastSchemaV1)
	}
	if in.Scale != "" {
		switch in.Scale {
		case ThreeCastScaleCapture, ThreeCastScaleResearch, ThreeCastScaleStory,
			ThreeCastScaleBeat, ThreeCastScaleFront, ThreeCastScaleManagement, ThreeCastScaleApp:
		default:
			return fmt.Errorf("three_cast scale %q is invalid", in.Scale)
		}
	}
	if err := checkThreeCastText("three_cast.desk_id", in.DeskID, 256); err != nil {
		return err
	}
	if err := checkThreeCastText("three_cast.revision_ref", in.RevisionRef, 256); err != nil {
		return err
	}
	if in.CutoffAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, in.CutoffAt); err != nil {
			return fmt.Errorf("three_cast.cutoff_at must be RFC3339: %w", err)
		}
	}
	if err := validateCastFactor("three_cast.pastcast", in.Pastcast); err != nil {
		return err
	}
	if err := validateCastFactor("three_cast.nowcast", in.Nowcast); err != nil {
		return err
	}
	if err := checkThreeCastText("three_cast.forecast_summary", in.ForecastSummary, 2000); err != nil {
		return err
	}
	if len(in.Forecast) > 32 {
		return fmt.Errorf("three_cast.forecast has %d claims (max 32)", len(in.Forecast))
	}
	for i, c := range in.Forecast {
		if strings.TrimSpace(c.Claim) == "" {
			return fmt.Errorf("three_cast.forecast[%d].claim is required", i)
		}
		if err := checkThreeCastText(fmt.Sprintf("three_cast.forecast[%d].claim", i), c.Claim, 1000); err != nil {
			return err
		}
		if err := checkThreeCastText(fmt.Sprintf("three_cast.forecast[%d].settlement_rule", i), c.SettlementRule, 500); err != nil {
			return err
		}
		if err := checkThreeCastText(fmt.Sprintf("three_cast.forecast[%d].falsifier", i), c.Falsifier, 500); err != nil {
			return err
		}
		if math.IsNaN(c.Probability) || math.IsInf(c.Probability, 0) || c.Probability < 0 || c.Probability > 1 {
			return fmt.Errorf("three_cast.forecast[%d].probability %v out of [0,1]", i, c.Probability)
		}
		if c.HorizonHours < 0 || c.HorizonHours > 87600 {
			return fmt.Errorf("three_cast.forecast[%d].horizon_hours %d out of [0,87600]", i, c.HorizonHours)
		}
		if c.RangeMin != nil && c.RangeMax != nil && *c.RangeMax < *c.RangeMin {
			return fmt.Errorf("three_cast.forecast[%d].range_max < range_min", i)
		}
	}
	for i, ref := range in.EvidenceRefs {
		if err := checkThreeCastText(fmt.Sprintf("three_cast.evidence_refs[%d]", i), ref, 300); err != nil {
			return err
		}
	}
	for i, dep := range in.Dependencies {
		if err := checkThreeCastText(fmt.Sprintf("three_cast.dependencies[%d]", i), dep, 300); err != nil {
			return err
		}
	}
	return nil
}

// ExtractDeskCastView projects a single factor (pastcast, nowcast, or forecast)
// from a ThreeCast for cross-desk REPL retrieval.
func (tc ThreeCast) ExtractDeskCastView(factor ThreeCastFactor, recordID string, labels []string) (DeskCastView, bool) {
	view := DeskCastView{
		SchemaVersion:    ThreeCastSchemaV1,
		DeskID:           tc.DeskID,
		Scale:            tc.Scale,
		Factor:           factor,
		CutoffAt:         tc.CutoffAt,
		RevisionRef:      tc.RevisionRef,
		RecordID:         recordID,
		EvidenceRefs:     append([]string(nil), tc.EvidenceRefs...),
		Dependencies:     append([]string(nil), tc.Dependencies...),
		ProvenanceLabels: append([]string(nil), labels...),
	}
	switch factor {
	case ThreeCastFactorPastcast:
		if tc.Pastcast == nil {
			return DeskCastView{}, false
		}
		cp := *tc.Pastcast
		view.Pastcast = &cp
		return view, true
	case ThreeCastFactorNowcast:
		if tc.Nowcast == nil {
			return DeskCastView{}, false
		}
		cp := *tc.Nowcast
		view.Nowcast = &cp
		return view, true
	case ThreeCastFactorForecast:
		if tc.ForecastSummary == "" && len(tc.Forecast) == 0 {
			return DeskCastView{}, false
		}
		view.ForecastSummary = tc.ForecastSummary
		view.Forecast = append([]ThreeCastForecastClaim(nil), tc.Forecast...)
		return view, true
	default:
		return DeskCastView{}, false
	}
}
