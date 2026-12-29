package newsroom

import (
	"encoding/json"
	"fmt"
	"maps"
	"testing"
)

// Failures: full incident copies on append, historical edits ignored,
// missing map deletions and mismatched replay through the wire.
func TestIncidentDeltaGrowth(t *testing.T) {
	var prev, replay durableDeskSnapshot
	inc := durableIncidentSnapshot{ID: "i", CaptureSet: map[string]bool{}}
	total, half := 0, 0
	for i := 1; i <= 65; i++ {
		id := fmt.Sprintf("c-%04d", i)
		inc.CaptureSet = maps.Clone(inc.CaptureSet)
		inc.CaptureSet[id] = true
		inc.Captures = append(inc.Captures, id)
		inc.Decisions = append(inc.Decisions, DecisionRecord{IncidentID: inc.ID, DeskID: "d"})
		inc.RevisionIDs = append(inc.RevisionIDs, "rev-"+id)
		inc.RevisionSeq = i
		inc.LastCaptureID = id
		if i == 65 {
			inc.Captures = append([]string(nil), inc.Captures[1:]...)
			delete(inc.CaptureSet, "c-0001")
			inc.Decisions = nil
		}
		cur := durableDeskSnapshot{ID: "d", IncidentOrder: []string{"i"}, Incidents: []durableIncidentSnapshot{inc}}
		b, err := json.Marshal(diffDeskSnapshot(&prev, &cur))
		if err != nil {
			t.Fatal(err)
		}
		var wire durableDeskDelta
		if err = json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		applyDeskDelta(&replay, &wire)
		if !jsonBytesEqual(replay.Incidents, cur.Incidents) {
			t.Fatalf("wrong incident at %d", i)
		}
		prev = cur
		if i <= 64 {
			total += len(b)
		}
		if i == 32 {
			half = total
		}
	}
	t.Logf("bytes32=%d bytes64=%d ratio=%.3f", half, total, float64(total)/float64(half))
	if total > half*5/2 {
		t.Fatal("incident history recopied")
	}
}

func TestIncidentPatchGuards(t *testing.T) {
	prev := durableDeskSnapshot{ID: "desk", Incidents: []durableIncidentSnapshot{{ID: "i", Captures: []string{"first"}}}}
	next := durableDeskSnapshot{ID: "desk", Incidents: []durableIncidentSnapshot{{ID: "i", Captures: []string{"first", "second"}}}}
	delta := diffDeskSnapshot(&prev, &next)
	prev.Incidents[0].Captures[0] = "wrong"
	before := string(mustJSON(prev))
	if applyDeskDelta(&prev, delta) == nil || string(mustJSON(prev)) != before {
		t.Fatal("wrong base accepted or modified")
	}
	delta.Schema = "choir.newsroom-durable-desk-delta.v1"
	if applyDeskDelta(&prev, delta) == nil {
		t.Fatal("v1 accepted patch")
	}
	legacy := &durableDeskDelta{Schema: delta.Schema, ID: "desk", IncidentsUpsert: next.Incidents}
	if err := applyDeskDelta(&prev, legacy); err != nil || !jsonBytesEqual(prev.Incidents, next.Incidents) {
		t.Fatalf("legacy: %v", err)
	}
}
