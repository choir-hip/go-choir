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
		case "choir.attribution", "choir.attribution_node":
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
	// The kinds are not registered in commit 1, so the rows go in by SQL, as
	// rows of a kind this binary does not know: the rolling-deploy case, an old
	// binary reading what a newer one wrote.
	put := func(kind objectgraph.ObjectKind, key string, body string) string {
		id := canonicalForTest(t, kind, labOwner, key)
		if _, err := l.store.corpus().ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by) VALUES (?, ?, ?, 'computer-paper', '', 'h', ?, '', ?, '{}', now(), now(), false, '')`,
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
		if err != nil || len(got) != want {
			t.Errorf("%s: %d rows, %v; want %d", kind, len(got), err, want)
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
		if len(edges) != 2 || kinds["relayed_by"] != 1 || kinds["published_by"] != 1 {
			t.Errorf("edges from %s = %+v, want exactly one relayed_by and one published_by", capID, kinds)
		}
	}

	// The account purge reads the new kinds as rows nobody decided about and
	// removes none of them (commit 2 adds the purge step).
	c2, err := l.svc.PurgeAccountData(ctx, labOwner, nil, acctOld, acctNow)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if c2.RemainingByKind["choir.attribution"] != 3 || c2.RemainingByKind["choir.attribution_node"] != 2 {
		t.Errorf("remaining by kind = %+v, want the 3 resolutions and 2 nodes still present", c2.RemainingByKind)
	}
	if c2.Undecided["choir.attribution"] != 3 || c2.Undecided["choir.attribution_node"] != 2 {
		t.Errorf("undecided = %+v, want the new kinds named", c2.Undecided)
	}
}
