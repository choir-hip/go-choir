package agentcore_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	contentowner "github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/provider"
	provideriface "github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// End-to-end production path: a real Texture Cast (committed by the real
// textureowner turn commit, with the store attaching the story), real Research
// Reports through the records reducer (interim then final, each writing its own
// record and self-score), and real Texture commits whose post-commit hook
// schedules the external score. No learning record is written by hand.
//
// Failure list, written before the code:
//   - the production path leaves the Cast without its external outcome;
//   - interim then final Reports are not both visible as one Cast, or the
//     external record lacks the forecast probability or packet self verdict;
//   - the commit hook does not run after the real Texture revision commit;
//   - the unused verdict lands before four ordinary Texture revisions after
//     the final Report.

type e2eCaptureStore struct {
	byHandle map[string]texturewrite.Capture
}

func (s e2eCaptureStore) CaptureBlocks(_ context.Context, _ string, handleOrURL string) (texturewrite.Capture, error) {
	if c, ok := s.byHandle[handleOrURL]; ok {
		return c, nil
	}
	return texturewrite.Capture{}, texturewrite.ErrNotCaptured
}

type e2eFixture struct {
	ctx      context.Context
	core     *agentcore.Runtime
	store    *store.Store
	handler  *textureowner.Handler
	owner    string
	computer string
	doc      string
	caller   types.RunRecord
}

func e2eHead(t *testing.T, s *store.Store, owner, computer, doc string) types.Revision {
	t.Helper()
	d, err := s.GetLifecycleDocument(context.Background(), owner, computer, doc)
	if err != nil {
		t.Fatalf("get story document: %v", err)
	}
	rev, err := s.GetLifecycleRevision(context.Background(), owner, computer, d.CurrentRevisionID)
	if err != nil {
		t.Fatalf("get story head: %v", err)
	}
	return rev
}

func newE2EFixture(t *testing.T, suffix, pageURL, pageQuote string) *e2eFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "e2e.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	bus := events.NewEventBus()
	core := agentcore.New(provideriface.Config{
		ComputerID:      "autoputer-test",
		StorePath:       dbPath,
		PromptRoot:      filepath.Join(dir, "prompts"),
		ProviderTimeout: time.Second,
	}, s, bus, provider.NewStubProvider(0), agentcore.WithContentService(contentowner.NewService(s, bus)))
	t.Cleanup(func() { core.Stop(); _ = s.Close() })
	if err := core.InstallDefaultAgentTools(); err != nil {
		t.Fatalf("install default agent tools: %v", err)
	}
	core.SetTextureCaptures(e2eCaptureStore{byHandle: map[string]texturewrite.Capture{
		pageURL: {
			Doc: "cap-report-e2e", Version: "doc-hash-e2e", URL: pageURL, Title: "Harbor report",
			Blocks: []quotematch.Block{{ID: "cid-e2e", Text: pageQuote}},
		},
		"cap-report-e2e": {
			Doc: "cap-report-e2e", Version: "doc-hash-e2e", URL: pageURL, Title: "Harbor report",
			Blocks: []quotematch.Block{{ID: "cid-e2e", Text: pageQuote}},
		},
	}})
	h := textureowner.NewHandler(core)

	owner, computer := "owner-e2e-external-"+suffix, core.TextureComputerID()
	now := time.Now().UTC()
	management := agentprofile.Management + ":" + owner
	openCast := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "cell-open-" + suffix + ":cast:c1", Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "Harbor reopens e2e"},
		Cast:      &types.CommitmentCast{}, Inbox: types.StoryOpenInbox(), SenderInbox: management, Addressee: types.StoryOpenInbox(),
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: management},
	}
	openReq := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "e2e-open-" + suffix, Records: []types.CommitmentRecord{openCast}}
	openReq.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(openReq)
	openReceipt, err := s.CommitInboxRecords(ctx, openReq)
	if err != nil || len(openReceipt.Records) != 1 || !openReceipt.Records[0].OpenedStory {
		t.Fatalf("open story: %+v, %v", openReceipt, err)
	}
	textureAgentID := openReceipt.Records[0].Inbox
	doc := strings.TrimPrefix(textureAgentID, agentprofile.Texture+":")
	document, err := s.GetLifecycleDocument(ctx, owner, computer, doc)
	if err != nil {
		t.Fatalf("story document: %v", err)
	}
	caller := types.RunRecord{
		RunID: "texture-run-e2e-" + suffix, OwnerID: owner, ComputerID: computer,
		AgentID: textureAgentID, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture,
		ChannelID: doc, TrajectoryID: document.TrajectoryID, State: types.RunRunning,
		Metadata:  map[string]any{"doc_id": doc, "records_route": true, "request_source": "inbox_record"},
		CreatedAt: now, UpdatedAt: now,
	}
	project := types.ReplaceLifecycleActivationRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "e2e-project-" + suffix,
		TrajectoryID: document.TrajectoryID, AgentID: textureAgentID, Run: caller,
	}
	project.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatalf("project Texture run: %v", err)
	}
	if err := s.CreateAgentMutation(ctx, store.AgentMutation{
		DocID: doc, RunID: caller.RunID, OwnerID: owner, ComputerID: computer, State: "pending", CreatedAt: now,
	}); err != nil {
		t.Fatalf("create Texture mutation: %v", err)
	}
	return &e2eFixture{ctx: ctx, core: core, store: s, handler: h, owner: owner, computer: computer, doc: doc, caller: caller}
}

func (fx *e2eFixture) commitCastTurn(t *testing.T, castID string) {
	t.Helper()
	researchInbox := deskmanifest.ResearchInbox(fx.doc)
	castRecord := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: castID, Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "find sources"},
		Cast:      &types.CommitmentCast{}, Inbox: researchInbox, SenderInbox: deskmanifest.DocumentInbox(fx.doc), Addressee: researchInbox,
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: fx.caller.AgentID, CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)},
	}
	head := e2eHead(t, fx.store, fx.owner, fx.computer, fx.doc)
	castTurn := yaegikernel.TextureTurn{
		BaseRevisionID: head.RevisionID,
		Write: &yaegikernel.TextureWrite{
			Edits: "@all\n# Harbor\n\nThe harbor reopens Monday.",
			Why:   "open with a research Cast",
		},
		InboxRecords: []types.CommitmentRecord{castRecord},
	}
	castBody, _ := json.Marshal(castTurn)
	if _, err := fx.handler.CommitCellTextureAuthor(fx.ctx, &fx.caller, string(castBody), "e2e-cast-turn-"+castID); err != nil {
		t.Fatalf("real Texture Cast turn commit: %v", err)
	}
	storedCast, err := fx.store.GetCommitmentRecord(fx.ctx, fx.owner, fx.computer, castID)
	if err != nil || storedCast == nil || !storedCast.IsCast() {
		t.Fatalf("real Texture Cast not committed: %+v, %v", storedCast, err)
	}
}

func (fx *e2eFixture) commitReport(t *testing.T, castID, key string, packet types.SourcePacket, final bool) string {
	t.Helper()
	raw, _ := json.Marshal(packet)
	recordID := agentcore.CommitResearchReportThroughReducerNamedForTest(t, fx.core, fx.owner, fx.computer, fx.doc, castID, key, string(raw), final)
	stored, err := fx.store.GetCommitmentRecord(fx.ctx, fx.owner, fx.computer, recordID)
	if err != nil || stored == nil || stored.Report == nil {
		t.Fatalf("reducer did not commit Report %s: %+v, %v", key, stored, err)
	}
	if stored.Final != final {
		t.Fatalf("Report %s Final = %v, want %v", key, stored.Final, final)
	}
	return recordID
}

func (fx *e2eFixture) checkOutcome(t *testing.T, castID, wantVerdict, wantSelf string) {
	t.Helper()
	learned, err := fx.core.LearningRecords(fx.ctx, fx.owner, fx.computer)
	if err != nil {
		t.Fatal(err)
	}
	want := "research-external:" + fx.doc + ":" + castID
	var got *types.LearningRecord
	for i := range learned {
		if learned[i].DecisionID == want {
			got = &learned[i]
		}
	}
	if got == nil {
		var ids []string
		for _, lr := range learned {
			ids = append(ids, lr.DecisionID)
		}
		t.Fatalf("no external outcome for %s; learning records: %v", castID, ids)
	}
	if got.Outcome == nil || got.Outcome.Verdict != wantVerdict {
		t.Fatalf("external outcome = %+v, want %s", got.Outcome, wantVerdict)
	}
	if got.Outcome.SelfVerdict != wantSelf {
		t.Fatalf("external self verdict = %q, want %q", got.Outcome.SelfVerdict, wantSelf)
	}
	if got.Forecast != nil || !got.Outcome.ForecastMissing {
		t.Fatalf("external record forecast = %+v missing=%v, want no invented probability with forecast missing recorded", got.Forecast, got.Outcome.ForecastMissing)
	}
	if got.ParentID != "learning:research-gap:"+fx.doc+":"+castID+":forecast" {
		t.Fatalf("external parent = %q", got.ParentID)
	}
}

func TestResearchExternalProductionPathInterimFinalUsedAndUnused(t *testing.T) {
	const pageURL = "https://example.org/e2e"
	const pageQuote = "The harbor reopens Monday."
	sourcePacket := types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1, Kind: "update_coagent", Summary: "found",
		Claims: []types.CoagentPacketClaim{{Text: pageQuote}},
		Sources: []types.CoagentPacketSource{{
			SourceID: "s1", Kind: "web_url",
			Target: types.CoagentPacketSourceTarget{URI: pageURL, CaptureID: "cap-report-e2e"},
		}},
	}
	finalNoClaims := types.SourcePacket{
		SchemaVersion: types.CoagentSourcePacketSchemaV1, Kind: "update_coagent", Summary: "done",
	}

	t.Run("interim then final used", func(t *testing.T) {
		fx := newE2EFixture(t, "used", pageURL, pageQuote)
		castID := "texture-cell:cast:r-used"
		fx.commitCastTurn(t, castID)
		fx.commitReport(t, castID, "interim", sourcePacket, false)
		fx.commitReport(t, castID, "final", finalNoClaims, true)
		head := e2eHead(t, fx.store, fx.owner, fx.computer, fx.doc)
		writeTurn := yaegikernel.TextureTurn{
			BaseRevisionID: head.RevisionID,
			Write: &yaegikernel.TextureWrite{
				Edits: "@all\n# Harbor\n\nThe report says: the harbor reopens Monday. {{cite " + pageURL + " \"" + pageQuote + "\"}}.",
				Why:   "cite the research report's source",
			},
		}
		writeBody, _ := json.Marshal(writeTurn)
		if _, err := fx.handler.CommitCellTextureAuthor(fx.ctx, &fx.caller, string(writeBody), "e2e-cite-turn"); err != nil {
			t.Fatalf("real Texture cite commit: %v", err)
		}
		fx.core.WaitResearchExternalScores()
		fx.checkOutcome(t, castID, "used", "supported")
	})

	t.Run("unused after four ordinary Texture revisions", func(t *testing.T) {
		fx := newE2EFixture(t, "unused", pageURL, pageQuote)
		castID := "texture-cell:cast:r-unused"
		fx.commitCastTurn(t, castID)
		fx.commitReport(t, castID, "interim", sourcePacket, false)
		fx.commitReport(t, castID, "final", finalNoClaims, true)
		for i := 1; i <= 4; i++ {
			head := e2eHead(t, fx.store, fx.owner, fx.computer, fx.doc)
			writeTurn := yaegikernel.TextureTurn{
				BaseRevisionID: head.RevisionID,
				Write: &yaegikernel.TextureWrite{
					Edits: fmt.Sprintf("@all\n# Harbor\n\nThe harbor reopens on day %d.", i),
					Why:   fmt.Sprintf("ordinary revision %d", i),
				},
			}
			writeBody, _ := json.Marshal(writeTurn)
			if _, err := fx.handler.CommitCellTextureAuthor(fx.ctx, &fx.caller, string(writeBody), fmt.Sprintf("e2e-unused-turn-%d", i)); err != nil {
				t.Fatalf("real Texture unused commit %d: %v", i, err)
			}
			fx.core.WaitResearchExternalScores()
			if i <= 3 {
				learned, err := fx.core.LearningRecords(fx.ctx, fx.owner, fx.computer)
				if err != nil {
					t.Fatal(err)
				}
				for _, lr := range learned {
					if lr.DecisionID == "research-external:"+fx.doc+":"+castID {
						t.Fatalf("unused settled after %d ordinary revisions: %+v", i, lr.Outcome)
					}
				}
			}
		}
		fx.checkOutcome(t, castID, "unused", "supported")
	})
}
