package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// P6a review P2: the channel window's tie order and snapshot coherence. Ways
// the index can fail, written before the code:
//
//	P1 an initial load reads objects/bodies and row ids from different
//	   snapshots, so a concurrent write can leave a missing row id (silently
//	   zero), a mixed window, or a row attached to another row's id;
//	P2 a refresh reads a row's header (channel, obj_id) and its body from
//	   different snapshots, so a move or replacement between them mixes them;
//	P3 equal updated_at rows beyond the window have no explicit tie order;
//	   the chosen rows must match recency semantics (updated_at DESC, obj_id
//	   DESC), including on a reload and a backfill after a deletion;
//	P4 a row on an unloaded channel or a deleted row is not removed from a
//	   loaded channel; a loaded row is not updated.

func channelEventIDs(events []types.EventRecord) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.EventID
	}
	return out
}

func TestEventChannelIndexSameTimestampBeyondWindow(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	s.eventChannels.window = 5
	owners, channels := []string{"owner-a"}, []string{"system1:c1"}
	var objs []objectgraph.Object
	for i := 0; i < 9; i++ {
		objs = append(objs, channelEventObject(t, "", channelEventSpec{
			owner: "owner-a", channel: "system1:c1", at: channelTestBase, updated: channelTestBase,
			stream: int64(i), note: fmt.Sprintf("tie%d", i),
		}))
	}
	putChannelEvents(t, s, objs...)
	// All nine rows share updated_at. The window keeps the five highest
	// obj_ids (tie4..tie8), which read in StreamSeq order.
	want := []string{"ev-tie4", "ev-tie5", "ev-tie6", "ev-tie7", "ev-tie8"}
	got := checkChannelMatchesScan(t, s, owners, channels)
	if ids := channelEventIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("window = %v, want %v", ids, want)
	}
	// No row id was a missing-map zero.
	w := s.eventChannels.channels["system1:c1"]
	if w == nil || len(w.byID) != 5 {
		t.Fatalf("channel window = %+v", w)
	}
	for id, e := range w.byID {
		if e.objID <= 0 {
			t.Fatalf("%s: objID = %d", id, e.objID)
		}
	}
	// A reload from the database picks the same rows in the same order.
	s.eventChannels.reset()
	got = checkChannelMatchesScan(t, s, owners, channels)
	if ids := channelEventIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("reloaded window = %v, want %v", ids, want)
	}
	// A same-timestamp write with the next row id enters the full window and
	// evicts the lowest row id (tie4), not an arbitrary row.
	putChannelEvents(t, s, channelEventObject(t, "", channelEventSpec{
		owner: "owner-a", channel: "system1:c1", at: channelTestBase, updated: channelTestBase, stream: 9, note: "tie9",
	}))
	want = []string{"ev-tie5", "ev-tie6", "ev-tie7", "ev-tie8", "ev-tie9"}
	got = checkChannelMatchesScan(t, s, owners, channels)
	if ids := channelEventIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("after same-timestamp write = %v, want %v", ids, want)
	}
	// Deleting inside the full window backfills the next row by the same tie
	// order: tie4, the highest row id outside the window.
	if err := s.ogStore.DeleteObject(ctx, objs[7].CanonicalID); err != nil { // ev-tie7
		t.Fatal(err)
	}
	want = []string{"ev-tie4", "ev-tie5", "ev-tie6", "ev-tie8", "ev-tie9"}
	got = checkChannelMatchesScan(t, s, owners, channels)
	if ids := channelEventIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("after deletion in a tied full window = %v, want %v", ids, want)
	}
}
