package types

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	MaxNewsroomEditorialEntries = 30
	BeatDecisionSchemaV1        = "choir.beat_decision.v1"
	FrontDecisionSchemaV1       = "choir.front_decision.v1"
)

const WorkingCastSchemaV1 = "choir.working_cast.v1"

// WorkingCast is a complete desk-local belief revision. Its predecessor is
// a report record ID, never the edition ID or the Texture revision.
type WorkingCast struct {
	SchemaVersion  string    `json:"schema_version"`
	PriorBeliefRef string    `json:"prior_belief_ref"`
	ThreeCast      ThreeCast `json:"three_cast"`
}

func ValidateWorkingCast(w WorkingCast) error {
	if w.SchemaVersion != WorkingCastSchemaV1 || w.PriorBeliefRef != strings.TrimSpace(w.PriorBeliefRef) {
		return fmt.Errorf("invalid working_cast schema or prior_belief_ref")
	}
	c := w.ThreeCast
	if c.DeskID != "" || c.Scale != "" || c.RevisionRef != "" || c.CutoffAt != "" {
		return fmt.Errorf("working_cast attribution is supplied by the host")
	}
	return validateNewsCast(c)
}

// NewsroomEntry has no route. Only the publication acknowledgement supplies it.
type NewsroomEntry struct {
	PublicationID string  `json:"publication_id"`
	VersionNumber int     `json:"version_number"`
	RevisionID    string  `json:"revision_id"`
	Rank          int     `json:"rank"`
	Prominence    float64 `json:"prominence"`
	Lead          bool    `json:"lead,omitempty"`
	FoldedUnder   string  `json:"folded_under,omitempty"`
	BeatSlug      string  `json:"beat_slug,omitempty"`
}
type BeatNomination struct {
	PublicationID    string                   `json:"publication_id"`
	Significance     string                   `json:"significance"`
	Uncertainty      string                   `json:"uncertainty"`
	CompetingStories []string                 `json:"competing_stories,omitempty"`
	Falsifier        string                   `json:"falsifier"`
	Predictions      []ThreeCastForecastClaim `json:"predictions"`
}
type BeatDecision struct {
	SchemaVersion  string           `json:"schema_version"`
	BeatSlug       string           `json:"beat_slug"`
	OrderedEntries []NewsroomEntry  `json:"ordered_entries"`
	Nominations    []BeatNomination `json:"nominations"`
	Withdrawals    []string         `json:"withdrawals"`
	ThreeCast      ThreeCast        `json:"three_cast"`
}
type FrontDecision struct {
	Program              *FrontProgram            `json:"program,omitempty"`
	SchemaVersion        string                   `json:"schema_version"`
	EditionID            string                   `json:"edition_id"`
	PredecessorEditionID string                   `json:"predecessor_edition_id"`
	Entries              []NewsroomEntry          `json:"entries"`
	Omissions            []FrontEditionOmission   `json:"omissions"`
	Forecasts            []ThreeCastForecastClaim `json:"forecasts"`
	NominationRefs       []string                 `json:"nomination_refs"`
	ThreeCast            ThreeCast                `json:"three_cast"`
}

func validateNewsClaims(cs []ThreeCastForecastClaim) error {
	if len(cs) == 0 {
		return fmt.Errorf("explicit predictions required")
	}
	for _, c := range cs {
		if c.HorizonHours <= 0 || c.Probability < .02 || c.Probability > .98 || strings.TrimSpace(c.Falsifier) == "" || strings.TrimSpace(c.SettlementRule) == "" {
			return fmt.Errorf("prediction requires positive horizon, probability in [0.02,0.98], settlement_rule and falsifier")
		}
		for _, v := range []*float64{c.RangeMin, c.RangeMax} {
			if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
				return fmt.Errorf("invalid forecast range")
			}
		}
	}
	return ValidateThreeCast(&ThreeCast{SchemaVersion: ThreeCastSchemaV1, Forecast: cs})
}
func validateNewsCast(c ThreeCast) error {
	if err := ValidateThreeCast(&c); err != nil {
		return err
	}
	if c.Pastcast == nil || c.Nowcast == nil || strings.TrimSpace(c.Pastcast.Summary) == "" || strings.TrimSpace(c.Nowcast.Summary) == "" {
		return fmt.Errorf("pastcast and nowcast summaries required")
	}
	return validateNewsClaims(c.Forecast)
}
func ValidateBeatDecision(d BeatDecision) error {
	if len(d.OrderedEntries) > MaxNewsroomEditorialEntries || d.SchemaVersion != BeatDecisionSchemaV1 || strings.TrimSpace(d.BeatSlug) == "" || len(d.OrderedEntries) == 0 && len(d.Withdrawals) == 0 {
		return fmt.Errorf("invalid beat decision")
	}
	if err := validateNewsCast(d.ThreeCast); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, e := range d.OrderedEntries {
		if strings.TrimSpace(e.PublicationID) == "" || seen[e.PublicationID] || e.Rank != i+1 || e.VersionNumber <= 0 || strings.TrimSpace(e.RevisionID) == "" || !(e.Prominence >= 0 && e.Prominence <= 1) || e.BeatSlug != "" && e.BeatSlug != d.BeatSlug || e.Lead || e.FoldedUnder != "" {
			return fmt.Errorf("invalid beat entry %d", i+1)
		}
		seen[e.PublicationID] = true
	}
	used := map[string]bool{}
	for _, n := range d.Nominations {
		if !seen[n.PublicationID] || used[n.PublicationID] || strings.TrimSpace(n.Significance) == "" || strings.TrimSpace(n.Uncertainty) == "" || strings.TrimSpace(n.Falsifier) == "" {
			return fmt.Errorf("invalid beat nomination")
		}
		used[n.PublicationID] = true
		if err := validateNewsClaims(n.Predictions); err != nil {
			return err
		}
	}
	for _, id := range d.Withdrawals {
		if strings.TrimSpace(id) == "" || used[id] {
			return fmt.Errorf("invalid withdrawal")
		}
		used[id] = true
	}
	return nil
}
func (e NewsroomEntry) EditionEntry(route string) FrontEditionEntry {
	return FrontEditionEntry{PublicationID: e.PublicationID, VersionNumber: e.VersionNumber, RevisionID: e.RevisionID, RoutePath: route, Rank: e.Rank, IsLead: e.Lead, Prominence: e.Prominence, FoldedUnder: e.FoldedUnder, BeatSlug: e.BeatSlug}
}
func ValidateFrontDecision(d FrontDecision) error {
	if len(d.Entries) > MaxNewsroomEditorialEntries || d.SchemaVersion != FrontDecisionSchemaV1 || len(d.NominationRefs) == 0 {
		return fmt.Errorf("invalid front decision")
	}
	if err := validateNewsCast(d.ThreeCast); err != nil {
		return err
	}
	if err := validateNewsClaims(d.Forecasts); err != nil {
		return err
	}
	// Validate the shared ordering, lead, fold, omission and identity contract
	// before the host resolves route and revision provenance.
	e := FrontEdition{Program: d.Program, SchemaVersion: FrontEditionSchemaVersion, EditionID: d.EditionID, PredecessorEditionID: d.PredecessorEditionID, PublishedAt: time.Unix(0, 0), FrontDocID: "pending", FrontRevisionID: "pending", DecisionDigest: "pending", NominationRefs: d.NominationRefs, Omissions: d.Omissions}
	for _, r := range d.Entries {
		if strings.TrimSpace(r.BeatSlug) == "" {
			return fmt.Errorf("missing beat slug")
		}
		e.Entries = append(e.Entries, r.EditionEntry("/pub/texture/pending"))
	}
	return ValidateFrontEdition(e)
}
