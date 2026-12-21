package platform

// Prominence carried from a live Texture revision through the published
// version manifest to the public front row. Failure list:
//
//  FP1 A publish drops the computer's normalized prominence score, so the
//      front row has no prominence and the host scorer cannot write it to
//      scores.json.
//  FP2 A later version's prominence is not reflected on the front row, or an
//      old version's prominence leaks onto a new version that has none.
//  FP3 An out-of-range prominence is accepted into the immutable manifest.

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestPublishCarriesProminenceToTheFrontRow(t *testing.T) { // FP1 FP2
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	pub := func(doc string, n int, title string, prom *float64) (*PublishTextureResponse, error) {
		return svc.PublishTexture(context.Background(), PublishTextureRequest{
			OwnerID:          "paper-owner",
			SourceDocID:      doc,
			SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, n),
			RevisionNumber:   n,
			Title:            title,
			Content:          "Body " + title + ".",
			RequestedBy:      "paper-owner",
			PublishMode:      PublishModeAuto,
			Prominence:       prom,
		})
	}
	if _, err := pub("doc-prom", 1, "Prominent story", testFloatPtr(0.8)); err != nil {
		t.Fatalf("publish v1: %v", err)
	}
	page, err := svc.ListFrontStories(context.Background(), 0, "")
	if err != nil || len(page.Stories) != 1 {
		t.Fatalf("front = %+v err=%v", page, err)
	}
	if page.Stories[0].Prominence == nil || *page.Stories[0].Prominence != 0.8 {
		t.Fatalf("front v1 prominence = %v, want 0.8", page.Stories[0].Prominence)
	}
	if _, err := pub("doc-prom", 2, "Prominent story", testFloatPtr(0.3)); err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	page, err = svc.ListFrontStories(context.Background(), 0, "")
	if err != nil || len(page.Stories) != 1 {
		t.Fatalf("front v2 = %+v err=%v", page, err)
	}
	if page.Stories[0].Prominence == nil || *page.Stories[0].Prominence != 0.3 {
		t.Fatalf("front v2 prominence = %v, want 0.3", page.Stories[0].Prominence)
	}
	// A version with no prominence carries none, never the previous version's.
	if _, err := pub("doc-prom", 3, "Prominent story", nil); err != nil {
		t.Fatalf("publish v3: %v", err)
	}
	page, err = svc.ListFrontStories(context.Background(), 0, "")
	if err != nil || len(page.Stories) != 1 {
		t.Fatalf("front v3 = %+v err=%v", page, err)
	}
	if page.Stories[0].Prominence != nil {
		t.Fatalf("front v3 prominence = %v, want nil (no leak from older version)", *page.Stories[0].Prominence)
	}
}

func TestPublishRefusesOutOfRangeProminence(t *testing.T) { // FP3
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	for _, p := range []float64{-0.1, 1.1} {
		_, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
			OwnerID:          "paper-owner",
			SourceDocID:      "doc-bad-prom",
			SourceRevisionID: "doc-bad-prom-rev-1",
			RevisionNumber:   1,
			Title:            "Bad prominence",
			Content:          "Body.",
			RequestedBy:      "paper-owner",
			PublishMode:      PublishModeAuto,
			Prominence:       testFloatPtr(p),
		})
		if err == nil {
			t.Fatalf("publish accepted prominence %v", p)
		}
	}
}

func TestPublishStripsProminenceForNonPlatformModes(t *testing.T) {
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	for i, mode := range []string{PublishModeOwner, PublishModeOpinion} {
		doc := fmt.Sprintf("doc-nonauto-%d", i)
		res, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
			OwnerID:          "tenant-owner",
			SourceDocID:      doc,
			SourceRevisionID: doc + "-rev-1",
			RevisionNumber:   1,
			Title:            "Tenant piece",
			Content:          "Body.",
			RequestedBy:      "tenant-owner",
			PublishMode:      mode,
			AuthorLabel:      "writer-abc123",
			Prominence:       testFloatPtr(1.0),
		})
		if err != nil {
			t.Fatalf("publish mode=%s: %v", mode, err)
		}
		verCID, err := publicationVersionCanonicalID("tenant-owner", res.PublicationVersionID)
		if err != nil {
			t.Fatalf("build version cid: %v", err)
		}
		manifest, err := svc.frontManifest(context.Background(), NewObjectGraphStore(store), verCID)
		if err != nil {
			t.Fatalf("frontManifest mode=%s: %v", mode, err)
		}
		if manifest.Prominence != nil {
			t.Fatalf("mode=%s retained prominence=%v, want nil", mode, *manifest.Prominence)
		}
	}
}

func testFloatPtr(v float64) *float64 { return &v }
