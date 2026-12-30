package types

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// Failures: open enums, resurrection, impossible shadow measurements, unpinned
// casts, unfalsifiable changes, unknown fields hidden inside aggregate data.
func TestOntologyConceptContract(t *testing.T) {
	at := time.Now().UTC()
	c := NormalizeOntologyConcept(OntologyConcept{ConceptID: "c",
		Kind:           "subbeat",
		Slug:           " energy ",
		Label:          "Energy",
		State:          "candidate",
		Definition:     OntologyDefinition{"Energy policy", "Is it about energy policy?", 1},
		ProposedByDesk: "capture",
		EvidenceRefs:   []string{"result:1"},
		CreatedAt:      at,
		UpdatedAt:      at})
	if err := ValidateOntologyConcept(c); err != nil || c.Slug != "energy" {
		t.Fatal(c, err)
	}
	for _, n := range []int{32, 33} {
		x := c
		x.EvidenceRefs = slices.Repeat(c.EvidenceRefs, n)
		if err := ValidateOntologyConcept(x); (err == nil) != (n == 32) {
			t.Fatalf("%d evidence references: %v", n, err)
		}
	}
	for _, from := range []string{"candidate", "active", "retired", "unknown"} {
		for _, to := range []string{"candidate", "active", "retired", "unknown"} {
			want := from == "candidate" && (to == "active" || to == "retired") || from == "active" && to == "retired"
			if ValidOntologyConceptStateTransition(from, to) != want {
				t.Fatal(from, to)
			}
		}
	}
	for _, mutate := range []func(*OntologyConcept){
		func(x *OntologyConcept) { x.EvidenceRefs = []string{"metric:1,owner_private:mail"} },
		func(x *OntologyConcept) { x.Definition.Description = "owner_private:mail" },
		func(x *OntologyConcept) { x.Kind = "other" },
		func(x *OntologyConcept) { x.State = "pending" },
		func(x *OntologyConcept) { x.ParentSlug = x.Slug },
		func(x *OntologyConcept) { x.SupersedesConceptID = x.ConceptID },
		func(x *OntologyConcept) { x.UpdatedAt = at.Add(-time.Second) },
		func(x *OntologyConcept) { x.EvidenceRefs = nil },
		func(x *OntologyConcept) { x.Definition.Question = " " },
		func(x *OntologyConcept) { x.ShadowStats = &OntologyShadowStats{1, 1.1, 0, at} },
		func(x *OntologyConcept) { x.ShadowStats = &OntologyShadowStats{1, 0, math.Inf(1), at} },
	} {
		x := c
		mutate(&x)
		if ValidateOntologyConcept(x) == nil {
			t.Fatalf("accepted %+v", x)
		}
	}
	for _, p := range []float64{0, -1, 1.1, math.NaN(), math.Inf(1)} {
		c.Definition.Threshold = p
		if ValidateOntologyConcept(c) == nil {
			t.Fatal(p)
		}
	}
}

func TestCaptureLearningAggregateOnly(t *testing.T) {
	d := NormalizeCaptureLearningUpdate(CaptureLearningUpdate{ThreeCast: ThreeCast{DeskID: "capture",
		Scale:       ThreeCastScaleCapture,
		CutoffAt:    "2026-12-30T00:00:00Z",
		RevisionRef: "rev:1",
		Pastcast:    &CastFactor{Summary: "Too many splits"},
		Nowcast:     &CastFactor{Summary: "Testing clustering"},
		Forecast: []ThreeCastForecastClaim{{Claim: "Splits fall",
			Probability:    .7,
			HorizonHours:   24,
			SettlementRule: "Compare split rates",
			Falsifier:      "No decrease"}}},
		Metrics: CaptureOutcomeMetrics{Samples: 20,
			FalseSplits: 4,
			JevBrier:    .23},
		ThresholdDeltas: []CaptureThresholdDelta{{"split", .7}}})
	if err := ValidateCaptureLearningUpdate(d); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	concept := NormalizeOntologyConcept(OntologyConcept{ConceptID: "energy", Kind: "subbeat", Slug: "energy", Label: "Energy", State: "candidate", Definition: OntologyDefinition{"Energy policy", "Is it about energy?", 1}, ProposedByDesk: "capture", EvidenceRefs: []string{"result:1"}, CreatedAt: at, UpdatedAt: at})
	for _, extra := range []int{0, 1} {
		for _, field := range []string{"threshold", "prompt", "concept"} {
			x := d
			switch field {
			case "threshold":
				x.ThresholdDeltas = slices.Repeat(d.ThresholdDeltas, 32+extra)
			case "prompt":
				x.PromptDeltas = slices.Repeat([]CapturePromptDelta{{"split", "rev:2"}}, 16+extra)
			case "concept":
				x.ConceptDeltas = slices.Repeat([]OntologyConcept{concept}, 32+extra)
			}
			if err := ValidateCaptureLearningUpdate(x); (err == nil) != (extra == 0) {
				t.Fatalf("%s deltas, extra=%d: %v", field, extra, err)
			}
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var got CaptureLearningUpdate
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "\"metrics\":", "\"pastcast\":", "\"threshold_deltas\":["} {
		raw := strings.Replace(string(b), key+"{", key+"{\"capture_body\":\"raw\",", 1)
		if json.Unmarshal([]byte(raw), &got) == nil {
			t.Fatal(raw)
		}
	}
	for _, mutate := range []func(*CaptureLearningUpdate){
		func(x *CaptureLearningUpdate) { x.Metrics.JevBrier = math.NaN() },
		func(x *CaptureLearningUpdate) { x.Metrics.FalseMerges = 21 },
		func(x *CaptureLearningUpdate) { x.ThreeCast.Scale = ThreeCastScaleStory },
		func(x *CaptureLearningUpdate) { x.ThreeCast.Forecast = nil },
		func(x *CaptureLearningUpdate) { x.ThreeCast.RevisionRef = "" },
		func(x *CaptureLearningUpdate) { x.ThresholdDeltas = nil },
		func(x *CaptureLearningUpdate) { x.ThresholdDeltas = []CaptureThresholdDelta{{"split", math.Inf(1)}} },
	} {
		x := d
		mutate(&x)
		if ValidateCaptureLearningUpdate(x) == nil {
			t.Fatal(x)
		}
	}
}
