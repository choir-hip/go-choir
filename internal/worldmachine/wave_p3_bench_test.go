package worldmachine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var waveP3Base = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// waveP3WideOutletSnapshot is the Paper shape behind the outlet arena: a few
// hub outcome events each backed by many publishers, and many collisions from
// captures attached to those hubs, so every collision carries the hub's whole
// outlet list.
func waveP3WideOutletSnapshot(hubs, outletsPerHub, collisions int) *Snapshot {
	snap := emptyWaveP3Snapshot()
	snap.Entities[NewsroomFrontEntityID] = makeFrontEntity(waveP3Base)
	snap.Entities[NewsroomOffbeatsEntityID] = makeOffbeatsEntity(waveP3Base)
	for h := 0; h < hubs; h++ {
		hubID := fmt.Sprintf("ev:hub-%02d", h)
		snap.Events[hubID] = Event{Envelope: EventEnvelope{
			ID: hubID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
			BackingKind: BackingSources, CreatedAt: waveP3Base,
			JoinedEntities: []string{fmt.Sprintf("entity:hub_%02d", h)},
		}}
		for p := 0; p < outletsPerHub; p++ {
			sid := fmt.Sprintf("src:hub-%02d-%04d", h, p)
			snap.Sources[sid] = Source{ID: sid, BodyRef: sid, ArrivedAt: waveP3Base,
				OriginPublisher: fmt.Sprintf("publisher-%02d-%04d.com", h, p)}
			snap.Backings[sid] = Backing{SourceID: sid, EventID: hubID, AttachedAt: waveP3Base}
		}
	}
	for i := 0; i < collisions; i++ {
		h := i % hubs
		sid := fmt.Sprintf("src:col-%05d", i)
		topic := fmt.Sprintf("entity:topic_%03d", i%97)
		snap.Sources[sid] = Source{ID: sid, BodyRef: sid, ArrivedAt: waveP3Base.Add(time.Second),
			OriginPublisher: fmt.Sprintf("extra-%d.com", i%5), Mentions: []string{topic}}
		snap.Backings[sid] = Backing{SourceID: sid, EventID: fmt.Sprintf("ev:hub-%02d", h), AttachedAt: waveP3Base}
		eid := fmt.Sprintf("ev:col-%05d", i)
		snap.Events[eid] = Event{
			Envelope: EventEnvelope{ID: eid, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				Tense: TenseNowcast, BackingKind: BackingEvents, CreatedAt: waveP3Base,
				JoinedEntities: []string{topic, fmt.Sprintf("entity:co_%03d", i%31)}},
			Payload: &EventPayload{Collision: &CollisionSpec{CaptureSourceID: sid,
				TargetEventID: fmt.Sprintf("ev:hub-%02d", h), Relation: CollisionAdds, Uncertainty: 0.3}},
		}
	}
	return snap
}

// waveP3SingletonOutletSnapshot is the sparse shape: every offbeat item is
// backed by one source of its own publisher, so no two outlet sets are equal.
func waveP3SingletonOutletSnapshot(items int) *Snapshot {
	snap := emptyWaveP3Snapshot()
	snap.Entities[NewsroomFrontEntityID] = makeFrontEntity(waveP3Base)
	snap.Entities[NewsroomOffbeatsEntityID] = makeOffbeatsEntity(waveP3Base)
	for i := range items {
		sid := fmt.Sprintf("src:one-%05d", i)
		eid := fmt.Sprintf("ev:one-%05d", i)
		topic := fmt.Sprintf("entity:topic_%03d", i%97)
		snap.Sources[sid] = Source{ID: sid, BodyRef: sid, ArrivedAt: waveP3Base,
			OriginPublisher: fmt.Sprintf("publisher-%05d.com", i), Mentions: []string{topic}}
		snap.Events[eid] = Event{Envelope: EventEnvelope{ID: eid, AuthorEntityID: CaptureDeskEntityID,
			Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources, CreatedAt: waveP3Base,
			JoinedEntities: []string{topic}}}
		snap.Backings[sid] = Backing{SourceID: sid, EventID: eid, AttachedAt: waveP3Base}
	}
	return snap
}

func emptyWaveP3Snapshot() *Snapshot {
	return &Snapshot{
		Entities: map[string]Entity{}, Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, Citations: map[string]Citation{},
		Supersessions: map[string]string{}, Settlements: map[string]HorizonSettlement{},
		backingHashes: map[string]string{},
	}
}

// waveP3RoutingSnapshot is a scope with a newsroom (front, beats, sub-beats,
// stories, lessons, ground forecasts), many backed capture sources and their
// outcome events, and some recorded collisions.
func waveP3RoutingSnapshot(sources int) *Snapshot {
	snap := emptyWaveP3Snapshot()
	at := waveP3Base
	snap.Entities[NewsroomFrontEntityID] = makeFrontEntity(at)
	snap.Entities[NewsroomOffbeatsEntityID] = makeOffbeatsEntity(at)
	ent := func(i int) string { return fmt.Sprintf("entity:e%03d", i%150) }
	forecast := func(id, author string, ents []string, p float64, created time.Time) {
		snap.Events[id] = Event{
			Envelope: EventEnvelope{ID: id, AuthorEntityID: author, Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: created, Horizon: created.Add(240 * time.Hour),
				JoinedEntities: ents, TopicTags: []string{NewsroomGroundTag}},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: p, Horizon: created.Add(240 * time.Hour),
				TargetKind: NewsroomGroundTargetKind}},
		}
	}
	for b := 0; b < 12; b++ {
		id := NewsroomBeatEntityID(fmt.Sprintf("beat%02d", b))
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, Label: id, ParentEntityID: NewsroomFrontEntityID, CreatedAt: at,
			Metadata: map[string]string{NewsroomTopicsKey: ent(b) + "," + ent(b+40), NewsroomTopicTagsKey: fmt.Sprintf("tag%d", b)}}
		sub := id + "/sub"
		snap.Entities[sub] = Entity{ID: sub, Kind: EntityDesk, Label: sub, ParentEntityID: id, CreatedAt: at,
			Metadata: map[string]string{NewsroomTopicsKey: ent(b + 80)}}
		story := NewsroomStoryEntityID(fmt.Sprintf("story%02d", b))
		snap.Entities[story] = Entity{ID: story, Kind: EntityDesk, Label: story, ParentEntityID: id, CreatedAt: at,
			Metadata: map[string]string{NewsroomTopicsKey: ent(b)}}
		forecast(fmt.Sprintf("wm:ground:beat%02d", b), id, []string{ent(b), ent(b + 40)}, 0.2, at.Add(time.Minute))
		lesson := fmt.Sprintf("lesson:beat%02d", b)
		snap.Events[lesson] = Event{
			Envelope: EventEnvelope{ID: lesson, AuthorEntityID: id, Stroke: StrokeLesson, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: at, JoinedEntities: []string{ent(b)}},
			Payload: &EventPayload{Lesson: &LessonSpec{ScopeDeskID: id, Text: "t", Rule: "r"},
				Claim: &ClaimSpec{Probability: 0.5}},
		}
	}
	forecast("wm:ground:front", NewsroomFrontEntityID, []string{ent(1), ent(2), ent(100), ent(120)}, 0.1, at.Add(time.Minute))
	for i := 0; i < sources; i++ {
		sid := CaptureSourceID(fmt.Sprintf("c%06d", i))
		arrived := at.Add(time.Duration(i%600) * time.Second)
		snap.Sources[sid] = Source{ID: sid, BodyRef: sid, ArrivedAt: arrived,
			OriginPublisher: fmt.Sprintf("pub%d.com", i%40), Mentions: []string{ent(i), ent(i * 7)},
			Metadata: map[string]string{"title": fmt.Sprintf("headline %d about things", i)}}
		eid := CaptureOutcomeEventID(fmt.Sprintf("c%06d", i))
		snap.Backings[sid] = Backing{SourceID: sid, EventID: eid, AttachedAt: arrived}
		snap.backingHashes[sid] = "h"
		snap.Events[eid] = Event{Envelope: EventEnvelope{ID: eid, AuthorEntityID: CaptureDeskEntityID,
			Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources, CreatedAt: arrived,
			JoinedEntities: normalizeIDs([]string{ent(i), ent(i * 7)})}}
		if i%11 == 0 {
			col := fmt.Sprintf("wm:capture:collision:%06d", i)
			snap.Events[col] = Event{
				Envelope: EventEnvelope{ID: col, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
					Tense: TenseNowcast, BackingKind: BackingEvents, CreatedAt: arrived},
				Payload: &EventPayload{Collision: &CollisionSpec{CaptureSourceID: sid,
					TargetEventID: "wm:ground:front", Relation: CollisionContradicts, Uncertainty: 0.2}},
			}
		}
	}
	return snap
}

func BenchmarkWaveP3DetectEmergentWideOutlets(b *testing.B) {
	snap := waveP3WideOutletSnapshot(8, 300, 6000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		DetectEmergentBeats(snap, 3, 2)
	}
}

func BenchmarkWaveP3DetectEmergentDistinctSingletons(b *testing.B) {
	snap := waveP3SingletonOutletSnapshot(16384)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		DetectEmergentBeats(snap, 3, 2)
	}
}

func BenchmarkWaveP3SurpriseScoped(b *testing.B) {
	snap := waveP3RoutingSnapshot(20000)
	opts := SurpriseCastOptions{OnlySourceIDs: []string{CaptureSourceID("c000151"), CaptureSourceID("c000191"), CaptureSourceID("c000301")}}
	if len(EvaluateSurpriseRouting(snap, opts)) == 0 {
		b.Fatal("fixture routes nothing")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EvaluateSurpriseRouting(snap, opts)
	}
}

func BenchmarkWaveP3LocalRegionFullScan(b *testing.B) {
	snap := waveP3RoutingSnapshot(20000)
	q := NeighborhoodQuery{Entities: []string{"entity:e001"}, Limit: 12}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		LoadCaptureLocalRegion(snap, q, false)
	}
}

// waveP3CachedStore is a Store over a memory object graph whose cache already
// holds snap, so ingests read the scope from memory and write through it.
func waveP3CachedStore(tb testing.TB, snap *Snapshot) *Store {
	tb.Helper()
	cache := NewSnapshotCache()
	scope := Scope{OwnerID: "owner-p3", ComputerID: "comp-p3"}
	og := objectgraph.NewMemoryStore()
	wm := NewStoreReadWrite(og, og, scope, cache)
	if _, err := cache.GetOrLoad(context.Background(), scope, func(context.Context) (*Snapshot, error) { return snap, nil }); err != nil {
		tb.Fatal(err)
	}
	return wm
}

func waveP3Inputs(n, from int) []CaptureIngestInput {
	out := make([]CaptureIngestInput, n)
	for i := range out {
		out[i] = CaptureIngestInput{
			CaptureID: fmt.Sprintf("new%08d", from+i), OriginPublisher: "fresh.example.com",
			Title: "a fresh headline", Summary: "something happened", ArrivedAt: waveP3Base.Add(time.Hour),
			Mentions: []string{"entity:e001", "entity:fresh"},
		}
	}
	return out
}

func benchWaveP3Ingest(b *testing.B, batch int) {
	wm := waveP3CachedStore(b, waveP3RoutingSnapshot(20000))
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(batch, i*batch)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWaveP3IngestOneCapture(b *testing.B) { benchWaveP3Ingest(b, 1) }
func BenchmarkWaveP3IngestBatch16(b *testing.B)    { benchWaveP3Ingest(b, 16) }

func BenchmarkWaveP3TextureScoreBatch(b *testing.B) {
	wm := waveP3CachedStore(b, waveP3RoutingSnapshot(20000))
	ctx := context.Background()
	res, err := IngestCapturesBatch(ctx, wm, waveP3Inputs(8, 0))
	if err != nil {
		b.Fatal(err)
	}
	_ = res
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var ins []TextureCaptureScoreInput
		for c := 0; c < 8; c++ {
			v := 0.5
			ins = append(ins, TextureCaptureScoreInput{ScorerDeskID: "desk:texture:s", CaptureID: fmt.Sprintf("new%08d", c),
				RawVerified: true, Score: &v, AuditKey: fmt.Sprintf("k%d", i)})
		}
		if _, err := RecordTextureCaptureScoresBatch(ctx, wm, ins); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWaveP3ApplyAfterReleasedRead is ApplyAfterSharedRead for a reader
// that releases: the apply then changes the cached maps in place.
func BenchmarkWaveP3ApplyAfterReleasedRead(b *testing.B) {
	scope := Scope{OwnerID: "o", ComputerID: "c"}
	base := perfSnapshot(8000, 300, 40)
	c := NewSnapshotCache()
	wm := NewStore(nil, scope)
	obj, err := wm.marshalObject(KindSource, "src-new", Source{ID: "src-new"}, nil, perfBase)
	if err != nil {
		b.Fatal(err)
	}
	load := func(context.Context) (*Snapshot, error) { return base, nil }
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, release, err := c.AcquireShared(ctx, scope, load)
		if err != nil {
			b.Fatal(err)
		}
		release()
		c.ApplyObjects(scope, []objectgraph.Object{obj})
	}
}
