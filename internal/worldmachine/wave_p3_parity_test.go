package worldmachine

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (written before the Wave P3 change):
//  1. Interned outlet bitsets merge two different sets (hash collision or a
//     set id reused), changing counts or the outlet list of a proposal.
//  2. Outlet bitsets built before and after the name table grows past 64
//     entries compare or union wrongly.
//  3. Lazy or skipped index parts change which desk a surprise is routed to,
//     its lessons, its lesson checks, or the order of decisions.
//  4. Scoped routing (OnlySourceIDs, with blanks, duplicates, unknown ids)
//     finds a different set of sources than the full scan did.
//  5. The geometry fast path returns unsorted or duplicated entities, loses an
//     empty-string entity, changes a span or vector, or lets a caller's append
//     write into a stored event.
//  6. A full-scan neighbourhood without a per-event cache returns different
//     neighbours or checks than the cached postings path.
//  7. A writer staging over a shared snapshot changes what another reader
//     holds, or commits different objects than it did over a clone.

func TestWaveP3OutletBitsetParityOnWideAndRandomSets(t *testing.T) {
	t.Parallel()
	check := func(name string, snap *Snapshot) {
		t.Helper()
		idx := buildEmergentBeatsIndex(snap)
		for _, c := range [][2]int{{3, 2}, {3, 5}, {4, 3}} {
			want := detectEmergentBeatsIndexedReference(idx, c[0], c[1])
			got := detectEmergentBeatsIndexed(idx, c[0], c[1])
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s min=%v: got %d proposals %#v\nwant %d %#v", name, c, len(got), got, len(want), want)
			}
		}
	}
	check("wide", waveP3WideOutletSnapshot(5, 90, 600))
	for seed := int64(0); seed < 6; seed++ {
		rng := rand.New(rand.NewSource(seed))
		snap := waveP3WideOutletSnapshot(3, 1, 0)
		publishers := 70 + rng.Intn(80)
		for i := 0; i < 500; i++ {
			sid := fmt.Sprintf("src:r%04d", i)
			topic := fmt.Sprintf("entity:r%02d", rng.Intn(25))
			snap.Sources[sid] = Source{ID: sid, BodyRef: sid, ArrivedAt: waveP3Base,
				OriginPublisher: fmt.Sprintf("p%03d.com", rng.Intn(publishers)), Mentions: []string{topic}}
			eid := fmt.Sprintf("ev:r%04d", i)
			snap.Events[eid] = Event{Envelope: EventEnvelope{ID: eid, AuthorEntityID: CaptureDeskEntityID,
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources, CreatedAt: waveP3Base,
				JoinedEntities: []string{topic}}}
			snap.Backings[sid] = Backing{SourceID: sid, EventID: eid}
			// Cite earlier events so outlet lists grow transitively.
			for c := 0; c < rng.Intn(4) && i > 0; c++ {
				to := fmt.Sprintf("ev:r%04d", rng.Intn(i))
				snap.Citations[citationKey(eid, to)] = Citation{FromEventID: eid, ToEventID: to, Kind: CiteSupports,
					AuthorEntityID: CaptureDeskEntityID, CreatedAt: waveP3Base}
			}
		}
		check(fmt.Sprintf("random-%d", seed), snap)
	}
}

func TestWaveP3SurpriseRoutingMatchesReference(t *testing.T) {
	t.Parallel()
	snap := waveP3RoutingSnapshot(3000)
	ids := []string{CaptureSourceID("c000151"), CaptureSourceID("c000191"), CaptureSourceID("c000301"),
		CaptureSourceID("c000001"), CaptureSourceID("c000660")}
	cases := []SurpriseCastOptions{
		{},
		{IncludeAlreadyCast: true},
		{OnlySourceIDs: ids},
		{OnlySourceIDs: []string{ids[0], " " + ids[0] + " ", "", "capture:missing"}},
		{OnlySourceIDs: []string{"  "}},
		{OnlySourceIDs: ids, Threshold: 0.0001},
		{OnlySourceIDs: ids, Threshold: 0.99},
	}
	nonEmpty := 0
	for i, opts := range cases {
		want := evaluateSurpriseRoutingReference(buildNewsroomIndex(snap), opts)
		got := EvaluateSurpriseRouting(snap, opts)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d %+v:\n got %#v\nwant %#v", i, opts, got, want)
		}
		if len(want) > 0 {
			nonEmpty++
		}
	}
	if nonEmpty < 3 {
		t.Fatalf("fixture routes too little: %d non-empty cases", nonEmpty)
	}
}

func TestWaveP3GeometryMatchesReference(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(3))
	snap := emptyWaveP3Snapshot()
	names := []string{"", "a", "b", "c", "d", "e"}
	pick := func() []string {
		n := rng.Intn(5)
		if n == 0 {
			return nil
		}
		out := make([]string, n)
		for i := range out {
			out[i] = names[rng.Intn(len(names))]
		}
		return out
	}
	for i := 0; i < 1500; i++ {
		id := fmt.Sprintf("ev%04d", i)
		kind := BackingClaim
		if i%2 == 0 {
			kind = BackingSources
		}
		env := EventEnvelope{ID: id, BackingKind: kind, CreatedAt: waveP3Base, JoinedEntities: pick()}
		if i%3 == 0 {
			env.Vector = []float64{0.25, -1}
		}
		if i%7 == 0 {
			env.Span = TimeSpan{Start: waveP3Base.Add(-time.Hour)}
		}
		if i%5 == 0 {
			env.Horizon = waveP3Base.Add(time.Hour)
		}
		snap.Events[id] = Event{Envelope: env}
		for s := 0; s < rng.Intn(4); s++ {
			sid := fmt.Sprintf("s%04d-%d", i, s)
			src := Source{ID: sid, Mentions: pick()}
			if rng.Intn(5) > 0 {
				src.ArrivedAt = waveP3Base.Add(time.Duration(rng.Intn(100)-50) * time.Minute).In(time.FixedZone("x", 3600))
			}
			if rng.Intn(3) > 0 {
				src.Vector = []float64{rng.Float64(), rng.Float64(), rng.Float64()}[:2+rng.Intn(2)]
			}
			if rng.Intn(10) > 0 {
				snap.Sources[sid] = src
			}
			snap.Backings[sid] = Backing{SourceID: sid, EventID: id}
		}
	}
	byEvent := buildBackingsByEvent(snap)
	for id, ev := range snap.Events {
		for _, idx := range []map[string][]string{byEvent, nil} {
			stored := append([]string(nil), ev.Envelope.JoinedEntities...)
			we, ws, wv := effectiveEventGeometryReference(snap, ev, idx)
			ge, gs, gv := effectiveEventGeometryIndexed(snap, ev, idx)
			if !reflect.DeepEqual(ge, we) || ws != gs || !reflect.DeepEqual(gv, wv) {
				t.Fatalf("%s: got (%q %v %v) want (%q %v %v)", id, ge, gs, gv, we, ws, wv)
			}
			_ = append(ge, "zz")
			if !reflect.DeepEqual(stored, append([]string(nil), ev.Envelope.JoinedEntities...)) {
				t.Fatalf("%s: geometry wrote into the stored event", id)
			}
		}
	}
}

func TestWaveP3FullScanRegionMatchesPostingsRegion(t *testing.T) {
	t.Parallel()
	snap := waveP3RoutingSnapshot(800)
	queries := []NeighborhoodQuery{
		{Entities: []string{"entity:e001"}},
		{Entities: []string{"entity:e001", "entity:e040"}, TopicTags: []string{NewsroomGroundTag}, Limit: 40},
		{TopicTags: []string{"nope"}},
		{},
	}
	for i, q := range queries {
		full := LoadCaptureLocalRegion(snap, q, false)
		posted := newRegionIndex(snap, nil).localRegion(q, false)
		if !reflect.DeepEqual(full, posted) {
			t.Fatalf("query %d: full scan %#v\npostings %#v", i, full, posted)
		}
	}
}

// A batch ingest over a cached scope must commit what an ingest over an
// uncached store commits, and leave the cached snapshot equal to a fresh load.
func TestWaveP3BatchIngestAndScoresMatchUncachedStore(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p3", ComputerID: "comp-p3"}
	run := func(cached bool) ([]CaptureIngestResult, []Event, string) {
		og := objectgraph.NewMemoryStore()
		var cache *SnapshotCache
		if cached {
			cache = NewSnapshotCache()
		}
		wm := NewStoreReadWrite(og, og, scope, cache)
		var all []CaptureIngestResult
		for round := 0; round < 3; round++ {
			ins := waveP3Inputs(5, round*4) // overlaps one capture: replay path
			res, err := IngestCapturesBatch(ctx, wm, ins)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, res...)
			one, err := IngestCapture(ctx, wm, waveP3Inputs(1, 100+round)[0])
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, one)
		}
		score := 0.75
		inputs := []TextureCaptureScoreInput{
			{ScorerDeskID: "desk:texture:a", CaptureID: "new00000001", RawVerified: true, Score: &score, ScoredAt: waveP3Base},
			{ScorerDeskID: "desk:texture:a", CaptureID: "new00000002", RawText: "something happened", ScoredAt: waveP3Base},
			{ScorerDeskID: "desk:texture:a", CaptureID: "new00000001", RawVerified: true, Score: &score, ScoredAt: waveP3Base},
		}
		events, err := RecordTextureCaptureScoresBatch(ctx, wm, inputs)
		if err != nil {
			t.Fatal(err)
		}
		single, err := RecordTextureCaptureScore(ctx, wm, TextureCaptureScoreInput{ScorerDeskID: "desk:texture:b",
			CaptureID: "new00000003", RawVerified: true, Score: &score, ScoredAt: waveP3Base})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, single)
		now, err := wm.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := NewStore(og, scope).Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := snapshotFingerprint(t, now), snapshotFingerprint(t, fresh); got != want {
			t.Fatal("cached snapshot differs from a fresh load")
		}
		return all, events, snapshotFingerprint(t, fresh)
	}
	wantRes, wantEv, wantFP := run(false)
	gotRes, gotEv, gotFP := run(true)
	if !reflect.DeepEqual(gotRes, wantRes) || !reflect.DeepEqual(gotEv, wantEv) {
		t.Fatalf("cached results differ:\n got %#v\nwant %#v", gotRes, wantRes)
	}
	if gotFP != wantFP {
		t.Fatal("cached store committed different objects")
	}
}
