package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestColdPackStoryAndLifecycle(t *testing.T) {
	s, _, _ := ColdPackTestHarness(t)
	ctx := t.Context()
	at := time.Unix(123, 0).UTC()
	put := func(kind og.ObjectKind, idField, id, body string) og.Object {
		t.Helper()
		obj, err := lifecycleObject(kind, "o", "pc", id, json.RawMessage(body), lifecycleMetadata(idField, id, "pc", "tr", 1), at, at)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AppendProjectionOps(ctx, []ce.ProjectionOp{{Kind: ce.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw}}); err != nil {
			t.Fatal(err)
		}
		return obj
	}
	put(ogKindTrajectory, "trajectory_id", "tr", `{"trajectory_id":"tr","lifecycle_version":1,"subject_refs":{"doc_id":"d"}}`)
	put(ogKindTexDoc, "doc_id", "d", `{"doc_id":"d","current_revision_id":"head"}`)
	put(ogKindTexRev, "revision_id", "head", `{"revision_id":"head","doc_id":"d"}`)
	put(ogKindRun, "run_id", "latest", `{"loop_id":"latest","agent_id":"a","trajectory_id":"tr","created_at":"2026-01-01T00:00:00Z"}`)
	for _, obj := range []og.Object{
		put(ogKindRun, "run_id", "old", `{"loop_id":"old","trajectory_id":"tr","state":"completed"}`),
		put(ogKindTexRev, "revision_id", "old", `{"revision_id":"old","doc_id":"d"}`),
		put(ogKindManagementTask, "task_id", "task", `{"task_id":"task","state":"closed"}`),
		put(ogKindLifecycleCmd, "command_id", "cmd", `{"command_id":"cmd","trajectory_id":"tr"}`),
	} {
		sha := strings.Repeat("a", 64)
		p := ce.ColdPackRetireProjection{OwnerID: "o", ComputerID: "pc", ObjectKind: string(obj.ObjectKind), PackID: sha, ManifestSHA256: sha, UncompressedSHA256: sha, CanonicalIDsSHA256: sha, ProofVersion: 1, Items: []ce.ColdPackRetireItem{{CanonicalID: obj.CanonicalID, ContentHash: obj.ContentHash, VersionID: obj.VersionID}}}
		a, b := s.ogStore.StoryIndexGenerations()
		if _, err := s.RetireColdPackBatches(ctx, []ce.ColdPackRetireProjection{p}); err != nil {
			t.Fatal(err)
		}
		c, d := s.ogStore.StoryIndexGenerations()
		if obj.ObjectKind == ogKindTexRev {
			a++
			b++
		}
		if a != c || b != d {
			t.Errorf("%s generations got %d,%d want %d,%d", obj.ObjectKind, c, d, a, b)
		}
	}
	snap, err := s.GetLifecycleSnapshot(ctx, "o", "pc", "tr")
	if err != nil || snap.HeadRevision.RevisionID != "head" || snap.Activation.RunID != "latest" {
		t.Fatal(snap, err)
	}
	a, b := s.ogStore.StoryIndexGenerations()
	s.observeStoryBatchAfterCommit(&ce.ProjectionBatch{Ops: []ce.ProjectionOp{{Kind: ce.ProjectionOpColdPackRetire, Body: []byte("{")}}})
	if c, d := s.ogStore.StoryIndexGenerations(); c <= a || d <= b {
		t.Fatal("malformed retire did not invalidate")
	}
}
