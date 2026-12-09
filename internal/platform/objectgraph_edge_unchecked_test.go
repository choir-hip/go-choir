package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for the two graph-store methods G2a commit 1 adds, nothing
// calling them yet (docs/design/graph-attribution-edges-2026-12-09.md
// sections 3, 6, 8 tests 14 and 15). Postgres-backed: SQLStore and the
// memory store are not the corpus store. Each clause names the change that
// turns its test red.
//
//  P1 PutEdgeUnchecked called twice leaves one row and the FIRST created_at:
//     the insert becomes the upsert (DO UPDATE) or Service.PutEdge is used.
//     TestPutEdgeUncheckedTwiceLeavesOneRowAndTheFirstCreatedAt.
//  P2 It reads an end: an edge whose ends are absent is refused.
//     TestPutEdgeUncheckedReadsNeitherEnd.
//  P3 It accepts an empty or non-canonical from or to id, an unregistered
//     edge kind or a zero time, or writes before refusing.
//     TestPutEdgeUncheckedRefusesAndWritesNothing.
//  P4 It picks its store by the from-object's kind (needing the object) and so
//     writes to the memory store: with a from-object registered as a memory
//     kind the row must still land in s.durable.
//     TestPutEdgeUncheckedWritesThroughDurableWhateverTheFromKind.
//  P5 A durable store that cannot insert-if-absent is used by falling back to
//     the upsert. TestPutEdgeUncheckedRefusesAStoreThatCannotInsertOnly.
//  P6 DeleteEdgesFrom drops the kind filter (deletes cites_capture too), the
//     from filter (deletes another object's edges), or the chunking is off by
//     one at 500 (the 501st id is skipped or the call fails): 501 ids.
//     TestDeleteEdgesFromRemovesOnlyTheNamedKindsFromTheNamedIdsAcrossAChunk.
//  P8 DeleteEdgesFrom deletes an edge leaving another owner's object, or
//     accepts a malformed id or an empty owner, or deletes part of a call that
//     it then refuses (og_edges has no owner column: the owner is the one
//     embedded in the from id, checked for every id before any delete).
//     TestDeleteEdgesFromRefusesAnotherOwnersIdAndDeletesNothing.
//  P7 DeleteEdgesFrom with no kinds deletes everything or errors late; with no
//     ids deletes anything. TestDeleteEdgesFromRefusesNoKindsAndIgnoresNoIds.

func newUncheckedService(t *testing.T) (*objectgraph.Service, *ObjectGraphStore) {
	t.Helper()
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	return objectgraph.NewService(objectgraph.Config{Durable: og}), og
}

func canonicalForTest(t *testing.T, kind objectgraph.ObjectKind, owner, key string) string {
	t.Helper()
	id, err := objectgraph.BuildCanonicalID(kind, owner, objectgraph.StableSuffixFromKey(key))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func edgesOf(t *testing.T, og *ObjectGraphStore, from string) []objectgraph.Edge {
	t.Helper()
	edges, err := og.ListEdges(context.Background(), objectgraph.EdgeFilter{FromID: from, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return edges
}

func TestPutEdgeUncheckedTwiceLeavesOneRowAndTheFirstCreatedAt(t *testing.T) {
	svc, og := newUncheckedService(t)
	ctx := context.Background()
	from := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "cap-1")
	to := canonicalForTest(t, "choir.attribution_node", "owner-1", "publisher:example.com")
	first := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := svc.PutEdgeUnchecked(ctx, from, to, "published_by", first); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := svc.PutEdgeUnchecked(ctx, from, to, "published_by", first.Add(time.Hour)); err != nil {
		t.Fatalf("second: %v", err)
	}
	edges := edgesOf(t, og, from)
	if len(edges) != 1 {
		t.Fatalf("%d edges after two calls, want 1: %+v", len(edges), edges)
	}
	e := edges[0]
	if !e.CreatedAt.Equal(first) {
		t.Errorf("created_at = %v, want the first call's %v", e.CreatedAt, first)
	}
	wantID, _ := objectgraph.BuildEdgeID(from, to, "published_by", json.RawMessage(`{}`))
	if e.EdgeID != wantID || e.FromID != from || e.ToID != to || e.Kind != "published_by" || e.Tombstone {
		t.Errorf("edge = %+v, want id %s", e, wantID)
	}
	if strings.TrimSpace(string(e.Metadata)) != "{}" {
		t.Errorf("metadata = %s, want {} (the edge carries no basis of its own)", e.Metadata)
	}
}

func TestPutEdgeUncheckedReadsNeitherEnd(t *testing.T) {
	svc, og := newUncheckedService(t)
	ctx := context.Background()
	from := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "absent-capture")
	to := canonicalForTest(t, "choir.attribution_node", "owner-1", "source:rss:absent")
	// The checked path refuses these absent ends; the unchecked one must not.
	if _, err := svc.PutEdge(ctx, from, to, "relayed_by", nil); err == nil {
		t.Fatal("Service.PutEdge accepted absent ends; the contrast of this test is gone")
	}
	if err := svc.PutEdgeUnchecked(ctx, from, to, "relayed_by", time.Now().UTC()); err != nil {
		t.Fatalf("unchecked with absent ends: %v", err)
	}
	if n := len(edgesOf(t, og, from)); n != 1 {
		t.Fatalf("%d edges, want 1", n)
	}
}

func TestPutEdgeUncheckedRefusesAndWritesNothing(t *testing.T) {
	svc, _ := newUncheckedService(t)
	ctx := context.Background()
	good := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "cap-1")
	now := time.Now().UTC()
	for name, c := range map[string]struct {
		from, to string
		kind     objectgraph.EdgeKind
		at       time.Time
	}{
		"empty from":            {"", good, "relayed_by", now},
		"empty to":              {good, "", "relayed_by", now},
		"non-canonical from":    {"not-an-id", good, "relayed_by", now},
		"non-canonical to":      {good, "obj:too:few", "relayed_by", now},
		"wrong prefix":          {"xxx:choir.web_capture:b3duZXItMQ:key-a", good, "relayed_by", now},
		"unregistered edge":     {good, good, "not_a_registered_edge", now},
		"empty edge kind":       {good, good, "", now},
		"zero created_at":       {good, good, "relayed_by", time.Time{}},
		"from has an empty sfx": {"obj:choir.web_capture:b3duZXItMQ:", good, "relayed_by", now},
	} {
		if err := svc.PutEdgeUnchecked(ctx, c.from, c.to, c.kind, c.at); err == nil {
			t.Errorf("%s: no refusal", name)
		}
	}
	// None of the refusals wrote.
	if n := edgeRowCount(t, svc); n != 0 {
		t.Errorf("%d rows after refusals, want 0", n)
	}
}

// edgeRowCount counts every live edge through the service's own listing.
func edgeRowCount(t *testing.T, svc *objectgraph.Service) int {
	t.Helper()
	edges, err := svc.ListEdges(context.Background(), objectgraph.EdgeFilter{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return len(edges)
}

func TestPutEdgeUncheckedWritesThroughDurableWhateverTheFromKind(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	mem := objectgraph.NewMemoryStore()
	reg := objectgraph.NewRegistry()
	// A kind the registry says lives in the memory store: PutEdge would pick it
	// by the from-object's kind.
	reg.RegisterKind(objectgraph.KindRegistration{Kind: "choir.source_entity", Store: objectgraph.StoreTypeMemory, IdentityMode: objectgraph.IdentityExternalKey})
	reg.RegisterEdge(objectgraph.EdgeRegistration{Kind: "relayed_by"})
	svc := objectgraph.NewService(objectgraph.Config{Registry: reg, Memory: mem, Durable: og})
	ctx := context.Background()
	obj, err := svc.CreateObject(ctx, objectgraph.CreateObjectRequest{Kind: "choir.source_entity", OwnerID: "owner-1", IdentityKey: "k1", Body: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	to := canonicalForTest(t, "choir.source_entity", "owner-1", "k2")
	if err := svc.PutEdgeUnchecked(ctx, obj.CanonicalID, to, "relayed_by", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if n := len(edgesOf(t, og, obj.CanonicalID)); n != 1 {
		t.Errorf("durable store holds %d edges, want 1", n)
	}
	if got, _ := mem.ListEdges(ctx, objectgraph.EdgeFilter{FromID: obj.CanonicalID}); len(got) != 0 {
		t.Errorf("the memory store holds %d edges, want 0 (routed by the from-object's kind)", len(got))
	}
}

func TestPutEdgeUncheckedRefusesAStoreThatCannotInsertOnly(t *testing.T) {
	svc := objectgraph.NewService(objectgraph.Config{}) // durable is the memory store
	from := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "cap-1")
	err := svc.PutEdgeUnchecked(context.Background(), from, from, "relayed_by", time.Now().UTC())
	if err == nil {
		t.Fatal("a store with no insert-if-absent was written by the upsert")
	}
	if n := edgeRowCount(t, svc); n != 0 {
		t.Fatalf("%d edges written", n)
	}
}

func TestDeleteEdgesFromRemovesOnlyTheNamedKindsFromTheNamedIdsAcrossAChunk(t *testing.T) {
	svc, og := newUncheckedService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const n = 501 // one past the chunk of 500
	froms := make([]string, n)
	node := canonicalForTest(t, "choir.attribution_node", "owner-1", "publisher:example.com")
	for i := range froms {
		froms[i] = canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", fmt.Sprintf("cap-%d", i))
		for _, kind := range []objectgraph.EdgeKind{"relayed_by", "published_by", "cites_capture"} {
			if err := svc.PutEdgeUnchecked(ctx, froms[i], node, kind, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	// An id outside the list, with the same kinds: must survive.
	other := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "not-listed")
	for _, kind := range []objectgraph.EdgeKind{"relayed_by", "published_by"} {
		if err := svc.PutEdgeUnchecked(ctx, other, node, kind, now); err != nil {
			t.Fatal(err)
		}
	}
	got, err := og.DeleteEdgesFrom(ctx, "owner-1", froms, []objectgraph.EdgeKind{"relayed_by", "published_by"})
	if err != nil {
		t.Fatal(err)
	}
	if got != 2*n {
		t.Fatalf("deleted %d, want %d", got, 2*n)
	}
	for _, i := range []int{0, 499, 500} {
		left := edgesOf(t, og, froms[i])
		if len(left) != 1 || left[0].Kind != "cites_capture" {
			t.Errorf("id %d keeps %+v, want only its cites_capture", i, left)
		}
	}
	if left := edgesOf(t, og, other); len(left) != 2 {
		t.Errorf("an id not named lost edges: %d left, want 2", len(left))
	}
	// A second call finds nothing.
	if again, err := og.DeleteEdgesFrom(ctx, "owner-1", froms, []objectgraph.EdgeKind{"relayed_by", "published_by"}); err != nil || again != 0 {
		t.Errorf("repeat = %d, %v; want 0, nil", again, err)
	}
}

func TestDeleteEdgesFromRefusesNoKindsAndIgnoresNoIds(t *testing.T) {
	svc, og := newUncheckedService(t)
	ctx := context.Background()
	from := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "cap-1")
	if err := svc.PutEdgeUnchecked(ctx, from, from, "relayed_by", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := og.DeleteEdgesFrom(ctx, "owner-1", []string{from}, nil); err == nil {
		t.Error("no kinds: no refusal")
	}
	if n, err := og.DeleteEdgesFrom(ctx, "owner-1", nil, []objectgraph.EdgeKind{"relayed_by"}); err != nil || n != 0 {
		t.Errorf("no ids = %d, %v; want 0, nil", n, err)
	}
	if left := edgesOf(t, og, from); len(left) != 1 {
		t.Errorf("%d edges left, want 1", len(left))
	}
}

func TestDeleteEdgesFromRefusesAnotherOwnersIdAndDeletesNothing(t *testing.T) {
	svc, og := newUncheckedService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	node := canonicalForTest(t, "choir.attribution_node", "owner-1", "publisher:example.com")
	mine := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-1", "mine")
	theirs := canonicalForTest(t, objectgraph.WebCaptureObjectKind, "owner-2", "theirs")
	for _, from := range []string{mine, theirs} {
		if err := svc.PutEdgeUnchecked(ctx, from, node, "published_by", now); err != nil {
			t.Fatal(err)
		}
	}
	kinds := []objectgraph.EdgeKind{"published_by"}
	// One id of another owner among the listed: the whole call is refused and
	// nothing is deleted, not even the owner's own listed edge.
	if n, err := og.DeleteEdgesFrom(ctx, "owner-1", []string{mine, theirs}, kinds); err == nil || n != 0 {
		t.Fatalf("mixed owners = %d, %v; want a refusal and 0", n, err)
	}
	for _, from := range []string{mine, theirs} {
		if got := edgesOf(t, og, from); len(got) != 1 {
			t.Errorf("%s keeps %d edges, want 1 after a refused call", from, len(got))
		}
	}
	for name, c := range map[string]struct {
		owner string
		ids   []string
	}{"empty owner": {"", []string{mine}}, "malformed id": {"owner-1", []string{"not-an-id"}}, "empty id": {"owner-1", []string{""}}} {
		if _, err := og.DeleteEdgesFrom(ctx, c.owner, c.ids, kinds); err == nil {
			t.Errorf("%s: no refusal", name)
		}
	}
	// The owner's own id deletes its own edge and not the other owner's.
	if n, err := og.DeleteEdgesFrom(ctx, "owner-1", []string{mine}, kinds); err != nil || n != 1 {
		t.Fatalf("own id = %d, %v; want 1", n, err)
	}
	if got := edgesOf(t, og, theirs); len(got) != 1 {
		t.Errorf("the other owner's edge was deleted")
	}
}
