package types

import (
	"fmt"
	"testing"
)

// The document's six-transclusion budget must neither reject a full edition
// nor allow an unbounded decision to hit publication reads.
func TestNewsroomEditorialBound(t *testing.T) {
	predictions := []ThreeCastForecastClaim{{Claim: "Port opens", HorizonHours: 24, Probability: .6, SettlementRule: "Port register", Falsifier: "Still closed"}}
	cast := ThreeCast{SchemaVersion: ThreeCastSchemaV1, Pastcast: &CastFactor{Summary: "Closed"}, Nowcast: &CastFactor{Summary: "Opening"}, Forecast: predictions}
	beat := BeatDecision{SchemaVersion: BeatDecisionSchemaV1, BeatSlug: "world", ThreeCast: cast}
	front := FrontDecision{SchemaVersion: FrontDecisionSchemaV1, EditionID: "edition", ThreeCast: cast, Forecasts: predictions, NominationRefs: []string{"nomination"}}
	for n := 1; n <= 31; n++ {
		beat.OrderedEntries = append(beat.OrderedEntries, NewsroomEntry{Rank: n, PublicationID: fmt.Sprint(n), RevisionID: "revision", VersionNumber: 1, BeatSlug: "world"})
		front.Entries = beat.OrderedEntries
		for _, err := range []error{ValidateBeatDecision(beat), ValidateFrontDecision(front)} {
			if (err == nil) != (n <= 30) {
				t.Fatalf("%d entries: %v", n, err)
			}
		}
	}
}
