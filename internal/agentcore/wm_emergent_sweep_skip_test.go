package agentcore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func wmSweepTestOutcome(t *testing.T, ctx context.Context, wm *worldmachine.Store, eventID, sourceID, publisher string, mentions, topicTags []string, at time.Time) {
	t.Helper()
	if err := wm.Arrive(ctx, worldmachine.Source{
		ID:              sourceID,
		ArrivedAt:       at,
		BodyRef:         "capture:" + sourceID,
		OriginPublisher: publisher,
		Mentions:        mentions,
	}); err != nil {
		t.Fatalf("Arrive(%s): %v", sourceID, err)
	}
	if err := wm.OpenOutcomeEvent(ctx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             eventID,
			AuthorEntityID: worldmachine.CaptureDeskEntityID,
			Stroke:         worldmachine.StrokeOutcome,
			Tense:          worldmachine.TenseNowcast,
			BackingKind:    worldmachine.BackingSources,
			CreatedAt:      at,
			JoinedEntities: mentions,
			TopicTags:      topicTags,
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent(%s): %v", eventID, err)
	}
	if err := wm.Attach(ctx, sourceID, eventID, worldmachine.CaptureDeskEntityID, at); err != nil {
		t.Fatalf("Attach(%s->%s): %v", sourceID, eventID, err)
	}
}

// Failure-first test for the newsroom emergent-beat sweep stall: a private-
// provenance-touching cluster is rejected before proposal under the shared
// Law L9 traversal so it neither fails the sweep (triggering exponential sweep
// backoff) nor prevents other valid proposals from promoting.
//
// The invalid cluster is backed by reuters.com plus a citation into an
// owner-private event (whose apnews.com backing MUST NOT count under Law L9).
// The valid cluster is backed by reuters.com plus a cited Choir story
// transcluding an apnews.com capture, i.e. two genuine underlying external
// outlets.
func TestWMEmergentBeatSweepSkipsInvalidProposalAndCompletes(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-sweep-skip", rt.TextureComputerID()
	rt.selfdevRouteOwnerID = owner
	t0 := time.Date(2026, 12, 22, 7, 10, 0, 0, time.UTC)

	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, nil); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)

	// --- Invalid cluster: reuters.com + cited owner-private apnews.com event ---
	wmSweepTestOutcome(t, wmCtx, wm, "ev-skip-invalid-private", "src-skip-invalid-private-ap", "apnews.com", nil, []string{worldmachine.OwnerPrivateCaptureLabel}, t0.Add(1*time.Minute))
	for i := 0; i < 3; i++ {
		evID := "ev-skip-invalid-" + string(rune('a'+i))
		srcID := "src-skip-invalid-reut-" + string(rune('a'+i))
		wmSweepTestOutcome(t, wmCtx, wm, evID, srcID, "reuters.com", []string{"entity:invalid_topic"}, nil, t0.Add(time.Duration(2+i)*time.Minute))
		if err := wm.Cite(wmCtx, worldmachine.Citation{
			FromEventID:    evID,
			ToEventID:      "ev-skip-invalid-private",
			Kind:           worldmachine.CiteTranscludes,
			CreatedAt:      t0.Add(time.Duration(5+i) * time.Minute),
			AuthorEntityID: worldmachine.CaptureDeskEntityID,
		}); err != nil {
			t.Fatalf("Cite invalid %d: %v", i, err)
		}
	}

	// --- Valid cluster: reuters.com + cited Choir story -> apnews.com ---
	storyEvID := "wm:texture_rev:rev-skip-valid-story"
	storyAuthor := worldmachine.NewsroomStoryEntityID("doc-skip-valid-story")
	if err := wm.Call(wmCtx, worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:             storyEvID,
			AuthorEntityID: storyAuthor,
			Stroke:         worldmachine.StrokeOutcome,
			Tense:          worldmachine.TenseNowcast,
			BackingKind:    worldmachine.BackingClaim,
			CreatedAt:      t0.Add(10 * time.Minute),
			JoinedEntities: []string{"entity:valid_base"},
			TopicTags:      []string{"document:write", "doc:doc-skip-valid-story"},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Valid cited story"}},
	}); err != nil {
		t.Fatalf("Call valid story: %v", err)
	}
	wmSweepTestOutcome(t, wmCtx, wm, "ev-skip-valid-base", "src-skip-valid-base-ap", "apnews.com", []string{"entity:valid_base"}, nil, t0.Add(11*time.Minute))
	if err := wm.Cite(wmCtx, worldmachine.Citation{
		FromEventID:    storyEvID,
		ToEventID:      "ev-skip-valid-base",
		Kind:           worldmachine.CiteTranscludes,
		CreatedAt:      t0.Add(12 * time.Minute),
		AuthorEntityID: storyAuthor,
	}); err != nil {
		t.Fatalf("Cite valid story: %v", err)
	}
	for i := 0; i < 3; i++ {
		evID := "ev-skip-valid-" + string(rune('a'+i))
		srcID := "src-skip-valid-reut-" + string(rune('a'+i))
		wmSweepTestOutcome(t, wmCtx, wm, evID, srcID, "reuters.com", []string{"entity:valid_topic"}, nil, t0.Add(time.Duration(13+i)*time.Minute))
		if err := wm.Cite(wmCtx, worldmachine.Citation{
			FromEventID:    evID,
			ToEventID:      storyEvID,
			Kind:           worldmachine.CiteTranscludes,
			CreatedAt:      t0.Add(time.Duration(16+i) * time.Minute),
			AuthorEntityID: worldmachine.CaptureDeskEntityID,
		}); err != nil {
			t.Fatalf("Cite valid %d: %v", i, err)
		}
	}

	now := t0.Add(30 * time.Minute)
	proposals, promoted, err := rt.DetectAndPromoteEmergentBeats(ctx, owner, computer, 3, 2, true, now)
	if err != nil {
		t.Fatalf("DetectAndPromoteEmergentBeats returned error (one invalid proposal stalled the sweep): %v; proposals=%+v promoted=%+v", err, proposals, promoted)
	}
	if len(proposals) != 1 {
		t.Fatalf("expected only the valid proposal (private-touching cluster rejected by shared L9 traversal), got %+v", proposals)
	}
	if len(promoted) != 1 {
		t.Fatalf("promoted %d beats, want only the valid cluster (1): %+v", len(promoted), promoted)
	}
	if promoted[0].Metadata[worldmachine.NewsroomEmergentKey] != "true" {
		t.Fatalf("promoted beat missing emergent metadata: %+v", promoted[0])
	}
	validSlugFound := false
	for _, p := range proposals {
		if len(p.TopicEntities) > 0 && p.TopicEntities[0] == "entity:valid_topic" || containsString(p.TopicEntities, "entity:valid_topic") {
			if promoted[0].ID == worldmachine.NewsroomBeatPrefix+p.ProposedSlug {
				validSlugFound = true
			}
		}
	}
	if !validSlugFound {
		t.Fatalf("promoted beat %q does not match the valid proposal: %+v", promoted[0].ID, proposals)
	}

	// The full live horizon sweep pass must complete with no error on rescans.
	if settled, err := rt.runWMHorizonSweepPass(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("runWMHorizonSweepPass returned error with an invalid emergent proposal: %v", err)
	} else {
		_ = settled
	}
	snap, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if _, ok := snap.Entities[promoted[0].ID]; !ok {
		t.Fatalf("sweep lost promoted beat %s", promoted[0].ID)
	}
	if _, ok := snap.Entities[worldmachine.NewsroomBeatPrefix+"invalid-topic"]; ok {
		t.Fatalf("invalid owner-private-backed cluster was promoted")
	}
}

// Rejected-proposal skip vs store/scope ErrInvalidInput propagation: the loop
// skips ONLY ErrEmergentBeatProposalRejected, while plain ErrInvalidInput
// readiness/scope failures still surface as sweep errors.
func TestWMEmergentBeatSweepSkipsOnlyRejectedProposalSentinel(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-sweep-sentinel", rt.TextureComputerID()
	t0 := time.Date(2026, 12, 22, 7, 30, 0, 0, time.UTC)
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, nil); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmCtx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	// Insufficient-outlet proposal is a dedicated proposal rejection: skipped.
	rejected := worldmachine.EmergentBeatProposal{
		ProposedSlug:  "no-outlets-rejected",
		ParentDeskID:  worldmachine.NewsroomFrontEntityID,
		TopicEntities: []string{"entity:no_outlets"},
	}
	promoted, perr := rt.promoteEmergentBeatProposals(wmCtx, wm, snap, []worldmachine.EmergentBeatProposal{rejected}, t0)
	if perr != nil {
		t.Fatalf("promoteEmergentBeatProposals returned %v, want rejected proposal skipped", perr)
	}
	if len(promoted) != 0 {
		t.Fatalf("rejected proposal promoted %d beats, want 0", len(promoted))
	}

	// A plain ErrInvalidInput from a nil snapshot/store readiness must NOT be
	// treated as a rejected proposal and must propagate.
	_, plainErr := rt.promoteEmergentBeatProposals(wmCtx, wm, nil, []worldmachine.EmergentBeatProposal{rejected}, t0)
	if !errors.Is(plainErr, worldmachine.ErrInvalidInput) {
		t.Fatalf("nil-snapshot propagation = %v, want ErrInvalidInput", plainErr)
	}
	if errors.Is(plainErr, worldmachine.ErrEmergentBeatProposalRejected) {
		t.Fatalf("nil-snapshot readiness failure misclassified as rejected proposal: %v", plainErr)
	}

	// Invalid scope on DetectAndPromoteEmergentBeats also propagates as plain
	// ErrInvalidInput and is not suppressed.
	_, _, scopeErr := rt.DetectAndPromoteEmergentBeats(ctx, "", computer, 3, 2, true, t0)
	if !errors.Is(scopeErr, worldmachine.ErrInvalidInput) || errors.Is(scopeErr, worldmachine.ErrEmergentBeatProposalRejected) {
		t.Fatalf("invalid scope error = %v, want plain ErrInvalidInput", scopeErr)
	}
}
