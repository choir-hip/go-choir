package platform

// Capture-level entity bridge (gap #2 of the 2026-12-21 capture-desk design).
// Failure list, written before the assertions:
//
//  CE1 A capture written through HandleCaptures gets no choir.entity link,
//      mints a new entity instead of reusing the existing name/alias row, or
//      links an ambiguous/generic mention.
//  CE2 A repeat capture write duplicates edges or changes an unchanged role.
//  CE3 The ready list still sees only post-publish story edges: a capture
//      written before the hook (or outside it) never gets its mentions_entity
//      edges, its neighbour links omit the entity, or entityMentionCounts
//      ignores capture-sourced edges.
//  CE4 An owner-private capture leaks entity edges, or a capture mention of
//      an unknown name creates a new choir.entity row.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func (f *vecFixture) mentionEdgesFrom(t *testing.T, captureID string, live bool) []objectgraph.Edge {
	t.Helper()
	tomb := !live
	edges, err := f.og.ListEdges(context.Background(), objectgraph.EdgeFilter{
		FromID: captureID, Kind: edgeMentionsEntity, Tombstone: &tomb, Limit: mentionEdgeLimit,
	})
	if err != nil {
		t.Fatalf("list capture mentions: %v", err)
	}
	return edges
}

func TestCaptureWriteBridgesEntitiesIntoStoreBIdempotently(t *testing.T) { // CE1 CE2 CE4
	f := newVecFixture(t)
	owner, computer := readyOwner, readyComputer
	valdoria := f.entityRow(t, owner, "Valdoria", types.EntityTypePlace)
	quorum := f.entityRow(t, owner, "Quorum Laboratories", types.EntityTypeOrganization, "Quorum Labs")

	mem := objectgraph.NewService(objectgraph.Config{Durable: f.og})
	defer mem.Close()
	h := NewObjectGraphHandler(mem, f.og)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{"10.200.1.2": {Found: true, UserID: owner, ComputerID: computer}}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(CaptureBodiesRoot(f.root))
	h.ConfigureReadyList(f.svc)

	item := sourcegraph.CaptureItem{Item: sources.Item{
		ID:         "item-bridge-1",
		SourceID:   "rss:example",
		SourceType: sources.SourceTypeRSS,
		Title:      "Treaty signed in the capital",
		Body:       "Officials met in the capital. Valdoria signed the treaty. Quorum Labs sent observers.",
		URL:        "https://example.com/bridge-1",
		FetchedAt:  time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
	}}
	post := func() sourcegraph.CaptureWriteResult {
		t.Helper()
		raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: owner, ComputerID: computer, Items: []sourcegraph.CaptureItem{item}})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		h.HandleCaptures(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("capture write = %d %s", rec.Code, rec.Body)
		}
		var out sourcegraph.CaptureWriteResult
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := post()
	if first.New != 1 || len(first.Captured) != 1 {
		t.Fatalf("first capture write = %+v, want one new capture", first)
	}
	captureID := first.Captured[0].CaptureID
	edges := f.mentionEdgesFrom(t, captureID, true)
	if len(edges) != 2 {
		t.Fatalf("capture %s has %d live mentions_entity edges, want 2: %+v", captureID, len(edges), edges)
	}
	roles := map[string]string{}
	for _, e := range edges {
		roles[e.ToID] = mentionRole(e)
	}
	if roles[valdoria] != types.EntityRoleCentral || roles[quorum] != types.EntityRoleIncidental {
		t.Fatalf("capture roles = %v, want Valdoria central (lead), Quorum Labs incidental (alias match)", roles)
	}
	// No new entity was minted from the capture.
	rows, err := f.svc.ogStore().ListObjects(context.Background(), objectgraph.ListFilter{Kind: "choir.entity", OwnerID: owner, Limit: 50})
	if err != nil || len(rows) != 2 {
		t.Fatalf("entity rows = %d err=%v, want the 2 existing rows only", len(rows), err)
	}

	// CE2: a repeat write is idempotent (same live edge rows, no second edge).
	second := post()
	if second.Repeated != 1 || second.New != 0 {
		t.Fatalf("repeat capture write = %+v, want one repeated", second)
	}
	if got := f.mentionEdgesFrom(t, captureID, true); len(got) != 2 {
		t.Fatalf("after repeat, capture has %d live edges, want 2", len(got))
	}

	// CE4: an unknown mention mints nothing and an owner-private capture gets
	// no edges.
	unknown := f.capture(t, owner, computer, "cap-unknown", "Mystery Unknownname arrives", "Mystery Unknownname spoke. Valdoria listened.", time.Now().UTC().Add(-time.Hour), false)
	if _, err := f.svc.RecordCaptureEntityLinks(context.Background(), owner, computer, unknown.CanonicalID, "Mystery Unknownname arrives", "Mystery Unknownname spoke. Valdoria listened."); err != nil {
		t.Fatalf("RecordCaptureEntityLinks unknown: %v", err)
	}
	unknownEdges := f.mentionEdgesFrom(t, unknown.CanonicalID, true)
	if len(unknownEdges) != 1 || unknownEdges[0].ToID != valdoria {
		t.Fatalf("unknown capture edges = %+v, want only the known Valdoria edge", unknownEdges)
	}
	private := f.capture(t, owner, computer, "cap-private", "Valdoria secret", "Valdoria secret Quorum Labs", time.Now().UTC().Add(-2*time.Hour), true)
	if _, err := f.svc.RecordCaptureEntityLinks(context.Background(), owner, computer, private.CanonicalID, "Valdoria secret", "Valdoria secret Quorum Labs"); err != nil {
		t.Fatalf("RecordCaptureEntityLinks private: %v", err)
	}
	if got := f.mentionEdgesFrom(t, private.CanonicalID, true); len(got) != 0 {
		t.Fatalf("owner-private capture got %d entity edges, want 0", len(got))
	}
}

func TestCaptureReadyListBackfillsAndReadsCaptureEntityEdges(t *testing.T) { // CE3
	f := newVecFixture(t)
	now := time.Now().UTC()
	valdoria := f.entityRow(t, readyOwner, "Valdoria", types.EntityTypePlace)
	// Written directly (not through HandleCaptures): the ready list bridges it.
	f.capture(t, readyOwner, readyComputer, "q", "Quorum meets", "quorum valdoria amber treaty ratified", now.Add(-time.Hour), false)
	f.capture(t, readyOwner, readyComputer, "n1", "Valdoria signs pact", "Officials met in the capital. Valdoria signed the treaty.", now.Add(-2*time.Hour), false)
	f.pass(t)
	n1ID := mustCaptureID(t, readyOwner, "n1")
	res := f.ready(t, readyReq(0))
	// The ready list wrote the capture-level edge for n1.
	edges := f.mentionEdgesFrom(t, n1ID, true)
	if len(edges) != 1 || edges[0].ToID != valdoria || mentionRole(edges[0]) != types.EntityRoleCentral {
		t.Fatalf("ready-list backfill edges for n1 = %+v, want one central Valdoria edge", edges)
	}
	// Entity mention weights count capture edges too, and are not zero.
	counts, err := f.svc.entityMentionCounts(context.Background(), map[string]bool{valdoria: true})
	if err != nil {
		t.Fatal(err)
	}
	if counts[valdoria].mentions != 1 || counts[valdoria].central != 1 {
		t.Fatalf("entityMentionCounts = %+v, want capture edge counted as mentions=1 central=1", counts[valdoria])
	}
	// The ready capture's neighbour link now carries the capture's entity.
	qID := mustCaptureID(t, readyOwner, "q")
	found := false
	for _, c := range res.Ready.Captures {
		if c.CaptureID != qID {
			continue
		}
		for _, n := range c.Neighbours {
			if n.CaptureID != n1ID {
				continue
			}
			for _, e := range n.Entities {
				if e.EntityID == types.MintedEntityID("Valdoria") && e.Role == types.EntityRoleCentral {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("ready neighbour link missing Valdoria on n1: %+v", res.Ready.Captures)
	}
}
