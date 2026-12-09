package sourcegraph

// G1 step 1a, the premise of docs/design/graph-event-identity-2026-12-09.md
// (section 0.3, F2): only a capture THIS call created is reported in
// Captured; a Repeated capture is reported in Repeats and never in
// Captured, on both branches that can find an existing capture.
//
// Failure list (each says the change that makes the test fail):
//   P1 TestRepeatedOnTheLookupBranchIsNeverCaptured: append the item to
//      Captured on the lookup branch (captures.go, "GetObject ... err == nil").
//   P2 TestRepeatedOnTheLostRaceBranchIsNeverCaptured: append the item to
//      Captured in the `!created` branch of captures.go. The store's lookup
//      misses an object that exists, so the branch is reached every time
//      (a concurrent test reaches it only by chance).
//   P3 TestTheLostRaceFixtureReallyMissesTheLookup: the fixture itself; it
//      fails if the wrapper stops missing, so P2 cannot pass without
//      exercising the branch.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

// blindLookupStore is a memory store whose NEXT GetObject misses an existing
// object once blind is set (the WriteCaptures lookup); every later call, the
// re-read CreateObjectIfAbsent makes after a lost insert included, and
// InsertObjectIfAbsent, reaches the real store.
type blindLookupStore struct {
	*objectgraph.MemoryStore
	blind bool
}

func (s *blindLookupStore) GetObject(ctx context.Context, id string) (objectgraph.Object, error) {
	if s.blind {
		s.blind = false
		return objectgraph.Object{}, objectgraph.ErrNotFound
	}
	return s.MemoryStore.GetObject(ctx, id)
}

func onlyNewFixture(t *testing.T) (*objectgraph.Service, *blindLookupStore, []CaptureItem, CaptureWriteConfig) {
	t.Helper()
	store := &blindLookupStore{MemoryStore: objectgraph.NewMemoryStore()}
	graph := objectgraph.NewService(objectgraph.Config{Memory: store, Durable: store})
	t.Cleanup(func() { graph.Close() })
	fetched := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	items := feedItems(sources.Item{ID: "item-1", SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
		Title: "One", Body: "Body one", URL: "https://example.com/1", FetchedAt: fetched, Language: "en"})
	return graph, store, items, CaptureWriteConfig{OwnerID: "owner-1", ComputerID: "computer-1", Now: fetched}
}

func TestRepeatedOnTheLookupBranchIsNeverCaptured(t *testing.T) {
	ctx := context.Background()
	graph, _, items, cfg := onlyNewFixture(t)
	first, err := WriteCaptures(ctx, graph, memoryBodies{}, items, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if first.New != 1 || len(first.Captured) != 1 || len(first.Repeats) != 0 {
		t.Fatalf("first write = %+v, want one New, one Captured, no Repeats", first)
	}
	second, err := WriteCaptures(ctx, graph, memoryBodies{}, items, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if second.New != 0 || second.Repeated != 1 || len(second.Captured) != 0 || len(second.CaptureIDs) != 0 {
		t.Fatalf("second write = %+v, want one Repeated and nothing Captured", second)
	}
	if len(second.Repeats) != 1 || second.Repeats[0].CaptureID != first.Captured[0].CaptureID {
		t.Fatalf("Repeats = %+v, want the first write's capture", second.Repeats)
	}
}

func TestRepeatedOnTheLostRaceBranchIsNeverCaptured(t *testing.T) {
	ctx := context.Background()
	graph, store, items, cfg := onlyNewFixture(t)
	first, err := WriteCaptures(ctx, graph, memoryBodies{}, items, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.blind = true // the lookup misses; the insert finds the winner
	second, err := WriteCaptures(ctx, graph, memoryBodies{}, items, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if second.New != 0 || second.Repeated != 1 || len(second.Captured) != 0 || len(second.CaptureIDs) != 0 {
		t.Fatalf("lost-race write = %+v, want one Repeated and nothing Captured", second)
	}
	if len(second.Repeats) != 1 || second.Repeats[0].CaptureID != first.Captured[0].CaptureID {
		t.Fatalf("Repeats = %+v, want the winner's capture", second.Repeats)
	}
}

func TestTheLostRaceFixtureReallyMissesTheLookup(t *testing.T) {
	ctx := context.Background()
	graph, store, items, cfg := onlyNewFixture(t)
	first, err := WriteCaptures(ctx, graph, memoryBodies{}, items, cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := first.Captured[0].CaptureID
	if _, err := graph.GetObject(ctx, id); err != nil {
		t.Fatalf("object must exist before blinding: %v", err)
	}
	store.blind = true
	if _, err := graph.GetObject(ctx, id); !errors.Is(err, objectgraph.ErrNotFound) {
		t.Fatalf("blind lookup err = %v, want ErrNotFound", err)
	}
	if _, err := graph.GetObject(ctx, id); err != nil {
		t.Fatalf("only the first lookup misses: %v", err)
	}
	if _, err := store.MemoryStore.GetObject(ctx, id); err != nil {
		t.Fatalf("the object must still exist underneath: %v", err)
	}
}
