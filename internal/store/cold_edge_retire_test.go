package store

import (
	"encoding/json"
	"testing"
	"time"

	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestColdEdgeRetireReplay(t *testing.T) {
	s, _, replay := ColdPackTestHarness(t)
	ctx := t.Context()
	at := time.Unix(123, 0).UTC()
	put := func(kind, id string, v any) {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AppendProjectionOps(ctx, []ce.ProjectionOp{{Kind: kind, CanonicalID: id, Body: raw}}); err != nil {
			t.Fatal(err)
		}
	}
	obj := func(kind og.ObjectKind, key, id string) string {
		o, err := lifecycleObject(kind, "o", "pc", id, json.RawMessage(`{"doc_id":"d","revision_id":"r","current_revision_id":"r"}`), lifecycleMetadata(key, id, "pc", "tr", 1), at, at)
		if err != nil {
			t.Fatal(err)
		}
		put(ce.ProjectionOpObject, o.CanonicalID, o)
		return o.CanonicalID
	}
	doc, rev := obj(ogKindTexDoc, "doc_id", "d"), obj(ogKindTexRev, "revision_id", "r")
	var ids []string
	for i, k := range []string{"document_revision", "revision_parent", "wm_mentions", "wm_joins", "wm_backs", "wm_cites", "document_revision", "revision_parent"} {
		id := string(rune('a' + i))
		ids = append(ids, id)
		e := og.Edge{EdgeID: id, FromID: rev, ToID: doc, Kind: og.EdgeKind(k), CreatedAt: at}
		if i == 6 {
			e.FromID = "gone"
		}
		if i == 7 {
			e.ToID = "gone"
		}
		put(ce.ProjectionOpObjectEdge, id, e)
	}
	edges := func(st *Store, want string) {
		t.Helper()
		var got string
		if err := st.ReadDB().QueryRow("SELECT group_concat(edge_id,'') FROM (SELECT edge_id FROM og_edges ORDER BY edge_id)").Scan(&got); err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
	wm := s.WorldMachine("o", "pc")
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := s.ogStore.StoryIndexGenerations()
	p := ce.ColdEdgeRetireProjection{OwnerID: "o", ComputerID: "pc", Mode: "orphan", EdgeIDs: ids}
	bad := p
	bad.ComputerID = "x"
	if r, err := s.RetireColdEdgeBatches(ctx, []ce.ColdEdgeRetireProjection{p, bad}); err == nil || r.Batches != 0 {
		t.Fatal(r, err)
	}
	edges(s, "abcdefgh")
	for _, mode := range []string{"orphan", "wm_unused", "wm_unused"} {
		p.Mode = mode
		r, err := s.RetireColdEdgeBatches(ctx, []ce.ColdEdgeRetireProjection{p})
		if err != nil || r.Batches != 1 || r.CandidateEdges != 8 {
			t.Fatal(r, err)
		}
		want := "ab"
		if mode == "orphan" {
			want = "abcdef"
		}
		edges(s, want)
		if c, d := s.ogStore.StoryIndexGenerations(); c != a || d != b {
			t.Fatal("story generation changed")
		}
		_, release, ok := wm.TryAcquireSharedSnapshot()
		if !ok {
			t.Fatal("cache invalidated")
		}
		release()
		edges(replay(), want)
	}
}
