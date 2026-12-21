package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// Failure list for corpusd image generation race & waste fix (2026-12-21):
//  1. Story carryover: when a new publication version supersedes a version that already has a ready image, queuePublicationImage carries over that image_id with 0 gateway generation calls.
//  2. Publish <-> distribution draft race: when PublishTexture starts an async publication_version image generation and createDistributionDraftFromResolvedSource runs concurrently for that same publicationVersionID, the draft waits on the in-flight publication image and attaches it, resulting in 1 total gateway call and 0 distribution_draft image_attachments rows.
//  3. Failed/unpaid story publication: when a SourceTextureStory publication_version has no ready image, creating its distribution draft makes 0 paid gateway calls, while a standalone manual draft (empty publicationVersionID) still generates normally.
func TestImageCorpusStoryCarryoverAndPublishDraftRace(t *testing.T) {
	ctx := context.Background()
	f := newDistributionTestFixture(t)
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	pngBytes := corpusTestPNG(t)
	var genCalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		genCalls.Add(1)
		// Hold briefly so concurrent publish + distribution draft race is deterministic.
		time.Sleep(80 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(provider.ImageGenResult{
			Data: pngBytes, MediaType: "image/png", Provider: "chatgpt", Model: "gpt-6-luna",
		})
	}))
	t.Cleanup(gateway.Close)
	if err := f.svc.StartImageCorpus(t.Context(), gateway.URL); err != nil {
		t.Fatal(err)
	}

	// Publish v1 as an Autopaper auto story so paid generation is allowed.
	pub1, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-race-story", SourceRevisionID: "doc-race-story-rev-1",
		RevisionNumber: 1, Title: "Harbor wind turbines break monthly record",
		Content: "Offshore turbines supplied half the port grid in December.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture v1: %v", err)
	}
	// Immediately request a distribution draft while v1's image generation is in-flight.
	draft1 := f.createDraft(distributionCreateDraftRequest{
		SourceKind: distribution.SourceTextureStory, SourceID: pub1.PublicationVersionID,
		Platforms: []string{distribution.PlatformBluesky},
	})
	if draft1.Source.Image == nil || draft1.Source.Image.ImageURL == "" {
		t.Fatalf("draft1 did not inherit in-flight publication image: %+v", draft1.Source.Image)
	}
	if got := genCalls.Load(); got != 1 {
		t.Fatalf("v1 publish + concurrent draft triggered %d image generations, want 1", got)
	}
	var draftAttachmentRows int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT count(*) FROM image_attachments WHERE subject_kind='distribution_draft'`).Scan(&draftAttachmentRows); err != nil {
		t.Fatal(err)
	}
	if draftAttachmentRows != 0 {
		t.Fatalf("story draft created %d distribution_draft image_attachments rows, want 0", draftAttachmentRows)
	}

	// Publish v2 superseding v1 with an updated title: must carry over v1's ready image with 0 new gateway calls.
	pub2, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-race-story", SourceRevisionID: "doc-race-story-rev-2",
		RevisionNumber: 2, Title: "Completely rewritten headline after final tally",
		Content: "Final grid figures confirmed the port record.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture v2: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var v2Img ImageFields
	for time.Now().Before(deadline) {
		v2Img = f.svc.readImageAttachment(ctx, publicationImageSubject, pub2.PublicationVersionID)
		if v2Img.ImageURL != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if v2Img.ImageURL == "" || v2Img.ImageURL != draft1.Source.Image.ImageURL {
		t.Fatalf("v2 image = %+v, want carried-over %q", v2Img, draft1.Source.Image.ImageURL)
	}
	if got := genCalls.Load(); got != 1 {
		t.Fatalf("v2 carryover triggered extra image generation: calls=%d, want 1", got)
	}

	// Non-Autopaper owner publish (allowPaid=false, no corpus match) + draft must NOT trigger paid generation.
	pubUnpaid, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-unpaid-story", SourceRevisionID: "doc-unpaid-rev-1",
		RevisionNumber: 1, Title: "Private owner essay about alpine geology",
		Content: "Limestone strata fold across the ridge.", RequestedBy: f.owner, PublishMode: PublishModeOwner,
	})
	if err != nil {
		t.Fatalf("PublishTexture unpaid: %v", err)
	}
	_ = f.createDraft(distributionCreateDraftRequest{
		SourceKind: distribution.SourceTextureStory, SourceID: pubUnpaid.PublicationVersionID,
		Platforms: []string{distribution.PlatformBluesky},
	})
	if got := genCalls.Load(); got != 1 {
		t.Fatalf("unpaid story draft triggered paid image generation: calls=%d, want 1", got)
	}
}
