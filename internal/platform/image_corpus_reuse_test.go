package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// Failure list for the no-auto-AI story image policy (owner ruling, 2026-12-21):
//  1. Publishing an Autopaper story triggers 0 gateway image generations and attaches no artwork.
//  2. A story draft for a publication version without an attachment makes 0 paid generation calls and creates 0 distribution_draft image_attachments rows.
//  3. A later version carries over a ready non-AI attachment from the superseded version with 0 gateway calls, but never carries over an AI-generated attachment.
func TestImageCorpusPublishNoAutoAIAndCarryoverNonAIOnly(t *testing.T) {
	ctx := context.Background()
	f := newDistributionTestFixture(t)
	if err := f.svc.StartDistribution(ctx); err != nil {
		t.Fatal(err)
	}
	var genCalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		genCalls.Add(1)
		_ = json.NewEncoder(w).Encode(provider.ImageGenResult{
			Data: corpusTestPNG(t), MediaType: "image/png", Provider: "chatgpt", Model: "gpt-6-luna",
		})
	}))
	t.Cleanup(gateway.Close)
	if err := f.svc.StartImageCorpus(t.Context(), gateway.URL); err != nil {
		t.Fatal(err)
	}

	// Publish v1 as an Autopaper auto story: no AI generation, no attachment.
	pub1, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-race-story", SourceRevisionID: "doc-race-story-rev-1",
		RevisionNumber: 1, Title: "Harbor wind turbines break monthly record",
		Content: "Offshore turbines supplied half the port grid in December.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture v1: %v", err)
	}
	if got := genCalls.Load(); got != 0 {
		t.Fatalf("publish v1 triggered %d AI image generations, want 0", got)
	}
	if status, exists, err := f.svc.publicationImageAttachmentStatus(ctx, pub1.PublicationVersionID); err != nil || exists {
		t.Fatalf("publish v1 attachment: status=%q exists=%v err=%v", status, exists, err)
	}
	draft1 := f.createDraft(distributionCreateDraftRequest{
		SourceKind: distribution.SourceTextureStory, SourceID: pub1.PublicationVersionID,
		Platforms: []string{distribution.PlatformBluesky},
	})
	if draft1.Source.Image != nil {
		t.Fatalf("draft1 acquired artwork from publish: %+v", draft1.Source.Image)
	}
	if got := genCalls.Load(); got != 0 {
		t.Fatalf("story draft triggered %d AI image generations, want 0", got)
	}
	var draftAttachmentRows int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT count(*) FROM image_attachments WHERE subject_kind='distribution_draft'`).Scan(&draftAttachmentRows); err != nil {
		t.Fatal(err)
	}
	if draftAttachmentRows != 0 {
		t.Fatalf("story draft created %d distribution_draft image_attachments rows, want 0", draftAttachmentRows)
	}

	// A researched, non-AI image attached to v1 carries over to v2 with 0 gateway calls.
	real, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Harbor photo"},
		Data:   corpusTestPNG(t), Title: "Harbor wind turbines",
	})
	if err != nil {
		t.Fatal(err)
	}
	realProv := real.provenance("source-licensed", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
		publicationImageSubject, pub1.PublicationVersionID, real.Asset.ID(), "web", "Harbor photo", mustJSON(realProv)); err != nil {
		t.Fatal(err)
	}
	pub2, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-race-story", SourceRevisionID: "doc-race-story-rev-2",
		RevisionNumber: 2, Title: "Completely rewritten headline after final tally",
		Content: "Final grid figures confirmed the port record.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture v2: %v", err)
	}
	f.svc.waitPublicationImage(ctx, pub2.PublicationVersionID)
	v2Img := f.svc.readImageAttachment(ctx, publicationImageSubject, pub2.PublicationVersionID)
	if v2Img.ImageURL == "" || v2Img.ImageProvenance == nil || v2Img.ImageProvenance.AI ||
		v2Img.ImageProvenance.ImageID != real.Asset.ID() {
		t.Fatalf("v2 image = %+v, want carried-over non-AI %s", v2Img, real.Asset.ID())
	}
	if got := genCalls.Load(); got != 0 {
		t.Fatalf("v2 carryover triggered image generation: calls=%d, want 0", got)
	}

	// An AI-generated attachment on the superseded version is never carried over.
	pubAI1, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-ai-story", SourceRevisionID: "doc-ai-story-rev-1",
		RevisionNumber: 1, Title: "Harbor solar array", Content: "The solar array opened.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture AI v1: %v", err)
	}
	aiItem, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "generated", Attribution: "AI illustration generated by Choir",
			AI: true, Disclosure: imagecorpus.Disclosure, Provider: "chatgpt", Model: "gpt-6-luna", PromptSHA: strings.Repeat("b", 64)},
		Data: corpusTestPNGSeed(t, 39), Title: "Harbor solar array",
	})
	if err != nil {
		t.Fatal(err)
	}
	aiProv := aiItem.provenance("generated", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
		publicationImageSubject, pubAI1.PublicationVersionID, aiItem.Asset.ID(), "web", "AI illustration", mustJSON(aiProv)); err != nil {
		t.Fatal(err)
	}
	pubAI2, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: f.owner, SourceDocID: "doc-ai-story", SourceRevisionID: "doc-ai-story-rev-2",
		RevisionNumber: 2, Title: "Harbor solar array", Content: "The solar array opened.", RequestedBy: f.owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture AI v2: %v", err)
	}
	f.svc.waitPublicationImage(ctx, pubAI2.PublicationVersionID)
	if got := f.svc.readImageAttachment(ctx, publicationImageSubject, pubAI2.PublicationVersionID); got.ImageURL != "" || got.ImageProvenance != nil {
		t.Fatalf("AI image was carried over to v2: %+v", got)
	}
	if status, exists, err := f.svc.publicationImageAttachmentStatus(ctx, pubAI2.PublicationVersionID); err != nil || exists {
		t.Fatalf("AI carryover left an attachment on v2: status=%q exists=%v err=%v", status, exists, err)
	}
	if got := genCalls.Load(); got != 0 {
		t.Fatalf("AI story publish triggered %d image generations, want 0", got)
	}
}
