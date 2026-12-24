package store

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written first. On the Paper every scanned revision was spared
// because its rows carry the caller's time and its revision the store's.
//
//	T1 a revision whose rows are earlier than it (by 40 ms, by 3 minutes, the
//	   entity by a day) is never retired, or reads differently afterwards in
//	   anything but created_at, or replays to another state
//	T2 a row later than its revision, or without a time, is excused
//	T3 a row with an earlier time and another difference is excused
//	T4 an op recorded without the flag retires what it spared when it was made,
//	   live or on replay
//	T5 a store rebuilt from its tape scans every source_ref row for each op

// seedRowTimes writes one revision whose rows were stamped refOff and entityOff
// from it.
func seedRowTimes(t *testing.T, id string, refOff, entityOff time.Duration, also func(*TextureSourceGraphWriteSet)) (*webCaptureReplayHarness, types.StartLifecycleRequest, types.RunRecord, types.Revision) {
	t.Helper()
	h, start, caller := newTextureRetireHarness(t)
	rev, _ := textureRetireSeedRevision(t, h.live, start, caller, id, "Row times.",
		[]texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")},
		[]string{"src-b", "src-a", "src-b"}, caller.RunID, func(rev types.Revision, g *TextureSourceGraphWriteSet) error {
			for i := range g.SourceRefs {
				g.SourceRefs[i].CreatedAt = rev.CreatedAt.Add(refOff)
			}
			for i := range g.SourceEntities {
				g.SourceEntities[i].CreatedAt = rev.CreatedAt.Add(entityOff)
			}
			if also != nil {
				also(g)
			}
			return nil
		})
	validateTextureRetireDerivedKeys(t, h.live)
	return h, start, caller, rev
}

func atRevisionTime(a textureRetireReaders, at time.Time) textureRetireReaders {
	refs := func(in []TextureSourceRefGraphRecord) []TextureSourceRefGraphRecord {
		out := append([]TextureSourceRefGraphRecord(nil), in...)
		for i := range out {
			out[i].CreatedAt = at
		}
		return out
	}
	entities := func(in []TextureSourceEntityGraphRecord) []TextureSourceEntityGraphRecord {
		out := append([]TextureSourceEntityGraphRecord(nil), in...)
		for i := range out {
			out[i].CreatedAt = at
		}
		return out
	}
	return textureRetireReaders{Refs: refs(a.Refs), Pinned: entities(a.Pinned),
		Batch: TextureSourceGraphWriteSet{SourceRefs: refs(a.Batch.SourceRefs), SourceEntities: entities(a.Batch.SourceEntities)}}
}

func TestTextureSourceSetRetireAcceptsRowsStampedBeforeTheirRevision(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	for name, off := range map[string][2]time.Duration{
		"subsecond":     {-40 * time.Millisecond, -40 * time.Millisecond},
		"three minutes": {-3 * time.Minute, -3 * time.Minute},
		"older entity":  {-time.Second, -24 * time.Hour},
		"refs only":     {-time.Second, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h, start, _, rev := seedRowTimes(t, "rev-earlier", off[0], off[1], nil)
			before := textureRetireReaderAnswers(t, h.live, start, rev.RevisionID, nil)
			if len(before.Refs) != 3 || !before.Refs[0].CreatedAt.Equal(rev.CreatedAt.Add(off[0])) {
				t.Fatalf("setup: %d refs, first at %v", len(before.Refs), before.Refs[0].CreatedAt)
			}
			if ops, err := h.live.RetireTextureSourceSets(ctx, time.Now().UTC()); err != nil || ops != 1 {
				t.Fatalf("ops = %d, err = %v, want 1 op", ops, err)
			}
			if refs, entities := sourceRowCount(t, h.live, start.OwnerID, start.ComputerID); refs != 0 || entities != 2 {
				t.Fatalf("rows left: refs=%d entities=%d, want 0 and 2", refs, entities)
			}
			want := atRevisionTime(before, rev.CreatedAt)
			requireSameJSON(t, "readers", textureRetireReaderAnswers(t, h.live, start, rev.RevisionID, before.Refs), want)

			replay := openProjectStore(t)
			if err := h.appender.ReconstructInto(ctx, replay); err != nil {
				t.Fatalf("replay: %v", err)
			}
			if l, r := textureReplayWitness(t, h.live), textureReplayWitness(t, replay); l.ContentRoot != r.ContentRoot || !reflect.DeepEqual(l.Tables, r.Tables) {
				t.Fatalf("replay reached another state: %s, live %s", r.ContentRoot, l.ContentRoot)
			}
		})
	}
}

func TestTextureSourceSetRetireStillSparesOtherRowTimes(t *testing.T) {
	withRetireKnobs(t)
	other := func(g *TextureSourceGraphWriteSet) {
		g.SourceRefs[0].DisplayMode, g.SourceRefs[0].VersionID, g.SourceRefs[0].ContentHash = "expanded_ref", "", ""
	}
	for name, tc := range map[string]struct {
		ref, entity time.Duration
		also        func(*TextureSourceGraphWriteSet)
	}{
		"later refs":                      {ref: time.Millisecond},
		"later entities":                  {ref: -time.Second, entity: time.Millisecond},
		"earlier with another difference": {ref: -time.Second, entity: -time.Second, also: other},
	} {
		t.Run(name, func(t *testing.T) {
			h, start, caller, rev := seedRowTimes(t, "rev-other", tc.ref, tc.entity, tc.also)
			if ops, err := h.live.RetireTextureSourceSets(context.Background(), time.Now().UTC()); err != nil || ops != 0 {
				t.Fatalf("ops = %d, err = %v, want none", ops, err)
			}
			if refs, _ := sourceRowCount(t, h.live, start.OwnerID, start.ComputerID); refs != 3 {
				t.Fatalf("refs = %d, want all 3 kept", refs)
			}
			// Apply refuses it too when a flagged op names it.
			appendRowTimesOp(t, h.live, start, caller, rev, true)
			if refs, _ := sourceRowCount(t, h.live, start.OwnerID, start.ComputerID); refs != 3 {
				t.Fatalf("refs = %d after a flagged op, want all 3 kept", refs)
			}
		})
	}
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if got := textureRetireWantTime(at, time.Time{}, true); !got.Equal(at) {
		t.Fatalf("a row without a time was excused: %v", got)
	}
}

// The stored entity row is changed in place, so its object id still answers the
// projection and only the field comparison can refuse it.
func TestTextureSourceSetRetireSparesAnEarlierEntityThatDiffers(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller, rev := seedRowTimes(t, "rev-entity", -time.Second, -time.Second, nil)
	res, err := h.live.db.ExecContext(ctx, `UPDATE og_bodies SET body = json_set(CAST(body AS TEXT), '$.legacy_source_entity_id', 'src-other')
		WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE object_kind = ? ORDER BY canonical_id LIMIT 1)`, string(TextureSourceEntityObjectKind))
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("setup changed %d entity rows, want 1", n)
	}
	pass, err := h.live.retireTextureSourceSetsPass(ctx)
	if err != nil || pass.ops != 0 || pass.spared["entity_field_entity"] != 1 {
		t.Fatalf("pass = %+v, %v, want the revision spared as entity_field_entity", pass, err)
	}
	appendRowTimesOp(t, h.live, start, caller, rev, true)
	if refs, _ := sourceRowCount(t, h.live, start.OwnerID, start.ComputerID); refs != 3 {
		t.Fatalf("refs = %d after a flagged op, want all 3 kept", refs)
	}
}

func appendRowTimesOp(t *testing.T, s *Store, start types.StartLifecycleRequest, caller types.RunRecord, rev types.Revision, earlier bool) {
	t.Helper()
	canonicalID, err := lifecycleCanonicalID(ogKindTexRev, start.OwnerID, start.ComputerID, rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions:             []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: canonicalID, RunID: caller.RunID}},
		AcceptEarlierRowTimes: earlier,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(context.Background(), []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: body}}); err != nil {
		t.Fatal(err)
	}
}

func TestTextureSourceSetRetireOpWithoutTheFlagKeepsItsMeaning(t *testing.T) {
	withRetireKnobs(t)
	h, start, caller, rev := seedRowTimes(t, "rev-old-op", -time.Second, -time.Second, nil)
	for _, tc := range []struct {
		earlier bool
		refs    int
	}{{false, 3}, {true, 0}} {
		appendRowTimesOp(t, h.live, start, caller, rev, tc.earlier)
		replay := openProjectStore(t)
		if err := h.appender.ReconstructInto(context.Background(), replay); err != nil {
			t.Fatal(err)
		}
		for name, s := range map[string]*Store{"live": h.live, "replay": replay} {
			if refs, _ := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != tc.refs {
				t.Fatalf("%s: op with earlier=%v left %d refs, want %d", name, tc.earlier, refs, tc.refs)
			}
		}
	}
}

func TestReplayValidatesSourceRefKeysOnceBeforeItsFirstRetireOp(t *testing.T) {
	withRetireKnobs(t)
	h, start, caller, rev := seedRowTimes(t, "rev-replay-keys", -time.Second, -time.Second, nil)
	appendRowTimesOp(t, h.live, start, caller, rev, false)
	appendRowTimesOp(t, h.live, start, caller, rev, true)
	counts := map[string]int{}
	textureRetireScanHook = func(phase string, _ int) { counts[phase]++ }
	t.Cleanup(func() { textureRetireScanHook = nil })
	replay := openProjectStore(t)
	if replay.textureSourceSetRetireDerivedKeysValidated() {
		t.Fatal("setup: a new store is already validated")
	}
	if err := h.appender.ReconstructInto(context.Background(), replay); err != nil {
		t.Fatal(err)
	}
	if counts["refs"] != 2 || counts["refs_legacy"] != 0 || counts["refs_legacy_unindexed"] != 0 {
		t.Fatalf("replay reads = %v, want two indexed reads and no scan", counts)
	}
	if !replay.textureSourceSetRetireDerivedKeysValidated() {
		t.Fatal("the replayed store's keys were not validated")
	}
}
