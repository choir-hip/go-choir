package worldmachine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for the capture-ingest region index (written before it):
//  1. An event sharing an entity only through a backed source's mentions is
//     not found (postings built from the envelope alone).
//  2. A backing added earlier in the same batch changes an event's entities,
//     span, vector, source titles and publishers; a cached value stays stale.
//  3. A source arriving for an already-committed backing changes the same.
//  4. An event opened or overwritten in the batch (partial replay included) is
//     missed by later captures.
//  5. A topic-tag-only or vector-only match is skipped by candidate selection.
//  6. Rank, tie order or the limit differ.
//  7. A forecast Check witness is stale after a backing in the batch.
//  8. An owner-private event reaches a public capture.
//
// The golden file was recorded from the full-scan code (3d3bfc2a8); -update
// rewrites it, which is only right when ingest behaviour is meant to change.

var updateIngestGolden = flag.Bool("update-ingest-golden", false, "rewrite testdata/ingest_equivalence.golden")

const ingestGoldenPath = "testdata/ingest_equivalence.golden"

var ingestBase = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

var ingestWords = strings.Fields("harbor strike talks council budget vote refinery fire court ruling " +
	"merger approved denied launch satellite drought rationing election recount tariff pipeline outage " +
	"confirmed retracted not announced signed halted reopened collapsed")

type ingestGen struct{ r *rand.Rand }

func (g ingestGen) entity() string { return fmt.Sprintf("entity:e%02d", g.r.Intn(40)) }
func (g ingestGen) entities() []string {
	out := make([]string, 0, 4)
	for range 1 + g.r.Intn(4) {
		out = append(out, g.entity())
	}
	return normalizeIDs(out)
}
func (g ingestGen) tag() string { return fmt.Sprintf("topic:t%d", g.r.Intn(12)) }
func (g ingestGen) text(n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = ingestWords[g.r.Intn(len(ingestWords))]
	}
	return strings.Join(out, " ")
}
func (g ingestGen) vector() []float64 {
	return []float64{float64(g.r.Intn(9) - 4), float64(g.r.Intn(9) - 4), float64(g.r.Intn(9) + 1)}
}

func seedIngestGraph(t testing.TB, wm *Store, g ingestGen, events int) {
	t.Helper()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	desk := "desk:seed"
	check(wm.PutEntity(ctx, Entity{ID: desk, Kind: EntityDesk, CreatedAt: ingestBase}))
	check(wm.PutEntity(ctx, Entity{ID: CaptureDeskEntityID, Kind: EntityDesk, Label: "Capture Desk", CreatedAt: ingestBase}))
	for i := range 40 {
		check(wm.PutEntity(ctx, Entity{ID: fmt.Sprintf("entity:e%02d", i), Kind: EntityOther, CreatedAt: ingestBase}))
	}
	source := func(id string, at time.Time) {
		src := Source{ID: id, ArrivedAt: at, BodyRef: "cap://" + id, Mentions: g.entities(),
			OriginPublisher: fmt.Sprintf("outlet%d.example.org", g.r.Intn(6)),
			Metadata:        map[string]string{"title": g.text(6), "url": "https://x.example.org/" + id, "doc_hash": "h" + id}}
		if g.r.Intn(5) == 0 {
			src.Vector = g.vector()
		}
		check(wm.Arrive(ctx, src))
	}
	for i := range events {
		at := ingestBase.Add(time.Duration(i) * time.Minute)
		var tags []string
		if g.r.Intn(3) == 0 {
			tags = []string{g.tag()}
		}
		if i%17 == 0 {
			tags = append(tags, OwnerPrivateCaptureLabel)
		}
		if i%4 == 0 {
			fc := Event{Envelope: EventEnvelope{ID: fmt.Sprintf("seed:fc:%03d", i), AuthorEntityID: desk, Stroke: StrokeForecast,
				Tense: TenseForecast, BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: at,
				Horizon: at.Add(96 * time.Hour), JoinedEntities: g.entities(), TopicTags: normalizeIDs(tags)},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: float64(g.r.Intn(10)) / 10, Horizon: at.Add(96 * time.Hour), Summary: g.text(8)}}}
			if g.r.Intn(4) == 0 {
				fc.Envelope.Vector = g.vector()
			}
			check(wm.Call(ctx, fc))
			continue
		}
		id := fmt.Sprintf("seed:out:%03d", i)
		ev := Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
			BackingKind: BackingSources, InterventionMode: InterventionBaseline, CreatedAt: at, TopicTags: normalizeIDs(tags)}}
		if g.r.Intn(2) == 0 {
			ev.Envelope.JoinedEntities = g.entities()
		}
		check(wm.OpenOutcomeEvent(ctx, ev))
		for j := range g.r.Intn(5) {
			sid := fmt.Sprintf("seed:src:%03d:%d", i, j)
			source(sid, at.Add(time.Duration(j)*time.Second))
			check(wm.Attach(ctx, sid, id, CaptureDeskEntityID, at))
		}
	}
	// A partial earlier ingest: source and backing committed, read event not.
	source(CaptureSourceID("partial"), ingestBase.Add(time.Hour))
	id := CaptureOutcomeEventID("partial")
	check(wm.OpenOutcomeEvent(ctx, Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
		Tense: TenseNowcast, BackingKind: BackingSources, InterventionMode: InterventionBaseline, CreatedAt: ingestBase.Add(time.Hour)}}))
	check(wm.Attach(ctx, CaptureSourceID("partial"), id, CaptureDeskEntityID, ingestBase.Add(time.Hour)))
}

func ingestBatch(g ingestGen, batch, n int) []CaptureIngestInput {
	out := make([]CaptureIngestInput, 0, n+3)
	for i := range n {
		in := CaptureIngestInput{
			CaptureID:       fmt.Sprintf("b%d-%03d", batch, i),
			URL:             fmt.Sprintf("https://news%d.example.org/%d/%d", g.r.Intn(6), batch, i),
			Title:           g.text(7),
			Summary:         g.text(10),
			OriginPublisher: fmt.Sprintf("outlet%d.example.org", g.r.Intn(6)),
			ArrivedAt:       ingestBase.Add(6*time.Hour + time.Duration(batch*1000+i)*time.Second),
			Mentions:        g.entities(),
		}
		if g.r.Intn(3) == 0 {
			in.TopicTags = []string{g.tag(), g.tag()}
		}
		if g.r.Intn(6) == 0 {
			in.Mentions = nil
			in.TopicTags = []string{g.tag()}
		}
		if g.r.Intn(5) == 0 {
			in.Vector = g.vector()
		}
		if g.r.Intn(8) == 0 {
			in.DocHash = fmt.Sprintf("hseed:src:%03d:0", g.r.Intn(60))
		}
		if g.r.Intn(11) == 0 {
			in.OwnerPrivate = true
		}
		if g.r.Intn(9) == 0 {
			in.NeighborhoodLimit = 2 + g.r.Intn(20)
		}
		if g.r.Intn(12) == 0 {
			in.NeighborhoodWindow = &TimeSpan{Start: ingestBase, End: ingestBase.Add(3 * time.Hour)}
		}
		if g.r.Intn(12) == 0 {
			in.AttachOutcomeEventID = fmt.Sprintf("seed:out:%03d", g.r.Intn(120))
		}
		out = append(out, in)
	}
	if batch > 0 {
		out = append(out, CaptureIngestInput{CaptureID: "b0-000", ArrivedAt: ingestBase}) // replay
	}
	out = append(out, out[0]) // duplicate inside the batch
	if batch == 1 {
		out = append(out, CaptureIngestInput{CaptureID: "partial", Title: g.text(5), Mentions: g.entities(), ArrivedAt: ingestBase})
	}
	return out
}

func normalizeDigestJSON(t testing.TB, v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = normalizeDigestJSON(t, val)
		}
		if env, ok := x["envelope"].(map[string]any); ok && x["payload"] != nil {
			if pd, ok := env["payload_digest"].(string); ok && strings.HasPrefix(pd, "sha256:") {
				raw, err := json.Marshal(x["payload"])
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(raw)
				env["payload_digest"] = "sha256:" + hex.EncodeToString(sum[:])
			}
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = normalizeDigestJSON(t, val)
		}
		return x
	case float64:
		if math.Abs(x) < 1e3 && x != math.Trunc(x) {
			r := math.Round(x*1e12) / 1e12
			if r == 0 {
				return 0.0
			}
			return r
		}
		return x
	default:
		return v
	}
}

// ingestDigest rounds small fractional float64 values to 12 decimal places and
// recomputes envelope.payload_digest from the normalized payload (since
// computePayloadDigest hashes raw float64 payload bytes) so arm64 fused
// multiply-add (FMADDD/FMSUBD) and amd64 GOAMD64=v1 non-FMA 1-ULP differences
// in CosineSimilarity/classify do not change the golden digest.
func ingestDigest(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	canon, err := json.Marshal(normalizeDigestJSON(t, decoded))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:8])
}

func ingestStore(t testing.TB) *Store {
	t.Helper()
	db := dbxtest.SQLite(t).Write
	og := objectgraph.NewSQLStore(db)
	if err := og.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	return NewStoreReadWrite(og, og, Scope{OwnerID: "owner-eq", ComputerID: "comp-eq"}, NewSnapshotCache())
}

func TestIngestCapturesBatchGoldenEquivalence(t *testing.T) {
	ctx := context.Background()
	wm := ingestStore(t)
	g := ingestGen{rand.New(rand.NewSource(20261225))}
	seedIngestGraph(t, wm, g, 120)

	var got strings.Builder
	collisions, checks := 0, 0
	for batch := range 4 {
		results, err := IngestCapturesBatch(ctx, wm, ingestBatch(g, batch, 40))
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range results {
			collisions += len(r.Collisions)
			for _, n := range r.LocalRegion.Neighbors {
				if n.Check != nil {
					checks++
				}
			}
			fmt.Fprintf(&got, "%d/%d %s attached=%s neighbors=%d %s\n", batch, i, r.Source.ID, r.AttachedEvent,
				len(r.LocalRegion.Neighbors), ingestDigest(t, r))
		}
	}
	snap, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&got, "snapshot events=%d backings=%d %s\n", len(snap.Events), len(snap.Backings), ingestDigest(t, snap))
	if collisions < 200 || checks < 20 {
		t.Fatalf("graph too sparse to prove anything: collisions=%d checks=%d", collisions, checks)
	}

	if *updateIngestGolden {
		if err := os.WriteFile(ingestGoldenPath, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(ingestGoldenPath)
	if err != nil {
		t.Fatal(err)
	}
	gotLines, wantLines := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		if i >= len(gotLines) || i >= len(wantLines) || gotLines[i] != wantLines[i] {
			t.Fatalf("first difference at line %d: got %q want %q", i+1, gotLines[min(i, len(gotLines)-1)], wantLines[min(i, len(wantLines)-1)])
		}
	}
}

// BenchmarkIngestCapturesBatch stages one poll's captures against a graph of
// a few thousand events; the store write is excluded by staging only.
func BenchmarkIngestCapturesBatch(b *testing.B) {
	for _, size := range []int{1, 25} {
		b.Run(fmt.Sprintf("batch=%d", size), func(b *testing.B) {
			ctx := context.Background()
			wm := ingestStore(b)
			g := ingestGen{rand.New(rand.NewSource(7))}
			seedIngestGraph(b, wm, g, 2000)
			base, err := wm.loadSnapshot(ctx)
			if err != nil {
				b.Fatal(err)
			}
			inputs := ingestBatch(g, 0, size)[:size]
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				snap := base.clone()
				b.StartTimer()
				benchStage(b, wm, snap, inputs)
			}
		})
	}
}

func benchStage(b *testing.B, wm *Store, snap *Snapshot, inputs []CaptureIngestInput) {
	index := newRegionIndex(snap, nil)
	index.fullScan = len(inputs) == 1
	batch := newCaptureCommitBatch()
	for _, in := range inputs {
		if _, err := stageCaptureIngest(wm, index, batch, in); err != nil {
			b.Fatal(err)
		}
	}
}
