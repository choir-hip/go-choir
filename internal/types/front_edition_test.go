package types

import (
	"math"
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
