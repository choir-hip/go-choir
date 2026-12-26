package worldmachine

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"
)

// p5cSnapshot is a Paper-shaped scope: source-backed outcomes, ground-style
// forecasts and the capture desk's own non-target events, over a skewed entity
// distribution, so a capture's postings are long and its neighbours carry text.
func p5cSnapshot(outcomes, forecasts int) *Snapshot {
	r := rand.New(rand.NewSource(5))
	z := rand.NewZipf(r, 1.2, 8, 2999)
	ent := func() string { return fmt.Sprintf("entity:e%04d", z.Uint64()) }
	words := []string{"harbor", "strike", "council", "budget", "refinery", "ruling", "merger", "launch", "drought",
		"election", "tariff", "outage", "confirmed", "approved", "denied", "signed", "halted", "pipeline"}
	text := func() string {
		out := ""
		for range 9 {
			out += words[r.Intn(len(words))] + " "
		}
		return out
	}
	snap := emptyWaveP3Snapshot()
	snap.Entities[CaptureDeskEntityID] = Entity{ID: CaptureDeskEntityID, Kind: EntityDesk, Label: "Capture Desk", CreatedAt: waveP3Base}
	for i := range 3000 {
		id := fmt.Sprintf("entity:e%04d", i)
		snap.Entities[id] = Entity{ID: id, Kind: EntityOther, CreatedAt: waveP3Base}
	}
	for i := range outcomes {
		id := fmt.Sprintf("wm:capture:outcome:seed%06d", i)
		at := waveP3Base.Add(time.Duration(i) * time.Second)
		joined := normalizeIDs([]string{ent(), ent()})
		snap.Events[id] = Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
			Tense: TenseNowcast, BackingKind: BackingSources, CreatedAt: at, JoinedEntities: joined}}
		for j := range 1 + i%3 {
			sid := fmt.Sprintf("seed:src:%06d:%d", i, j)
			snap.Sources[sid] = Source{ID: sid, ArrivedAt: at, BodyRef: "cap://" + sid, OriginPublisher: fmt.Sprintf("o%d.example.org", r.Intn(40)),
				Mentions: normalizeIDs([]string{ent(), ent(), ent()}), Metadata: map[string]string{"title": text(), "doc_hash": "h" + sid}}
			snap.Backings[sid] = Backing{SourceID: sid, EventID: id, AttachedAt: at}
			snap.backingHashes[sid] = "h"
		}
		read := CaptureReadEventID(fmt.Sprintf("seed%06d", i))
		snap.Events[read] = Event{Envelope: EventEnvelope{ID: read, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast,
			Tense: TenseNowcast, BackingKind: BackingClaim, CreatedAt: at, JoinedEntities: joined, TopicTags: []string{CaptureCompressionTag}},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.7, TargetKind: CaptureCompressionTargetKind, Summary: text()}}}
	}
	for i := range forecasts {
		id := fmt.Sprintf("seed:fc:%06d", i)
		at := waveP3Base.Add(time.Duration(i) * time.Minute)
		snap.Events[id] = Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: "desk:newsroom:front", Stroke: StrokeForecast,
			Tense: TenseForecast, BackingKind: BackingClaim, CreatedAt: at, Horizon: at.Add(240 * time.Hour),
			JoinedEntities: normalizeIDs([]string{ent(), ent()}), TopicTags: []string{fmt.Sprintf("topic:t%d", r.Intn(40))}},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.6, Horizon: at.Add(240 * time.Hour), Summary: text()}}}
	}
	return snap
}

func p5cInputs(seq, n int) []CaptureIngestInput {
	r := rand.New(rand.NewSource(int64(seq) + 77))
	out := make([]CaptureIngestInput, n)
	for i := range out {
		id := fmt.Sprintf("p5c-%d-%d", seq, i)
		out[i] = CaptureIngestInput{CaptureID: id, URL: "https://news.example.org/" + id,
			Title: "council approved the harbor budget", Summary: "the refinery outage halted the pipeline launch",
			OriginPublisher: "fresh.example.org", ArrivedAt: waveP3Base.Add(48*time.Hour + time.Duration(seq*100+i)*time.Second),
			Mentions: []string{fmt.Sprintf("entity:e%04d", r.Intn(20)), fmt.Sprintf("entity:e%04d", r.Intn(200)), fmt.Sprintf("entity:e%04d", r.Intn(3000))}}
	}
	return out
}

// p5cCopies counts how many of the cached scope's maps a write copied.
func p5cCopies(tb testing.TB, wm *Store, was map[string]uintptr) (int, map[string]uintptr) {
	tb.Helper()
	snap, release, err := wm.AcquireSharedSnapshot(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	defer release()
	now := snapshotMapPointers(snap)
	n := 0
	for name, p := range now {
		if was != nil && was[name] != p {
			n++
		}
	}
	return n, now
}

func benchP5cCaptureIngest(b *testing.B, batch int) {
	wm := waveP3CachedStore(b, p5cSnapshot(20000, 4000))
	ctx := context.Background()
	// One warm-up batch: the live Paper's caches are warm between polls.
	if _, err := IngestCapturesBatch(ctx, wm, p5cInputs(0, batch)); err != nil {
		b.Fatal(err)
	}
	_, ptrs := p5cCopies(b, wm, nil)
	copies := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := IngestCapturesBatch(ctx, wm, p5cInputs(i+1, batch)); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		var n int
		n, ptrs = p5cCopies(b, wm, ptrs)
		copies += n
		b.StartTimer()
	}
	b.ReportMetric(float64(copies)/float64(b.N), "mapcopies/op")
}

func BenchmarkWaveP5cCaptureIngestOne(b *testing.B)     { benchP5cCaptureIngest(b, 1) }
func BenchmarkWaveP5cCaptureIngestBatch8(b *testing.B)  { benchP5cCaptureIngest(b, 8) }
func BenchmarkWaveP5cCaptureIngestBatch40(b *testing.B) { benchP5cCaptureIngest(b, 40) }
