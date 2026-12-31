package agentcore

// K27 P0 Lane B — System 1 story-match tri-modal shortlist.
//
// Failure list, written before the code:
//
//	M1 an earlier live story pushed past the 60-story chronological window
//	   (80 newer unrelated stories) is not offered to Jev even when the waiting
//	   capture's keywords/vector/graph match it;
//	M2 a story whose opening Cast is private/mail, non-publish-auto, or from
//	   another owner/computer leaks into the candidates through a corpusd hit;
//	M3 retrieval hits duplicate a chronological candidate, or blow past the
//	   bounded candidate count;
//	M4 the tri-modal shortlist costs a second Jev call or crosses the vendor
//	   request budget.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// openStoryStamped commits an opening Cast for one story at at (for tests that
// need a controlled updated_at / event_id / labels).
func openStoryStamped(t *testing.T, rt *Runtime, owner, computer, id, headline, eventID string, labels []string, at time.Time) string {
	t.Helper()
	management := "management:" + owner
	subjectRefs := map[string]string{}
	if eventID != "" {
		subjectRefs["event_id"] = eventID
	}
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: id,
		Kind: types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
		EmitterKind: types.CommitmentEmitterAgent,
		Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: captureRouterOpenObjective},
		Cast: &types.CommitmentCast{
			Publish: types.CastPublishAuto, Captures: []string{id + "-cap"},
			MainPoint: captureRouterMainPoint,
			EvidencePacket: &types.EvidencePacket{
				Version: types.EvidencePacketVersion, Headline: headline,
				Captures:      []types.EvidenceCapture{{CaptureID: id + "-cap", Title: headline}},
				LeadSummaries: []string{headline + ": OPENINGLEAD"},
			},
		},
		Inbox: types.StoryOpenInbox(), SenderInbox: management,
		SubjectRefs: subjectRefs,
		Provenance:  types.CommitmentProvenance{AgentID: management, Labels: labels, CommittedAt: at.UTC().Format(time.RFC3339Nano)},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "cell-records:" + id, Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := rt.store.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("open stamped story %s: %v", id, err)
	}
	if len(receipt.Records) != 1 || !receipt.Records[0].OpenedStory {
		t.Fatalf("story %s not opened: %+v", id, receipt.Records)
	}
	return docOfStoryRef(receipt.Records[0].Inbox)
}

// setStoryDocumentUpdatedAt rewrites the stored updated_at of the named story
// documents so a test can order them deterministically (the store sets now on
// story open).
func setStoryDocumentUpdatedAt(t *testing.T, rt *Runtime, stamps map[string]time.Time) {
	t.Helper()
	rows, err := rt.store.DB().Query(`SELECT canonical_id, metadata FROM og_objects WHERE object_kind = 'choir.texture_document'`)
	if err != nil {
		t.Fatal(err)
	}
	updates := map[string]time.Time{}
	for rows.Next() {
		var canonicalID, rawMeta string
		if err := rows.Scan(&canonicalID, &rawMeta); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		var meta map[string]any
		if json.Unmarshal([]byte(rawMeta), &meta) != nil {
			continue
		}
		docID, _ := meta["doc_id"].(string)
		if docID == "" {
			docID, _ = meta["canonical_id"].(string)
		}
		if at, ok := stamps[docID]; ok {
			updates[canonicalID] = at.UTC()
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(updates) == 0 {
		t.Fatalf("no story documents matched %d stamps", len(stamps))
	}
	for canonicalID, at := range updates {
		if _, err := rt.store.DB().Exec(`UPDATE og_objects SET updated_at = ? WHERE canonical_id = ?`, at.Format(time.RFC3339Nano), canonicalID); err != nil {
			t.Fatalf("update %s updated_at: %v", canonicalID, err)
		}
	}
}

// M1–M4: 80 unrelated stories published after an earlier Gemini story push it
// past the 60-story chronological cap; the tri-modal shortlist still delivers
// it first into eventStoryCandidates and into the one Jev call.
func TestEventStoryCandidatesTriModalHitPastChronologicalCap(t *testing.T) {
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, _, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	_ = judge
	now := time.Now().UTC()

	earlyDoc := openStoryStamped(t, rt, owner, computer, "early-gemini", "Gemini Christmas breach exposes user data", "ev-gemini-early", nil, now.Add(-100*time.Hour))
	privateDoc := openStoryStamped(t, rt, owner, computer, "private-gemini", "Gemini private draft from mail", "", []string{types.OwnerPrivateLabel("mail")}, now.Add(-99*time.Hour))
	stamps := map[string]time.Time{
		earlyDoc:   now.Add(-100 * time.Hour),
		privateDoc: now.Add(-99 * time.Hour),
	}
	var filler []string
	for i := 0; i < 80; i++ {
		id := fmt.Sprintf("filler-%02d", i)
		doc := openStoryStamped(t, rt, owner, computer, id, fmt.Sprintf("Unrelated municipal story %d", i), "", nil, now.Add(-time.Duration(i+1)*time.Minute))
		filler = append(filler, doc)
		stamps[doc] = now.Add(-time.Duration(i+1) * time.Minute)
	}
	setStoryDocumentUpdatedAt(t, rt, stamps)

	earlyPub := types.StoryPublicationID(owner, earlyDoc)
	privatePub := types.StoryPublicationID(owner, privateDoc)
	const foreignPub = "pub-ffffffffffffffffffffffffffffffff"
	backend := &fakePublishedStoryBackend{
		keywordHits: []publishedStoryPieceHit{
			{PublicationID: earlyPub, RoutePath: "/pub/texture/gemini-christmas", Title: "Gemini Christmas breach exposes user data", Snippet: "lead", Kind: "story"},
			{PublicationID: privatePub, RoutePath: "/pub/texture/private", Title: "Gemini private draft from mail", Kind: "story"},
			{PublicationID: foreignPub, RoutePath: "/pub/texture/foreign", Title: "Another owner's Gemini story", Kind: "story"},
		},
		vectorHits: []publishedStoryVectorHit{
			{PublicationID: earlyPub, Title: "Gemini Christmas breach exposes user data", Score: 0.93},
			{PublicationID: foreignPub, Title: "Another owner's Gemini story", Score: 0.88},
		},
		graphLinks: []publishedStoryRelatedLink{
			{PublicationID: earlyPub, Route: "/pub/texture/gemini-christmas", Title: "Gemini Christmas breach exposes user data", Reason: "entity"},
			{PublicationID: privatePub, Title: "Gemini private draft from mail", Reason: "capture"},
		},
	}
	installFakePublishedStoryBackend(t, rt, backend)

	ctx := context.Background()
	waiting := []eventInput{capItem("new-gemini", "Gemini Christmas breach hits more users", "https://www.bbc.co.uk/news/gemini", "Google confirms the Christmas breach.")}
	cands := rt.eventStoryCandidatesFor(ctx, owner, computer, waiting)

	// The earlier story is offered first and carries all three signals.
	if len(cands) == 0 || cands[0].DocID != earlyDoc {
		t.Fatalf("earlier story not first among %d candidates: first=%+v", len(cands), firstStoryCandidate(cands))
	}
	if got := strings.Join(cands[0].Signals, ","); got != "bm25,vector,graph" {
		t.Fatalf("earlier story signals = %q, want bm25,vector,graph", got)
	}
	if len(cands) > eventStoryCandidates+eventStoryMatchLimit {
		t.Fatalf("candidate count %d over bound %d", len(cands), eventStoryCandidates+eventStoryMatchLimit)
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c.DocID] {
			t.Fatalf("duplicate candidate %s", c.DocID)
		}
		seen[c.DocID] = true
		if c.DocID == privateDoc {
			t.Fatalf("private opening leaked into candidates: %+v", c)
		}
	}
	if len(cands) <= eventStoryCandidates {
		t.Errorf("tri-modal match did not extend past the chronological cap: %d candidates", len(cands))
	}
	for _, f := range filler[:5] {
		if !seen[f] {
			t.Errorf("recent chronological candidate %s missing", f)
		}
	}
	if len(backend.keywordQueries) == 0 || !strings.Contains(backend.keywordQueries[0], "Gemini") {
		t.Errorf("query did not carry capture terms: %v", backend.keywordQueries)
	}

	// End to end: one flush is still one Jev call, and the earlier story is in
	// the state/questions Jev sees.
	rt.SetCandidateJudge(&eventJudge{answers: map[string]eventAnswer{}})
	inner := rt.candidateJudge.(*eventJudge)
	report, err := rt.resolveEvents(ctx, owner, computer, waiting)
	if err != nil {
		t.Fatal(err)
	}
	if inner.callCount() != 1 || report.Calls != 1 {
		t.Fatalf("Jev calls = %d (report %d), want 1", inner.callCount(), report.Calls)
	}
	inner.mu.Lock()
	raw, _ := json.Marshal(inner.calls[len(inner.calls)-1])
	asked := inner.asked[len(inner.asked)-1]
	inner.mu.Unlock()
	if !strings.Contains(string(raw), "Gemini Christmas breach exposes user data") {
		t.Fatalf("earlier story missing from Jev state: %s", raw)
	}
	if strings.Contains(string(raw), "Gemini private draft from mail") || strings.Contains(string(raw), "Another owner's Gemini story") {
		t.Fatalf("private/foreign story leaked into Jev state: %s", raw)
	}
	if asked["k1_story"] == nil {
		t.Fatalf("story question not offered: %v", asked)
	}
}

func firstStoryCandidate(cands []storyCandidate) storyCandidate {
	if len(cands) == 0 {
		return storyCandidate{}
	}
	return cands[0]
}

// M2/M3: retrieval errors fail open to the chronological shortlist, and a
// failed corpusd never fails the flush.
func TestEventStoryCandidatesFailOpenWhenTriModalErrors(t *testing.T) {
	rt, _, owner, computer := clusterRuntime(t, map[string]eventAnswer{}, map[string]string{})
	now := time.Now().UTC()
	doc := openStoryStamped(t, rt, owner, computer, "recent-story", "Recent harbor report", "", nil, now)
	backend := &fakePublishedStoryBackend{
		keywordErr: errors.New("corpusd timeout"),
		vectorErr:  context.DeadlineExceeded,
		graphErr:   errors.New("403"),
	}
	installFakePublishedStoryBackend(t, rt, backend)
	cands := rt.eventStoryCandidatesFor(context.Background(), owner, computer, []eventInput{capItem("c1", "Harbor report", "https://www.bbc.co.uk/news/x", "")})
	if len(cands) != 1 || cands[0].DocID != doc {
		t.Fatalf("failed tri-modal retrieval lost the chronological shortlist: %+v", cands)
	}
}
