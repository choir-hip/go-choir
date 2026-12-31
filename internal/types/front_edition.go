package types

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const FrontEditionSchemaVersion = "choir.front_edition.v1"
const MaxFrontEditionEntries = 500

type FrontEditionRequest struct {
	OwnerID    string       `json:"owner_id"`
	ComputerID string       `json:"computer_id"`
	Edition    FrontEdition `json:"edition"`
}

// FrontProgram replaces the continuing Front parameters as a unit.
// An omitted program preserves the prior parameters. {} restores defaults.
type FrontProgram struct {
	CategoryWeights   map[string]float64 `json:"category_weights,omitempty"`
	LeadPublicationID string             `json:"lead_publication_id,omitempty"`
	LeadUntil         int64              `json:"lead_until,omitempty"` // exclusive Unix seconds
}

type FrontEdition struct {
	Program              *FrontProgram          `json:"program,omitempty"`
	ThreeCast            *DeskCastSummary       `json:"three_cast,omitempty"`
	Section              string                 `json:"section,omitempty"`
	SchemaVersion        string                 `json:"schema_version"`
	EditionID            string                 `json:"edition_id"`
	PredecessorEditionID string                 `json:"predecessor_edition_id"`
	PublishedAt          time.Time              `json:"published_at"`
	DecisionDigest       string                 `json:"decision_digest"`
	FrontDocID           string                 `json:"front_doc_id"`
	FrontRevisionID      string                 `json:"front_revision_id"`
	Entries              []FrontEditionEntry    `json:"entries"`
	Omissions            []FrontEditionOmission `json:"omissions"`
	ForecastRefs         []string               `json:"forecast_refs"`
	NominationRefs       []string               `json:"nomination_refs"`
}

type FrontEditionEntry struct {
	PublicationID string  `json:"publication_id"`
	VersionNumber int     `json:"version_number"`
	RevisionID    string  `json:"revision_id"`
	RoutePath     string  `json:"route_path"`
	Rank          int     `json:"rank"`
	IsLead        bool    `json:"is_lead"`
	Prominence    float64 `json:"prominence"`
	FoldedUnder   string  `json:"folded_under,omitempty"`
	BeatSlug      string  `json:"beat_slug,omitempty"`
}

type FrontEditionOmission struct {
	PublicationID string `json:"publication_id"`
	Reason        string `json:"reason"`
}

func NormalizeFrontEdition(e FrontEdition) FrontEdition {
	trim := strings.TrimSpace
	e.SchemaVersion = trim(e.SchemaVersion)
	if e.SchemaVersion == "" {
		e.SchemaVersion = FrontEditionSchemaVersion
	}
	e.EditionID = trim(e.EditionID)
	e.PredecessorEditionID = trim(e.PredecessorEditionID)
	e.PublishedAt = e.PublishedAt.UTC()
	e.FrontDocID = trim(e.FrontDocID)
	e.FrontRevisionID = trim(e.FrontRevisionID)
	e.DecisionDigest = trim(e.DecisionDigest)
	if e.Program != nil {
		p := *e.Program
		p.CategoryWeights = maps.Clone(p.CategoryWeights)
		e.Program = &p
	}
	e.Entries = slices.Clone(e.Entries)
	for i := range e.Entries {
		r := &e.Entries[i]
		r.PublicationID = trim(r.PublicationID)
		r.RevisionID = trim(r.RevisionID)
		r.RoutePath = trim(r.RoutePath)
		r.FoldedUnder = trim(r.FoldedUnder)
		r.BeatSlug = trim(r.BeatSlug)
		if r.Prominence == 0 {
			r.Prominence = 0 // collapse -0.0 so replay bytes match 0.0
		}
	}
	e.Omissions = append([]FrontEditionOmission{}, e.Omissions...)
	for i := range e.Omissions {
		r := &e.Omissions[i]
		r.PublicationID = trim(r.PublicationID)
		r.Reason = trim(r.Reason)
	}
	for _, refs := range []*[]string{&e.ForecastRefs, &e.NominationRefs} {
		*refs = append([]string{}, *refs...)
		for i, v := range *refs {
			(*refs)[i] = trim(v)
		}
	}
	return e
}

var frontEditionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,191}$`)

var frontEditionSection = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ValidFrontEditionSection(s string) bool {
	return CanonicalBeat(s) != "" || s != "head" && s != "front" && s != "opinion" && frontEditionSection.MatchString(s)
}

// Reserve every mutable pointer key in the otherwise immutable ID namespace.
func ValidFrontEditionID(id string) bool {
	return id != "head" && !strings.HasPrefix(id, "head:") && frontEditionID.MatchString(id)
}

func ValidateFrontEdition(e FrontEdition) error {
	required := func(v string) bool { return strings.TrimSpace(v) != "" && len(v) <= 256 }
	if e.Section != "" && !ValidFrontEditionSection(e.Section) || e.SchemaVersion != FrontEditionSchemaVersion || !ValidFrontEditionID(e.EditionID) ||
		e.PredecessorEditionID != "" && (!ValidFrontEditionID(e.PredecessorEditionID) || e.PredecessorEditionID == e.EditionID) {
		return fmt.Errorf("invalid front edition identity")
	}
	if e.PublishedAt.IsZero() || e.PublishedAt.Year() < 1 || e.PublishedAt.Year() > 9999 ||
		!required(e.FrontDocID) || !required(e.FrontRevisionID) || !required(e.DecisionDigest) {
		return fmt.Errorf("invalid front decision provenance")
	}
	if len(e.Entries) == 0 || len(e.Entries) > MaxFrontEditionEntries || len(e.Omissions) > 2000 {
		return fmt.Errorf("invalid front edition size")
	}
	seen := map[string]bool{}
	leads := 0
	for i, r := range e.Entries {
		if !required(r.PublicationID) || seen[r.PublicationID] || r.Rank != i+1 || r.VersionNumber <= 0 || !required(r.RevisionID) ||
			!strings.HasPrefix(r.RoutePath, "/pub/texture/") || len(r.RoutePath) > 1024 || math.IsNaN(r.Prominence) || r.Prominence < 0 || r.Prominence > 1 ||
			len(r.FoldedUnder) > 256 || len(r.BeatSlug) > 128 {
			return fmt.Errorf("invalid front entry at rank %d", i+1)
		}
		if r.IsLead {
			leads++
			if leads > 1 {
				return fmt.Errorf("multiple lead front entries")
			}
		}
		seen[r.PublicationID] = true
	}
	for i, r := range e.Entries {
		if r.FoldedUnder != "" && (r.FoldedUnder == r.PublicationID || !seen[r.FoldedUnder]) {
			return fmt.Errorf("invalid folded_under at rank %d", i+1)
		}
	}
	if p := e.Program; p != nil {
		if e.Section != "" {
			return fmt.Errorf("only Front may set the program")
		}
		for slug, weight := range p.CategoryWeights {
			if !slices.Contains(CanonicalSections(), slug) || weight < 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				return fmt.Errorf("invalid Front category weight for %q", slug)
			}
		}
		// Validate against selections before adding omissions. Expiry is
		// evaluated by the program at its replay clock, never at ingestion.
		if p.LeadPublicationID != "" || p.LeadUntil != 0 {
			if p.LeadUntil <= 0 || !seen[p.LeadPublicationID] {
				return fmt.Errorf("Front lead requires a selected publication and positive lead_until")
			}
		}
	}
	for _, o := range e.Omissions {
		if !required(o.PublicationID) || seen[o.PublicationID] || len(o.Reason) > 1024 || strings.TrimSpace(o.Reason) == "" {
			return fmt.Errorf("invalid front omission")
		}
		seen[o.PublicationID] = true
	}
	for _, refs := range [][]string{e.ForecastRefs, e.NominationRefs} {
		if len(refs) > 2000 {
			return fmt.Errorf("too many front references")
		}
		for _, ref := range refs {
			if !required(ref) {
				return fmt.Errorf("invalid front reference")
			}
		}
	}
	return nil
}
