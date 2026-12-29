package newsroom

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list and cluster assessment: conversion drops privacy and provenance,
// hides malformed and future clocks behind defaults, and duplicates raw text
// into source metadata. All three lose constraints at the evidence boundary.
// Refuse before journaling, bind public provenance to identity, and exercise
// horizon matching independently of settlement. Bootstrap must also refuse
// another actor occupying either desk ID.
func TestAdapterEvidenceAdmission(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	exec := newCountingResearchExecutor()
	e := openDurableTest(t, sc, t.TempDir(), true, exec)
	defer e.Close()
	before := durableWorkingSet(t, e)
	at := sc.Batches[1].At
	future := at.Add(time.Second).Format(time.RFC3339Nano)
	for name, change := range map[string]func(*worldmachine.CaptureIngestInput){
		"private":  func(c *worldmachine.CaptureIngestInput) { c.OwnerPrivate = true },
		"label":    func(c *worldmachine.CaptureIngestInput) { c.ProvenanceLabels = []string{" owner_private:note"} },
		"joined":   func(c *worldmachine.CaptureIngestInput) { c.ProvenanceLabels = []string{"public,owner_private:note"} },
		"metadata": func(c *worldmachine.CaptureIngestInput) { c.ExtraMetadata["owner_private"] = "true" },
		"metadata-label": func(c *worldmachine.CaptureIngestInput) {
			c.ExtraMetadata["provenance_labels"] = "owner_private:capture"
		},
		"internal":            func(c *worldmachine.CaptureIngestInput) { c.SourceDeskID = "desk:research" },
		"owned":               func(c *worldmachine.CaptureIngestInput) { c.URL = "https://choir.news/internal" },
		"publication":         func(c *worldmachine.CaptureIngestInput) { c.PublishedAt = "bad" },
		"availability":        func(c *worldmachine.CaptureIngestInput) { c.ExtraMetadata["available_at"] = "bad" },
		"delivery":            func(c *worldmachine.CaptureIngestInput) { c.ExtraMetadata["delivered_at"] = "bad" },
		"zero":                func(c *worldmachine.CaptureIngestInput) { c.PublishedAt = time.Time{}.Format(time.RFC3339Nano) },
		"future publication":  func(c *worldmachine.CaptureIngestInput) { c.PublishedAt = future },
		"future availability": func(c *worldmachine.CaptureIngestInput) { c.ExtraMetadata["available_at"] = future },
		"future delivery":     func(c *worldmachine.CaptureIngestInput) { c.ExtraMetadata["delivered_at"] = future },
		"masked arrival":      func(c *worldmachine.CaptureIngestInput) { c.ArrivedAt = at.Add(time.Second) },
		"inverted": func(c *worldmachine.CaptureIngestInput) {
			c.ArrivedAt = time.Time{}
			c.ExtraMetadata["delivered_at"] = at.Add(-time.Second).Format(time.RFC3339Nano)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := batchToCaptureBatch(sc.Batches[1])
			b.ID = name
			c := &b.Captures[1]
			c.Title = "confidential-marker"
			change(c)
			if err := e.Adapter().Submit(ctx, b); err == nil || strings.Contains(err.Error(), c.Title) {
				t.Fatalf("unsafe admission: %v", err)
			}
			if durableWorkingSet(t, e) != before || len(e.batchDigests) != 0 || len(e.captures) != 0 || exec.total() != 0 {
				t.Fatal("refusal changed state")
			}
		})
	}
}

func TestAdapterPublicProvenance(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	e := openDurableTest(t, sc, dir, true, nil)
	b := batchToCaptureBatch(sc.Batches[0])
	c := &b.Captures[0]
	c.BodyRef = "cap://original"
	c.SourceFeedID = "rss:origin"
	c.DocHash = "doc"
	c.ProvenanceLabels = []string{"wire", "wire"}
	c.PublishedAt = b.At.Add(-time.Hour).Format(time.RFC3339Nano)
	if err := e.Adapter().Submit(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openDurableTest(t, sc, dir, false, nil)
	defer e.Close()
	snap, err := e.wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Sources[worldmachine.CaptureSourceID(c.CaptureID)]
	if s.BodyRef != c.BodyRef || s.Metadata["doc_hash"] != "doc" || s.Metadata["source_feed_id"] != "rss:origin" || s.Metadata["provenance_labels"] != "wire,world_untrusted" || s.Metadata["available_at"] != c.ExtraMetadata["available_at"] || s.Metadata["published_at"] != c.PublishedAt {
		t.Fatalf("lost provenance: %+v", s)
	}
	if err := e.Adapter().Submit(ctx, b); err != nil {
		t.Fatal(err)
	}
	c.DocHash = "changed"
	if err := e.Adapter().Submit(ctx, b); err == nil {
		t.Fatal("changed provenance accepted as identical retry")
	}
	b.ID = "changed"
	b.At = b.At.Add(time.Minute)
	if err := e.Adapter().Submit(ctx, b); err != nil || len(e.conflicts) != 1 {
		t.Fatalf("changed provenance escaped conflict: %v", err)
	}
}

func TestAdapterLateWithoutTick(t *testing.T) {
	sc := mustScenario(t)
	e := openDurableTest(t, sc, t.TempDir(), true, nil)
	defer e.Close()
	for _, i := range []int{0, 1, 7} {
		if err := e.Adapter().Submit(context.Background(), batchToCaptureBatch(sc.Batches[i])); err != nil {
			t.Fatal(err)
		}
	}
	r := e.BuildReceipt()
	p := findPrediction(t, r, "corroboration", findIncident(t, r, "geography", "Storm warning closes").IncidentID)
	if !sc.Batches[7].At.After(p.Horizon) || len(p.Matches) > 0 || p.Status != "settled_lapsed" {
		t.Fatalf("late match: %+v", p)
	}
}

func TestDurableRefusesDeskCollision(t *testing.T) {
	sc := mustScenario(t)
	ctx := context.Background()
	for _, id := range []string{"desk:capture", fixtureResearchActor} {
		wm := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{OwnerID: sc.OwnerID, ComputerID: sc.ComputerID})
		if err := wm.PutEntity(ctx, worldmachine.Entity{ID: id, Kind: worldmachine.EntityDesk, Label: "Other", CreatedAt: sc.Start}); err != nil {
			t.Fatal(err)
		}
		e := Engine{wm: wm, sc: sc}
		if err := e.bootstrapDurableWorld(ctx); err == nil {
			t.Errorf("accepted collision on %s", id)
		}
	}
}
