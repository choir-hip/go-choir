package types

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	MaxOntologyEvidenceRefs   = 32
	MaxCaptureThresholdDeltas = 32
	MaxCapturePromptDeltas    = 16
	MaxCaptureConceptDeltas   = 32

	OntologyConceptSchemaV1       = "choir.ontology_concept.v1"
	CaptureLearningUpdateSchemaV1 = "choir.capture_learning_update.v1"
)

type OntologyConcept struct {
	SchemaVersion       string               `json:"schema_version"`
	ConceptID           string               `json:"concept_id"`
	Kind                string               `json:"kind"`
	Slug                string               `json:"slug"`
	Label               string               `json:"label"`
	ParentSlug          string               `json:"parent_slug,omitempty"`
	State               string               `json:"state"`
	Definition          OntologyDefinition   `json:"definition"`
	ProposedByDesk      string               `json:"proposed_by_desk"`
	EvidenceRefs        []string             `json:"evidence_refs"`
	CreatedAt           time.Time            `json:"created_at"`
	UpdatedAt           time.Time            `json:"updated_at"`
	ShadowStats         *OntologyShadowStats `json:"shadow_stats,omitempty"`
	SupersedesConceptID string               `json:"supersedes_concept_id,omitempty"`
}

type OntologyDefinition struct {
	Description string  `json:"description"`
	Question    string  `json:"question"`
	Threshold   float64 `json:"threshold"`
}

type OntologyShadowStats struct {
	ShadowSamples       int       `json:"shadow_samples"`
	BrierDelta          float64   `json:"brier_delta"`
	CompressionGainBits float64   `json:"compression_gain_bits"`
	LastEvaluatedAt     time.Time `json:"last_evaluated_at"`
}

func NormalizeOntologyConcept(c OntologyConcept) OntologyConcept {
	for _, v := range []*string{&c.SchemaVersion, &c.ConceptID, &c.Kind, &c.Slug, &c.Label, &c.ParentSlug, &c.State, &c.Definition.Description, &c.Definition.Question, &c.ProposedByDesk, &c.SupersedesConceptID} {
		*v = strings.TrimSpace(*v)
	}
	if c.SchemaVersion == "" {
		c.SchemaVersion = OntologyConceptSchemaV1
	}
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	c.EvidenceRefs = slices.Clone(c.EvidenceRefs)
	for i, r := range c.EvidenceRefs {
		c.EvidenceRefs[i] = strings.TrimSpace(r)
	}
	slices.Sort(c.EvidenceRefs)
	c.EvidenceRefs = slices.Compact(c.EvidenceRefs)
	if c.ShadowStats != nil {
		s := *c.ShadowStats
		s.LastEvaluatedAt = s.LastEvaluatedAt.UTC()
		c.ShadowStats = &s
	}
	return c
}

func ValidOntologyConceptStateTransition(from, to string) bool {
	return from == "candidate" && (to == "active" || to == "retired") || from == "active" && to == "retired"
}

var ontologySlug = regexp.MustCompile(`^[a-z0-9]+([-_][a-z0-9]+)*$`)

func ontologyText(v string, n int) bool {
	return !strings.Contains(strings.ToLower(v), "owner_private:") && strings.TrimSpace(v) != "" && checkThreeCastText("ontology", v, n) == nil
}

func validThreshold(p float64) bool { return p > 0 && p <= 1 }

func ValidateOntologyConcept(c OntologyConcept) error {
	if c.SchemaVersion != OntologyConceptSchemaV1 ||
		!ontologyText(c.ConceptID, 256) ||
		!ontologyText(c.ProposedByDesk, 256) ||
		!ontologyText(c.Label, 256) ||
		c.SupersedesConceptID == c.ConceptID ||
		c.SupersedesConceptID != "" && !ontologyText(c.SupersedesConceptID, 256) {
		return errors.New("invalid ontology identity or proposer")
	}
	switch c.Kind {
	case "entity_type", "relation_type", "subbeat", "event_frame":
	default:
		return errors.New("invalid ontology kind")
	}
	switch c.State {
	case "candidate", "active", "retired":
	default:
		return errors.New("invalid ontology state")
	}
	if !ontologySlug.MatchString(c.Slug) ||
		len(c.Slug) > 128 ||
		c.ParentSlug == c.Slug ||
		c.ParentSlug != "" && (!ontologySlug.MatchString(c.ParentSlug) ||
			len(c.ParentSlug) > 128) {
		return errors.New("invalid ontology slug or parent")
	}
	if !ontologyText(c.Definition.Description, 1024) || !ontologyText(c.Definition.Question, 1024) || !validThreshold(c.Definition.Threshold) {
		return errors.New("invalid ontology definition")
	}
	if len(c.EvidenceRefs) > MaxOntologyEvidenceRefs {
		return errors.New("too many ontology evidence references")
	}
	if c.CreatedAt.IsZero() || c.UpdatedAt.Before(c.CreatedAt) || len(c.EvidenceRefs) == 0 {
		return errors.New("missing ontology evidence or invalid dates")
	}
	for _, ref := range c.EvidenceRefs {
		if !ontologyText(ref, 512) {
			return errors.New("invalid ontology evidence reference")
		}
	}
	if s := c.ShadowStats; s != nil && (s.ShadowSamples <= 0 ||
		!(math.Abs(s.BrierDelta) <= 1) ||
		math.IsInf(s.CompressionGainBits, 0) ||
		math.IsNaN(s.CompressionGainBits) ||
		s.LastEvaluatedAt.Before(c.CreatedAt) ||
		s.LastEvaluatedAt.After(c.UpdatedAt)) {
		return errors.New("invalid ontology shadow statistics")
	}
	return nil
}

// CaptureLearningUpdate carries forecasts in ThreeCast.Forecast. Prompt changes
// point to revisions so no capture or prompt body is needed at this boundary.
type CaptureLearningUpdate struct {
	SchemaVersion   string                  `json:"schema_version"`
	ThreeCast       ThreeCast               `json:"three_cast"`
	Metrics         CaptureOutcomeMetrics   `json:"metrics"`
	ThresholdDeltas []CaptureThresholdDelta `json:"threshold_deltas,omitempty"`
	PromptDeltas    []CapturePromptDelta    `json:"prompt_deltas,omitempty"`
	ConceptDeltas   []OntologyConcept       `json:"concept_deltas,omitempty"`
}

type CaptureOutcomeMetrics struct {
	Samples           int     `json:"samples"`
	FalseSplits       int     `json:"false_splits"`
	FalseMerges       int     `json:"false_merges"`
	QuietAttachMisses int     `json:"quiet_attach_misses"`
	SubbeatMisroutes  int     `json:"subbeat_misroutes"`
	JevBrier          float64 `json:"jev_brier"`
}

type CaptureThresholdDelta struct {
	Target    string  `json:"target"`
	Threshold float64 `json:"threshold"`
}

type CapturePromptDelta struct {
	Target      string `json:"target"`
	RevisionRef string `json:"revision_ref"`
}

func (d *CaptureLearningUpdate) UnmarshalJSON(data []byte) error {
	type wire CaptureLearningUpdate
	var w wire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return err
	}
	if err := ValidateCaptureLearningUpdate(CaptureLearningUpdate(w)); err != nil {
		return err
	}
	*d = CaptureLearningUpdate(w)
	return nil
}

func NormalizeCaptureLearningUpdate(d CaptureLearningUpdate) CaptureLearningUpdate {
	d.SchemaVersion = strings.TrimSpace(d.SchemaVersion)
	if d.SchemaVersion == "" {
		d.SchemaVersion = CaptureLearningUpdateSchemaV1
	}
	if c := NormalizeThreeCast(&d.ThreeCast); c != nil && len(c.Forecast) == len(d.ThreeCast.Forecast) {
		d.ThreeCast = *c
	}
	d.ThresholdDeltas = slices.Clone(d.ThresholdDeltas)
	for i, v := range d.ThresholdDeltas {
		d.ThresholdDeltas[i].Target = strings.TrimSpace(v.Target)
	}
	d.PromptDeltas = slices.Clone(d.PromptDeltas)
	for i, v := range d.PromptDeltas {
		d.PromptDeltas[i] = CapturePromptDelta{strings.TrimSpace(v.Target), strings.TrimSpace(v.RevisionRef)}
	}
	d.ConceptDeltas = slices.Clone(d.ConceptDeltas)
	for i, c := range d.ConceptDeltas {
		d.ConceptDeltas[i] = NormalizeOntologyConcept(c)
	}
	return d
}

func ValidateCaptureLearningUpdate(d CaptureLearningUpdate) error {
	c := d.ThreeCast
	if d.SchemaVersion != CaptureLearningUpdateSchemaV1 ||
		c.Scale != ThreeCastScaleCapture ||
		strings.TrimSpace(c.DeskID) == "" ||
		strings.TrimSpace(c.RevisionRef) == "" ||
		c.CutoffAt == "" {
		return errors.New("expected revision-pinned capture cast")
	}
	if err := validateNewsCast(c); err != nil {
		return err
	}
	if err := ValidateCaptureOutcomeMetrics(d.Metrics); err != nil {
		return err
	}
	if len(d.ThresholdDeltas) > MaxCaptureThresholdDeltas || len(d.PromptDeltas) > MaxCapturePromptDeltas || len(d.ConceptDeltas) > MaxCaptureConceptDeltas {
		return errors.New("too many capture learning deltas")
	}
	if len(d.ThresholdDeltas)+len(d.PromptDeltas)+len(d.ConceptDeltas) == 0 {
		return errors.New("missing capture proposal")
	}
	for _, v := range d.ThresholdDeltas {
		if !ontologyText(v.Target, 256) || !validThreshold(v.Threshold) {
			return errors.New("invalid capture threshold")
		}
	}
	for _, v := range d.PromptDeltas {
		if !ontologyText(v.Target, 256) || !ontologyText(v.RevisionRef, 256) {
			return errors.New("invalid prompt revision")
		}
	}
	for _, v := range d.ConceptDeltas {
		if err := ValidateOntologyConcept(v); err != nil {
			return err
		}
	}
	return nil
}

func ValidateCaptureOutcomeMetrics(m CaptureOutcomeMetrics) error {
	if m.Samples <= 0 || !(m.JevBrier >= 0 && m.JevBrier <= 1) {
		return errors.New("invalid capture sample count or Brier score")
	}
	for _, n := range []int{m.FalseSplits, m.FalseMerges, m.QuietAttachMisses, m.SubbeatMisroutes} {
		if n < 0 || n > m.Samples {
			return errors.New("capture outcome count outside sample")
		}
	}
	return nil
}
