package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for Wave P5c (written before the code).
//
// Source index kept on the derived cache and extended on writes:
//  S1. After pure additions it holds other items, or another order, than a
//      fresh build (ties are by arrival then source ID).
//  S2. A witness read across layers is later than the single sorted list's, or
//      ignores a span or horizon bound.
//  S3. A source arriving for a committed backing is missed, or a backing and
//      its source written together are counted twice.
//  S4. A reader holding an older snapshot sees later additions.
//  S5. A replaced backing (split, merge) leaves its old items behind.
//  S6. A prominence count over several layers counts twice, or names another
//      witness.
//  S7. Readers and writers race on a layer.
//
// Cached collision postings and per-event comparison values:
//  R1. A cached region differs from the full scan: a new event, a new
//      backing's entities or a tag is not posted.
//  R2. An event's cached geometry, sources, text, tokens or polarity is stale
//      after a backing or source attaches.
//  R3. Values from a batch's staged, uncommitted records reach the shared cache.
//  R4. An owner-private event cached by a private query reaches a public one.
//  R5. An older snapshot is served a newer value.
//  R6. A replaced record does not rebuild the cache.
//  R7. A source staged for a committed backing is missing from forecast checks.
//  R8. A write no other derived view cares about never reaches the postings.
//  R9. Keeping only the best Limit hits changes rank, tie order or the set.
//
// Writers:
//  W1. The beat sweep holds its snapshot across its own writes.
//  W2. An emergent-beat promotion does the same.
//  W3. The capture batch's conflict fallback does the same.
//  W4. The texture score batch's conflict fallback does the same.

func p5cStore(t testing.TB) (*Store, *SnapshotCache) {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	cache := NewSnapshotCache()
	return NewStoreReadWrite(og, og, Scope{OwnerID: "owner-p5c", ComputerID: "comp-p5c"}, cache), cache
}

func p5cQueries(g ingestGen) []NeighborhoodQuery {
	return []NeighborhoodQuery{
		{Entities: g.entities(), Limit: 1 + g.r.Intn(30)},
		{Entities: g.entities(), TopicTags: []string{g.tag()}},
		{TopicTags: []string{g.tag(), g.tag()}, Limit: 40},
		{Entities: g.entities(), Vector: g.vector(), MinSimilarity: 0.3, Limit: 8},
		{Entities: g.entities(), Window: &TimeSpan{Start: ingestBase, End: ingestBase.Add(90 * time.Minute)}, Limit: 12},
	}
}

func p5cFlatSources(idx sourceSegments, ent string) []attachedSource {
	var out []attachedSource
	idx.each(ent, func(items []attachedSource) { out = append(out, items...) })
	slices.SortFunc(out, compareAttachedSources)
	return out
}

// p5cCheckParity compares what the cached view of the current snapshot answers
// with what an uncached read of the stored records answers.
func p5cCheckParity(t *testing.T, wm *Store, g ingestGen, step string) {
	t.Helper()
	ctx := context.Background()
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fresh, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index := newRegionIndex(newStagingSnapshot(base), nil)
	if index.region == nil {
		t.Fatalf("%s: no cached region over a cached snapshot", step)
	}
	plain := newRegionIndex(fresh, nil)
	for i, query := range p5cQueries(g) {
		// Alternate which of the private and public reads fills the cache.
		for _, private := range []bool{i%2 == 0, i%2 != 0} {
			got := index.localRegion(query, private)
			want := LoadCaptureLocalRegion(fresh, query, private)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s query %d private=%v: cached region differs\n got %d neighbours %d entities\nwant %d neighbours %d entities",
					step, i, private, len(got.Neighbors), len(got.Entities), len(want.Neighbors), len(want.Entities))
			}
			for _, item := range want.Neighbors {
				if a, b := index.target(item.Event), plain.target(item.Event); !reflect.DeepEqual(a, b) {
					t.Fatalf("%s: cached values of %s differ:\n got %+v\nwant %+v", step, item.Event.Envelope.ID, a, b)
				}
			}
		}
	}
	cached := base.derivedFor().getSources(base)
	want := computeSourcesByEntityFor(fresh, nil)
	for i := range 40 {
		ent := fmt.Sprintf("entity:e%02d", i)
		var items []attachedSource
		if list := want[ent]; list != nil {
			items = slices.Clone(list.items)
			slices.SortFunc(items, compareAttachedSources)
		}
		if got := p5cFlatSources(cached, ent); !reflect.DeepEqual(got, items) {
			t.Fatalf("%s: cached sources of %s: %d items, want %d", step, ent, len(got), len(items))
		}
		for _, layer := range cached.layers {
			if list := layer[ent]; list != nil && (!list.ordered || !slices.IsSortedFunc(list.items, compareAttachedSources)) {
				t.Fatalf("%s: a cached layer of %s is not ordered", step, ent)
			}
		}
	}
}

func TestWaveP5cCachedViewsMatchFullScanAcrossWrites(t *testing.T) { // S1, S3, S5, R1, R2, R4, R6, R8
	ctx := context.Background()
	wm, _ := p5cStore(t)
	g := ingestGen{rand.New(rand.NewSource(51))}
	seedIngestGraph(t, wm, g, 60)
	p5cCheckParity(t, wm, g, "seed") // builds the views the writes below extend

	outcomes := []string{"seed:out:001", "seed:out:002", "seed:out:003", "seed:out:005"}
	source := func(id string, at time.Time) Source {
		return Source{ID: id, ArrivedAt: at, BodyRef: "cap://" + id, Mentions: g.entities(),
			OriginPublisher: fmt.Sprintf("outlet%d.example.org", g.r.Intn(6)), Metadata: map[string]string{"title": g.text(5)}}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for step := range 40 {
		at := ingestBase.Add(time.Duration(200+step) * time.Minute)
		var write string
		pureAddition := true
		switch step % 8 {
		case 0:
			_, err := IngestCapturesBatch(ctx, wm, ingestBatch(g, step, 4))
			must(err)
			write = "a capture batch"
		case 1:
			id := fmt.Sprintf("p5c:src:%d", step)
			must(wm.Arrive(ctx, source(id, at)))
			write = "a source with no backing"
		case 2:
			id := fmt.Sprintf("p5c:att:%d", step)
			must(wm.Arrive(ctx, source(id, at)))
			must(wm.Attach(ctx, id, outcomes[g.r.Intn(len(outcomes))], CaptureDeskEntityID, at))
			write = "a new backing of an old event"
		case 3:
			id := fmt.Sprintf("p5c:open:%d", step)
			must(wm.OpenOutcomeEvent(ctx, Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				Tense: TenseNowcast, BackingKind: BackingSources, InterventionMode: InterventionBaseline, CreatedAt: at,
				JoinedEntities: g.entities(), TopicTags: []string{g.tag()}}}))
			outcomes = append(outcomes, id)
			write = "an opened event"
		case 4:
			id := fmt.Sprintf("p5c:fc:%d", step)
			must(wm.Call(ctx, Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:seed", Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: at, Horizon: at.Add(96 * time.Hour),
				JoinedEntities: g.entities(), TopicTags: []string{g.tag()}},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, Horizon: at.Add(96 * time.Hour), Summary: g.text(8)}}}))
			write = "a forecast"
		case 5:
			id := fmt.Sprintf("p5c:private:%d", step)
			must(wm.Call(ctx, Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:seed", Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: at, Horizon: at.Add(96 * time.Hour),
				JoinedEntities: g.entities(), TopicTags: []string{OwnerPrivateCaptureLabel}},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.2, Horizon: at.Add(96 * time.Hour), Summary: g.text(8)}}}))
			write = "an owner-private forecast"
		case 6:
			id := fmt.Sprintf("p5c:two:%d", step)
			for j := range 2 {
				sid := fmt.Sprintf("%s:%d", id, j)
				must(wm.Arrive(ctx, source(sid, at.Add(time.Duration(j)*time.Second))))
				must(wm.Attach(ctx, sid, outcomes[0], CaptureDeskEntityID, at))
			}
			write = "two sources on one event"
		case 7:
			from := fmt.Sprintf("p5c:from:%d", step)
			must(wm.OpenOutcomeEvent(ctx, Event{Envelope: EventEnvelope{ID: from, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				Tense: TenseNowcast, BackingKind: BackingSources, InterventionMode: InterventionBaseline, CreatedAt: at}}))
			sid := from + ":src"
			must(wm.Arrive(ctx, source(sid, at)))
			must(wm.Attach(ctx, sid, from, CaptureDeskEntityID, at))
			p5cCheckParity(t, wm, g, "before the merge")
			must(wm.Merge(ctx, from, outcomes[1], CaptureDeskEntityID, at))
			write, pureAddition = "a merge that replaces a backing", false
		}
		if pureAddition {
			// S1, R8: a pure addition extends the built views in place of a rebuild.
			snap, release, err := wm.AcquireSharedSnapshot(ctx)
			must(err)
			d := snap.derivedFor()
			if !d.sources.ready.Load() || !d.region.ready.Load() {
				t.Fatalf("step %d after %s: a view was dropped on a pure addition", step, write)
			}
			release()
		}
		p5cCheckParity(t, wm, g, fmt.Sprintf("step %d after %s", step, write))
	}
}

func TestWaveP5cOlderSnapshotKeepsItsViews(t *testing.T) { // S4, R5
	ctx := context.Background()
	wm, _ := p5cStore(t)
	g := ingestGen{rand.New(rand.NewSource(52))}
	seedIngestGraph(t, wm, g, 60)
	query := NeighborhoodQuery{Entities: []string{"entity:e01", "entity:e02", "entity:e03"}, Limit: 50}
	held, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	read := func() (CaptureLocalRegion, []int) {
		index := newRegionIndex(newStagingSnapshot(held), nil)
		var sizes []int
		for i := range 40 {
			sizes = append(sizes, len(p5cFlatSources(held.derivedFor().getSources(held), fmt.Sprintf("entity:e%02d", i))))
		}
		return index.localRegion(query, false), sizes
	}
	region, sizes := read()
	for i := range 5 {
		if _, err := IngestCapturesBatch(ctx, wm, ingestBatch(g, i, 10)); err != nil {
			t.Fatal(err)
		}
	}
	after, sizesAfter := read()
	if !reflect.DeepEqual(after, region) || !slices.Equal(sizes, sizesAfter) {
		t.Fatal("a held snapshot's views changed under it")
	}
}

func TestWaveP5cStagedValuesStayOutOfTheSharedCache(t *testing.T) { // R3
	ctx := context.Background()
	wm, _ := p5cStore(t)
	g := ingestGen{rand.New(rand.NewSource(53))}
	seedIngestGraph(t, wm, g, 60)
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	index := newRegionIndex(newStagingSnapshot(base), nil)
	batch := newCaptureCommitBatch()
	for _, in := range ingestBatch(g, 0, 30) {
		if _, err := stageCaptureIngest(wm, index, batch, in); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing was committed: a second reader of the same base sees none of it.
	p5cCheckParity(t, wm, g, "after an uncommitted batch")
}

func TestWaveP5cSourceStagedForCommittedBacking(t *testing.T) { // R7
	ctx := context.Background()
	wm, cache := p5cStore(t)
	at := ingestBase
	fc := Event{Envelope: EventEnvelope{ID: "fc", Stroke: StrokeForecast, CreatedAt: at, JoinedEntities: []string{"entity:x"}}}
	snap := emptyWaveP3Snapshot()
	snap.Events["fc"] = fc
	snap.Backings["orphan"] = Backing{SourceID: "orphan", EventID: "out"}
	snap.Sources["other"] = Source{ID: "other", ArrivedAt: at, Mentions: []string{"entity:y"}}
	snap.Backings["other"] = Backing{SourceID: "other", EventID: "out"}
	if _, err := cache.GetOrLoad(ctx, wm.scope, func(context.Context) (*Snapshot, error) { return snap, nil }); err != nil {
		t.Fatal(err)
	}
	base, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	index := newRegionIndex(newStagingSnapshot(base), nil)
	index.putSource(Source{ID: "orphan", ArrivedAt: at.Add(time.Hour), Mentions: []string{"entity:x"}})
	witness, ok := index.sourcesByEntity().firstWitness(fc, "entity:x")
	if !ok || witness.id != "orphan" {
		t.Fatalf("witness = %+v %v, want the staged source", witness, ok)
	}
}

func TestWaveP5cSegmentedSourcesMatchOneSortedIndex(t *testing.T) { // S1, S2, S6
	for seed := int64(0); seed < 30; seed++ {
		r := rand.New(rand.NewSource(seed))
		full := forecastIndexSnapshot(r, 150, 60)
		// Grow the same records in random steps, extending the index each time.
		grow := &Snapshot{Events: full.Events, Sources: map[string]Source{}, Backings: map[string]Backing{},
			Settlements: full.Settlements, Supersessions: full.Supersessions, Entities: full.Entities}
		var ids []string
		for id := range full.Backings {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		r.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		var segments sourceSegments
		for len(ids) > 0 {
			n := min(1+r.Intn(20), len(ids))
			for _, id := range ids[:n] {
				grow.Backings[id] = full.Backings[id]
				if src, ok := full.Sources[id]; ok {
					grow.Sources[id] = src
				}
			}
			before := segments
			var held []int
			for i := range 10 {
				held = append(held, len(p5cFlatSources(before, fmt.Sprintf("entity:e%d", i))))
			}
			segments = segments.with(grow, ids[:n])
			for i := range 10 {
				if got := len(p5cFlatSources(before, fmt.Sprintf("entity:e%d", i))); got != held[i] {
					t.Fatalf("seed %d: extending changed the older index", seed)
				}
			}
			ids = ids[n:]
			want := computeSourcesByEntityFor(grow, nil)
			flat := sourceSegments{}
			flat = flat.with(grow, p5cBackingIDs(grow))
			for id, fc := range grow.Events {
				if got, w := checkForecastIndexed(grow, fc, segments), checkForecastIndexed(grow, fc, want); !reflect.DeepEqual(got, w) {
					t.Fatalf("seed %d %s: segmented check %+v, want %+v", seed, id, got, w)
				}
				got, _, gotErr := prominenceCheckFromSourceIndex(grow, id, time.Time{}, segments, nil)
				one, _, oneErr := prominenceCheckFromSourceIndex(grow, id, time.Time{}, flat, nil)
				scan, scanErr := ProminenceCheck(grow, id, time.Time{})
				if (gotErr == nil) != (scanErr == nil) || (oneErr == nil) != (scanErr == nil) {
					t.Fatalf("seed %d %s: errors %v %v %v", seed, id, gotErr, oneErr, scanErr)
				}
				if !reflect.DeepEqual(got, scan) || !reflect.DeepEqual(one, scan) {
					t.Fatalf("seed %d %s: prominence segmented %+v, one layer %+v, want %+v", seed, id, got, one, scan)
				}
			}
		}
	}
}

func p5cBackingIDs(s *Snapshot) []string {
	var out []string
	for id := range s.Backings {
		out = append(out, id)
	}
	return out
}

func TestWaveP5cBoundedRankMatchesFullSort(t *testing.T) { // R9
	g := ingestGen{rand.New(rand.NewSource(54))}
	snap := emptyWaveP3Snapshot()
	for i := range 400 {
		id := fmt.Sprintf("wm:capture:outcome:%03d", g.r.Intn(1000)*1000+i)
		snap.Events[id] = Event{Envelope: EventEnvelope{ID: id, Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: ingestBase,
			JoinedEntities: g.entities(), TopicTags: []string{g.tag()}}}
	}
	for range 100 {
		query := NeighborhoodQuery{Entities: g.entities(), TopicTags: []string{g.tag()}}
		all := Neighborhood(snap, query)
		query.Limit = 1 + g.r.Intn(60)
		got := Neighborhood(snap, query)
		if want := all[:min(query.Limit, len(all))]; !reflect.DeepEqual(got, want) {
			t.Fatalf("limit %d: bounded ranking differs from the full sort", query.Limit)
		}
	}
}

func TestWaveP5cConcurrentReadersAndWriters(t *testing.T) { // S7
	ctx := context.Background()
	wm, _ := p5cStore(t)
	g := ingestGen{rand.New(rand.NewSource(55))}
	seedIngestGraph(t, wm, g, 40)
	var wg sync.WaitGroup
	var done atomic.Bool
	for w := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := ingestGen{rand.New(rand.NewSource(int64(60 + w)))}
			for i := range 8 {
				if _, err := IngestCapturesBatch(ctx, wm, ingestBatch(g, w*100+i, 5)); err != nil {
					t.Error(err)
				}
			}
			done.Store(true)
		}()
	}
	for r := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := ingestGen{rand.New(rand.NewSource(int64(70 + r)))}
			for !done.Load() {
				snap, release, err := wm.AcquireSharedSnapshot(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				query := NeighborhoodQuery{Entities: g.entities(), Limit: 12}
				got := newRegionIndex(newStagingSnapshot(snap), nil).localRegion(query, r%2 == 0)
				plain := newRegionIndex(snap.clone(), nil)
				plain.fullScan = true
				if want := plain.localRegion(query, r%2 == 0); !reflect.DeepEqual(got, want) {
					t.Error("a concurrent read differs from the full scan of its snapshot")
					release()
					return
				}
				release()
			}
		}()
	}
	wg.Wait()
}

// p5cConflictStore loses the first conditional write after it is armed.
type p5cConflictStore struct {
	*objectgraph.SQLStore
	armed atomic.Bool
}

func (s *p5cConflictStore) PutBatchConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	if s.armed.CompareAndSwap(true, false) {
		return objectgraph.ErrConflict
	}
	return s.SQLStore.PutBatchConditional(ctx, conditions, batch)
}

func TestWaveP5cConflictFallbacksLetGoBeforeWriting(t *testing.T) { // W3, W4
	ctx := context.Background()
	sqlStore := objectgraph.NewSQLStore(dbxtest.SQLite(t).Write)
	if err := sqlStore.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	og := &p5cConflictStore{SQLStore: sqlStore}
	cache := NewSnapshotCache()
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "owner-p5c", ComputerID: "comp-p5c"}, cache)
	g := ingestGen{rand.New(rand.NewSource(56))}
	seedIngestGraph(t, wm, g, 30)
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}

	before := cache.mapCopies.Load()
	og.armed.Store(true)
	inputs := ingestBatch(g, 0, 6)
	results, err := IngestCapturesBatch(ctx, wm, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if og.armed.Load() {
		t.Fatal("the capture conflict was not injected")
	}
	if got := cache.mapCopies.Load() - before; got != 0 {
		t.Errorf("the capture fallback copied %d maps with no reader holding any", got)
	}
	fresh, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var scores []TextureCaptureScoreInput
	score := 0.5
	if len(results) != len(inputs) {
		t.Fatalf("results = %d, want %d", len(results), len(inputs))
	}
	for i, r := range results[:6] { // the last input repeats the first
		id := inputs[i].CaptureID
		if _, ok := fresh.Events[CaptureReadEventID(id)]; !ok || r.Source.ID != CaptureSourceID(id) {
			t.Fatalf("capture %s missing after the fallback", id)
		}
		scores = append(scores, TextureCaptureScoreInput{ScorerDeskID: "desk:texture:a", CaptureID: id, RawVerified: true, Score: &score})
	}
	scores = append(scores, scores[0]) // the same audit twice writes once

	before = cache.mapCopies.Load()
	og.armed.Store(true)
	events, err := RecordTextureCaptureScoresBatch(ctx, wm, scores)
	if err != nil {
		t.Fatal(err)
	}
	if og.armed.Load() {
		t.Fatal("the score conflict was not injected")
	}
	if got := cache.mapCopies.Load() - before; got != 0 {
		t.Errorf("the score fallback copied %d maps with no reader holding any", got)
	}
	// As before this change, the fallback answers only the items it had staged.
	if len(events) != len(scores)-1 {
		t.Fatalf("events = %d, want %d", len(events), len(scores)-1)
	}
	written, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if _, ok := written.Events[ev.Envelope.ID]; !ok {
			t.Fatalf("score %s missing after the fallback", ev.Envelope.ID)
		}
	}
	if _, ok := written.Entities["desk:texture:a"]; !ok {
		t.Fatal("the scorer desk is missing after the fallback")
	}
}

func TestWaveP5cUncachedConflictFallbackLoadsOnce(t *testing.T) { // W3
	ctx := context.Background()
	_, counted, _ := newCacheTestStore(t)
	og := &conflictStore{countingSnapshotStore: counted}
	wm := NewStoreReadWrite(og, og, Scope{OwnerID: "owner-cache", ComputerID: "comp-cache"}, nil)
	og.armed.Store(true)
	inputs := waveP3Inputs(3, 0)
	results, err := IngestCapturesBatch(ctx, wm, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if og.armed.Load() {
		t.Fatal("the capture conflict was not injected")
	}
	// The batch's own load, then one for every capture it redoes.
	if got := counted.loads.Load(); got != 2 {
		t.Errorf("loads = %d, want 2", got)
	}
	for i, r := range results {
		if r.Source.ID != CaptureSourceID(inputs[i].CaptureID) {
			t.Fatalf("capture %s missing after the fallback", inputs[i].CaptureID)
		}
	}
}

func TestWaveP5cNewsroomWritersLetGoBeforeWriting(t *testing.T) { // W1, W2
	ctx := context.Background()
	wm, cache := p5cStore(t)
	t0 := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSparseBeatSpine(t, wm, t0)
	if _, err := RegisterNewsroomBeat(ctx, wm, NewsroomBeatSpec{Slug: "quiet", TopicEntities: []string{"entity:quiet_topic"}}, t0); err != nil {
		t.Fatal(err)
	}
	now := t0.Add(60 * 24 * time.Hour)
	ingestSwarmCluster(t, wm, 6, now.Add(-48*time.Hour), "entity:swarm_robotics")
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	before := cache.mapCopies.Load()
	res, err := RunBeatLifecycleSweep(ctx, wm, now, BeatLifecycleSweepOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Dormant) == 0 || len(res.Promoted) != 1 || len(res.Errors) != 0 {
		t.Fatalf("sweep = %+v, want a fold and a promotion", res)
	}
	if got := cache.mapCopies.Load() - before; got != 0 {
		t.Errorf("the sweep copied %d maps with no reader holding any", got)
	}
}

func TestWaveP5cCommitErrorStillReported(t *testing.T) { // W3: a lost write is never silent
	ctx := context.Background()
	_, counted, cache := newCacheTestStore(t)
	wm := NewStoreReadWrite(counted, counted, Scope{OwnerID: "owner-cache", ComputerID: "comp-cache"}, cache)
	boom := errors.New("boom")
	counted.failCommit = boom
	if _, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(2, 0)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the commit error", err)
	}
}
