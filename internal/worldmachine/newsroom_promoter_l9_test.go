package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func wmPromoterTestSourceEvent(t *testing.T, ctx context.Context, wm *Store, eventID, sourceID, publisher string, mentions []string, topicTags []string, at time.Time) {
	t.Helper()
	if err := wm.Arrive(ctx, Source{
		ID:              sourceID,
		ArrivedAt:       at,
		BodyRef:         "capture:" + sourceID,
		OriginPublisher: publisher,
		Mentions:        mentions,
	}); err != nil {
		t.Fatalf("Arrive(%s): %v", sourceID, err)
	}
	if err := wm.OpenOutcomeEvent(ctx, Event{
		Envelope: EventEnvelope{
			ID:             eventID,
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingSources,
			CreatedAt:      at,
			JoinedEntities: mentions,
			TopicTags:      topicTags,
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent(%s): %v", eventID, err)
	}
	if err := wm.Attach(ctx, sourceID, eventID, CaptureDeskEntityID, at); err != nil {
		t.Fatalf("Attach(%s->%s): %v", sourceID, eventID, err)
	}
}

func wmPromoterTestCiteTranscludes(t *testing.T, ctx context.Context, wm *Store, fromID, authorID, toID string, at time.Time) {
	t.Helper()
	if err := wm.Cite(ctx, Citation{
		FromEventID:    fromID,
		ToEventID:      toID,
		Kind:           CiteTranscludes,
		CreatedAt:      at,
		AuthorEntityID: authorID,
	}); err != nil {
		t.Fatalf("Cite(%s->%s): %v", fromID, toID, err)
	}
}

// Failure-first test for the live friedrich-merz sweep stall: DetectEmergentBeats
// counts external outlets through citations under Law L9, while
// PromoteEmergentBeatWithSnapshot must recount the same underlying outlets from
// the proposal's events/sources rather than only its direct SourceIDs.
//
// A cluster of 3 offbeat outcome events directly backed by reuters.com and
// citing a Choir story that transcludes an apnews.com-backed capture has two
// underlying external outlets and must promote cleanly. A single-outlet cited
// chain and owner-private sources must still be refused.
func TestPromoteEmergentBeatRecountsCitedOutletsUnderLawL9(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC)
	if _, err := BootstrapNewsroomTree(ctx, wm, nil, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Cited Choir story rev event backed by an apnews.com external capture.
	storyEvID := "wm:texture_rev:rev-cited-story"
	storyAuthor := NewsroomStoryEntityID("doc-cited-story")
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             storyEvID,
			AuthorEntityID: storyAuthor,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0.Add(1 * time.Minute),
			JoinedEntities: []string{"entity:cited_base"},
			TopicTags:      []string{"document:write", "doc:doc-cited-story"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Cited Choir story"}},
	}); err != nil {
		t.Fatalf("Call cited story: %v", err)
	}
	wmPromoterTestSourceEvent(t, ctx, wm, "ev-cited-base-ap", "src-cited-base-ap", "apnews.com", []string{"entity:cited_base"}, nil, t0.Add(2*time.Minute))
	wmPromoterTestCiteTranscludes(t, ctx, wm, storyEvID, storyAuthor, "ev-cited-base-ap", t0.Add(3*time.Minute))

	// Three offbeat outcome events, each directly backed by reuters.com and
	// transcluding the Choir story (whose underlying outlet is apnews.com).
	for i := 0; i < 3; i++ {
		evID := "ev-cited-off-" + string(rune('a'+i))
		srcID := "src-cited-reut-" + string(rune('a'+i))
		wmPromoterTestSourceEvent(t, ctx, wm, evID, srcID, "reuters.com", []string{"entity:cited_topic"}, nil, t0.Add(time.Duration(4+i)*time.Minute))
		wmPromoterTestCiteTranscludes(t, ctx, wm, evID, CaptureDeskEntityID, storyEvID, t0.Add(time.Duration(8+i)*time.Minute))
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	proposals := DetectEmergentBeats(snap, 3, 2)
	if len(proposals) != 1 {
		t.Fatalf("DetectEmergentBeats returned %d proposals, want 1: %+v", len(proposals), proposals)
	}
	p := proposals[0]
	if p.OutletCount != 2 || len(p.SourceIDs) != 3 {
		t.Fatalf("unexpected proposal outlets/sources: %+v", p)
	}
	beatEnt, _, err := PromoteEmergentBeat(ctx, wm, p, t0.Add(15*time.Minute))
	if err != nil {
		t.Fatalf("PromoteEmergentBeat refused cited 2-outlet cluster: %v (proposal=%+v)", err, p)
	}
	if beatEnt.ID != NewsroomBeatPrefix+p.ProposedSlug {
		t.Fatalf("promoted beat id = %q, want %q", beatEnt.ID, NewsroomBeatPrefix+p.ProposedSlug)
	}

	// Law L9 refusal: a cited chain that collapses to ONE external outlet
	// (reuters.com everywhere) is still refused even with forged DistinctOutlets.
	singleEvID := "wm:texture_rev:rev-single-story"
	singleAuthor := NewsroomStoryEntityID("doc-single-story")
	if err := wm.Call(ctx, Event{
		Envelope: EventEnvelope{
			ID:             singleEvID,
			AuthorEntityID: singleAuthor,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingClaim,
			CreatedAt:      t0.Add(20 * time.Minute),
			JoinedEntities: []string{"entity:single_base"},
			TopicTags:      []string{"document:write", "doc:doc-single-story"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: "Single-outlet Choir story"}},
	}); err != nil {
		t.Fatalf("Call single story: %v", err)
	}
	wmPromoterTestSourceEvent(t, ctx, wm, "ev-single-base-reut", "src-single-base-reut", "reuters.com", []string{"entity:single_base"}, nil, t0.Add(21*time.Minute))
	wmPromoterTestCiteTranscludes(t, ctx, wm, singleEvID, singleAuthor, "ev-single-base-reut", t0.Add(22*time.Minute))
	var singleEvents, singleSources []string
	for i := 0; i < 3; i++ {
		evID := "ev-single-off-" + string(rune('a'+i))
		srcID := "src-single-reut-" + string(rune('a'+i))
		wmPromoterTestSourceEvent(t, ctx, wm, evID, srcID, "reuters.com", []string{"entity:single_topic"}, nil, t0.Add(time.Duration(23+i)*time.Minute))
		wmPromoterTestCiteTranscludes(t, ctx, wm, evID, CaptureDeskEntityID, singleEvID, t0.Add(time.Duration(27+i)*time.Minute))
		singleEvents = append(singleEvents, evID)
		singleSources = append(singleSources, srcID)
	}
	if _, _, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "single-outlet-cited",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:single_topic"},
		EventIDs:        singleEvents,
		SourceIDs:       singleSources,
		DistinctOutlets: []string{"reuters.com", "apnews.com", "bbc.co.uk"},
	}, t0.Add(35*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeat single-outlet cited chain = %v, want ErrInvalidInput", err)
	}

	// Law L9 refusal: owner-private sources are still rejected outright.
	if err := wm.Arrive(ctx, Source{
		ID:        "src-promoter-private",
		ArrivedAt: t0.Add(36 * time.Minute),
		BodyRef:   "capture:src-promoter-private",
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": OwnerPrivateCaptureLabel,
		},
	}); err != nil {
		t.Fatalf("Arrive private source: %v", err)
	}
	if _, _, err := PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "private-source-cited",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:private_topic"},
		SourceIDs:       []string{"src-promoter-private"},
		DistinctOutlets: []string{"reuters.com", "apnews.com"},
	}, t0.Add(37*time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeat owner-private source = %v, want ErrInvalidInput", err)
	}
}

// Failure-first test for transitive owner-private provenance under Law L9:
// a proposal that directly names two public sources but cites an event whose
// citation chain reaches an owner-private source MUST be rejected, even though
// two (or more) public publishers would otherwise satisfy CorroborationMinOutlets.
// The detector and promoter share the same prebuilt Law L9 traversal, so the
// private-touching cluster is neither proposed nor promotable.
func TestPromoteEmergentBeatRejectsTransitiveOwnerPrivateProvenance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 22, 7, 20, 0, 0, time.UTC)
	if _, err := BootstrapNewsroomTree(ctx, wm, nil, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Owner-private source + event reached transitively through a citation.
	if err := wm.Arrive(ctx, Source{
		ID:              "src-trans-private",
		ArrivedAt:       t0.Add(time.Minute),
		BodyRef:         "capture:src-trans-private",
		OriginPublisher: "secret-outlet.example",
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": OwnerPrivateCaptureLabel,
		},
	}); err != nil {
		t.Fatalf("Arrive private source: %v", err)
	}
	if err := wm.OpenOutcomeEvent(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "ev-trans-private",
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingSources,
			CreatedAt:      t0.Add(2 * time.Minute),
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent private: %v", err)
	}
	if err := wm.Attach(ctx, "src-trans-private", "ev-trans-private", CaptureDeskEntityID, t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("Attach private: %v", err)
	}

	// Public middle event backed by bbc.co.uk that transcludes the private event.
	wmPromoterTestSourceEvent(t, ctx, wm, "ev-trans-mid", "src-trans-mid-bbc", "bbc.co.uk", []string{"entity:trans_private"}, nil, t0.Add(3*time.Minute))
	wmPromoterTestCiteTranscludes(t, ctx, wm, "ev-trans-mid", CaptureDeskEntityID, "ev-trans-private", t0.Add(4*time.Minute))

	// Two more public events (reuters.com and apnews.com) so >= 2 external
	// outlets would qualify under a naive direct/outlet count.
	wmPromoterTestSourceEvent(t, ctx, wm, "ev-trans-pub-reut", "src-trans-reut", "reuters.com", []string{"entity:trans_private"}, nil, t0.Add(5*time.Minute))
	wmPromoterTestSourceEvent(t, ctx, wm, "ev-trans-pub-ap", "src-trans-ap", "apnews.com", []string{"entity:trans_private"}, nil, t0.Add(6*time.Minute))

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// The shared Law L9 traversal sees the transitive private source without
	// counting it as an outlet.
	uo := UnderlyingOutlets(snap, "ev-trans-mid")
	if !uo.OwnerPrivateTouched {
		t.Fatalf("UnderlyingOutlets(ev-trans-mid) = %+v, want OwnerPrivateTouched=true", uo)
	}
	for _, out := range uo.Outlets {
		if out == "secret-outlet.example" {
			t.Fatalf("owner-private outlet leaked into UnderlyingOutlets: %+v", uo)
		}
	}

	// Detector must reject the private-touching cluster (no proposal).
	if props := DetectEmergentBeats(snap, 3, 2); len(props) != 0 {
		t.Fatalf("DetectEmergentBeats proposed private-touching cluster: %+v", props)
	}

	// Promoter must reject a caller-supplied proposal even with two direct
	// public sources and extra public events.
	_, _, err = PromoteEmergentBeat(ctx, wm, EmergentBeatProposal{
		ProposedSlug:    "transitive-private-cited",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:trans_private"},
		EventIDs:        []string{"ev-trans-pub-reut", "ev-trans-pub-ap", "ev-trans-mid"},
		SourceIDs:       []string{"src-trans-reut", "src-trans-ap"},
		DistinctOutlets: []string{"reuters.com", "apnews.com", "bbc.co.uk"},
	}, t0.Add(10*time.Minute))
	if !errors.Is(err, ErrEmergentBeatProposalRejected) || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeat transitive private provenance = %v, want ErrEmergentBeatProposalRejected wrapping ErrInvalidInput", err)
	}
	after, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after: %v", err)
	}
	if _, exists := after.Entities[NewsroomBeatPrefix+"transitive-private-cited"]; exists {
		t.Fatalf("rejected transitive-private proposal still registered a beat")
	}

	// Store/snapshot readiness failures are NOT proposal rejections.
	if _, _, err := PromoteEmergentBeatWithSnapshot(ctx, nil, snap, EmergentBeatProposal{ProposedSlug: "nil-store"}, t0); !errors.Is(err, ErrInvalidInput) || errors.Is(err, ErrEmergentBeatProposalRejected) {
		t.Fatalf("nil store error = %v, want plain ErrInvalidInput not ErrEmergentBeatProposalRejected", err)
	}
}

// Failure-first test for Law L9 detector/promoter parity on candidate event
// own citations: a collision candidate event that is directly backed by a
// public external source but whose own citation transcludes an owner-private
// source must be rejected identically by DetectEmergentBeats and the promoter.
// The detector must traverse the candidate event itself through the shared
// lawL9Index, not only the source's backing event.
func TestEmergentBeatCandidateOwnCitationOwnerPrivateRejectedByDetectorAndPromoter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wm := newTestNewsroomStore(t)
	t0 := time.Date(2026, 12, 22, 7, 40, 0, 0, time.UTC)
	if _, err := BootstrapNewsroomTree(ctx, wm, nil, t0); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}

	// Owner-private source reached through a citation from a public collision
	// candidate event.
	if err := wm.Arrive(ctx, Source{
		ID:              "src-cand-private",
		ArrivedAt:       t0.Add(1 * time.Minute),
		BodyRef:         "capture:src-cand-private",
		OriginPublisher: "secret-cand.example",
		Metadata: map[string]string{
			"owner_private":     "true",
			"provenance_labels": OwnerPrivateCaptureLabel,
		},
	}); err != nil {
		t.Fatalf("Arrive private: %v", err)
	}
	if err := wm.OpenOutcomeEvent(ctx, Event{
		Envelope: EventEnvelope{
			ID:             "ev-cand-private",
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingSources,
			CreatedAt:      t0.Add(2 * time.Minute),
			JoinedEntities: []string{"entity:cand_private"},
		},
	}); err != nil {
		t.Fatalf("OpenOutcomeEvent private: %v", err)
	}
	if err := wm.Attach(ctx, "src-cand-private", "ev-cand-private", CaptureDeskEntityID, t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("Attach private: %v", err)
	}

	// Three collision candidate events across three public publishers. Each is
	// directly public-backed, but its own citation reaches the private source.
	pubs := []string{"reuters.com", "apnews.com", "bbc.co.uk"}
	eventIDs := make([]string, 0, len(pubs))
	sourceIDs := make([]string, 0, len(pubs))
	for i, pub := range pubs {
		at := t0.Add(time.Duration(3+i) * time.Minute)
		pubEvID := fmt.Sprintf("ev-cand-pub-%d", i)
		srcID := fmt.Sprintf("src-cand-pub-%d", i)
		wmPromoterTestSourceEvent(t, ctx, wm, pubEvID, srcID, pub, []string{"entity:cand_topic"}, nil, at)
		colID := fmt.Sprintf("ev-cand-col-%d", i)
		if err := wm.RecordCollision(ctx, Event{
			Envelope: EventEnvelope{
				ID:               colID,
				AuthorEntityID:   CaptureDeskEntityID,
				Stroke:           StrokeOutcome,
				Tense:            TenseNowcast,
				BackingKind:      BackingEvents,
				InterventionMode: InterventionBaseline,
				CreatedAt:        at.Add(30 * time.Second),
				JoinedEntities:   []string{"entity:cand_topic"},
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: srcID,
				TargetEventID:   pubEvID,
				Relation:        CollisionAdds,
				Uncertainty:     0.2,
			}},
		}); err != nil {
			t.Fatalf("RecordCollision %d: %v", i, err)
		}
		// The candidate event's own corroborating citation reaches private provenance.
		wmPromoterTestCiteTranscludes(t, ctx, wm, colID, CaptureDeskEntityID, "ev-cand-private", at.Add(45*time.Second))
		eventIDs = append(eventIDs, colID)
		sourceIDs = append(sourceIDs, srcID)
	}

	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, evID := range eventIDs {
		uo := UnderlyingOutlets(snap, evID)
		if !uo.OwnerPrivateTouched {
			t.Fatalf("UnderlyingOutlets(%s) = %+v, want OwnerPrivateTouched=true from own citation", evID, uo)
		}
		for _, out := range uo.Outlets {
			if out == "secret-cand.example" {
				t.Fatalf("owner-private outlet leaked into UnderlyingOutlets(%s): %+v", evID, uo)
			}
		}
	}

	// Detector must not propose the cluster: each candidate event's own
	// citation reaches the private source.
	if props := DetectEmergentBeats(snap, 3, 2); len(props) != 0 {
		t.Fatalf("DetectEmergentBeats proposed cluster whose candidate event citation reaches private source: %+v", props)
	}

	// Promoter must reject the same proposal with the same provenance failure.
	_, _, err = PromoteEmergentBeatWithSnapshot(ctx, wm, snap, EmergentBeatProposal{
		ProposedSlug:    "cand-own-citation-private",
		ParentDeskID:    NewsroomFrontEntityID,
		TopicEntities:   []string{"entity:cand_topic"},
		EventIDs:        eventIDs,
		SourceIDs:       sourceIDs,
		DistinctOutlets: []string{"reuters.com", "apnews.com", "bbc.co.uk"},
	}, t0.Add(10*time.Minute))
	if !errors.Is(err, ErrEmergentBeatProposalRejected) || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("PromoteEmergentBeatWithSnapshot candidate own citation = %v, want ErrEmergentBeatProposalRejected wrapping ErrInvalidInput", err)
	}
	after, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot after: %v", err)
	}
	if _, exists := after.Entities[NewsroomBeatPrefix+"cand-own-citation-private"]; exists {
		t.Fatal("rejected candidate-own-citation proposal registered a beat")
	}
}
