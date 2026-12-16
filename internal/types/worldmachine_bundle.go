package types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// ReadExpect is an optional four-stroke forecast bundled with an ordinary REPL
// read, retrieval, or search call (world-machine spec section 2, R34/R39-R41).
// The host records the forecast under the run's trusted desk identity, observes
// the mechanical outcome (found/count), and writes a ScoreHostRule score
// without requiring an extra model turn.
//
// Author and scorer identities are NEVER accepted here; the host stamps them.
type ReadExpect struct {
	ExpectFound *bool    `json:"expect_found,omitempty"`
	MinResults  *int     `json:"min_results,omitempty"`
	MaxResults  *int     `json:"max_results,omitempty"`
	Probability *float64 `json:"probability,omitempty"`
	Entities    []string `json:"entities,omitempty"`
	Summary     string   `json:"summary,omitempty"`
}

// WorldModelLesson is an optional world-modeling lesson bundled with a wake-end
// verb (Done or Wait; world-machine spec section 2, R54-R55). Every lesson
// carries its own testable forecast claim (probability in [0,1], horizon, and
// joined entities) so it is kept or retired by its forecast record.
//
// AuthorEntityID and ScopeDeskID are NEVER accepted from the cell; the host
// stamps both from the trusted run record.
type WorldModelLesson struct {
	Text             string   `json:"text"`
	Rule             string   `json:"rule,omitempty"`
	Probability      *float64 `json:"probability"`
	HorizonHours     float64  `json:"horizon_hours,omitempty"`
	Horizon          string   `json:"horizon,omitempty"`
	Entities         []string `json:"entities"`
	CitedEventIDs    []string `json:"cited_event_ids,omitempty"`
	RetractsLessonID string   `json:"retracts_lesson_id,omitempty"`
	Summary          string   `json:"summary,omitempty"`
}

const (
	// EgressCheckEntityPrefix is reserved for host-minted per-call witness
	// entities on mechanical egress read checks (B4: prevents a cell's
	// expect.entities from forging a witness Source for another desk's forecast).
	EgressCheckEntityPrefix = "egress_check:"

	MaxWorldMachineHorizonHours = 87600.0
	MaxWorldMachineEntities     = 64
	MaxWorldMachineIDLen        = 256
	MaxProminenceHorizons       = 16
	MaxTextureCitedRefs         = 64
)

// ProminenceForecastSpec is one horizon entry of a multi-horizon prominence
// commitment bundled with a TextureWrite (K9 Station WM6, R56-R58).
type ProminenceForecastSpec struct {
	HorizonHours int      `json:"horizon_hours"`
	Probability  float64  `json:"probability"`
	RangeMin     *float64 `json:"range_min,omitempty"`
	RangeMax     *float64 `json:"range_max,omitempty"`
	Tense        string   `json:"tense,omitempty"`
	Summary      string   `json:"summary,omitempty"`
}

// ValidateProminenceForecastSpecs checks count, horizon, probability, range,
// tense, and summary bounds on multi-horizon prominence entries.
func ValidateProminenceForecastSpecs(specs []ProminenceForecastSpec) ([]ProminenceForecastSpec, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	if len(specs) > MaxProminenceHorizons {
		return nil, fmt.Errorf("prominence_horizons: at most %d entries allowed", MaxProminenceHorizons)
	}
	out := make([]ProminenceForecastSpec, 0, len(specs))
	for i, s := range specs {
		if s.HorizonHours <= 0 || float64(s.HorizonHours) > MaxWorldMachineHorizonHours {
			return nil, fmt.Errorf("prominence_horizons[%d]: horizon_hours %d must be in [1, %d]", i, s.HorizonHours, int(MaxWorldMachineHorizonHours))
		}
		if math.IsNaN(s.Probability) || math.IsInf(s.Probability, 0) || s.Probability < 0 || s.Probability > 1 {
			return nil, fmt.Errorf("prominence_horizons[%d]: probability %v must be in [0,1]", i, s.Probability)
		}
		if s.RangeMin != nil && (math.IsNaN(*s.RangeMin) || math.IsInf(*s.RangeMin, 0) || *s.RangeMin < 0) {
			return nil, fmt.Errorf("prominence_horizons[%d]: range_min must be finite and non-negative", i)
		}
		if s.RangeMax != nil && (math.IsNaN(*s.RangeMax) || math.IsInf(*s.RangeMax, 0) || *s.RangeMax < 0) {
			return nil, fmt.Errorf("prominence_horizons[%d]: range_max must be finite and non-negative", i)
		}
		if s.RangeMin != nil && s.RangeMax != nil && *s.RangeMax < *s.RangeMin {
			return nil, fmt.Errorf("prominence_horizons[%d]: range_max < range_min", i)
		}
		tense := strings.ToLower(strings.TrimSpace(s.Tense))
		switch tense {
		case "", "past", "nowcast", "forecast":
		default:
			return nil, fmt.Errorf("prominence_horizons[%d]: invalid tense %q", i, s.Tense)
		}
		summary := strings.TrimSpace(s.Summary)
		if len(summary) > 512 {
			return nil, fmt.Errorf("prominence_horizons[%d]: summary exceeds 512 bytes", i)
		}
		cp := ProminenceForecastSpec{
			HorizonHours: s.HorizonHours,
			Probability:  s.Probability,
			Tense:        tense,
			Summary:      summary,
		}
		if s.RangeMin != nil {
			v := *s.RangeMin
			cp.RangeMin = &v
		}
		if s.RangeMax != nil {
			v := *s.RangeMax
			cp.RangeMax = &v
		}
		out = append(out, cp)
	}
	return out, nil
}

// ValidateTextureCitedRefs checks count and length bounds on optional explicit
// cited Choir story / prediction IDs carried on a TextureWrite.
func ValidateTextureCitedRefs(field string, refs []string) ([]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if len(refs) > MaxTextureCitedRefs {
		return nil, fmt.Errorf("%s: at most %d entries allowed", field, MaxTextureCitedRefs)
	}
	clean := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, raw := range refs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, fmt.Errorf("%s: entry must be non-empty", field)
		}
		if len(id) > MaxWorldMachineIDLen {
			return nil, fmt.Errorf("%s: entry exceeds %d bytes", field, MaxWorldMachineIDLen)
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	return clean, nil
}

// ValidateTextureWriteBounds enforces finite horizon bounds (0 <= horizonHours
// <= 87600, matching ValidateWorldModelLesson and preventing time.Duration
// int64 overflow) and entity count/length/prefix bounds on TextureWrite.
func ValidateTextureWriteBounds(horizonHours float64, entities []string) ([]string, error) {
	if math.IsNaN(horizonHours) || math.IsInf(horizonHours, 0) || horizonHours < 0 || horizonHours > MaxWorldMachineHorizonHours {
		return nil, fmt.Errorf("horizon_hours %v must be finite and in [0, %v]", horizonHours, MaxWorldMachineHorizonHours)
	}
	if len(entities) > MaxWorldMachineEntities {
		return nil, fmt.Errorf("at most %d entities allowed", MaxWorldMachineEntities)
	}
	if len(entities) == 0 {
		return nil, nil
	}
	clean := make([]string, 0, len(entities))
	for _, ent := range entities {
		ent = strings.TrimSpace(ent)
		if ent == "" {
			return nil, fmt.Errorf("entity id must be non-empty")
		}
		if len(ent) > MaxWorldMachineIDLen {
			return nil, fmt.Errorf("entity id exceeds %d bytes", MaxWorldMachineIDLen)
		}
		if strings.HasPrefix(strings.ToLower(ent), EgressCheckEntityPrefix) {
			return nil, fmt.Errorf("entity id prefix %q is reserved for host egress checks", EgressCheckEntityPrefix)
		}
		clean = append(clean, ent)
	}
	return clean, nil
}

var cellForbiddenWorldMachineKeys = []string{
	"author", "author_entity_id", "scorer", "scorer_entity_id",
	"subject_entity_id", "scope_desk_id", "desk", "writer", "provenance", "origin",
}

func checkForbiddenWorldMachineKeys(scope string, keys map[string]json.RawMessage) error {
	for k := range keys {
		for _, forbidden := range cellForbiddenWorldMachineKeys {
			if strings.EqualFold(k, forbidden) {
				return fmt.Errorf("%s field %q is stamped by the host, never supplied by a cell", scope, k)
			}
		}
	}
	return nil
}

// ParseReadExpect decodes and validates a cell-supplied read expectation map.
// Short aliases ("found" -> "expect_found", "p" -> "probability") are accepted;
// unknown keys and host-stamped identity keys are refused by name.
func ParseReadExpect(raw string) (*ReadExpect, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, fmt.Errorf("expect must be a JSON object")
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return nil, fmt.Errorf("expect must be a JSON object: %w", err)
	}
	if err := checkForbiddenWorldMachineKeys("expect", keys); err != nil {
		return nil, err
	}
	// Normalize convenience aliases without allowing duplicate conflicting keys.
	if v, ok := keys["found"]; ok {
		if _, dup := keys["expect_found"]; dup {
			return nil, fmt.Errorf("expect cannot specify both found and expect_found")
		}
		keys["expect_found"] = v
		delete(keys, "found")
	}
	if v, ok := keys["p"]; ok {
		if _, dup := keys["probability"]; dup {
			return nil, fmt.Errorf("expect cannot specify both p and probability")
		}
		keys["probability"] = v
		delete(keys, "p")
	}
	normalized, err := json.Marshal(keys)
	if err != nil {
		return nil, fmt.Errorf("expect normalize: %w", err)
	}
	var out ReadExpect
	dec := json.NewDecoder(bytes.NewReader(normalized))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("expect: %w", err)
	}
	if err := ValidateReadExpect(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ValidateReadExpect checks every field bound on e.
func ValidateReadExpect(e *ReadExpect) error {
	if e == nil {
		return nil
	}
	if e.Probability != nil && (math.IsNaN(*e.Probability) || math.IsInf(*e.Probability, 0) || *e.Probability < 0 || *e.Probability > 1) {
		return fmt.Errorf("expect: probability %v must be in [0,1]", *e.Probability)
	}
	if e.MinResults != nil && *e.MinResults < 0 {
		return fmt.Errorf("expect: min_results %d must be non-negative", *e.MinResults)
	}
	if e.MaxResults != nil && *e.MaxResults < 0 {
		return fmt.Errorf("expect: max_results %d must be non-negative", *e.MaxResults)
	}
	if e.MinResults != nil && e.MaxResults != nil && *e.MaxResults < *e.MinResults {
		return fmt.Errorf("expect: max_results (%d) cannot be less than min_results (%d)", *e.MaxResults, *e.MinResults)
	}
	if len(e.Summary) > 1024 {
		return fmt.Errorf("expect: summary exceeds 1024 bytes")
	}
	if len(e.Entities) > MaxWorldMachineEntities {
		return fmt.Errorf("expect: at most %d entities allowed", MaxWorldMachineEntities)
	}
	if len(e.Entities) > 0 {
		clean := make([]string, 0, len(e.Entities))
		for _, ent := range e.Entities {
			ent = strings.TrimSpace(ent)
			if ent == "" {
				return fmt.Errorf("expect: entity id must be non-empty")
			}
			if len(ent) > MaxWorldMachineIDLen {
				return fmt.Errorf("expect: entity id exceeds %d bytes", MaxWorldMachineIDLen)
			}
			if strings.HasPrefix(strings.ToLower(ent), EgressCheckEntityPrefix) {
				return fmt.Errorf("expect: entity id prefix %q is reserved for host egress checks", EgressCheckEntityPrefix)
			}
			clean = append(clean, ent)
		}
		e.Entities = clean
	}
	return nil
}

// ParseWorldModelLesson decodes and validates a cell-supplied world-model
// lesson, enforcing R55 (every lesson carries its own testable forecast claim)
// and refusing host-stamped identity keys.
func ParseWorldModelLesson(raw string) (*WorldModelLesson, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, fmt.Errorf("lesson must be a JSON object")
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return nil, fmt.Errorf("lesson must be a JSON object: %w", err)
	}
	if err := checkForbiddenWorldMachineKeys("lesson", keys); err != nil {
		return nil, err
	}
	if v, ok := keys["p"]; ok {
		if _, dup := keys["probability"]; dup {
			return nil, fmt.Errorf("lesson cannot specify both p and probability")
		}
		keys["probability"] = v
		delete(keys, "p")
	}
	normalized, err := json.Marshal(keys)
	if err != nil {
		return nil, fmt.Errorf("lesson normalize: %w", err)
	}
	var out WorldModelLesson
	dec := json.NewDecoder(bytes.NewReader(normalized))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("lesson: %w", err)
	}
	if err := ValidateWorldModelLesson(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ValidateWorldModelLesson checks R55 requirements on a lesson.
func ValidateWorldModelLesson(l *WorldModelLesson) error {
	if l == nil {
		return nil
	}
	l.Text = strings.TrimSpace(l.Text)
	if l.Text == "" {
		return fmt.Errorf("lesson: text is required")
	}
	if len(l.Text) > 4096 {
		return fmt.Errorf("lesson: text exceeds 4096 bytes")
	}
	if len(l.Rule) > 1024 {
		return fmt.Errorf("lesson: rule exceeds 1024 bytes")
	}
	if len(l.Summary) > 1024 {
		return fmt.Errorf("lesson: summary exceeds 1024 bytes")
	}
	if l.Probability == nil {
		return fmt.Errorf("lesson: probability is required (R55: every lesson carries its own forecast claim)")
	}
	if math.IsNaN(*l.Probability) || math.IsInf(*l.Probability, 0) || *l.Probability < 0 || *l.Probability > 1 {
		return fmt.Errorf("lesson: probability %v must be in [0,1]", *l.Probability)
	}
	hasHorizon := false
	if strings.TrimSpace(l.Horizon) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(l.Horizon)); err != nil {
			return fmt.Errorf("lesson: horizon must be RFC3339: %w", err)
		}
		hasHorizon = true
	}
	if l.HorizonHours != 0 {
		if math.IsNaN(l.HorizonHours) || math.IsInf(l.HorizonHours, 0) || l.HorizonHours <= 0 || l.HorizonHours > 87600 {
			return fmt.Errorf("lesson: horizon_hours %v must be in (0, 87600]", l.HorizonHours)
		}
		hasHorizon = true
	}
	if !hasHorizon {
		return fmt.Errorf("lesson: horizon or horizon_hours is required (R55)")
	}
	if len(l.Entities) > MaxWorldMachineEntities {
		return fmt.Errorf("lesson: at most %d entities allowed", MaxWorldMachineEntities)
	}
	cleanEnts := make([]string, 0, len(l.Entities))
	for _, ent := range l.Entities {
		ent = strings.TrimSpace(ent)
		if ent == "" {
			continue
		}
		if len(ent) > MaxWorldMachineIDLen {
			return fmt.Errorf("lesson: entity id exceeds %d bytes", MaxWorldMachineIDLen)
		}
		if strings.HasPrefix(strings.ToLower(ent), EgressCheckEntityPrefix) {
			return fmt.Errorf("lesson: entity id prefix %q is reserved for host egress checks", EgressCheckEntityPrefix)
		}
		cleanEnts = append(cleanEnts, ent)
	}
	if len(cleanEnts) == 0 {
		return fmt.Errorf("lesson: at least one target entity in entities is required (R55)")
	}
	if len(cleanEnts) > MaxWorldMachineEntities {
		return fmt.Errorf("lesson: at most %d entities allowed", MaxWorldMachineEntities)
	}
	l.Entities = cleanEnts
	l.RetractsLessonID = strings.TrimSpace(l.RetractsLessonID)
	if len(l.RetractsLessonID) > MaxWorldMachineIDLen {
		return fmt.Errorf("lesson: retracts_lesson_id exceeds %d bytes", MaxWorldMachineIDLen)
	}
	if len(l.CitedEventIDs) > MaxWorldMachineEntities {
		return fmt.Errorf("lesson: at most %d cited_event_ids allowed", MaxWorldMachineEntities)
	}
	if len(l.CitedEventIDs) > 0 {
		cleanCited := make([]string, 0, len(l.CitedEventIDs))
		for _, cid := range l.CitedEventIDs {
			cid = strings.TrimSpace(cid)
			if cid == "" {
				return fmt.Errorf("lesson: cited_event_id must be non-empty")
			}
			if len(cid) > MaxWorldMachineIDLen {
				return fmt.Errorf("lesson: cited_event_id exceeds %d bytes", MaxWorldMachineIDLen)
			}
			cleanCited = append(cleanCited, cid)
		}
		l.CitedEventIDs = cleanCited
	}
	return nil
}
