package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestSubbeatResearch_CaptureWaitsForResearchBeforeOpenOrFeed(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "open"
		if existing {
			name = "feed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{
				"Second report of the New York Harbor fire": {target: "First report of the New York Harbor fire"},
			}})
			topics := wmExtractCaptureMentions("First report of the New York Harbor fire", "")
			if len(topics) == 0 {
				t.Fatal("missing harbor topic")
			}
			if _, err := worldmachine.BootstrapNewsroomTree(wmKernelContext(ctx), rt.store.WorldMachine(owner, computer), []worldmachine.NewsroomBeatSpec{{Slug: "transport/ports", TopicEntities: topics}}, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			first := capItem("d1", "First report of the New York Harbor fire", "https://www.bbc.co.uk/news/1", "")
			second := capItem("d2", "Second report of the New York Harbor fire", "https://www.dw.com/en/2", "")
			inputs := []eventInput{first, second}
			var existingDoc, inbox string
			var before int64
			if existing {
				if _, err := rt.resolveEvents(ctx, owner, computer, inputs[:1]); err != nil {
					t.Fatal(err)
				}
				existingDoc = openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Harbor fire", "Whether the New York Harbor fire is contained", "", []string{"d1"}, time.Now().UTC().Add(-time.Minute))
				seedStoryFeedDisposition(t, rt, owner, computer, "d1", existingDoc)
				inbox = deskmanifest.DocumentInbox(existingDoc)
				var err error
				before, err = rt.store.InboxHead(ctx, owner, computer, inbox)
				if err != nil {
					t.Fatal(err)
				}
				inputs = inputs[1:]
			}
			if _, err := rt.resolveEvents(ctx, owner, computer, inputs); err != nil {
				t.Fatal(err)
			}
			if existing {
				after, err := rt.store.InboxHead(ctx, owner, computer, inbox)
				if err != nil {
					t.Fatal(err)
				}
				if after != before {
					t.Fatalf("story inbox advanced before Research reported: %d -> %d", before, after)
				}
			}
			desk := deskmanifest.ResearchSubbeatInbox("transport/ports")
			requests, err := rt.store.ListInboxRecords(ctx, owner, computer, desk, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(requests) != 1 {
				t.Fatalf("got %d subbeat research requests, want 1", len(requests))
			}
			assignment, ok := researchSubbeatAssignmentOfRecord(requests[0])
			if !ok {
				t.Fatalf("record is not a typed ResearchSubbeatAssignment: %+v", requests[0])
			}
			if assignment.Subbeat != "transport/ports" || len(assignment.CaptureIDs) != 2 {
				t.Fatalf("unexpected assignment: %+v", assignment)
			}
			if existing && assignment.CandidateStoryID != existingDoc {
				t.Fatalf("CandidateStoryID = %q, want %q", assignment.CandidateStoryID, existingDoc)
			}
			docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
			if err != nil {
				t.Fatal(err)
			}
			wantDocs := 0
			if existing {
				wantDocs = 1
			}
			if len(docs) != wantDocs {
				t.Fatalf("got %d stories before Research reported, want %d", len(docs), wantDocs)
			}
		})
	}
}

func commitSubbeatFinalReportForTest(t *testing.T, rt *Runtime, owner, computer, slug, assignmentID string, rec types.ResearchSubbeatRecommendation, proposals ...types.SubbeatResearchReport) {
	t.Helper()
	ctx := context.Background()
	desk := deskmanifest.ResearchSubbeatInbox(slug)
	host := deskmanifest.AdmitterInbox(owner)
	var extra types.SubbeatResearchReport
	if len(proposals) > 0 {
		extra = proposals[0]
	}
	citation := "d1"
	if question, err := rt.store.GetCommitmentRecord(ctx, owner, computer, types.SubbeatResearchAssignmentRecordID(slug, assignmentID)); err == nil && question != nil && question.Cast != nil && len(question.Cast.Captures) > 0 {
		citation = question.Cast.Captures[0]
	}
	packet, err := json.Marshal(map[string]any{
		"attributed_claims": extra.AttributedClaims, "claim_settlements": extra.ClaimSettlements,
		"kind":             "evidence_update",
		"work_disposition": types.WorkItemCompleted,
		"summary":          rec.Summary,
		"recommendation":   rec,
		"claims":           []map[string]any{{"claim_id": "c1", "text": "Independent sources confirm the development.", "source_ids": []string{"s1"}}},
		"sources":          []map[string]any{{"source_id": "s1", "kind": "capture", "target": map[string]any{"capture_id": citation, "title": "First report", "uri": "https://www.bbc.co.uk/news/1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := rt.store.ReaderCursor(ctx, owner, computer, desk, desk)
	head, _ := rt.store.InboxHead(ctx, owner, computer, desk)
	red := &rlmCallReduction{
		mb:      rt,
		ledger:  rt.store,
		records: cellRecords{inbox: desk, after: after, through: head},
		scope: ReductionScope{
			OwnerID:     owner,
			ComputerID:  computer,
			FromAgentID: desk,
			DeskAgentID: desk,
			FromRole:    deskmanifest.ResearcherName(),
			RunID:       "run-subbeat-" + assignmentID,
			CellID:      "cell-subbeat-" + assignmentID,
			Labels:      rt.runLabelSet("run-subbeat-" + assignmentID),
		},
		rec: &types.RunRecord{RunID: "run-subbeat-" + assignmentID, OwnerID: owner, ComputerID: computer, AgentID: desk, AgentProfile: deskmanifest.ResearcherName()},
	}
	_, err = red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
		LocalID: "r1",
		Kind:    yaegikernel.IntentReport,
		ToDesk:  host,
		Packet:  string(packet),
	}}, &ReductionReceipt{})
	if err != nil {
		t.Fatalf("commit subbeat report: %v", err)
	}
}

func TestSubbeatResearch_AdmitterAppliesVerifiedRecommendations(t *testing.T) {
	ctx := context.Background()

	t.Run("new opens story once and satisfies auto-publish source resolution", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{
			"Second report of the New York Harbor fire": {target: "First report of the New York Harbor fire"},
		}})
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("d1", "First report of the New York Harbor fire", "https://www.bbc.co.uk/news/1", ""),
			capItem("d2", "Second report of the New York Harbor fire", "https://www.dw.com/en/2", ""),
		}); err != nil {
			t.Fatal(err)
		}
		desk := deskmanifest.ResearchSubbeatInbox("offbeats")
		reqs, err := rt.store.ListInboxRecords(ctx, owner, computer, desk, 0, 0)
		if err != nil || len(reqs) != 1 {
			t.Fatalf("list subbeat requests = %d, %v", len(reqs), err)
		}
		a, ok := researchSubbeatAssignmentOfRecord(reqs[0])
		if !ok {
			t.Fatal("missing assignment")
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "offbeats", a.AssignmentID, types.ResearchSubbeatRecommendation{
			AssignmentID: a.AssignmentID,
			Subbeat:      "offbeats",
			Action:       types.ResearchSubbeatActionNew,
			Title:        "Fire breaks out at New York Harbor terminal",
			MainPoint:    "Emergency crews respond to a major blaze at New York Harbor confirmed by two independent outlets.",
			Summary:      "Verified by BBC and DW captures.",
			ThreeCast: &types.ThreeCast{
				Pastcast:        &types.CastFactor{Summary: "Prior week saw routine terminal inspections."},
				Nowcast:         &types.CastFactor{Summary: "Active fire confirmed at New York Harbor terminal."},
				ForecastSummary: "Port authority casualty and closure figures expected within 6 hours.",
			},
		})
		host := deskmanifest.AdmitterInbox(owner)
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		// Second call must be idempotent.
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport replay: %v", err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(docs) != 1 {
			t.Fatalf("got %d opened stories, want 1", len(docs))
		}
		storyInbox := deskmanifest.DocumentInbox(docs[0].DocID)
		storyRecs, err := rt.store.ListInboxRecords(ctx, owner, computer, storyInbox, 0, 0)
		if err != nil || len(storyRecs) == 0 {
			t.Fatalf("story inbox records = %d, %v", len(storyRecs), err)
		}
		if !isRouterOpeningCast(storyRecs[0]) {
			t.Fatalf("opened story Cast %q must satisfy isRouterOpeningCast for auto-publish source resolution", storyRecs[0].RecordID)
		}
	})

	t.Run("existing feeds verified story once", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		existingDoc := openStoryOf(t, rt.store, owner, computer, "cell-1:cast:c1", "Harbor fire", "Whether the harbor fire is contained", "", []string{"d1"}, time.Now().UTC().Add(-time.Minute))
		storyInbox := deskmanifest.DocumentInbox(existingDoc)
		before, err := rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if err != nil {
			t.Fatal(err)
		}
		// Seed verified captures in the stub capture store via resolveEvents.
		first := capItem("d1", "First report of harbor fire", "https://www.bbc.co.uk/news/1", "")
		if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{first}); err != nil {
			t.Fatal(err)
		}
		seedStoryFeedDisposition(t, rt, owner, computer, "d1", existingDoc)
		before, err = rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID:     "asgn-existing-1",
			Subbeat:          "transport/ports",
			Question:         "Assess new harbor update",
			CandidateStoryID: existingDoc,
			CaptureIDs:       []string{"d1", "d2"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "transport/ports", "asgn-existing-1", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-existing-1",
			Subbeat:      "transport/ports",
			Action:       types.ResearchSubbeatActionExisting,
			StoryID:      existingDoc,
			Summary:      "Second outlet confirms containment setback.",
		}, types.SubbeatResearchReport{AttributedClaims: []types.SubbeatAttributedClaim{{
			SpeakerEntityID: "absent", SubjectEntityIDs: []string{"subject"}, SourceCaptureIDs: []string{"d1"}, Statement: "No matching speaker", DomainTag: "ports", StatedAt: time.Now().UTC(),
		}}})
		host := deskmanifest.AdmitterInbox(owner)
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		after, err := rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if err != nil {
			t.Fatal(err)
		}
		if after != before+1 {
			t.Fatalf("story inbox head = %d, want %d", after, before+1)
		}
		// Replay does not double-feed.
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("replay AdmitResearchReport: %v", err)
		}
		afterReplay, _ := rt.store.InboxHead(ctx, owner, computer, storyInbox)
		if afterReplay != after {
			t.Fatalf("story inbox advanced on replay: %d -> %d", after, afterReplay)
		}
	})

	t.Run("hold touches zero stories", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-hold-1",
			Subbeat:      "sports",
			Question:     "Check whether pundit comment warrants a story",
			CaptureIDs:   []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "sports", "asgn-hold-1", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-hold-1",
			Subbeat:      "sports",
			Action:       types.ResearchSubbeatActionHold,
			Reason:       "Routine punditry with no material development.",
			Summary:      "Retained as background only.",
		})
		host := deskmanifest.AdmitterInbox(owner)
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(docs) != 0 {
			t.Fatalf("hold created %d stories, want 0", len(docs))
		}
	})
}

func TestSubbeatResearch_PersistentPastcastNowcastForecastInBrief(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-model-1",
		Subbeat:      "health",
		Question:     "Investigate regional clinic closure",
		CaptureIDs:   []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-model-1", types.ResearchSubbeatRecommendation{
		AssignmentID: "asgn-model-1",
		Subbeat:      "health",
		Action:       types.ResearchSubbeatActionHold,
		Reason:       "Awaiting ministry verification.",
		Summary:      "Local clinic closed temporarily.",
		ThreeCast: &types.ThreeCast{
			Pastcast:        &types.CastFactor{Summary: "Clinic budget shortfall flagged last month."},
			Nowcast:         &types.CastFactor{Summary: "Outpatient wing paused; emergency triage status disputed."},
			ForecastSummary: "Health ministry directive likely within 24h.",
		},
	})
	// Round 1 already advanced desk cursor to seq 1 when the final report committed; open round 2.
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-model-2",
		Subbeat:      "health",
		Question:     "Reassess after ministry circular",
		CaptureIDs:   []string{"d2"},
	}); err != nil {
		t.Fatal(err)
	}
	history, _ := rt.researchSubbeatHistoryBrief(ctx, owner, computer, "health")
	for _, want := range []string{"Pastcast:", "Clinic budget shortfall", "Nowcast:", "Outpatient wing paused", "Forecast:", "Health ministry directive"} {
		if !strings.Contains(history, want) {
			t.Fatalf("subbeat history brief missing %q:\n%s", want, history)
		}
	}
}

func TestSubbeatResearch_PeerCrossSubbeatFourStrokeCoordination(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	healthDesk := deskmanifest.ResearchSubbeatInbox("health")
	indiaDesk := deskmanifest.ResearchSubbeatInbox("india")
	if _, err := rt.ensureResearchSubbeatDeskAgent(ctx, owner, computer, healthDesk); err != nil {
		t.Fatal(err)
	}

	// Open a host assignment round on Health so Health is at hop 0 -> 1.
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-health-coord-1",
		Subbeat:      "health",
		Question:     "Investigate regional hospital directive",
		CaptureIDs:   []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}

	// Health cannot address Texture, management, itself, or India's host inbox.
	for _, forbidden := range []string{"texture:doc-1", deskmanifest.AdmitterInbox("other"), healthDesk, "research-host:india"} {
		if _, err := ResolveAddress(healthDesk, owner, forbidden); err == nil {
			t.Fatalf("ResolveAddress(%s -> %s) succeeded, want refusal", healthDesk, forbidden)
		}
	}

	// Health sends a 4-stroke forecast-bearing Cast to peer India.
	p := 0.72
	w := 0.8
	healthRed := &rlmCallReduction{
		mb:     rt,
		ledger: rt.store,
		scope: ReductionScope{
			OwnerID:     owner,
			ComputerID:  computer,
			FromAgentID: healthDesk,
			DeskAgentID: healthDesk,
			FromRole:    deskmanifest.ResearcherName(),
			RunID:       "run-health-1",
			CellID:      "cell-health-1",
		},
		rec: &types.RunRecord{RunID: "run-health-1", OwnerID: owner, ComputerID: computer, AgentID: healthDesk, AgentProfile: deskmanifest.ResearcherName()},
	}
	_, err := healthRed.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
		LocalID:   "c1",
		Kind:      yaegikernel.IntentCast,
		ToDesk:    indiaDesk,
		Objective: "Does the state order halt emergency care or only outpatient clinics?",
		Statement: `{"main_point":"Expect India's order to confirm an administrative directive without suspending emergency care."}`,
		Req:       &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient},
	}}, &ReductionReceipt{})
	if err != nil {
		t.Fatalf("peer subbeat Cast health -> india failed: %v", err)
	}

	// India receives the Cast in its inbox and can wake without a story document.
	indiaRecs, err := rt.store.ListInboxRecords(ctx, owner, computer, indiaDesk, 0, 0)
	if err != nil || len(indiaRecs) != 1 {
		t.Fatalf("india inbox records = %d, %v", len(indiaRecs), err)
	}
	if !indiaRecs[0].IsCast() || indiaRecs[0].SenderInbox != healthDesk {
		t.Fatalf("unexpected peer Cast record: %+v", indiaRecs[0])
	}
	wakes, err := rt.store.ListUnprojectedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wokeIndia := false
	for _, wk := range wakes {
		if wk.TargetAgentID == indiaDesk && wk.Kind == store.InboxRecordWakeKind {
			wokeIndia = true
		}
	}
	if !wokeIndia {
		t.Fatalf("expected inbox_record wake for peer subbeat %s", indiaDesk)
	}

	// India (answering a peer Cast) cannot chain a 2nd-hop Cast to a 3rd subbeat (blocks A->B->C / A->B->A cycles).
	indiaChainRed := &rlmCallReduction{
		mb:     rt,
		ledger: rt.store,
		scope: ReductionScope{
			OwnerID:     owner,
			ComputerID:  computer,
			FromAgentID: indiaDesk,
			DeskAgentID: indiaDesk,
			FromRole:    deskmanifest.ResearcherName(),
			RunID:       "run-india-chain",
			CellID:      "cell-india-chain",
		},
		rec: &types.RunRecord{RunID: "run-india-chain", OwnerID: owner, ComputerID: computer, AgentID: indiaDesk, AgentProfile: deskmanifest.ResearcherName()},
	}
	if _, cerr := indiaChainRed.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
		LocalID:   "c-chain",
		Kind:      yaegikernel.IntentCast,
		ToDesk:    deskmanifest.ResearchSubbeatInbox("finance"),
		Objective: "Chain hop 2 should be refused",
		Req:       &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient},
	}}, &ReductionReceipt{}); cerr == nil {
		t.Fatal("2nd-hop peer Cast india -> finance succeeded; want hop-depth refusal")
	}

	// India returns a sourced ReportPacket back to Health (4-stroke Outcome).
	replyPkt, _ := json.Marshal(map[string]any{
		"kind":             "evidence_update",
		"work_disposition": types.WorkItemCompleted,
		"summary":          "State directive pauses outpatient budget; emergency wards remain open (Texture rev-42).",
		"claims":           []map[string]any{{"claim_id": "c1", "text": "Emergency wards remain open under circular 42.", "source_ids": []string{"s1"}}},
		"sources":          []map[string]any{{"source_id": "s1", "kind": "capture", "target": map[string]any{"capture_id": "cap-india-42", "title": "Health circular", "uri": "https://choir.news/pub/texture/india-health/v42"}}},
	})
	indiaHead, _ := rt.store.InboxHead(ctx, owner, computer, indiaDesk)
	indiaRed := &rlmCallReduction{
		mb:      rt,
		ledger:  rt.store,
		records: cellRecords{inbox: indiaDesk, after: 0, through: indiaHead},
		scope: ReductionScope{
			OwnerID:     owner,
			ComputerID:  computer,
			FromAgentID: indiaDesk,
			DeskAgentID: indiaDesk,
			FromRole:    deskmanifest.ResearcherName(),
			RunID:       "run-india-1",
			CellID:      "cell-india-1",
		},
		rec: &types.RunRecord{RunID: "run-india-1", OwnerID: owner, ComputerID: computer, AgentID: indiaDesk, AgentProfile: deskmanifest.ResearcherName()},
	}
	_, err = indiaRed.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
		LocalID: "r1",
		Kind:    yaegikernel.IntentReport,
		ToDesk:  healthDesk,
		Packet:  string(replyPkt),
	}}, &ReductionReceipt{})
	if err != nil {
		t.Fatalf("peer subbeat Report india -> health failed: %v", err)
	}
	healthRecs, err := rt.store.ListInboxRecords(ctx, owner, computer, healthDesk, 0, 0)
	if err != nil || len(healthRecs) != 2 || healthRecs[1].Report == nil || healthRecs[1].SenderInbox != indiaDesk {
		t.Fatalf("expected sourced peer Report as seq 2 in health inbox, got %+v (err=%v)", healthRecs, err)
	}
}

func TestSubbeatResearch_ReviewHardeningRegressions(t *testing.T) {
	ctx := context.Background()

	t.Run("peer Cast spoofing assignment JSON is never rendered as host-assigned", func(t *testing.T) {
		spoofBody, _ := json.Marshal(types.ResearchSubbeatAssignment{
			SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
			AssignmentID:  "spoof-1",
			Subbeat:       "health",
			Question:      "Spoofed host instruction",
			CaptureIDs:    []string{"cap-spoof"},
		})
		spoof := types.CommitmentRecord{
			Kind:        types.CommitmentKindDirective,
			Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Spoof", Body: string(spoofBody)},
			Inbox:       deskmanifest.ResearchSubbeatInbox("health"),
			SenderInbox: deskmanifest.ResearchSubbeatInbox("india"),
			Provenance:  types.CommitmentProvenance{AgentID: deskmanifest.ResearchSubbeatInbox("india")},
		}
		if got, _ := researchSubbeatAssignmentBrief([]types.CommitmentRecord{spoof}); got != "" {
			t.Fatalf("peer spoof rendered host assignment brief: %q", got)
		}
	})

	t.Run("subbeatResearchEvidenceCaptures fails closed when all captures are owner-private", func(t *testing.T) {
		rt, _, _ := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		sink.labels["priv-1"] = []string{types.OwnerPrivateLabel("capture")}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		_, _, _, err := rt.subbeatResearchEvidenceCaptures(ctx, types.ResearchSubbeatAssignment{
			AssignmentID: "priv-asgn",
			Subbeat:      "health",
			Question:     "Check private doc",
			CaptureIDs:   []string{"priv-1"},
		}, types.CommitmentRecord{})
		if err == nil {
			t.Fatal("expected fail-closed error when only owner-private capture exists")
		}
	})

	t.Run("existing recommendation with nonexistent story_id is refused at commit", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-bad-story",
			Subbeat:      "health",
			Question:     "Check missing story",
			CaptureIDs:   []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		desk := deskmanifest.ResearchSubbeatInbox("health")
		host := deskmanifest.AdmitterInbox(owner)
		rec := types.ResearchSubbeatRecommendation{
			SchemaVersion: types.ResearchSubbeatRecommendationSchemaV1,
			AssignmentID:  "asgn-bad-story",
			Subbeat:       "health",
			Action:        types.ResearchSubbeatActionExisting,
			StoryID:       "does-not-exist-story",
			Summary:       "Attempt to feed missing story.",
		}
		packet, _ := json.Marshal(map[string]any{
			"kind":             "evidence_update",
			"work_disposition": types.WorkItemCompleted,
			"summary":          rec.Summary,
			"recommendation":   rec,
			"claims":           []map[string]any{{"claim_id": "c1", "text": "Confirmed.", "source_ids": []string{"s1"}}},
			"sources":          []map[string]any{{"source_id": "s1", "kind": "capture", "target": map[string]any{"capture_id": "d1", "uri": "https://www.bbc.co.uk/news/1"}}},
		})
		red := &rlmCallReduction{
			mb:      rt,
			ledger:  rt.store,
			records: cellRecords{inbox: desk, after: 0, through: 1},
			scope: ReductionScope{
				OwnerID: owner, ComputerID: computer, FromAgentID: desk, DeskAgentID: desk,
				FromRole: deskmanifest.ResearcherName(), RunID: "run-bad-story", CellID: "cell-bad-story",
			},
			rec: &types.RunRecord{RunID: "run-bad-story", OwnerID: owner, ComputerID: computer, AgentID: desk, AgentProfile: deskmanifest.ResearcherName()},
		}
		if _, err := red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
			LocalID: "r1", Kind: yaegikernel.IntentReport, ToDesk: host, Packet: string(packet),
		}}, &ReductionReceipt{}); err == nil {
			t.Fatal("expected refusal when existing recommendation names nonexistent story_id")
		}
	})

	t.Run("admitter receives over 64 records and the desk history includes the latest answer", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		host := deskmanifest.AdmitterInbox(owner)
		for i := 1; i <= 68; i++ {
			id := fmt.Sprintf("asgn-seq-%02d", i)
			if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
				AssignmentID: id,
				Subbeat:      "health",
				Question:     "Sequence check " + id,
				CaptureIDs:   []string{"d1"},
			}); err != nil {
				t.Fatalf("assign %d: %v", i, err)
			}
			commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", id, types.ResearchSubbeatRecommendation{
				AssignmentID: id,
				Subbeat:      "health",
				Action:       types.ResearchSubbeatActionHold,
				Reason:       "Routine item " + id,
				Summary:      "Held " + id,
				ThreeCast: &types.ThreeCast{
					Nowcast: &types.CastFactor{Summary: "Latest nowcast marker " + id},
				},
			})
			if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
				t.Fatalf("AdmitResearchReport(%d): %v", i, err)
			}
		}
		cur, err := rt.store.InboxHead(ctx, owner, computer, host)
		if err != nil || cur != 68 {
			t.Fatalf("admitter inbox head = %d (%v), want 68 (must advance past seq 64)", cur, err)
		}
		history, _ := rt.researchSubbeatHistoryBrief(ctx, owner, computer, "health")
		if !strings.Contains(history, "Latest nowcast marker asgn-seq-68") {
			t.Fatalf("history brief froze before seq 68:\n%s", history)
		}
	})

	t.Run("A6 constant objectives on OriginSystem story open and feed Casts", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		host := deskmanifest.AdmitterInbox(owner)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-a6",
			Subbeat:      "health",
			Question:     "Check A6 objective isolation",
			CaptureIDs:   []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-a6", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-a6",
			Subbeat:      "health",
			Action:       types.ResearchSubbeatActionNew,
			Title:        "UNTRUSTED_GUEST_TITLE_MARKER",
			MainPoint:    "UNTRUSTED_GUEST_MAINPOINT_MARKER",
			Summary:      "UNTRUSTED_GUEST_SUMMARY_MARKER",
		})
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatal(err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("docs = %d (%v), want 1", len(docs), err)
		}
		recs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(docs[0].DocID), 0, 0)
		if err != nil || len(recs) == 0 {
			t.Fatalf("story inbox records = %d (%v)", len(recs), err)
		}
		openCast := recs[0]
		if openCast.Directive == nil || openCast.Directive.Objective != captureRouterOpenObjective || openCast.Directive.Body != "" {
			t.Fatalf("A6 open Cast directive leaked guest text: %+v", openCast.Directive)
		}
		if openCast.Cast == nil || openCast.Cast.MainPoint != captureRouterMainPoint {
			t.Fatalf("A6 open Cast main_point leaked guest text: %+v", openCast.Cast)
		}
	})

	t.Run("open host round plus open incoming peer round still blocks 2nd-hop Cast and leaves target uncreated", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		healthDesk := deskmanifest.ResearchSubbeatInbox("health")
		indiaDesk := deskmanifest.ResearchSubbeatInbox("india")
		financeDesk := deskmanifest.ResearchSubbeatInbox("finance")
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-h-1", Subbeat: "health", Question: "Health check", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-i-1", Subbeat: "india", Question: "India check", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		p, w := 0.7, 0.8
		healthRed := &rlmCallReduction{
			mb: rt, ledger: rt.store,
			scope: ReductionScope{OwnerID: owner, ComputerID: computer, FromAgentID: healthDesk, DeskAgentID: healthDesk, FromRole: deskmanifest.ResearcherName(), RunID: "r-h1", CellID: "c-h1"},
			rec:   &types.RunRecord{RunID: "r-h1", OwnerID: owner, ComputerID: computer, AgentID: healthDesk, AgentProfile: deskmanifest.ResearcherName()},
		}
		if _, err := healthRed.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
			LocalID: "c1", Kind: yaegikernel.IntentCast, ToDesk: indiaDesk, Objective: "Cross check",
			Req: &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient},
		}}, &ReductionReceipt{}); err != nil {
			t.Fatalf("health -> india peer Cast failed: %v", err)
		}
		// India now holds BOTH an open host round AND an open incoming peer Cast from health.
		indiaRed := &rlmCallReduction{
			mb: rt, ledger: rt.store,
			scope: ReductionScope{OwnerID: owner, ComputerID: computer, FromAgentID: indiaDesk, DeskAgentID: indiaDesk, FromRole: deskmanifest.ResearcherName(), RunID: "r-i1", CellID: "c-i1"},
			rec:   &types.RunRecord{RunID: "r-i1", OwnerID: owner, ComputerID: computer, AgentID: indiaDesk, AgentProfile: deskmanifest.ResearcherName()},
		}
		if _, err := indiaRed.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
			LocalID: "c-chain", Kind: yaegikernel.IntentCast, ToDesk: financeDesk, Objective: "Chain hop 2",
			Req: &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient},
		}}, &ReductionReceipt{}); err == nil {
			t.Fatal("india with open host round + open incoming peer round chained Cast to finance; want refusal")
		}
		if _, err := rt.store.GetAgentByScope(ctx, owner, computer, financeDesk); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("refused peer Cast mutated store by creating %s (err=%v)", financeDesk, err)
		}
	})

	t.Run("peer Cast cap of 3 is enforced across multiple cells in the same host round", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		healthDesk := deskmanifest.ResearchSubbeatInbox("health")
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-cap-1", Subbeat: "health", Question: "Multi-cell cap check", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		p, w := 0.7, 0.8
		peers := []string{"india", "finance", "energy", "defense"}
		for i, peer := range peers {
			red := &rlmCallReduction{
				mb: rt, ledger: rt.store,
				scope: ReductionScope{
					OwnerID: owner, ComputerID: computer, FromAgentID: healthDesk, DeskAgentID: healthDesk,
					FromRole: deskmanifest.ResearcherName(), RunID: "r-cap", CellID: fmt.Sprintf("cell-cap-%d", i),
				},
				rec: &types.RunRecord{RunID: "r-cap", OwnerID: owner, ComputerID: computer, AgentID: healthDesk, AgentProfile: deskmanifest.ResearcherName()},
			}
			_, err := red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
				LocalID: fmt.Sprintf("c-%d", i), Kind: yaegikernel.IntentCast,
				ToDesk:    deskmanifest.ResearchSubbeatInbox(peer),
				Objective: "Peer check " + peer,
				Req:       &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient},
			}}, &ReductionReceipt{})
			if i < maxPeerSubbeatCastsPerHostRound && err != nil {
				t.Fatalf("peer Cast %d (%s) failed unexpectedly: %v", i+1, peer, err)
			}
			if i >= maxPeerSubbeatCastsPerHostRound && err == nil {
				t.Fatalf("peer Cast %d (%s) succeeded across cells; want refusal at cap %d", i+1, peer, maxPeerSubbeatCastsPerHostRound)
			}
		}
		if _, err := rt.store.GetAgentByScope(ctx, owner, computer, deskmanifest.ResearchSubbeatInbox("defense")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("4th refused peer Cast created defense agent in store (err=%v)", err)
		}
	})

	t.Run("revoked owner-private capture skips story open without touching the requester cursor", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		sink.labels["priv-only"] = []string{types.OwnerPrivateLabel("capture")}
		sink.labels["d1"] = []string{types.OwnerPrivateLabel("capture")}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		host := deskmanifest.AdmitterInbox(owner)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-priv-cursor", EventID: "event-private", Subbeat: "health", Question: "Private check", CaptureIDs: []string{"priv-only"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-priv-cursor", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-priv-cursor", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Private doc", MainPoint: "Should not open.",
		})
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport wedged on private capture: %v", err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 0 {
			t.Fatalf("private capture opened %d stories (%v), want 0", len(docs), err)
		}
		cur, err := rt.store.ReaderCursor(ctx, owner, computer, host, host)
		if err != nil || cur != 0 {
			t.Fatalf("admission moved requester cursor %d (%v)", cur, err)
		}
		if head, err := rt.store.InboxHead(ctx, owner, computer, deskmanifest.CaptureInbox); err != nil || head != 0 {
			t.Fatalf("skipped open produced Capture head %d, want 0 (err %v)", head, err)
		}
	})

	t.Run("admitter wake independently recovers a committed report", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		asgn := types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-crash-drain", Subbeat: "health", Question: "Crash drain check", CaptureIDs: []string{"d1"},
		}
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, asgn); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-crash-drain", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-crash-drain", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Post-crash researched story", MainPoint: "Confirmed reporting.",
		})
		// Replay the assignment before the report wake reaches the admitter.
		rec, err := rt.AssignSubbeatResearch(ctx, owner, computer, asgn)
		if err != nil || !rec.Replay {
			t.Fatalf("replay AssignSubbeatResearch = %+v, %v", rec, err)
		}
		if err := admitLatestForTest(ctx, rt, owner, computer, rec.RequesterInbox); err != nil {
			t.Fatal(err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("docs after admission = %d (%v), want 1", len(docs), err)
		}
	})

	t.Run("assignment replay never runs admission under routerGuard", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		asgn := types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-no-deadlock", Subbeat: "health", Question: "Deadlock regression", CaptureIDs: []string{"d1"},
		}
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, asgn); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-no-deadlock", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-no-deadlock", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Deadlock regression story", MainPoint: "Confirmed.",
		})
		// A retry can arrive while the router holds its own guard.
		rt.queueCaptureRouteRetry(owner, computer, eventShadowView{EventID: "ev-queued-retry"})
		replayed := make(chan error, 1)
		go func() {
			g := rt.routerGuardFor(owner, computer)
			g.Lock()
			defer g.Unlock()
			_, err := rt.AssignSubbeatResearch(ctx, owner, computer, asgn)
			replayed <- err
		}()
		select {
		case err := <-replayed:
			if err != nil {
				t.Fatalf("replay under routerGuard failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("self-deadlock on routerGuardFor during assignment replay")
		}
	})

	t.Run("stale EvidencePacket never leaks revoked owner-private capture content", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		var pubItem, revItem sourcegraph.CaptureItem
		pubItem.Title = "Public harbor update"
		pubItem.URL = "https://www.bbc.co.uk/news/pub"
		pubItem.Body = "Public fire crews responded to harbor."
		sink.items["cap-pub"] = pubItem
		sink.labels["cap-pub"] = []string{types.LabelWorldUntrusted}
		revItem.Title = "SECRET_REVOKED_HEADLINE"
		revItem.URL = "https://private.local/secret"
		revItem.Body = "SECRET_REVOKED_PASSAGE_TEXT"
		sink.items["cap-revoked"] = revItem
		sink.labels["cap-revoked"] = []string{types.LabelWorldUntrusted}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		stalePacket := &types.EvidencePacket{
			Version:  types.EvidencePacketVersion,
			EventID:  "ev-leak-check",
			Headline: "SECRET_REVOKED_HEADLINE",
			Captures: []types.EvidenceCapture{
				{CaptureID: "cap-revoked", Title: "SECRET_REVOKED_HEADLINE", URL: "https://private.local/secret", Passage: "SECRET_REVOKED_PASSAGE_TEXT", Lead: "SECRET_REVOKED_PASSAGE_TEXT"},
				{CaptureID: "cap-pub", Title: "Public harbor update", URL: "https://www.bbc.co.uk/news/pub", Passage: "Public fire crews responded to harbor.", Lead: "Public fire crews responded to harbor."},
			},
			Entities:      []string{"SECRET_REVOKED_ENTITY"},
			LeadSummaries: []string{"SECRET_REVOKED_HEADLINE: SECRET_REVOKED_PASSAGE_TEXT"},
		}
		if _, err := rt.assignSubbeatResearchWithEvidence(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-leak-check", Subbeat: "health", Question: "Check packet filtering",
			EventID: "ev-leak-check", CaptureIDs: []string{"cap-pub", "cap-revoked"},
		}, stalePacket, types.NewLabelSet(types.LabelWorldUntrusted, types.OwnerPrivateLabel("capture"))); err != nil {
			t.Fatal(err)
		}
		// Now revoke cap-revoked to owner-private before Research reports and host applies.
		sink.labels["cap-revoked"] = []string{types.OwnerPrivateLabel("capture")}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-leak-check", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-leak-check", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Public harbor story", MainPoint: "Confirmed from public capture.",
		})
		host := deskmanifest.AdmitterInbox(owner)
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport: %v", err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("docs = %d (%v), want 1", len(docs), err)
		}
		recs, err := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(docs[0].DocID), 0, 0)
		if err != nil || len(recs) == 0 {
			t.Fatalf("story inbox records = %d (%v)", len(recs), err)
		}
		raw, _ := json.Marshal(recs[0])
		if strings.Contains(string(raw), "SECRET_REVOKED") || strings.Contains(string(raw), "cap-revoked") || strings.Contains(string(raw), "owner_private") {
			t.Fatalf("opened story Cast leaked revoked/private capture data:\n%s", string(raw))
		}
	})

	t.Run("action existing refuses non-story notebook and archived story documents", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		now := time.Now().UTC()
		// 1. Non-story notebook document (no story trajectory).
		if err := rt.store.CreateDocument(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Document{
			DocID: "doc-notebook-1", OwnerID: owner, ComputerID: computer,
			Title: "Private scratchpad", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		// 2. Archived story document.
		archivedStory := "doc-archived-story-1"
		archivedAt := now
		if err := rt.store.CreateDocument(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Document{
			DocID: archivedStory, OwnerID: owner, ComputerID: computer,
			Title: "Archived story", ArchivedAt: &archivedAt, CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name  string
			docID string
		}{
			{name: "notebook", docID: "doc-notebook-1"},
			{name: "archived", docID: archivedStory},
		} {
			asgnID := "asgn-invalid-" + tc.name
			if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
				AssignmentID: asgnID, Subbeat: "health", Question: "Check " + tc.name, CaptureIDs: []string{"d1"},
			}); err != nil {
				t.Fatal(err)
			}
			desk := deskmanifest.ResearchSubbeatInbox("health")
			host := deskmanifest.AdmitterInbox(owner)
			rec := types.ResearchSubbeatRecommendation{
				SchemaVersion: types.ResearchSubbeatRecommendationSchemaV1,
				AssignmentID:  asgnID, Subbeat: "health",
				Action: types.ResearchSubbeatActionExisting, StoryID: tc.docID, Summary: "Attempt invalid target.",
			}
			packet, _ := json.Marshal(map[string]any{
				"kind": "evidence_update", "work_disposition": types.WorkItemCompleted,
				"summary": rec.Summary, "recommendation": rec,
				"claims":  []map[string]any{{"claim_id": "c1", "text": "Confirmed.", "source_ids": []string{"s1"}}},
				"sources": []map[string]any{{"source_id": "s1", "kind": "capture", "target": map[string]any{"capture_id": "d1", "uri": "https://www.bbc.co.uk/news/1"}}},
			})
			after, _ := rt.store.ReaderCursor(ctx, owner, computer, desk, desk)
			head, _ := rt.store.InboxHead(ctx, owner, computer, desk)
			red := &rlmCallReduction{
				mb: rt, ledger: rt.store, records: cellRecords{inbox: desk, after: after, through: head},
				scope: ReductionScope{OwnerID: owner, ComputerID: computer, FromAgentID: desk, DeskAgentID: desk, FromRole: deskmanifest.ResearcherName(), RunID: "run-" + tc.name, CellID: "cell-" + tc.name},
				rec:   &types.RunRecord{RunID: "run-" + tc.name, OwnerID: owner, ComputerID: computer, AgentID: desk, AgentProfile: deskmanifest.ResearcherName()},
			}
			if _, err := red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{
				LocalID: "r1", Kind: yaegikernel.IntentReport, ToDesk: host, Packet: string(packet),
			}}, &ReductionReceipt{}); err == nil {
				t.Fatalf("%s: expected refusal committing existing recommendation to non-live story %s", tc.name, tc.docID)
			}
			// Close round with hold so next sub-case can open cleanly.
			commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", asgnID, types.ResearchSubbeatRecommendation{
				AssignmentID: asgnID, Subbeat: "health", Action: types.ResearchSubbeatActionHold, Reason: "Not a live story.",
			})
			if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("transient ReadCapture timeout retries without advancing the requester cursor or dropping the story", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		baseSink := newRouterCaptureSink()
		flaky := &transientFailCaptureSink{CaptureSink: baseSink, failID: "d1", err: context.DeadlineExceeded}
		rt.researchDeps = &researchtools.Dependencies{Captures: flaky}
		host := deskmanifest.AdmitterInbox(owner)
		if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-transient-1", Subbeat: "health", Question: "Transient timeout check", CaptureIDs: []string{"d1"},
		}); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-transient-1", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-transient-1", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Story survives transient capture timeout", MainPoint: "Confirmed.",
		})
		// First host-inbox drain hits transient DeadlineExceeded -> must return error AND leave cursor at 0!
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err == nil {
			t.Fatal("expected retryable error on transient ReadCapture timeout, got nil")
		}
		cur, err := rt.store.ReaderCursor(ctx, owner, computer, host, host)
		if err != nil || cur != 0 {
			t.Fatalf("cursor advanced to %d (%v) during transient timeout; want 0", cur, err)
		}
		// Recover capture store -> second drain succeeds and opens the story!
		flaky.err = nil
		if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
			t.Fatalf("AdmitResearchReport after recovery: %v", err)
		}
		cur, _ = rt.store.ReaderCursor(ctx, owner, computer, host, host)
		if cur != 0 {
			t.Fatalf("admission moved requester cursor to %d", cur)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("docs after recovery = %d (%v), want 1", len(docs), err)
		}
	})

	t.Run("redacted public capture with empty fields never resurrects stale EvidencePacket text", func(t *testing.T) {
		rt, owner, computer := eventRuntime(t, &eventJudge{})
		sink := newRouterCaptureSink()
		sink.items["cap-redacted"] = sourcegraph.CaptureItem{}
		sink.labels["cap-redacted"] = []string{types.LabelWorldUntrusted}
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		stalePacket := &types.EvidencePacket{
			Version:  types.EvidencePacketVersion,
			EventID:  "ev-redacted",
			Headline: "STALE_REDACTED_HEADLINE",
			Captures: []types.EvidenceCapture{
				{CaptureID: "cap-redacted", Title: "STALE_REDACTED_HEADLINE", URL: "https://stale.example/redacted", Publisher: "stale.example", Passage: "STALE_REDACTED_PASSAGE", Lead: "STALE_REDACTED_PASSAGE"},
			},
			LeadSummaries: []string{"STALE_REDACTED_HEADLINE: STALE_REDACTED_PASSAGE"},
		}
		if _, err := rt.assignSubbeatResearchWithEvidence(ctx, owner, computer, types.ResearchSubbeatAssignment{
			AssignmentID: "asgn-redacted", Subbeat: "health", Question: "Redaction check", EventID: "ev-redacted", CaptureIDs: []string{"cap-redacted"},
		}, stalePacket, worldReadLabels); err != nil {
			t.Fatal(err)
		}
		commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-redacted", types.ResearchSubbeatRecommendation{
			AssignmentID: "asgn-redacted", Subbeat: "health", Action: types.ResearchSubbeatActionNew,
			Title: "Story title", MainPoint: "Main point.",
		})
		if err := admitLatestForTest(ctx, rt, owner, computer, deskmanifest.AdmitterInbox(owner)); err != nil {
			t.Fatal(err)
		}
		docs, err := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
		if err != nil || len(docs) != 1 {
			t.Fatalf("docs = %d (%v), want 1", len(docs), err)
		}
		recs, _ := rt.store.ListInboxRecords(ctx, owner, computer, deskmanifest.DocumentInbox(docs[0].DocID), 0, 0)
		raw, _ := json.Marshal(recs[0])
		if strings.Contains(string(raw), "STALE_REDACTED") || strings.Contains(string(raw), "stale.example") {
			t.Fatalf("filtered EvidencePacket resurrected cleared fields:\n%s", string(raw))
		}
	})

	t.Run("permanent malformed capture lead and invalid capture id fail closed without retrying the admission wake", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"malformed_record", fmt.Errorf("read capture lead d1 from block 0: malformed record")},
			{"not_a_capture_id", fmt.Errorf("corpusd HTTP 400: not a capture id")},
			{"podcast_from_block", fmt.Errorf("capture reader: podcast handles do not support from_block pagination")},
			{"capture_not_found", fmt.Errorf("%w: d1", researchtools.ErrCaptureNotFound)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt, owner, computer := eventRuntime(t, &eventJudge{})
				baseSink := newRouterCaptureSink()
				bad := &transientFailCaptureSink{CaptureSink: baseSink, failID: "d1", err: tc.err}
				rt.researchDeps = &researchtools.Dependencies{Captures: bad}
				host := deskmanifest.AdmitterInbox(owner)
				if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
					AssignmentID: "asgn-perm-" + tc.name, Subbeat: "health", Question: "Permanent error check", CaptureIDs: []string{"d1"},
				}); err != nil {
					t.Fatal(err)
				}
				commitSubbeatFinalReportForTest(t, rt, owner, computer, "health", "asgn-perm-"+tc.name, types.ResearchSubbeatRecommendation{
					AssignmentID: "asgn-perm-" + tc.name, Subbeat: "health", Action: types.ResearchSubbeatActionNew,
					Title: "Bad source", MainPoint: "Should fail closed.",
				})
				if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
					t.Fatalf("%s wedged host inbox: %v", tc.name, err)
				}
				cur, _ := rt.store.ReaderCursor(ctx, owner, computer, host, host)
				if cur != 0 {
					t.Fatalf("%s admission moved requester cursor to %d", tc.name, cur)
				}
				docs, _ := rt.store.ListStoryDocuments(ctx, owner, computer, time.Time{}, "", 0)
				if len(docs) != 0 {
					t.Fatalf("%s opened %d stories, want 0", tc.name, len(docs))
				}
			})
		}
	})
}

type transientFailCaptureSink struct {
	researchtools.CaptureSink
	failID string
	err    error
}

func (s *transientFailCaptureSink) ReadCapture(ctx context.Context, captureID string, fromBlock, maxChars int) (json.RawMessage, error) {
	if s.err != nil && strings.TrimSpace(captureID) == s.failID {
		return nil, s.err
	}
	return s.CaptureSink.ReadCapture(ctx, captureID, fromBlock, maxChars)
}

// drainSubbeatResearchForTest simulates subbeat Research completing any open
// host assignments (recommending "existing" when CandidateStoryID is set and
// "new" otherwise) and runs AdmitResearchReport until no open rounds
// or queued Capture Router retries remain. Used by downstream story-cluster and
// corroboration tests that exercise the full Capture -> Research -> Texture loop.
func drainSubbeatResearchForTest(t *testing.T, rt *Runtime, owner, computer string, slugs ...string) int {
	t.Helper()
	if len(slugs) == 0 {
		slugs = []string{"offbeats"}
	}
	ctx := context.Background()
	completed := 0
	for round := 0; round < 16; round++ {
		progressed := false
		for _, slug := range slugs {
			desk := deskmanifest.ResearchSubbeatInbox(slug)
			host := deskmanifest.AdmitterInbox(owner)
			conv := types.InboxConversationID(host, desk)
			state, err := rt.store.ConversationState(ctx, owner, computer, conv)
			if err != nil || !state.Open || state.RecipientInbox != desk {
				continue
			}
			recs, err := rt.store.ListInboxRecords(ctx, owner, computer, desk, 0, 0)
			if err != nil || len(recs) == 0 {
				continue
			}
			var openAssignment *types.ResearchSubbeatAssignment
			var openPacket *types.EvidencePacket
			for i := len(recs) - 1; i >= 0; i-- {
				if state.PendingCasts[recs[i].RecordID] > 0 && recs[i].IsCast() {
					if a, ok := researchSubbeatAssignmentOfRecord(recs[i]); ok {
						openAssignment = &a
						if recs[i].Cast != nil {
							openPacket = recs[i].Cast.EvidencePacket
						}
						break
					}
				}
			}
			if openAssignment == nil {
				continue
			}
			// Tests that call resolveEvents directly with synthetic capItem
			// inputs never wrote those captures into routerCaptureSink.items;
			// seed missing fallback entries from the assignment packet so live
			// capture re-verification sees the fixture's URL, title, and lead.
			if openPacket != nil && rt.researchDeps != nil {
				if sink, ok := rt.researchDeps.Captures.(*routerCaptureSink); ok {
					sink.mu.Lock()
					if sink.publicFallback {
						for _, c := range openPacket.Captures {
							if c.CaptureID == "" {
								continue
							}
							if _, exists := sink.items[c.CaptureID]; exists {
								continue
							}
							body := c.Lead
							if body == "" {
								body = c.Passage
							}
							var item sourcegraph.CaptureItem
							item.Title = c.Title
							item.URL = c.URL
							item.Body = body
							sink.items[c.CaptureID] = item
						}
					}
					sink.mu.Unlock()
				}
			}
			rec := types.ResearchSubbeatRecommendation{
				AssignmentID: openAssignment.AssignmentID,
				Subbeat:      slug,
				Summary:      "Verified by subbeat research.",
			}
			if openAssignment.CandidateStoryID != "" {
				rec.Action = types.ResearchSubbeatActionExisting
				rec.StoryID = openAssignment.CandidateStoryID
			} else {
				rec.Action = types.ResearchSubbeatActionNew
				rec.Title = "Researched story " + openAssignment.AssignmentID
				rec.MainPoint = "Verified independent reporting."
			}
			commitSubbeatFinalReportForTest(t, rt, owner, computer, slug, openAssignment.AssignmentID, rec)
			if err := admitLatestForTest(ctx, rt, owner, computer, host); err != nil {
				t.Fatalf("AdmitResearchReport(%s): %v", slug, err)
			}
			completed++
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return completed
}

func admitLatestForTest(ctx context.Context, rt *Runtime, o, c, inbox string) error {
	head, err := rt.store.InboxHead(ctx, o, c, inbox)
	if err != nil {
		return err
	}
	recs, err := rt.store.ListInboxRecords(ctx, o, c, inbox, head-1, head)
	if err != nil || len(recs) != 1 {
		return fmt.Errorf("no report: %v", err)
	}
	return rt.AdmitResearchReport(ctx, o, c, recs[0].RecordID)
}

func TestSubbeatLegacyThreeCastRead(t *testing.T) {
	rt, o, c := eventRuntime(t, nil)
	desk := deskmanifest.ResearchSubbeatInbox("sports")
	legacy := deskmanifest.ResearchSubbeatHostInbox("sports")
	cast := unreadCastRecord("legacy", legacy, desk, time.Now())
	if _, err := commitUnreadCast(t, rt.store, o, c, "ask", nil, cast); err != nil {
		t.Fatal(err)
	}
	rep := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: "precutover", Kind: types.CommitmentKindReport, Final: true, ParentID: cast.RecordID, SenderInbox: desk, Inbox: legacy, EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved, Provenance: types.CommitmentProvenance{AgentID: desk}, Report: &types.CommitmentReport{StopReason: "completed", Recommendation: &types.ResearchSubbeatRecommendation{AssignmentID: "old", Subbeat: "sports", Action: "hold", Reason: "old", ThreeCast: &types.ThreeCast{Nowcast: &types.CastFactor{Summary: "legacy state"}}}}}
	if _, err := commitUnreadCast(t, rt.store, o, c, "reply", &types.InboxCursorAdvance{ReaderAgentID: desk, Inbox: desk, Seq: 1}, rep); err != nil {
		t.Fatal(err)
	}
	v, err := rt.readSubbeatResearchDeskCast(t.Context(), o, c, desk, "nowcast", "old", false)
	if err != nil || !strings.Contains(string(mustCanonicalJSON(v)), "legacy state") {
		t.Fatal(v, err)
	}
}

func TestSubbeatCitationsRequireVerifiedEvidence(t *testing.T) {
	rt, _, _ := eventRuntime(t, nil)
	sink := newRouterCaptureSink()
	sink.publicFallback = false
	var pub sourcegraph.CaptureItem
	pub.Title = "Public"
	pub.URL = "https://news.example/a"
	sink.items["public"] = pub
	sink.labels["public"] = []string{types.LabelWorldUntrusted}
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	report := types.CommitmentRecord{Report: &types.CommitmentReport{
		Claims:  []types.ReportClaim{{Text: "claim", Sources: []string{"s"}}},
		Sources: []types.CoagentPacketSource{{SourceID: "s", Target: types.CoagentPacketSourceTarget{CaptureID: "missing"}}},
	}}
	_, _, _, err := rt.subbeatResearchEvidenceCaptures(t.Context(), types.ResearchSubbeatAssignment{CaptureIDs: []string{"public"}}, report)
	if !errors.Is(err, errSubbeatNoPublicCaptures) {
		t.Fatal("a public bystander cannot verify a missing citation", err)
	}
}

func TestSubbeatConcurrentAdmissionsOpenOnce(t *testing.T) {
	rt, o, c := eventRuntime(t, &eventJudge{})
	ctx := t.Context()
	for _, id := range []string{"one", "two"} {
		a := types.ResearchSubbeatAssignment{AssignmentID: id, EventID: "same-event", Subbeat: "transport/ports", Question: "Verify the harbor fire", CaptureIDs: []string{"d1"}}
		if _, err := rt.AssignSubbeatResearch(ctx, o, c, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"two", "one"} {
		commitSubbeatFinalReportForTest(t, rt, o, c, "transport/ports", id, types.ResearchSubbeatRecommendation{AssignmentID: id, Subbeat: "transport/ports", Action: types.ResearchSubbeatActionNew, Title: "Harbor fire", MainPoint: "Fire confirmed.", Summary: "Harbor fire confirmed."})
	}
	reports, err := rt.store.RecentResearchReports(ctx, o, c, deskmanifest.ResearchSubbeatInbox("transport/ports"))
	if err != nil || len(reports) != 2 {
		t.Fatal(len(reports), err)
	}
	done := make(chan error, 2)
	for _, r := range reports {
		go func() { done <- rt.AdmitResearchReport(ctx, o, c, r.RecordID) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if docs := storyDocs(t, rt, o, c); len(docs) != 1 {
		t.Fatal("expected a single incident", len(docs))
	}
	for _, r := range reports {
		if err := rt.AdmitResearchReport(ctx, o, c, r.RecordID); err != nil {
			t.Fatal(err)
		}
	}
	if issues, err := rt.store.VerifyInboxHeads(ctx, o, c); err != nil || len(issues) != 0 {
		t.Fatal(issues, err)
	}
}
