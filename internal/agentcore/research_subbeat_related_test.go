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
//	   story.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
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
		vectorHits: []publishedStoryVectorHit{{PublicationID: pubID, Title: "Gemini Christmas breach", Score: 0.9}},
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
		"doc_id: " + docID,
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
		if err := rt.HandleSubbeatResearchHostInbox(ctx, owner, computer, deskmanifest.ResearchSubbeatHostInbox("transport/ports")); err != nil {
			t.Fatalf("HandleSubbeatResearchHostInbox: %v", err)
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
		if err := rt.HandleSubbeatResearchHostInbox(ctx, owner, computer, deskmanifest.ResearchSubbeatHostInbox("transport/ports")); err != nil {
			t.Fatalf("HandleSubbeatResearchHostInbox: %v", err)
		}
		if docs := storyDocs(t, rt, owner, computer); len(docs) != 2 {
			t.Fatalf("docs=%d want private + new = 2", len(docs))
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
