package agentcore

// K27 P0 Lane B — Research subbeat tri-modal digest & duplicate-open guard.
//
// Failure list, written before the code:
//
//	D1 a subbeat Research run's first message carries no [Related stories
//	   (BM25 + graph + vector)] section for its open assignment;
//	D2 the related-stories section leaks private fields, omits the doc_id /
//	   route / signals / instruction, or is added when there are no hits;
//	D3 researchSubbeatHistoryBrief returns empty when there is no prior
//	   3-cast, starving a first-round subbeat of its related stories;
//	D4 openStoryFromSubbeatResearch opens a second story when another live
//	   offerable story already exists for the same assignment event_id;
//	D5 a private/non-offerable story on the same event suppresses a genuine new
//	   story;
//	D6 action "existing" rejected a live story's pub-... publication id from
//	   the tri-modal digest instead of resolving and feeding its local doc_id;
//	D7 action "existing" rejected a /pub/texture/... route for a live story
//	   (including one outside the 168h local index) instead of resolving it
//	   through the published-story reader and feeding its local doc_id;
//	D8 action "existing" still failed closed (no feed, no normalization) for an
//	   archived story publication, a foreign/out-of-scope publication, or a
//	   non-story document publication.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestSubbeatResearchDigestIncludesTriModalRelatedStories(t *testing.T) {
	rt, _, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	now := time.Now().UTC()
	docID := openStoryStamped(t, rt, owner, computer, "gemini-story", "Gemini Christmas breach", "", nil, now.Add(-time.Hour))
	pubID := types.StoryPublicationID(owner, docID)
	backend := &fakePublishedStoryBackend{
		keywordHits: []publishedStoryPieceHit{{
			PublicationID: pubID, RoutePath: "/pub/texture/gemini-christmas-breach",
			Title: "Gemini Christmas breach", Snippet: "lead about the breach", Kind: "story",
		}},
		vectorHits: []publishedStoryVectorHit{{PublicationID: "pub-read-only", Title: "Prior report", Score: 0.5}, {PublicationID: pubID, Title: "Gemini Christmas breach", Score: 0.9}},
		graphLinks: []publishedStoryRelatedLink{{
			PublicationID: pubID, Route: "/pub/texture/gemini-christmas-breach",
			Title: "Gemini Christmas breach", Dek: "lead about the breach", Reason: "entity",
		}},
	}
	installFakePublishedStoryBackend(t, rt, backend)

	assignment := types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  "assign-related-1",
		Subbeat:       "technology",
		Question:      "Did a new Gemini Christmas breach expose user data?",
		EventID:       "ev-gemini",
		CaptureIDs:    []string{"cap-1", "cap-2"},
	}
	if _, err := rt.AssignSubbeatResearch(context.Background(), owner, computer, assignment); err != nil {
		t.Fatal(err)
	}
	probe := &briefProbe{result: briefResult([]map[string]any{briefCapture(1, "breach confirmed")}, 0)}
	rt.researchBriefSearch = probe.search
	rec := &types.RunRecord{
		RunID: "run-subbeat-related", OwnerID: owner, ComputerID: computer,
		AgentID: deskmanifest.ResearchSubbeatInbox("technology"), ChannelID: deskmanifest.ResearchSubbeatInbox("technology"),
		AgentProfile: agentprofile.Research, AgentRole: agentprofile.Research, State: types.RunRunning,
	}
	objectgraph.ResetUndeclaredReads()
	stop := objectgraph.TrackUndeclaredReadsFromProduct()
	b := rt.researchBriefOpening(context.Background(), rec)
	stop()
	if b == nil || b.digest != nil {
		t.Fatalf("subbeat brief/digest = %+v", b)
	}
	opening := b.openingText()
	for _, want := range []string{
		"[Related stories (BM25 + graph + vector)]",
		"live_story_id: " + docID,
		`live_story_id: none (read-only/archived; do not use action "existing")`,
		"publication_id: " + pubID,
		"route: /pub/texture/gemini-christmas-breach",
		"title: \"Gemini Christmas breach\"",
		"signals: [bm25, vector, graph]",
		"lead about the breach",
		"choir.ReadStory",
		"choir.RelatedStories",
		`action "existing"`,
		"duplicate",
	} {
		if !strings.Contains(opening, want) {
			t.Errorf("subbeat opening lacks %q:\n%s", want, opening)
		}
	}
	if !b.res.labels.Has(types.LabelWorldUntrusted) {
		t.Errorf("related stories section did not carry world_untrusted label: %v", b.res.labels)
	}
	assertNoUndeclaredTextureReads(t)

	// D3: no prior host replies still yields the related-stories history
	// section (history alone is empty, related section is not).
	history, labels := rt.researchSubbeatHistoryBrief(context.Background(), owner, computer, "technology")
	if !strings.Contains(history, "[Related stories (BM25 + graph + vector)]") {
		t.Fatalf("history brief with no prior rounds lacks related section:\n%s", history)
	}
	if !labels.Has(types.LabelWorldUntrusted) {
		t.Errorf("history labels = %v", labels)
	}

	// D2: with no hits the section is omitted.
	rt.researchDeps = nil
	setPublishedStorySearchBackend(rt, nil)
	history, _ = rt.researchSubbeatHistoryBrief(context.Background(), owner, computer, "technology")
	if strings.Contains(history, "[Related stories") {
		t.Fatalf("empty retrieval still rendered a related section:\n%s", history)
	}
}

func TestOpenStoryFromSubbeatResearchRedirectsDuplicateEventToFeed(t *testing.T) {
	ctx := context.Background()
	t.Run("same event live offerable story is fed instead of opening a duplicate", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		existing := openStoryStamped(t, rt, owner, computer, "capture-router:open:ev-dup", "Harbor fire live story", "ev-dup", nil, time.Now().UTC().Add(-time.Hour))
		storyInbox := deskmanifest.DocumentInbox(existing)
		before, err := rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  "assign-dup-new",
			Subbeat:       "transport/ports",
			Question:      "Should a new story open for the harbor fire?",
			EventID:       "ev-dup",
			CaptureIDs:    []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "transport/ports", "assign-dup-new", types.ResearchSubbeatRecommendation{
			AssignmentID: "assign-dup-new", Subbeat: "transport/ports",
			Action: types.ResearchSubbeatActionNew, Title: "Harbor fire update", MainPoint: "More reporting.",
			Summary: "New reporting on the same harbor fire.",
		})
		if err := admitLatestForTest(ctx, rt, owner, computer, deskmanifest.AdmitterInbox(owner)); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		docs := storyDocs(t, rt, owner, computer)
		if len(docs) != 1 || docs[0].DocID != existing {
			t.Fatalf("duplicate story opened: docs=%d want only %s", len(docs), existing)
		}
		after, err := rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if err != nil {
			t.Fatal(err)
		}
		if after != before+1 {
			t.Fatalf("existing story inbox head %d -> %d, want one feed Cast", before, after)
		}
		feedID := researchSubbeatFeedRecordPrefix + "transport/ports:" + "assign-dup-new"
		found := false
		recs, err := rt.store.ListInboxRecords(ctx, owner, computer, storyInbox, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range recs {
			if rec.RecordID == feedID {
				found = true
			}
		}
		if !found {
			t.Fatalf("redirect did not commit feed Cast %s; records=%d", feedID, len(recs))
		}
		if rt.storyOpenRecordExists(ctx, owner, computer, researchSubbeatOpenRecordPrefix+"transport/ports:assign-dup-new") {
			t.Fatal("duplicate-open record was also committed")
		}
	})

	t.Run("same event private story does not block a genuine new story", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
		_ = openStoryStamped(t, rt, owner, computer, "private-open:ev-dup2", "Private harbor draft", "ev-dup2", []string{types.OwnerPrivateLabel("mail")}, time.Now().UTC().Add(-time.Hour))
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  "assign-dup-new-2",
			Subbeat:       "transport/ports",
			Question:      "Did the harbor fire escalate?",
			EventID:       "ev-dup2",
			CaptureIDs:    []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "transport/ports", "assign-dup-new-2", types.ResearchSubbeatRecommendation{
			AssignmentID: "assign-dup-new-2", Subbeat: "transport/ports",
			Action: types.ResearchSubbeatActionNew, Title: "Harbor fire escalation", MainPoint: "Escalation confirmed.",
			Summary: "Distinct incident detail confirmed.",
		})
		guard := rt.routerGuardFor(owner, computer)
		var observed, locked atomic.Bool
		previous := worldmachine.SetCommitObserverForTests(func(scope worldmachine.Scope, _, _, _ int) {
			if scope.OwnerID != owner || scope.ComputerID != computer {
				return
			}
			observed.Store(true)
			if guard.TryLock() {
				guard.Unlock()
			} else {
				locked.Store(true)
			}
		})
		defer worldmachine.SetCommitObserverForTests(previous)
		if err := admitLatestForTest(ctx, rt, owner, computer, deskmanifest.AdmitterInbox(owner)); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		if !observed.Load() || locked.Load() {
			t.Fatalf("registration observed=%v router guard held=%v", observed.Load(), locked.Load())
		}
		if docs := storyDocs(t, rt, owner, computer); len(docs) != 2 {
			t.Fatalf("docs=%d want private + new = 2", len(docs))
		}
	})
}

func seedSubbeatExistingStoryFixture(t *testing.T, rt *Runtime, owner, computer, recordID string, storyAt time.Time) string {
	t.Helper()
	ctx := context.Background()
	doc := openStoryOf(t, rt.store, owner, computer, recordID, "Harbor fire", "Whether the harbor fire is contained", "", []string{"d1"}, storyAt)
	first := capItem("d1", "First report of harbor fire", "https://www.bbc.co.uk/news/1", "")
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{first}); err != nil {
		t.Fatal(err)
	}
	seedStoryFeedDisposition(t, rt, owner, computer, "d1", doc)
	return doc
}

func storyInboxHead(t *testing.T, rt *Runtime, owner, computer, docID string) int64 {
	t.Helper()
	head, err := rt.store.InboxHead(context.Background(), owner, computer, deskmanifest.DocumentInbox(docID))
	if err != nil {
		t.Fatal(err)
	}
	return head
}

func assertSubbeatFeedCastCommitted(t *testing.T, rt *Runtime, owner, computer, docID, slug, assignmentID string) {
	t.Helper()
	ctx := context.Background()
	storyInbox := deskmanifest.DocumentInbox(docID)
	feedID := researchSubbeatFeedRecordPrefix + slug + ":" + assignmentID
	recs, err := rt.store.ListInboxRecords(ctx, owner, computer, storyInbox, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.RecordID == feedID {
			return
		}
	}
	t.Fatalf("feed Cast %s not committed to %s; records=%d", feedID, storyInbox, len(recs))
}

// commitSubbeatExistingReportRefused commits an action "existing" final report
// through the real bind/commit path and returns the refusal error.
func commitSubbeatExistingReportRefused(t *testing.T, rt *Runtime, owner, computer, slug, assignmentID, storyID string) error {
	t.Helper()
	ctx := context.Background()
	desk := deskmanifest.ResearchSubbeatInbox(slug)
	host := deskmanifest.AdmitterInbox(owner)
	rec := types.ResearchSubbeatRecommendation{
		SchemaVersion: types.ResearchSubbeatRecommendationSchemaV1,
		AssignmentID:  assignmentID, Subbeat: slug,
		Action: types.ResearchSubbeatActionExisting, StoryID: storyID, Summary: "Attempt existing target.",
	}
	packet, err := json.Marshal(map[string]any{
		"kind": "evidence_update", "work_disposition": types.WorkItemCompleted,
		"summary": rec.Summary, "recommendation": rec,
		"claims":  []map[string]any{{"claim_id": "c1", "text": "Confirmed.", "source_ids": []string{"s1"}}},
		"sources": []map[string]any{{"source_id": "s1", "kind": "capture", "target": map[string]any{"capture_id": "d1", "uri": "https://www.bbc.co.uk/news/1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := rt.store.ReaderCursor(ctx, owner, computer, desk, desk)
	head, _ := rt.store.InboxHead(ctx, owner, computer, desk)
	red := &rlmCallReduction{
		mb: rt, ledger: rt.store, records: cellRecords{inbox: desk, after: after, through: head},
		scope: ReductionScope{OwnerID: owner, ComputerID: computer, FromAgentID: desk, DeskAgentID: desk, FromRole: deskmanifest.ResearcherName(), RunID: "run-" + assignmentID, CellID: "cell-" + assignmentID},
		rec:   &types.RunRecord{RunID: "run-" + assignmentID, OwnerID: owner, ComputerID: computer, AgentID: desk, AgentProfile: deskmanifest.ResearcherName()},
	}
	_, err = red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
		LocalID: "r1", Kind: yaegikernel.IntentReport, ToDesk: host, Packet: string(packet),
	}}, &ReductionReceipt{})
	return err
}

// D6: action "existing" with a live story's pub-... publication id from the
// tri-modal digest resolves to the live local doc_id, normalizes the committed
// recommendation, and feeds that story.
func TestSubbeatResearchExistingAcceptsPublicationID(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	existingDoc := seedSubbeatExistingStoryFixture(t, rt, owner, computer, "cell-1:cast:existing-pub", time.Now().UTC().Add(-time.Minute))
	pubID := types.StoryPublicationID(owner, existingDoc)
	const (
		slug = "transport/ports"
		asgn = "assign-existing-pub"
	)
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  asgn,
		Subbeat:       slug,
		Question:      "Does an existing story already cover the harbor fire?",
		CaptureIDs:    []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, owner, computer, slug, asgn, types.ResearchSubbeatRecommendation{
		AssignmentID: asgn, Subbeat: slug,
		Action:  types.ResearchSubbeatActionExisting,
		StoryID: pubID,
		Summary: "Existing harbor fire story already covers the incident.",
	})
	out, ok, err := rt.ResearchSubbeatOutcome(ctx, owner, computer, slug, asgn)
	if err != nil || !ok {
		t.Fatalf("ResearchSubbeatOutcome: ok=%v err=%v", ok, err)
	}
	if out.Recommendation.StoryID != existingDoc {
		t.Fatalf("normalized story_id = %q, want live doc_id %q", out.Recommendation.StoryID, existingDoc)
	}
	before := storyInboxHead(t, rt, owner, computer, existingDoc)
	if err := admitLatestForTest(ctx, rt, owner, computer, deskmanifest.AdmitterInbox(owner)); err != nil {
		t.Fatalf("AdmitResearchReport: %v", err)
	}
	if after := storyInboxHead(t, rt, owner, computer, existingDoc); after != before+1 {
		t.Fatalf("story inbox head = %d, want %d", after, before+1)
	}
	assertSubbeatFeedCastCommitted(t, rt, owner, computer, existingDoc, slug, asgn)
	if docs := storyDocs(t, rt, owner, computer); len(docs) != 1 || docs[0].DocID != existingDoc {
		t.Fatalf("publication-id existing target changed story set: %+v", docs)
	}
}

// D7: action "existing" with a /pub/texture/... route for a live local story
// older than the 168h local index resolves through PublishedStoryReader
// (publication id + source_doc_id), normalizes, and feeds the live doc_id.
func TestSubbeatResearchExistingAcceptsRouteViaPublishedStoryReader(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	oldAt := time.Now().UTC().Add(-200 * time.Hour)
	existingDoc := seedSubbeatExistingStoryFixture(t, rt, owner, computer, "cell-1:cast:existing-route", oldAt)
	setStoryDocumentUpdatedAt(t, rt, map[string]time.Time{existingDoc: oldAt})
	pubID := types.StoryPublicationID(owner, existingDoc)
	const route = "/pub/texture/harbor-fire-route"
	backend := &fakePublishedStoryBackend{readResult: &researchtools.PublishedStoryResult{
		SourceKind:           "publication_version",
		PublicationID:        pubID,
		PublicationVersionID: "obj:choir.publication_version:" + owner + ":route-1",
		SourceDocID:          existingDoc,
		RoutePath:            route,
		PermalinkPath:        route + "/v1",
		Title:                "Harbor fire",
		BlockCount:           1,
		Blocks:               []researchtools.PublishedStoryBlock{{ID: "b1", Kind: "paragraph", Text: "Harbor fire contained."}},
	}}
	installFakePublishedStoryBackend(t, rt, backend)
	const (
		slug = "transport/ports"
		asgn = "assign-existing-route"
	)
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  asgn,
		Subbeat:       slug,
		Question:      "Does the harbor fire route already cover the incident?",
		CaptureIDs:    []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, owner, computer, slug, asgn, types.ResearchSubbeatRecommendation{
		AssignmentID: asgn, Subbeat: slug,
		Action:  types.ResearchSubbeatActionExisting,
		StoryID: route,
		Summary: "The routed harbor fire story already covers the incident.",
	})
	if len(backend.readRefs) == 0 || backend.readRefs[len(backend.readRefs)-1].Route != route {
		t.Fatalf("route target was not resolved via PublishedStoryReader: refs=%+v", backend.readRefs)
	}
	out, ok, err := rt.ResearchSubbeatOutcome(ctx, owner, computer, slug, asgn)
	if err != nil || !ok {
		t.Fatalf("ResearchSubbeatOutcome: ok=%v err=%v", ok, err)
	}
	if out.Recommendation.StoryID != existingDoc {
		t.Fatalf("normalized story_id = %q, want live doc_id %q", out.Recommendation.StoryID, existingDoc)
	}
	before := storyInboxHead(t, rt, owner, computer, existingDoc)
	if err := admitLatestForTest(ctx, rt, owner, computer, deskmanifest.AdmitterInbox(owner)); err != nil {
		t.Fatalf("AdmitResearchReport: %v", err)
	}
	if after := storyInboxHead(t, rt, owner, computer, existingDoc); after != before+1 {
		t.Fatalf("story inbox head = %d, want %d", after, before+1)
	}
	assertSubbeatFeedCastCommitted(t, rt, owner, computer, existingDoc, slug, asgn)
}

// archiveSubbeatStoryForTest cancels a story doc's live trajectory and archives
// the document through the store's lifecycle authority.
func archiveSubbeatStoryForTest(t *testing.T, rt *Runtime, owner, computer, docID string) {
	t.Helper()
	ctx := objectgraph.WithReader(context.Background(), objectgraph.WriterManagement)
	doc, err := rt.store.GetLifecycleDocument(ctx, owner, computer, docID)
	if err != nil {
		t.Fatalf("load story document %s: %v", docID, err)
	}
	if doc.ArchivedAt != nil {
		return
	}
	traj, err := rt.store.GetLifecycleTrajectory(ctx, owner, computer, doc.TrajectoryID)
	if err != nil {
		t.Fatalf("load story trajectory %s: %v", doc.TrajectoryID, err)
	}
	cancel := types.CancelLifecycleRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "cancel-archive:" + docID,
		TrajectoryID: doc.TrajectoryID, ExpectedLifecycleVersion: traj.LifecycleVersion,
		ExpectedHeadRevisionID: doc.CurrentRevisionID, Reason: "test archive story",
	}
	cancel.CommandDigest, _ = store.ComputeCancelLifecycleDigest(cancel)
	if _, err := rt.store.CancelLifecycleTrajectory(ctx, cancel); err != nil {
		t.Fatalf("cancel story trajectory %s: %v", doc.TrajectoryID, err)
	}
	archived, err := rt.store.ArchiveTextureDocumentAuthority(ctx, docID, owner, computer)
	if err != nil || archived.ArchivedAt == nil {
		t.Fatalf("archive story document %s: archived=%+v err=%v", docID, archived, err)
	}
}

// D8: action "existing" still fails closed when a publication id resolves to
// an archived story, an out-of-scope story, or a non-story document.
func TestSubbeatResearchExistingPublicationTargetsFailClosed(t *testing.T) {
	ctx := context.Background()

	t.Run("archived story publication id", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		archivedDoc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:archived-pub", "Archived story", "Point", "", []string{"d1"}, time.Now().UTC().Add(-time.Hour))
		archiveSubbeatStoryForTest(t, rt, owner, computer, archivedDoc)
		pubID := types.StoryPublicationID(owner, archivedDoc)
		installFakePublishedStoryBackend(t, rt, &fakePublishedStoryBackend{readResult: &researchtools.PublishedStoryResult{
			PublicationID: pubID, SourceDocID: archivedDoc, RoutePath: "/pub/texture/archived-story", Title: "Archived story",
		}})
		const (
			slug = "health"
			asgn = "assign-archived-pub"
		)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  asgn, Subbeat: slug, Question: "Is the archived story target live?", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		err := commitSubbeatExistingReportRefused(t, rt, owner, computer, slug, asgn, pubID)
		if err == nil || !errors.Is(err, errSubbeatInvalidStoryTarget) || !strings.Contains(err.Error(), "archived") {
			t.Fatalf("archived publication target error = %v, want archived errSubbeatInvalidStoryTarget", err)
		}
	})

	t.Run("foreign owner story publication id", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		foreignOwner := "owner-other"
		foreignDoc := openStoryOf(t, rt.store, foreignOwner, computer, "cell-other:cast:1", "Foreign story", "Not this owner's story", "", []string{"d1"}, time.Now().UTC().Add(-time.Minute))
		foreignPub := types.StoryPublicationID(foreignOwner, foreignDoc)
		installFakePublishedStoryBackend(t, rt, &fakePublishedStoryBackend{readResult: &researchtools.PublishedStoryResult{
			PublicationID: foreignPub, SourceDocID: foreignDoc, RoutePath: "/pub/texture/foreign-story", Title: "Foreign story",
		}})
		const (
			slug = "health"
			asgn = "assign-foreign-pub"
		)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  asgn, Subbeat: slug, Question: "Is the foreign publication in scope?", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		if err := commitSubbeatExistingReportRefused(t, rt, owner, computer, slug, asgn, foreignPub); err == nil {
			t.Fatal("foreign publication target was accepted")
		}
	})

	t.Run("unknown publication id", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		installFakePublishedStoryBackend(t, rt, &fakePublishedStoryBackend{readErr: errors.New("not found")})
		unknownPub := "pub-0123456789abcdef0123456789abcdef"
		const (
			slug = "health"
			asgn = "assign-unknown-pub"
		)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  asgn, Subbeat: slug, Question: "Is the unknown publication live?", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		if err := commitSubbeatExistingReportRefused(t, rt, owner, computer, slug, asgn, unknownPub); err == nil {
			t.Fatal("unknown publication target was accepted")
		}
	})

	t.Run("non-story document publication id", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		now := time.Now().UTC()
		notebook := "doc-notebook-pub"
		if err := rt.store.CreateDocument(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Document{
			DocID: notebook, OwnerID: owner, ComputerID: computer, Title: "Notebook",
			CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		pubID := types.StoryPublicationID(owner, notebook)
		installFakePublishedStoryBackend(t, rt, &fakePublishedStoryBackend{readResult: &researchtools.PublishedStoryResult{
			PublicationID: pubID, SourceDocID: notebook, RoutePath: "/pub/texture/notebook", Title: "Notebook",
		}})
		const (
			slug = "health"
			asgn = "assign-notebook-pub"
		)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  asgn, Subbeat: slug, Question: "Is the notebook publication a story?", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		if err := commitSubbeatExistingReportRefused(t, rt, owner, computer, slug, asgn, pubID); err == nil {
			t.Fatal("non-story document publication target was accepted")
		}
	})
}

// Ensure the JSON shape of the digest section's hit matches the REPL result
// type (doc_id / publication_id / route / signals round-trip).
func TestRelatedStoryHitJSONShape(t *testing.T) {
	raw, _ := json.Marshal(RelatedStoryHit{
		PublicationID: "pub-0123456789abcdef0123456789abcdef", DocID: "doc-1",
		Route: "/pub/texture/x", Title: "X", Signals: []string{"bm25", "vector", "graph"},
	})
	for _, key := range []string{`"publication_id"`, `"doc_id"`, `"route"`, `"signals"`, `"title"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("hit JSON lacks %s: %s", key, raw)
		}
	}
}

// Failure list: publication reads drop old live documents, surface archived or
// foreign IDs, follow a cycle indefinitely, or hide a transient backend error.
// ReadStory and vector enrichment must agree with final report validation.
type subbeatMergeBackend struct {
	fakePublishedStoryBackend
	results map[string]*researchtools.PublishedStoryResult
	calls   int
}

func (b *subbeatMergeBackend) ReadPublishedStory(ctx context.Context, ref texturewrite.PublishedStoryRef, _, _ int) (*researchtools.PublishedStoryResult, error) {
	b.calls++
	if b.calls > 5 {
		return nil, errors.New("too many reads")
	}
	if res := b.results[ref.PublicationID]; res != nil {
		return res, nil
	}
	return nil, context.DeadlineExceeded
}
func TestSubbeatPublishedStorySurvivor(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	old := time.Now().UTC().Add(-200 * time.Hour)
	live := seedSubbeatExistingStoryFixture(t, rt, owner, computer, "cell-1:cast:old", old)
	setStoryDocumentUpdatedAt(t, rt, map[string]time.Time{live: old})
	archived := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:dup", "Duplicate", "Point", "", []string{"d1"}, old)
	archiveSubbeatStoryForTest(t, rt, owner, computer, archived)
	foreign := openStoryOf(t, rt.store, "other-owner", computer, "cell-1:cast:foreign", "Foreign", "Point", "", []string{"d1"}, old)
	other := openStoryOf(t, rt.store, owner, "other-computer", "cell-1:cast:other", "Other", "Point", "", []string{"d1"}, old)
	if err := rt.store.CreateDocument(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Document{DocID: "notebook", OwnerID: owner, ComputerID: computer, Title: "Notebook", CreatedAt: old, UpdatedAt: old}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, doc string
		hops      int
		want      string
	}{
		{"source", live, 0, live}, {"single", live, 1, live}, {"multi", live, 4, live}, {"too long", live, 5, ""}, {"cycle", "", 2, ""}, {"archived", archived, 1, ""}, {"foreign", foreign, 1, ""}, {"other computer", other, 1, ""}, {"nonstory", "notebook", 1, ""}, {"timeout", "", 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &subbeatMergeBackend{results: map[string]*researchtools.PublishedStoryResult{}}
			setPublishedStorySearchBackend(rt, b)
			defer setPublishedStorySearchBackend(rt, nil)
			first := types.StoryPublicationID(owner, archived)
			id := first
			for i := 0; i < tc.hops; i++ {
				next := types.StoryPublicationID(owner, string(rune('a'+i)))
				if tc.name == "cycle" && i == 1 {
					next = first
				}
				b.results[id] = &researchtools.PublishedStoryResult{PublicationID: id, SourceDocID: archived, MergedInto: next}
				id = next
			}
			if tc.doc != "" {
				b.results[id] = &researchtools.PublishedStoryResult{PublicationID: id, SourceDocID: tc.doc}
			}
			got, err := rt.resolveLiveStoryTarget(ctx, owner, computer, first)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("resolve = %q %v", got, err)
			}
			if tc.name == "timeout" {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("lost timeout: %v", err)
				}
			} else if err != nil && !strings.Contains(err.Error(), `use action "hold"`) {
				t.Fatalf("missing guidance: %v", err)
			}
			if b.calls > 5 || tc.name == "cycle" && b.calls != 2 {
				t.Fatalf("reads = %d", b.calls)
			}
			b.calls = 0
			story, err := rt.readPublishedStoryFull(ctx, owner, computer, first, 100)
			if err != nil || story.DocID != tc.want || story.PublicationID != first {
				t.Fatalf("read = %+v %v", story, err)
			}
			b.calls = 0
			b.vectorHits = []publishedStoryVectorHit{{PublicationID: first, Title: "Historical", Score: 1}}
			hits := rt.retrieveRelatedStories(ctx, owner, computer, relatedStoryQuery{Query: "Historical"}).Stories
			if len(hits) != 1 || hits[0].DocID != tc.want {
				t.Fatalf("hits = %+v", hits)
			}
		})
	}
}
