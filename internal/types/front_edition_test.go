package types

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// Reject malformed ranks, duplicate publications, unsafe IDs and non-finite scores.
func TestFrontEditionValidation(t *testing.T) {
	row := FrontEditionEntry{PublicationID: "pub-a", RevisionID: "r", RoutePath: "/pub/texture/a", Rank: 1, VersionNumber: 1}
	e := NormalizeFrontEdition(FrontEdition{EditionID: " a ", PublishedAt: time.Now(), DecisionDigest: "d", FrontDocID: "doc", FrontRevisionID: "rev", Entries: []FrontEditionEntry{row}})
	if err := ValidateFrontEdition(e); err != nil || e.EditionID != "a" {
		t.Fatal(err)
	}
	for _, id := range []string{"", "head", "a/b"} {
		bad := e
		bad.EditionID = id
		if ValidateFrontEdition(bad) == nil {
			t.Fatal(id)
		}
	}
	for _, p := range []float64{-1, 1.1, math.NaN()} {
		e.Entries[0].Prominence = p
		if ValidateFrontEdition(e) == nil {
			t.Fatal(p)
		}
	}
	e.Entries[0] = row
	e.Entries[0].Rank = 2
	if ValidateFrontEdition(e) == nil {
		t.Fatal("rank")
	}
	e.Entries[0] = row
	row.Rank = 2
	e.Entries = append(e.Entries, row)
	if ValidateFrontEdition(e) == nil {
		t.Fatal("duplicate")
	}
}

// Failure list: unrooted, ambiguous or over-depth paths become public.
func TestCanonicalBeat(t *testing.T) {
	for _, bad := range []string{"wztv", "world//france", "world/europe/france/paris", "technology/../ai", "world/front", "world/a--b"} {
		if CanonicalBeat(bad) != "" {
			t.Fatal(bad)
		}
	}
	if CanonicalBeat("tech_ai/ai") != "technology/ai" || ParentDesk("technology/ai") != "technology" || ParentDesk("technology") != "front" {
		t.Fatal("hierarchy")
	}
}

func TestFrontProgram(t *testing.T) {
	e := NormalizeFrontEdition(FrontEdition{EditionID: "a", PublishedAt: time.Now(), DecisionDigest: "d", FrontDocID: "doc", FrontRevisionID: "rev", Entries: []FrontEditionEntry{{PublicationID: "pub", RevisionID: "r", RoutePath: "/pub/texture/a", Rank: 1, VersionNumber: 1}}})
	for _, bad := range []FrontProgram{
		{LeadPublicationID: "pub"}, {LeadUntil: 1}, {LeadPublicationID: "pub", LeadUntil: -1}, {LeadPublicationID: "other", LeadUntil: 1},
		{CategoryWeights: map[string]float64{"tech_ai": 1}}, {CategoryWeights: map[string]float64{"world/asia": 1}},
		{CategoryWeights: map[string]float64{"world": -1}}, {CategoryWeights: map[string]float64{"world": math.Inf(1)}}, {CategoryWeights: map[string]float64{"world": math.NaN()}},
	} {
		e.Program = &bad
		if ValidateFrontEdition(e) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	e.Program = &FrontProgram{CategoryWeights: map[string]float64{"world": 0, "technology": 2}, LeadPublicationID: "pub", LeadUntil: 1}
	copy := NormalizeFrontEdition(e)
	if err := ValidateFrontEdition(copy); err != nil {
		t.Fatal(err)
	}
	copy.Program.CategoryWeights["world"] = 9
	copy.Program.LeadUntil = 3
	if e.Program.CategoryWeights["world"] != 0 || e.Program.LeadUntil != 1 {
		t.Fatal("aliased program")
	}
	e.Section = "world"
	if ValidateFrontEdition(e) == nil {
		t.Fatal("Beat changed Front policy")
	}
	for _, p := range []*FrontProgram{nil, {}} {
		raw, err := json.Marshal(FrontDecision{Program: p})
		if err != nil || strings.Contains(string(raw), `"program":{}`) != (p != nil) || p == nil && strings.Contains(string(raw), "program") {
			t.Fatal(string(raw), err)
		}
	}
}
