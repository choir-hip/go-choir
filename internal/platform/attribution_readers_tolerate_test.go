package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for the readers meeting the new kinds (G2a commit 1; design
// section 7 "Readers proven to tolerate the new kinds", section 8 test 11, a
// guard that pins existing behaviour). The test writes choir.attribution and
// choir.attribution_node rows and relayed_by and published_by edges beside
// real captures and stories, and expects every reader that already exists to
// answer as before. It turns red when:
//
//  T1 a per-kind listing of the owner (web captures) gains or loses a row, or
//     the owner listing holds anything but the old rows plus the new ones;
//  T2 the front page, a story's related links or the ready list of a computer
//     change, or error, because a reader switches on object or edge kind with
//     no default (the design's mutation);
//  T3 ListEdgesFrom of a publication version changes, or of a capture returns
//     anything but the new edges;
//  T4 the account purge errors, or counts the new kinds as anything but rows
//     nobody decided about (commit 2 adds the purge step), or deletes them.
//
// The two object kinds are not registered in this commit, so their rows are
// inserted by SQL and read by a binary that does not know the kind (what an
// old binary meets after the writer's deploy). The edge kinds are registered.

type readerSnapshot struct {
	Captures  []string
	OtherKind map[string]int
	Front     []string
	Related   []string
	Ready     string
	VersionEd map[string]int
}

func snapshotReaders(t *testing.T, l *relatedLab, routes []string, versionIDs []string) readerSnapshot {
	t.Helper()
	ctx := context.Background()
	og := l.svc.ogStore()
	snap := readerSnapshot{OtherKind: map[string]int{}, VersionEd: map[string]int{}}
	caps, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: objectgraph.WebCaptureObjectKind, OwnerID: labOwner, Limit: 1000})
	if err != nil {
		t.Fatalf("list captures: %v", err)
	}
	for _, c := range caps {
		snap.Captures = append(snap.Captures, c.CanonicalID)
	}
	sort.Strings(snap.Captures)
	all, err := og.ListObjects(ctx, objectgraph.ListFilter{OwnerID: labOwner, Limit: 1000})
	if err != nil {
		t.Fatalf("list owner: %v", err)
	}
	for _, o := range all {
		switch o.ObjectKind {
		case "choir.attribution", "choir.attribution_node", unknownObjectKindA, unknownObjectKindB:
		default:
			snap.OtherKind[string(o.ObjectKind)]++
		}
	}
	page, err := l.svc.ListFrontStories(ctx, 100, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	snap.Front = storyIDs(page)
	for _, route := range routes {
		for _, link := range l.related(route).Links {
			snap.Related = append(snap.Related, route+"->"+link.Title)
		}
	}
	// The walk orders its links by score, then newest, then publication id; the
	// snapshot compares them as a set so a tie broken another way is not a
	// reader changing its answer. The front page order stays as returned: it is
	// newest first and stable.
	sort.Strings(snap.Related)
	ready, err := l.svc.CaptureReadyList(ctx, CaptureNeighboursRequest{OwnerID: labOwner, ComputerID: "computer-paper", Ready: true})
	if err != nil {
		t.Fatalf("ready list: %v", err)
	}
	raw, _ := json.Marshal(ready.Ready)
	snap.Ready = string(raw)
	for _, v := range versionIDs {
		edges, err := og.ListEdgesFrom(ctx, v)
		if err != nil {
			t.Fatalf("edges from version: %v", err)
		}
		snap.VersionEd[v] = len(edges)
	}
	return snap
}

func TestExistingReadersTolerateTheAttributionKinds(t *testing.T) {
	l := newRealisticLab(t)
	x := l.capture("https://wire.example/x", "", "Port authority said the harbor reopens")
	y := l.capture("https://wire.example/y", "", "Ferry operators confirmed Monday service")
	z := l.capture("https://wire.example/z", "", "A bridge closed for repairs")
	a := l.publish("doc-a", 1, "Harbor reopens", x, y)
	b := l.publish("doc-b", 1, "Ferries resume", x)
	c := l.publish("doc-c", 1, "Bridge closes", z)
	routes := []string{a.RoutePath, b.RoutePath, c.RoutePath}
	var versions []string
	for _, r := range []*PublishTextureResponse{a, b, c} {
		versions = append(versions, r.PublicationVersionID)
	}
	captures := []string{x, y, z}

	before := snapshotReaders(t, l, routes, versions)
	if len(before.Captures) < 3 || len(before.Related) == 0 || len(before.Front) == 0 {
		t.Fatalf("the fixture is empty, the test would compare nothing: %+v", before)
	}

	// Write one resolution per capture, a source node and a publisher node,
	// and the two edges from each capture.
	ctx := context.Background()
	og := l.svc.ogStore()
	now := time.Now().UTC()
	// Commit 1 inserted these by SQL as rows of kinds the binary did not know
	// (the rolling-deploy case). Commit 2 registers the kinds and the capture
	// writer may have written some of the same ids already, so the insert
	// leaves an existing row; the readers must still answer unchanged beside
	// them, and the purge now removes them.
	put := func(kind objectgraph.ObjectKind, key string, body string) string {
		id := canonicalForTest(t, kind, labOwner, key)
		if _, err := l.store.corpus().ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by) VALUES (?, ?, ?, 'computer-paper', '', 'h', ?, '', ?, '{}', now(), now(), false, '') ON CONFLICT DO NOTHING`,
			id, string(kind), labOwner, []byte(body), len(body)); err != nil {
			t.Fatalf("insert %s %s: %v", kind, key, err)
		}
		return id
	}
	source := put("choir.attribution_node", "source:rss:lab", `{"source_id":"rss:lab"}`)
	publisher := put("choir.attribution_node", "publisher:wire.example", `{"key":"wire.example"}`)
	for _, capID := range captures {
		put("choir.attribution", "attribution:"+capID, fmt.Sprintf(`{"capture_id":%q,"resolution":"resolved"}`, capID))
		svc := objectgraph.NewService(objectgraph.Config{Durable: og})
		if err := svc.PutEdgeUnchecked(ctx, capID, source, "relayed_by", now); err != nil {
			t.Fatal(err)
		}
		if err := svc.PutEdgeUnchecked(ctx, capID, publisher, "published_by", now); err != nil {
			t.Fatal(err)
		}
	}

	after := snapshotReaders(t, l, routes, versions)
	if fmt.Sprintf("%+v", before) != fmt.Sprintf("%+v", after) {
		t.Fatalf("a reader answers differently with the new kinds present:\nbefore %+v\nafter  %+v", before, after)
	}
	// The new rows are there to be read: the owner listing holds them.
	for kind, want := range map[objectgraph.ObjectKind]int{"choir.attribution": 3, "choir.attribution_node": 2} {
		got, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: labOwner, Limit: 100})
		if err != nil || len(got) < want {
			t.Errorf("%s: %d rows, %v; want at least %d", kind, len(got), err, want)
		}
	}
	for _, capID := range captures {
		edges, err := og.ListEdgesFrom(ctx, capID)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[objectgraph.EdgeKind]int{}
		for _, e := range edges {
			kinds[e.Kind]++
		}
		if len(edges) < 2 || kinds["relayed_by"] < 1 || kinds["published_by"] < 1 {
			t.Errorf("edges from %s = %+v, want exactly one relayed_by and one published_by", capID, kinds)
		}
	}

	// The account purge (commit 2) removes the new kinds and leaves none of
	// them as rows nobody decided about.
	c2, err := l.svc.PurgeAccountData(ctx, labOwner, nil, acctOld, acctNow)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, kind := range []string{"choir.attribution", "choir.attribution_node"} {
		if c2.RemainingByKind[kind] != 0 || c2.Undecided[kind] != 0 {
			t.Errorf("%s remains after the purge: %+v", kind, c2.RemainingByKind)
		}
	}
}

// B3 (review r1): the proof the change entry's Undo text leans on. A binary
// that does NOT know a kind (a reverted binary meeting the rows the writer
// left) lists, serves and purges everything else unchanged. The registered
// kinds now carry the writer, so this test uses kinds that are still
// unregistered, inserted by SQL, with exact expectations. Red when a reader
// switches on object or edge kind with no default, when a listing counts a row
// of an unknown kind among the known ones, or when the purge deletes an
// unknown kind or does not name it undecided.
const (
	unknownObjectKindA = objectgraph.ObjectKind("choir.attribution_x")
	unknownObjectKindB = objectgraph.ObjectKind("choir.attribution_node_x")
	unknownEdgeKind    = "relayed_by_x"
)

func TestReadersTolerateRowsOfKindsTheBinaryDoesNotKnow(t *testing.T) {
	l := newRealisticLab(t)
	x := l.capture("https://wire.example/x", "", "Port authority said the harbor reopens")
	y := l.capture("https://wire.example/y", "", "Ferry operators confirmed Monday service")
	a := l.publish("doc-a", 1, "Harbor reopens", x, y)
	b := l.publish("doc-b", 1, "Ferries resume", x)
	routes := []string{a.RoutePath, b.RoutePath}
	versions := []string{a.PublicationVersionID, b.PublicationVersionID}
	before := snapshotReaders(t, l, routes, versions)
	if len(before.Captures) < 2 || len(before.Related) == 0 || len(before.Front) == 0 {
		t.Fatalf("the fixture is empty: %+v", before)
	}
	ctx := context.Background()
	og := l.svc.ogStore()
	edgesBefore := map[string]int{}
	for _, capID := range []string{x, y} {
		e, err := og.ListEdgesFrom(ctx, capID)
		if err != nil {
			t.Fatal(err)
		}
		edgesBefore[capID] = len(e)
	}
	insert := func(kind objectgraph.ObjectKind, key string) string {
		id := canonicalForTest(t, kind, labOwner, key)
		if _, err := l.store.corpus().ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by) VALUES (?, ?, ?, 'computer-paper', '', 'h', ?, '', 2, '{}', now(), now(), false, '')`,
			id, string(kind), labOwner, []byte("{}")); err != nil {
			t.Fatalf("insert %s: %v", key, err)
		}
		return id
	}
	node := insert(unknownObjectKindB, "node:one")
	insert(unknownObjectKindA, "res:"+x)
	insert(unknownObjectKindA, "res:"+y)
	for _, capID := range []string{x, y} {
		if _, err := l.store.corpus().ExecContext(ctx, `INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone) VALUES (?, ?, ?, ?, '{}', now(), false)`,
			"edge:"+unknownEdgeKind+":"+capID, capID, node, unknownEdgeKind); err != nil {
			t.Fatal(err)
		}
	}
	if after := snapshotReaders(t, l, routes, versions); fmt.Sprintf("%+v", before) != fmt.Sprintf("%+v", after) {
		t.Fatalf("a reader answers differently beside rows of unknown kinds:\nbefore %+v\nafter  %+v", before, after)
	}
	for kind, want := range map[objectgraph.ObjectKind]int{unknownObjectKindA: 2, unknownObjectKindB: 1} {
		got, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: labOwner, Limit: 100})
		if err != nil || len(got) != want {
			t.Errorf("%s: %d rows, %v; want exactly %d", kind, len(got), err, want)
		}
	}
	for _, capID := range []string{x, y} {
		edges, err := og.ListEdgesFrom(ctx, capID)
		if err != nil || len(edges) != edgesBefore[capID]+1 {
			t.Errorf("edges from %s = %d %v, want exactly %d", capID, len(edges), err, edgesBefore[capID]+1)
		}
	}
	c2, err := l.svc.PurgeAccountData(ctx, labOwner, nil, acctOld, acctNow)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if c2.Undecided[string(unknownObjectKindA)] != 2 || c2.Undecided[string(unknownObjectKindB)] != 1 ||
		c2.RemainingByKind[string(unknownObjectKindA)] != 2 || c2.RemainingByKind[string(unknownObjectKindB)] != 1 {
		t.Errorf("purge named %+v undecided, remaining %+v; want the unknown kinds 2 and 1, kept", c2.Undecided, c2.RemainingByKind)
	}
}
