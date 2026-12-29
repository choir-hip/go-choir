package editorial

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/isolatedmigration"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// Failure list, written before implementation of the production-backed
// editorial replay:
//   - rank by a hand-written toy score instead of calling frontrank.RankScored
//     on production FrontStory-shaped rows;
//   - drop a publication (merged, private, withdrawn, owner/opinion, tombstoned,
//     missing, no versions, owner-not-allowed) without an explicit exclusion;
//   - emit routes or revision identities that differ from the production
//     publication manifest/version metadata (latest revision by number, not by
//     arrival order);
//   - confuse explicit zero prominence with absent prominence, or let an old
//     revision inherit a later revision's forecast;
//   - read wall time in the reducer/witness or ignore forecast expiry,
//     settlement time or supersession at the explicit clock;
//   - accept a stale cursor or changed source epoch, or leave partial events
//     and publication state after a failed/conflicting Apply;
//   - produce different witnesses for out-of-order incremental Apply, full
//     reconstruction and an isolated migrated copy, or fail to roll back to
//     exact original bytes.

func testClock(sec int) time.Time { return time.Date(2026, 12, 27, 12, 0, sec, 0, time.UTC) }
func floatPtr(v float64) *float64 { return &v }

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func publicationObject(t *testing.T, canonicalID, pubID, docID string, meta map[string]any, at time.Time, tombstone bool) objectgraph.Object {
	t.Helper()
	base := map[string]any{
		"publication_id": pubID, "title": "Story " + pubID, "state": "published",
		"route_path": "/pub/texture/" + pubID, "publish_mode": "auto", "owner_id": "paper-owner",
		"source_doc_id": docID, "front_updated_at": at.Format(time.RFC3339Nano),
	}
	for k, v := range meta {
		base[k] = v
	}
	metaRaw := mustRaw(t, base)
	bodyRaw := mustRaw(t, map[string]any{"publication_id": pubID, "title": base["title"], "state": base["state"], "route_path": base["route_path"]})
	return objectgraph.Object{
		CanonicalID: canonicalID, ObjectKind: "choir.publication", OwnerID: "paper-owner",
		ComputerID: "computer-paper", ContentHash: shaHex(metaRaw), Body: bodyRaw, Metadata: metaRaw,
		CreatedAt: at, UpdatedAt: at, Tombstone: tombstone,
	}
}

func versionIDFor(pubID string, rev int) string { return fmt.Sprintf("%s-v%d", pubID, rev) }
func versionCanonical(pubCanonical string, rev int) string {
	return pubCanonical + ":version:" + fmt.Sprintf("%d", rev)
}
func manifestCanonical(versionCanonical string) string { return versionCanonical + ":manifest" }

func versionAndManifest(t *testing.T, pubCanonical, pubID, docID string, rev int, title string, prominence *float64, accessPolicy map[string]any, at time.Time, words string) (objectgraph.Object, objectgraph.Object, objectgraph.Object) {
	t.Helper()
	verCID := versionCanonical(pubCanonical, rev)
	manCID := manifestCanonical(verCID)
	vid := versionIDFor(pubID, rev)
	route := "/pub/texture/" + pubID
	permalink := fmt.Sprintf("%s/v%d", route, rev)
	if accessPolicy == nil {
		accessPolicy = map[string]any{"visibility": "public", "route": "public"}
	}
	bodyDoc := mustRaw(t, map[string]any{
		"schema": "choir.texture_doc.v1",
		"doc": map[string]any{"type": "doc", "attrs": map[string]any{"id": docID}, "content": []any{
			map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "p1"}, "content": []any{
				map[string]any{"type": "text", "text": words},
			}},
		}},
	})
	manifest := map[string]any{
		"schema": "choir.platform.publication_version_manifest.v1", "subject_kind": "publication_version",
		"publication_id": pubID, "publication_version_id": vid, "revision": rev,
		"route_path": route, "permalink_path": permalink, "title": title,
		"content_hash": "content-" + vid, "body_doc": bodyDoc, "access_policy": accessPolicy,
		"anchors": []any{
			map[string]any{"anchor_id": "a1", "source_entity_id": "se1", "relation": "cites", "ref": map[string]any{"doc": "c1"}},
			map[string]any{"anchor_id": "a2", "source_entity_id": "se2", "relation": "cites", "ref": map[string]any{"doc": "c2"}},
		},
	}
	if prominence != nil {
		manifest["prominence"] = *prominence
	}
	manObj := objectgraph.Object{
		CanonicalID: manCID, ObjectKind: "choir.artifact_manifest", OwnerID: "paper-owner",
		ComputerID: "computer-paper", ContentHash: shaHex(mustRaw(t, manifest)), Body: mustRaw(t, manifest),
		Metadata:  mustRaw(t, map[string]any{"subject_kind": "publication_version", "subject_id": vid}),
		CreatedAt: at, UpdatedAt: at,
	}
	versionMeta := map[string]any{
		"edition_label": fmt.Sprintf("v%d", rev), "revision": rev, "publication_id": pubID,
		"publication_version_id": vid, "source_doc_id": docID,
		"source_revision_id": fmt.Sprintf("%s-rev-%d", docID, rev), "source_revision_hash": "src-" + vid,
		"artifact_manifest_id": manCID, "manifest_hash": shaHex(manObj.Body), "route_path": route,
		"permalink_path": permalink, "published_at": at.Format(time.RFC3339Nano),
	}
	if rev > 1 {
		versionMeta["supersedes_version_id"] = versionIDFor(pubID, rev-1)
	}
	verObj := objectgraph.Object{
		CanonicalID: verCID, ObjectKind: "choir.publication_version", OwnerID: "paper-owner",
		ComputerID: "computer-paper", VersionID: vid, ContentHash: "content-" + vid,
		Body: mustRaw(t, map[string]any{"revision": rev}), Metadata: mustRaw(t, versionMeta),
		CreatedAt: at, UpdatedAt: at,
	}
	edgeVersion := objectgraph.Edge{
		EdgeID: pubCanonical + "->" + verCID, FromID: pubCanonical, ToID: verCID, Kind: "has_version",
		Metadata: mustRaw(t, map[string]any{"revision": rev}), CreatedAt: at,
	}
	edgeManifest := objectgraph.Edge{
		EdgeID: verCID + "->" + manCID, FromID: verCID, ToID: manCID, Kind: "has_manifest",
		Metadata: mustRaw(t, map[string]any{}), CreatedAt: at,
	}
	_ = verObj
	return verObj, manObj, combineEdges(edgeVersion, edgeManifest)
}

// combineEdges packs edges into a marker Object whose Body is unused; the
// helper is never passed as an object op, only via eventOps.
func combineEdges(edges ...objectgraph.Edge) objectgraph.Object {
	raw, _ := json.Marshal(edges)
	return objectgraph.Object{CanonicalID: "edges", ObjectKind: "test.edges", Body: raw}
}

func decodeCombinedEdges(t *testing.T, o objectgraph.Object) []objectgraph.Edge {
	t.Helper()
	if o.ObjectKind != "test.edges" {
		t.Fatal("not an edge bundle")
	}
	var edges []objectgraph.Edge
	if err := json.Unmarshal(o.Body, &edges); err != nil {
		t.Fatal(err)
	}
	return edges
}

func makeEvent(t *testing.T, seq uint64, eventID string, at time.Time, objs ...objectgraph.Object) Event {
	t.Helper()
	var ops []computerevent.ProjectionOp
	for _, obj := range objs {
		if obj.ObjectKind == "test.edges" {
			for _, edge := range decodeCombinedEdges(t, obj) {
				ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObjectEdge, CanonicalID: edge.EdgeID, Body: mustRaw(t, edge)})
			}
			continue
		}
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: mustRaw(t, obj)})
	}
	batch := computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: "computer-paper", EventID: eventID, Ops: ops,
	}
	ev, err := DecodeProjectionEvent(seq, eventID, "", at, mustRaw(t, batch))
	if err != nil {
		t.Fatalf("event %s: %v", eventID, err)
	}
	return ev
}

func publishStep(t *testing.T, seq uint64, eventID, pubID, docID string, rev int, title string, prominence *float64, meta map[string]any, accessPolicy map[string]any, at time.Time, words string) Event {
	t.Helper()
	pubCanonical := "obj:choir.publication:paper-owner:" + pubID
	pubObj := publicationObject(t, pubCanonical, pubID, docID, meta, at, false)
	verObj, manObj, edgeBundle := versionAndManifest(t, pubCanonical, pubID, docID, rev, title, prominence, accessPolicy, at, words)
	return makeEvent(t, seq, eventID, at, pubObj, verObj, manObj, edgeBundle)
}

func wmEventObject(t *testing.T, docID, revisionID string, horizonHours int, probability float64, supersedes string, createdAt time.Time) objectgraph.Object {
	t.Helper()
	claim := map[string]any{
		"probability": probability, "horizon": createdAt.Add(time.Duration(horizonHours) * time.Hour).Format(time.RFC3339Nano),
		"grace_buffer": int64(15 * time.Minute), "target_kind": "prominence", "summary": "forecast",
	}
	ev := map[string]any{
		"envelope": map[string]any{
			"id":               fmt.Sprintf("wm:prominence:%s:%s:%dh", docID, revisionID, horizonHours),
			"author_entity_id": "desk:texture:doc-" + docID, "stroke": "forecast", "tense": "forecast",
			"created_at":          createdAt.UTC().Format(time.RFC3339Nano),
			"horizon":             createdAt.Add(time.Duration(horizonHours) * time.Hour).UTC().Format(time.RFC3339Nano),
			"grace_buffer":        int64(15 * time.Minute),
			"topic_tags":          []string{"prominence", "doc:" + docID, fmt.Sprintf("horizon:%dh", horizonHours), "tense:forecast", "prominence_value:declared"},
			"supersedes_event_id": supersedes,
		},
		"payload": map[string]any{"claim": claim},
	}
	id := ev["envelope"].(map[string]any)["id"].(string)
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_event:paper-owner:" + id, ObjectKind: "choir.wm_event",
		OwnerID: "paper-owner", ComputerID: "computer-paper",
		ContentHash: shaHex(mustRaw(t, ev)), Body: mustRaw(t, ev),
		Metadata: mustRaw(t, map[string]any{"wm_id": id}), CreatedAt: createdAt, UpdatedAt: createdAt,
	}
}

func wmSettlementObject(t *testing.T, forecastID string, verdict string, settledAt time.Time) objectgraph.Object {
	t.Helper()
	body := map[string]any{
		"forecast_event_id": forecastID, "horizon": settledAt.Add(-time.Hour).UTC().Format(time.RFC3339Nano),
		"grace_buffer": int64(15 * time.Minute), "settled_at": settledAt.UTC().Format(time.RFC3339Nano),
		"verdict": verdict, "should_wake": false,
	}
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_settlement:paper-owner:" + forecastID, ObjectKind: "choir.wm_settlement",
		OwnerID: "paper-owner", ComputerID: "computer-paper",
		ContentHash: shaHex(mustRaw(t, body)), Body: mustRaw(t, body),
		Metadata: mustRaw(t, map[string]any{"wm_id": forecastID}), CreatedAt: settledAt, UpdatedAt: settledAt,
	}
}

func wmCitationObject(t *testing.T, fromID, toID, kind string, at time.Time) objectgraph.Object {
	t.Helper()
	body := map[string]any{"from_event_id": fromID, "to_event_id": toID, "kind": kind, "created_at": at.UTC().Format(time.RFC3339Nano)}
	return objectgraph.Object{
		CanonicalID: "obj:choir.wm_citation:paper-owner:" + fromID + ":" + toID, ObjectKind: "choir.wm_citation",
		OwnerID: "paper-owner", ComputerID: "computer-paper",
		ContentHash: shaHex(mustRaw(t, body)), Body: mustRaw(t, body),
		Metadata: mustRaw(t, map[string]any{"citation_kind": kind}), CreatedAt: at, UpdatedAt: at,
	}
}

func TestIncrementalOutOfOrderDuplicateConflictRollbackAndFullWitnessParity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p, err := Open(filepath.Join(dir, "projection.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	epoch := "computer-paper:reducer-7"
	// Canonical sequence: A v1 (seq 1), A v2 (seq 2), B v1 (seq 3), C v1 (seq 4).
	ev1 := publishStep(t, 1, "evt-a-v1", "pub-a", "doc-a", 1, "Alpha v1", floatPtr(0.8), nil, nil, testClock(0), "first alpha story has enough words to be counted as a full article for depth.")
	ev2 := publishStep(t, 2, "evt-a-v2", "pub-a", "doc-a", 2, "Alpha v2", floatPtr(0), nil, nil, testClock(10), "second alpha story replaces the first and has an explicit zero prominence score.")
	ev3 := publishStep(t, 3, "evt-b-v1", "pub-b", "doc-b", 1, "Beta", nil, nil, nil, testClock(20), "beta story has no prominence score at all so missing is distinct from zero.")
	ev4 := publishStep(t, 4, "evt-c-v1", "pub-c", "doc-c", 1, "Gamma", floatPtr(0.9), nil, nil, testClock(30), "gamma story carries the highest prominence and should lead the ranked front page.")

	// Deliver out of order: newer A v2 arrives before older A v1.
	cur1, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{ev2, ev4})
	if err != nil {
		t.Fatal(err)
	}
	if cur1.HeadSequence != 4 || cur1.EventCount != 2 || cur1.Epoch != epoch {
		t.Fatalf("cursor after first out-of-order batch = %+v", cur1)
	}
	cur2, err := p.ApplyWithExpectation(ctx, epoch, cur1.Expectation().withZeroHeadAsWildcard(), []Event{ev1, ev3, ev2})
	if err != nil {
		t.Fatal(err)
	}
	if cur2.HeadSequence != 4 || cur2.EventCount != 4 {
		t.Fatalf("cursor after second batch = %+v", cur2)
	}
	// Identical duplicate delivery is a no-op (cursor unchanged).
	cur3, err := p.ApplyWithExpectation(ctx, epoch, cur2.Expectation(), []Event{ev2, ev1})
	if err != nil {
		t.Fatal(err)
	}
	if cur3 != cur2 {
		t.Fatalf("duplicate delivery changed cursor: %+v -> %+v", cur2, cur3)
	}
	// Conflicting duplicate rolls back everything and is refused.
	conflict := ev2
	conflict.Batch.Ops = append([]computerevent.ProjectionOp(nil), ev2.Batch.Ops...)
	var newOps []computerevent.ProjectionOp
	for _, op := range conflict.Batch.Ops {
		if op.Kind == computerevent.ProjectionOpObject && strings.Contains(string(op.Body), "choir.artifact_manifest") {
			var obj objectgraph.Object
			if err := json.Unmarshal(op.Body, &obj); err != nil {
				t.Fatal(err)
			}
			var manifest map[string]any
			if err := json.Unmarshal(obj.Body, &manifest); err != nil {
				t.Fatal(err)
			}
			manifest["prominence"] = 0.7
			obj.Body = mustRaw(t, manifest)
			op.Body = mustRaw(t, obj)
		}
		newOps = append(newOps, op)
	}
	conflict.Batch.Ops = newOps
	if _, err := p.ApplyWithExpectation(ctx, epoch, cur2.Expectation(), []Event{conflict}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("conflicting duplicate = %v, want ErrDuplicate", err)
	}
	if cur, _ := p.Cursor(ctx); cur != cur2 {
		t.Fatalf("conflict changed cursor: %+v -> %+v", cur2, cur)
	}
	// Injected mid-apply failure rolls back events, affected publication rows
	// and cursor atomically (failure fires while recomputing publications).
	ev5 := publishStep(t, 5, "evt-d-v1", "pub-d", "doc-d", 1, "Delta", floatPtr(0.5), nil, nil, testClock(40), "delta story is applied in a batch that fails midway and must be fully rolled back.")
	failureHook = func() error { return errors.New("injected failure") }
	_, err = p.ApplyWithExpectation(ctx, epoch, cur2.Expectation(), []Event{ev5})
	failureHook = nil
	if err == nil {
		t.Fatal("injected failure succeeded")
	}
	if cur, _ := p.Cursor(ctx); cur != cur2 {
		t.Fatalf("failed apply changed cursor: %+v -> %+v", cur2, cur)
	}
	// The failed event is absent and applies cleanly now.
	cur4, err := p.ApplyWithExpectation(ctx, epoch, cur2.Expectation(), []Event{ev5})
	if err != nil {
		t.Fatal(err)
	}
	if cur4.HeadSequence != 5 || cur4.EventCount != 5 {
		t.Fatalf("cursor after retry = %+v", cur4)
	}

	opts := WitnessOptions{Head: 5, Clock: testClock(60), Epoch: epoch, HeadDigest: cur4.HeadDigest,
		Calibration: "cal-1", Eligibility: "news", AutopaperOwners: []string{"paper-owner"}}
	inc, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	all := []Event{ev1, ev2, ev3, ev4, ev5}
	full, err := FullWitness(all, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inc, full) || inc.Digest != full.Digest {
		a, _ := json.Marshal(inc)
		b, _ := json.Marshal(full)
		t.Fatalf("incremental != full:\ninc=%s\nfull=%s", a, b)
	}
	if len(inc.Stories) != 4 {
		t.Fatalf("stories = %d, want 4: %+v", len(inc.Stories), inc.Stories)
	}
	// Production frontrank retains the highest prominence first: Gamma 0.9
	// leads; Alpha has explicit 0 (present) ahead of Beta absent; Delta 0.5
	// orders between them by score.
	if inc.Stories[0].PublicationID != "pub-c" || !inc.Stories[0].Lead || inc.Stories[0].RevisionID != "pub-c-v1" {
		t.Fatalf("lead story = %+v", inc.Stories[0])
	}
	if inc.Stories[0].Route.Bare != "/pub/texture/pub-c" || inc.Stories[0].Route.Permalink != "/pub/texture/pub-c/v1" {
		t.Fatalf("lead route = %+v", inc.Stories[0].Route)
	}
	byID := map[string]WitnessStory{}
	for _, s := range inc.Stories {
		byID[s.PublicationID] = s
	}
	alpha := byID["pub-a"]
	if alpha.LatestRevision != 2 || alpha.VersionCount != 2 || alpha.RevisionID != "pub-a-v2" ||
		alpha.Route.Permalink != "/pub/texture/pub-a/v2" || !alpha.ProminencePresent || alpha.Prominence == nil || *alpha.Prominence != 0 {
		t.Fatalf("alpha = %+v", alpha)
	}
	beta := byID["pub-b"]
	if beta.ProminencePresent || beta.Prominence != nil {
		t.Fatalf("beta (missing score) = %+v", beta)
	}
	if len(alpha.Historical) == 0 || !hasHistorical(alpha.Historical, "revision:pub-a-v1:superseded_by:pub-a-v2") {
		t.Fatalf("alpha historical = %+v", alpha.Historical)
	}
	// Fixed-head freshness: stale/future heads and stale digest/epoch refused.
	if _, err := p.Witness(ctx, WitnessOptions{Head: 4, Clock: testClock(60)}); !errors.Is(err, ErrStaleHead) {
		t.Fatalf("stale head = %v", err)
	}
	if _, err := p.Witness(ctx, WitnessOptions{Head: 6, Clock: testClock(60)}); !errors.Is(err, ErrFutureHead) {
		t.Fatalf("future head = %v", err)
	}
	if _, err := p.Witness(ctx, WitnessOptions{Head: 5, Clock: testClock(60), HeadDigest: strings.Repeat("0", 64)}); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("stale head digest = %v", err)
	}
	if _, err := p.Witness(ctx, WitnessOptions{Head: 5, Clock: testClock(60), Epoch: "other-epoch"}); !errors.Is(err, ErrEpochMismatch) {
		t.Fatalf("wrong epoch witness = %v", err)
	}
	if _, err := p.Witness(ctx, WitnessOptions{Head: 5}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("missing clock = %v", err)
	}

	// Rebuild from the canonical event log (in order) produces the same cursor
	// identity and witness; Rebuild refuses an existing target.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	rebuildPath := filepath.Join(dir, "rebuilt.db")
	rebuilt, err := RebuildWithEpoch(ctx, rebuildPath, epoch, all)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	rc, err := rebuilt.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Epoch != cur4.Epoch || rc.HeadSequence != cur4.HeadSequence || rc.HeadDigest != cur4.HeadDigest || rc.Digest != cur4.Digest || rc.EventCount != cur4.EventCount {
		t.Fatalf("rebuilt cursor identity differs: rebuilt=%+v incremental=%+v", rc, cur4)
	}
	rw, err := rebuilt.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rw, inc) {
		t.Fatal("rebuilt witness differs from incremental witness")
	}
	if _, err := Rebuild(ctx, rebuildPath, all); err == nil {
		t.Fatal("rebuild overwrote an existing projection")
	}
}

func (e CursorExpectation) withZeroHeadAsWildcard() *CursorExpectation {
	cp := e
	cp.HeadSequence = 0
	return &cp
}

func hasHistorical(refs []HistoricalRef, want string) bool {
	for _, r := range refs {
		if r.Ref == want {
			return true
		}
	}
	return false
}

func TestDelayedOlderRevisionForecastBindingSettlementSupersessionAndClock(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	epoch := "computer-paper:reducer-7"
	ev1 := publishStep(t, 1, "evt-s1", "pub-s", "doc-s", 1, "S v1", nil, nil, nil, testClock(0), "story revision one is published first.")
	fc1 := wmEventObject(t, "doc-s", "doc-s-rev-1", 24, 0.7, "", testClock(5))
	ev2 := makeEvent(t, 2, "evt-fc1", testClock(5), fc1)
	ev3 := publishStep(t, 3, "evt-s2", "pub-s", "doc-s", 2, "S v2", floatPtr(0.6), nil, nil, testClock(10), "story revision two arrives after revision one and must stay latest.")
	fc2 := wmEventObject(t, "doc-s", "doc-s-rev-2", 24, 0.3, "wm:prominence:doc-s:doc-s-rev-1:24h", testClock(15))
	ev4 := makeEvent(t, 4, "evt-fc2", testClock(15), fc2)
	settle := wmSettlementObject(t, "wm:prominence:doc-s:doc-s-rev-1:24h", "met", testClock(90000))
	ev5 := makeEvent(t, 5, "evt-settle", testClock(90000), settle)
	cite := wmCitationObject(t, "wm:prominence:doc-s:doc-s-rev-2:24h", "wm:prominence:doc-s:doc-s-rev-1:24h", "supersedes", testClock(15))
	ev6 := makeEvent(t, 6, "evt-cite", testClock(15), cite)

	// Deliver newer revision and its forecast before the older revision event
	// and before the supersession citation: out-of-order arrivals converge.
	for i, batch := range [][]Event{{ev4, ev3}, {ev6, ev2}, {ev1, ev5}} {
		cur, err := p.Cursor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var exp *CursorExpectation
		if i > 0 {
			exp = cur.Expectation()
		}
		if _, err := p.ApplyWithExpectation(ctx, epoch, exp, batch); err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	cur, err := p.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	opts := WitnessOptions{Head: 6, Clock: testClock(100000), Epoch: epoch, HeadDigest: cur.HeadDigest, Calibration: "cal-1", Eligibility: "news"}
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	all := []Event{ev1, ev2, ev3, ev4, ev5, ev6}
	full, err := FullWitness(all, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w, full) {
		t.Fatal("out-of-order forecast/settlement witness differs from full")
	}
	if len(w.Stories) != 1 {
		t.Fatalf("stories = %+v", w.Stories)
	}
	s := w.Stories[0]
	if s.LatestRevision != 2 || s.RevisionID != "pub-s-v2" || s.SourceRevisionID != "doc-s-rev-2" {
		t.Fatalf("latest revision identity = %+v", s)
	}
	if len(s.Forecasts) != 2 {
		t.Fatalf("forecasts = %+v", s.Forecasts)
	}
	byFC := map[string]WitnessForecast{}
	for _, f := range s.Forecasts {
		byFC[f.ForecastID] = f
	}
	old := byFC["wm:prominence:doc-s:doc-s-rev-1:24h"]
	next := byFC["wm:prominence:doc-s:doc-s-rev-2:24h"]
	if !old.Bound || old.PublicationVersionID != "pub-s-v1" || old.RevisionKey != "doc-s-rev-1" {
		t.Fatalf("old forecast binding = %+v", old)
	}
	if !next.Bound || next.PublicationVersionID != "pub-s-v2" || next.RevisionKey != "doc-s-rev-2" {
		t.Fatalf("new forecast binding = %+v", next)
	}
	if next.SupersededBy != "" || old.SupersededBy != "wm:prominence:doc-s:doc-s-rev-2:24h" {
		t.Fatalf("supersession old=%+v next=%+v", old, next)
	}
	if !old.Settled || old.Verdict != "met" || next.Settled {
		t.Fatalf("settlement old=%+v next=%+v", old, next)
	}
	if !hasHistorical(s.Historical, "forecast:wm:prominence:doc-s:doc-s-rev-1:24h:revision:doc-s-rev-1:superseded_by:wm:prominence:doc-s:doc-s-rev-2:24h") {
		t.Fatalf("supersession historical ref missing: %+v", s.Historical)
	}

	// Time advance without events: at an earlier clock before the settlement
	// time the settlement is not visible and the forecast is not yet expired;
	// at the horizon boundary it is expired. Head/cursor and ranked order do
	// not change.
	beforeCur, _ := p.Cursor(ctx)
	optsEarly := opts
	optsEarly.Clock = testClock(15) // before rev1 settlement at 90000, horizon at 86405
	early, err := p.Witness(ctx, optsEarly)
	if err != nil {
		t.Fatal(err)
	}
	if afterCur, _ := p.Cursor(ctx); afterCur != beforeCur {
		t.Fatalf("witness changed cursor: %+v -> %+v", beforeCur, afterCur)
	}
	if len(early.Stories) != 1 || early.Stories[0].LatestRevision != 2 || early.Stories[0].RevisionID != "pub-s-v2" {
		t.Fatalf("early witness story changed: %+v", early.Stories)
	}
	if early.Stories[0].Rank != s.Rank || early.Stories[0].Score != s.Score || early.Stories[0].Lead != s.Lead {
		t.Fatalf("time advance changed rank/score: early=%+v late=%+v", early.Stories[0], s)
	}
	var earlyOld WitnessForecast
	for _, f := range early.Stories[0].Forecasts {
		if f.ForecastID == "wm:prominence:doc-s:doc-s-rev-1:24h" {
			earlyOld = f
		}
	}
	if earlyOld.Settled || earlyOld.Expired {
		t.Fatalf("early forecast should be unsettled and unexpired: %+v", earlyOld)
	}
	// At the exact horizon (createdAt 5s + 24h = 86405s) expired is true, and
	// at the clock after grace (15m) Due is true.
	atHorizon := opts
	atHorizon.Clock = testClock(5 + 24*3600)
	horizonW, err := p.Witness(ctx, atHorizon)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range horizonW.Stories[0].Forecasts {
		if f.ForecastID == "wm:prominence:doc-s:doc-s-rev-1:24h" && !f.Expired {
			t.Fatalf("horizon boundary should be expired: %+v", f)
		}
	}
	optsDue := opts
	optsDue.Clock = testClock(5 + 24*3600 + 15*60 + 1)
	dueW, err := p.Witness(ctx, optsDue)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range dueW.Stories[0].Forecasts {
		if f.ForecastID == "wm:prominence:doc-s:doc-s-rev-1:24h" && !f.Due {
			t.Fatalf("after grace boundary should be due: %+v", f)
		}
	}
	// Settled becomes visible at/after its SettledAt without new events.
	optsSettled := opts
	optsSettled.Clock = testClock(90000)
	settledW, err := p.Witness(ctx, optsSettled)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range settledW.Stories[0].Forecasts {
		if f.ForecastID == "wm:prominence:doc-s:doc-s-rev-1:24h" && !f.Settled {
			t.Fatalf("settlement not visible at SettledAt: %+v", f)
		}
	}
}

func TestMergePrivateWithdrawalOwnerSelectionAndNoSilentOmissions(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	epoch := "computer-paper:reducer-7"
	// Good survivor story.
	evs := []Event{
		publishStep(t, 1, "evt-good", "pub-good", "doc-good", 1, "Good story", floatPtr(0), nil, nil, testClock(0), "good story is public auto and survives."),
		// Duplicate published then merged into the good story.
		publishStep(t, 2, "evt-dup", "pub-dup", "doc-dup", 1, "Duplicate story", floatPtr(0.4), nil, nil, testClock(1), "duplicate story will be merged into the survivor."),
		publishStep(t, 3, "evt-dup-merge", "pub-dup", "doc-dup", 1, "Duplicate story", floatPtr(0.4), map[string]any{
			"state": "merged", "merged_into": "pub-good", "merged_into_route": "/pub/texture/pub-good",
			"merged_reason": "same event", "merged_at": testClock(2).Format(time.RFC3339Nano), "merged_by": "operator-1", "prior_state": "published",
		}, nil, testClock(2), "duplicate story will be merged into the survivor."),
		// Private access policy.
		publishStep(t, 4, "evt-private", "pub-private", "doc-private", 1, "Private story", floatPtr(0.9), nil, map[string]any{"visibility": "private", "route": "private"}, testClock(3), "private story has a non-public access policy."),
		// Withdrawn.
		publishStep(t, 5, "evt-withdrawn", "pub-withdrawn", "doc-withdrawn", 1, "Withdrawn story", floatPtr(0.8), nil, nil, testClock(4), "withdrawn story was published then withdrawn."),
		publishStep(t, 6, "evt-withdrawn-state", "pub-withdrawn", "doc-withdrawn", 1, "Withdrawn story", floatPtr(0.8), map[string]any{"state": "withdrawn"}, nil, testClock(5), "withdrawn story was published then withdrawn."),
		// Owner and opinion modes.
		publishStep(t, 7, "evt-owner", "pub-owner", "doc-owner", 1, "Owner story", floatPtr(0.5), map[string]any{"publish_mode": "owner"}, nil, testClock(6), "owner published texture is not an Autopaper story."),
		publishStep(t, 8, "evt-opinion", "pub-opinion", "doc-opinion", 1, "Opinion piece", floatPtr(0.5), map[string]any{"publish_mode": "opinion", "author_label": "writer"}, nil, testClock(7), "opinion piece belongs to the opinion section, not the news front."),
		// Tombstoned publication.
		makeEvent(t, 9, "evt-tomb", testClock(8),
			publicationObject(t, "obj:choir.publication:paper-owner:pub-tomb", "pub-tomb", "doc-tomb", map[string]any{}, testClock(8), true),
			func() objectgraph.Object {
				v, _, _ := versionAndManifest(t, "obj:choir.publication:paper-owner:pub-tomb", "pub-tomb", "doc-tomb", 1, "Tombstoned", floatPtr(0.5), nil, testClock(8), "tombstoned story body.")
				return v
			}(),
			func() objectgraph.Object {
				_, m, _ := versionAndManifest(t, "obj:choir.publication:paper-owner:pub-tomb", "pub-tomb", "doc-tomb", 1, "Tombstoned", floatPtr(0.5), nil, testClock(8), "tombstoned story body.")
				return m
			}(),
			func() objectgraph.Object {
				_, _, e := versionAndManifest(t, "obj:choir.publication:paper-owner:pub-tomb", "pub-tomb", "doc-tomb", 1, "Tombstoned", floatPtr(0.5), nil, testClock(8), "tombstoned story body.")
				return e
			}(),
		),
		// Publication with no versions at all.
		makeEvent(t, 10, "evt-noversions", testClock(9),
			publicationObject(t, "obj:choir.publication:paper-owner:pub-noversions", "pub-noversions", "doc-noversions", map[string]any{}, testClock(9), false)),
		// Another owner's auto story, included only without the allowlist.
		publishStep(t, 11, "evt-other-owner", "pub-other", "doc-other", 1, "Other owner story", floatPtr(0.2), map[string]any{"owner_id": "other-owner"}, nil, testClock(10), "another owner's auto story is listed unless the allowlist excludes it."),
	}
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, evs); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.Cursor(ctx)
	opts := WitnessOptions{Head: cur.HeadSequence, Clock: testClock(60), Epoch: epoch, HeadDigest: cur.HeadDigest, AutopaperOwners: []string{"paper-owner"}}
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Stories) != 1 || w.Stories[0].PublicationID != "pub-good" {
		t.Fatalf("included stories = %+v", w.Stories)
	}
	good := w.Stories[0]
	if !good.ProminencePresent || good.Prominence == nil || *good.Prominence != 0 || !good.ByProminence {
		t.Fatalf("good explicit zero prominence = %+v", good)
	}
	reasons := map[string]string{}
	for _, ex := range w.Exclusions {
		reasons[ex.PublicationID] = ex.Reason
	}
	wantReasons := map[string]string{
		"pub-dup": "state_merged", "pub-private": "access_policy_not_public",
		"pub-withdrawn": "state_withdrawn", "pub-owner": "publish_mode_owner",
		"pub-opinion": "publish_mode_opinion", "pub-tomb": "publication_tombstoned",
		"pub-noversions": "no_versions", "pub-other": "owner_not_allowed",
	}
	for pub, want := range wantReasons {
		if got := reasons[pub]; got != want {
			t.Fatalf("exclusion for %s = %q, want %q (all exclusions %+v)", pub, got, want, w.Exclusions)
		}
	}
	if len(reasons)+len(w.Stories) != 9 {
		t.Fatalf("publication accounting: %d stories + %d exclusions != 9", len(w.Stories), len(reasons))
	}
	var dupDetail string
	for _, ex := range w.Exclusions {
		if ex.PublicationID == "pub-dup" {
			dupDetail = ex.Detail
		}
	}
	if !strings.Contains(dupDetail, "merged_into=pub-good") || !strings.Contains(dupDetail, "/pub/texture/pub-good") {
		t.Fatalf("merge detail = %q", dupDetail)
	}
	if !hasHistorical(w.Historical, "publication:pub-dup:merged_into:pub-good@"+testClock(2).Format(time.RFC3339Nano)) {
		t.Fatalf("merge historical ref missing: %+v", w.Historical)
	}
	if !hasHistorical(w.Historical, "publication:pub-withdrawn:state_withdrawn@"+testClock(5).Format(time.RFC3339Nano)) {
		t.Fatalf("withdrawal historical ref missing: %+v", w.Historical)
	}
	// Clearing the allowlist includes the other owner's story too.
	opts.AutopaperOwners = nil
	w2, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	foundOther := false
	for _, s := range w2.Stories {
		if s.PublicationID == "pub-other" {
			foundOther = true
		}
		if s.PublicationID == "pub-dup" || s.PublicationID == "pub-private" || s.PublicationID == "pub-withdrawn" {
			t.Fatalf("excluded publication appeared with allowlist cleared: %+v", s)
		}
	}
	if !foundOther || len(w2.Stories) != 2 {
		t.Fatalf("allowlist cleared stories = %+v", w2.Stories)
	}
}

func TestStaleCursorEpochRefusalInterruptedResumeAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "proj.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	epoch := "computer-paper:reducer-7"
	ev1 := publishStep(t, 1, "evt-1", "pub-1", "doc-1", 1, "One", floatPtr(0.5), nil, nil, testClock(0), "one story body with enough words.")
	ev2 := publishStep(t, 2, "evt-2", "pub-2", "doc-2", 1, "Two", floatPtr(0.6), nil, nil, testClock(10), "two story body with enough words.")
	ev3 := publishStep(t, 3, "evt-3", "pub-3", "doc-3", 1, "Three", floatPtr(0.7), nil, nil, testClock(20), "three story body with enough words.")
	cur1, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{ev1})
	if err != nil {
		t.Fatal(err)
	}
	cur2, err := p.ApplyWithExpectation(ctx, epoch, cur1.Expectation(), []Event{ev2})
	if err != nil {
		t.Fatal(err)
	}
	// Stale cursor expectation (old cursor before ev2) is refused and writes
	// nothing.
	if _, err := p.ApplyWithExpectation(ctx, epoch, cur1.Expectation(), []Event{ev3}); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("stale cursor = %v, want ErrStaleCursor", err)
	}
	if cur, _ := p.Cursor(ctx); cur != cur2 {
		t.Fatalf("stale cursor changed cursor: %+v -> %+v", cur2, cur)
	}
	// Changed epoch is refused with a distinct error.
	if _, err := p.ApplyWithExpectation(ctx, "computer-paper:reducer-8", cur2.Expectation(), []Event{ev3}); !errors.Is(err, ErrEpochMismatch) {
		t.Fatalf("changed epoch = %v, want ErrEpochMismatch", err)
	}
	if cur, _ := p.Cursor(ctx); cur != cur2 {
		t.Fatalf("epoch mismatch changed cursor: %+v -> %+v", cur2, cur)
	}
	// Interrupted apply: inject failure, reopen projection, resume from the
	// durable cursor with the next event. The resumed projection equals full
	// reconstruction.
	failureHook = func() error { return errors.New("crash before commit") }
	_, err = p.ApplyWithExpectation(ctx, epoch, cur2.Expectation(), []Event{ev3})
	failureHook = nil
	if err == nil {
		t.Fatal("injected crash did not fail")
	}
	if cur, _ := p.Cursor(ctx); cur != cur2 {
		t.Fatalf("failed apply changed cursor: %+v -> %+v", cur2, cur)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	reopened, err := p.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reopened != cur2 {
		t.Fatalf("cursor after reopen = %+v, want %+v", reopened, cur2)
	}
	cur3, err := p.ApplyWithExpectation(ctx, epoch, reopened.Expectation(), []Event{ev3})
	if err != nil {
		t.Fatal(err)
	}
	opts := WitnessOptions{Head: 3, Clock: testClock(60), Epoch: epoch, HeadDigest: cur3.HeadDigest}
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	full, err := FullWitness([]Event{ev1, ev2, ev3}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w, full) {
		t.Fatal("resumed witness differs from full reconstruction")
	}
	if len(w.Stories) != 3 || w.Stories[0].PublicationID != "pub-3" {
		t.Fatalf("resumed stories = %+v", w.Stories)
	}
}

func TestIsolatedMigrationPrePostWitnessAndRollbackOnProductionSchemaFixture(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")
	// Build a disposable production-schema guest store with the real
	// internal/store DDL, seed actual Autopaper publication/version/manifest
	// rows into og_objects, and attach the editorial projection tables.
	st, err := store.OpenFresh(statePath)
	if err != nil {
		t.Fatalf("open production schema: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	ev1 := publishStep(t, 1, "evt-m1", "pub-m1", "doc-m1", 1, "Migration one", floatPtr(0.4), nil, nil, testClock(0), "migration story one body.")
	ev2 := publishStep(t, 2, "evt-m2", "pub-m2", "doc-m2", 1, "Migration two", floatPtr(0.8), nil, nil, testClock(10), "migration story two body.")
	all := []Event{ev1, ev2}
	// Seed production og_objects/og_bodies with the actual publication rows
	// from the event stream, and a production projection head row.
	rawDB, err := sql.Open("sqlite", statePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	seedProductionObjects(t, ctx, rawDB, all)
	headRaw := sha256.Sum256([]byte("migration-head"))
	head := hex.EncodeToString(headRaw[:])
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES ('computer-paper', 2, ?, ?, ?, NULL, ?, ?, 7, 129, ?)`, head, head, head, head, head, testClock(10).Format(time.RFC3339Nano)); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	// Apply the actual projection events to the editorial projection in the
	// same production-schema file.
	proj, err := Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	epoch := "computer-paper:reducer-7"
	cur, err := proj.ApplyWithExpectation(ctx, epoch, nil, all)
	if err != nil {
		t.Fatal(err)
	}
	opts := WitnessOptions{Head: 2, Clock: testClock(60), Epoch: epoch, HeadDigest: cur.HeadDigest, Calibration: "cal-1", Eligibility: "news"}
	pre, err := proj.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := proj.Close(); err != nil {
		t.Fatal(err)
	}
	// Seal the production-schema fixture (single regular SQLite file, no
	// sidecars) for isolated migration.
	sealDB(t, statePath)
	chmodErr := os.Chmod(statePath, 0o444)
	t.Cleanup(func() { _ = os.Chmod(statePath, 0o644) })
	if chmodErr != nil {
		t.Fatal(chmodErr)
	}
	sourceBefore, err := fileSHA256ForTest(statePath)
	if err != nil {
		t.Fatal(err)
	}
	// Confirm the sealed fixture still has real production tables/rows.
	check, err := sql.Open("sqlite", "file:"+statePath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"computer_event_projection_heads", "og_objects", "og_bodies", "choir_events"} {
		var n int
		if err := check.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			check.Close()
			t.Fatalf("production table %s: %v", table, err)
		}
	}
	var pubRows int
	if err := check.QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.publication'`).Scan(&pubRows); err != nil || pubRows != 2 {
		check.Close()
		t.Fatalf("seeded og_objects publications = %d err=%v", pubRows, err)
	}
	check.Close()

	ws, err := isolatedmigration.Prepare(statePath, filepath.Join(dir, "ws"))
	if err != nil {
		t.Fatalf("isolated Prepare: %v", err)
	}
	if ws.SourceSHA256 != sourceBefore {
		t.Fatalf("workspace source hash = %s, want %s", ws.SourceSHA256, sourceBefore)
	}
	receipt, err := isolatedmigration.Apply(ctx, ws, "rebuild-editorial-derived", func(ctx context.Context, workingPath string) error {
		if err := MigrateRebuildDerived(ctx, workingPath); err != nil {
			return err
		}
		db, err := sql.Open("sqlite", workingPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS editorial_migration_proof (version INTEGER NOT NULL, migrated_at TEXT NOT NULL)`); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO editorial_migration_proof(version, migrated_at) VALUES (2, ?)`, testClock(100).Format(time.RFC3339Nano)); err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		return err
	})
	if err != nil {
		t.Fatalf("isolated migration Apply: %v", err)
	}
	if receipt.Status != "applied" || receipt.AfterFingerprint == receipt.BeforeFingerprint {
		t.Fatalf("migration receipt = %+v", receipt)
	}
	// Source and pristine original bytes are unchanged.
	if got, _ := fileSHA256ForTest(statePath); got != sourceBefore {
		t.Fatalf("source changed by isolated migration: %s != %s", got, sourceBefore)
	}
	// Open the migrated working copy on a writable copy and compare witness.
	postWitness := witnessOfCopy(t, ws.WorkingPath, opts, epoch)
	if !reflect.DeepEqual(postWitness, pre) {
		t.Fatalf("post-migration witness differs:\npre=%+v\npost=%+v", pre, postWitness)
	}
	// Roll back to exact original bytes and fingerprint; witness equals pre.
	rolled, err := isolatedmigration.Rollback(ctx, ws)
	if err != nil {
		t.Fatalf("isolated Rollback: %v", err)
	}
	if rolled.Status != "rolled_back" || rolled.RolledBackSHA256 != sourceBefore || rolled.RolledBackFingerprint != receipt.BeforeFingerprint {
		t.Fatalf("rollback receipt = %+v", rolled)
	}
	if got, _ := fileSHA256ForTest(ws.WorkingPath); got != sourceBefore {
		t.Fatalf("rolled back working hash %s != source %s", got, sourceBefore)
	}
	rolledWitness := witnessOfCopy(t, ws.WorkingPath, opts, epoch)
	if !reflect.DeepEqual(rolledWitness, pre) {
		t.Fatal("rolled-back witness differs from original")
	}
}

func seedProductionObjects(t *testing.T, ctx context.Context, db *sql.DB, events []Event) {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	seen := map[string]bool{}
	for _, ev := range events {
		for _, op := range ev.Batch.Ops {
			if op.Kind != computerevent.ProjectionOpObject {
				continue
			}
			var obj objectgraph.Object
			if err := json.Unmarshal(op.Body, &obj); err != nil {
				t.Fatal(err)
			}
			if seen[obj.CanonicalID] {
				continue
			}
			seen[obj.CanonicalID] = true
			if _, err := objectgraph.WriteObjectTx(ctx, tx, obj); err != nil {
				t.Fatalf("seed production object %s: %v", obj.CanonicalID, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func sealDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func fileSHA256ForTest(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func witnessOfCopy(t *testing.T, path string, opts WitnessOptions, epoch string) Witness {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(copyPath, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	p, err := Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	w, err := p.Witness(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestProjectionEventsSinceBoundedRangeAndHashCheck(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "editorial.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const total = 10
	for i := 1; i <= total; i++ {
		ev := publishStep(t, uint64(i), fmt.Sprintf("ev-%02d", i), fmt.Sprintf("pub-%02d", i), fmt.Sprintf("doc-%02d", i), 1, fmt.Sprintf("Title %d", i), floatPtr(0.5), nil, nil, testClock(i), "Body words for event")
		if _, err := p.Apply(ctx, []Event{ev}); err != nil {
			t.Fatalf("apply %d: %v", i, err)
		}
	}
	all, err := p.EventsSince(ctx, 0)
	if err != nil || len(all) != total {
		t.Fatalf("EventsSince(0) len=%d err=%v, want %d", len(all), err, total)
	}
	tail, err := p.EventsSince(ctx, 8)
	if err != nil || len(tail) != 3 || tail[0].Sequence != 8 || tail[2].Sequence != 10 {
		t.Fatalf("EventsSince(8) = %+v err=%v", tail, err)
	}
	headOnly, err := p.EventsSince(ctx, 10)
	if err != nil || len(headOnly) != 1 || headOnly[0].Sequence != 10 {
		t.Fatalf("EventsSince(10) = %+v err=%v", headOnly, err)
	}
	empty, err := p.EventsSince(ctx, 11)
	if err != nil || len(empty) != 0 {
		t.Fatalf("EventsSince(11) len=%d err=%v, want 0", len(empty), err)
	}
	// Tampering event_json without matching event_hash must be refused.
	if _, err := p.db.ExecContext(ctx, `UPDATE editorial_events SET event_hash = '0000' WHERE sequence = 10`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.EventsSince(ctx, 10); err == nil {
		t.Fatalf("EventsSince accepted mismatched event_hash")
	}
}

func TestCursorCannotEndorseMissingPrefix(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "editorial.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	event := func(i int) Event {
		return publishStep(t, uint64(i), fmt.Sprintf("ev-%d", i), fmt.Sprintf("pub-%d", i), fmt.Sprintf("doc-%d", i), 1, "Title", floatPtr(0.5), nil, nil, testClock(i), "Body")
	}
	cur, err := p.Apply(ctx, []Event{event(1), event(3)})
	if err != nil {
		t.Fatal(err)
	}
	cur, err = p.ApplyWithExpectation(ctx, cur.Epoch, cur.Expectation(), []Event{event(2)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.ExecContext(ctx, "DELETE FROM editorial_events WHERE sequence=1"); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.ApplyWithExpectation(ctx, cur.Epoch, cur.Expectation(), []Event{event(4)}); err == nil {
		t.Fatal("endorsed missing prefix")
	}
	got, err := p.Cursor(ctx)
	if err != nil || got.HeadDigest != cur.HeadDigest {
		t.Fatal("cursor advanced after failed write", err)
	}
	if err := p.BeginBatch(ctx, cur.Epoch, cur.Expectation()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Apply(ctx, []Event{event(4)}); err == nil {
		t.Fatal("batch accepted missing prefix")
	}
	if err := p.CommitBatch(ctx); err == nil {
		t.Error("failed batch committed")
	}
	if err := MigrateRebuildDerived(ctx, path); err == nil {
		t.Error("migration endorsed missing prefix")
	}

}

func TestReplaySelectsEarliestLiveManifest(t *testing.T) {
	for _, deleted := range []bool{true, false} {
		p, err := Open(filepath.Join(t.TempDir(), "editorial.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		v, m, bundle := versionAndManifest(t, "pub", "p", "d", 1, "Live", nil, nil, testClock(2), "body")
		good := decodeCombinedEdges(t, bundle)[1]
		bad := good
		bad.EdgeID = "obsolete"
		bad.ToID = "absent"
		bad.Tombstone = deleted
		bad.CreatedAt = testClock(3)
		if deleted {
			bad.CreatedAt = testClock(1)
		}
		_, err = p.Apply(t.Context(), []Event{makeEvent(t, 1, "edges", testClock(4), m, combineEdges(bad, good))})
		if err != nil {
			t.Fatal(err)
		}
		tx, err := p.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		vs := versionState{CanonicalID: v.CanonicalID}
		var max uint64
		err = attachManifestTx(t.Context(), tx, &vs, &max)
		tx.Rollback()
		if err != nil || !vs.ManifestOK || vs.Manifest.Title != "Live" {
			t.Errorf("failed live manifest selection deleted=%v err=%v", deleted, err)
		}
	}
}

func TestBatchPreflightFailureDiscardsStagedEvents(t *testing.T) {
	for _, cause := range []string{"invalid", "cancelled"} {
		t.Run(cause, func(t *testing.T) {
			p, err := Open(filepath.Join(t.TempDir(), "editorial.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ctx := t.Context()
			if err := p.BeginBatch(ctx, "", nil); err != nil {
				t.Fatal(err)
			}
			ev := publishStep(t, 1, "ev", "pub", "doc", 1, "Title", floatPtr(0.5), nil, nil, testClock(1), "Body")
			if _, err := p.Apply(ctx, []Event{ev}); err != nil {
				t.Fatal(err)
			}
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			if cause == "cancelled" {
				cancel()
			} else {
				ev = Event{}
			}
			if _, err := p.Apply(call, []Event{ev}); err == nil {
				t.Fatal("accepted failed preflight")
			}
			if err := p.CommitBatch(ctx); err == nil {
				t.Error("committed partial batch")
			}
			cur, err := p.Cursor(ctx)
			if err != nil || cur.EventCount != 0 {
				t.Fatalf("cursor after failure %+v %v", cur, err)
			}
		})
	}
}
