package agentcore_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// twoOutlets holds one page each of two outlets, by URL and by id, and counts
// its reads.
type twoOutlets struct{ reads atomic.Int64 }

func (c *twoOutlets) CaptureBlocks(_ context.Context, _ string, handle string) (texturewrite.Capture, error) {
	c.reads.Add(1)
	switch handle {
	case "https://example.org/court", "cap-court":
		return texturewrite.Capture{Doc: "cap-court", Version: "v1", URL: "https://example.org/court", Title: "Court ruling",
			Blocks: []quotematch.Block{{ID: "cid-1", Text: "The court ruled that the merger may proceed."}}}, nil
	case "https://wire.example.net/merger", "cap-wire":
		return texturewrite.Capture{Doc: "cap-wire", Version: "v1", URL: "https://wire.example.net/merger", Title: "Regulator response",
			Blocks: []quotematch.Block{{ID: "cid-2", Text: "The regulator said it will not appeal the ruling."}}}, nil
	}
	return texturewrite.Capture{}, texturewrite.ErrNotCaptured
}

// failingCaptures fails every read with one error.
type failingCaptures struct{ err error }

func (c failingCaptures) CaptureBlocks(context.Context, string, string) (texturewrite.Capture, error) {
	return texturewrite.Capture{}, c.err
}

const holdLine = "The publish check holds this version"

// Ways the frame could fail to say a version is held, written first:
//   - H1 a run that starts on a held version is not told, or not told why;
//   - H2 it is told of a hold on a version that published, on the story's
//     seed, or on a document that is no publish-auto story;
//   - H3 captures that are gone or cannot be read just now make a published
//     version read as held;
//   - H4 the publish check runs before every model call, not only when a
//     frame is shown.
func TestAFrameSaysWhyThePublishCheckHoldsItsVersion(t *testing.T) {
	for _, publish := range []string{types.CastPublishAuto, ""} {
		ctx := context.Background()
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "held.db")
		s, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		core := agentcore.New(provideriface.Config{ComputerID: "autoputer-test", StorePath: dbPath, PromptRoot: filepath.Join(dir, "prompts"), ProviderTimeout: time.Second},
			s, events.NewEventBus(), provider.NewStubProvider(0))
		core.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
		h := textureowner.NewHandler(core)
		t.Cleanup(func() { core.Stop(); _ = s.Close() })
		captures := &twoOutlets{}
		core.SetTextureCaptures(captures)

		owner, computer := "owner-held", core.TextureComputerID()
		management := agentprofile.Management + ":" + owner
		cast := types.CommitmentRecord{
			SchemaID: types.CommitmentRecordSchemaV1, RecordID: "cell-open-held:cast:c1", Kind: types.CommitmentKindDirective,
			Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: "The merger ruling"},
			Cast:      &types.CommitmentCast{Captures: []string{"cap-court"}, Publish: publish},
			Inbox:     types.StoryOpenInbox(), SenderInbox: management, Addressee: types.StoryOpenInbox(),
			EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
			Provenance: types.CommitmentProvenance{AgentID: management},
		}
		req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "cell-records:open-held", Records: []types.CommitmentRecord{cast}}
		req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
		receipt, err := s.CommitInboxRecords(ctx, req)
		if err != nil || len(receipt.Records) != 1 {
			t.Fatalf("open story: %+v, %v", receipt, err)
		}
		agent := receipt.Records[0].Inbox
		docID := strings.TrimPrefix(agent, agentprofile.Texture+":")
		doc, err := s.GetLifecycleDocument(ctx, owner, computer, docID)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		rec := types.RunRecord{RunID: "run-held", OwnerID: owner, ComputerID: computer, AgentID: agent, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture,
			ChannelID: docID, TrajectoryID: doc.TrajectoryID, State: types.RunRunning, CreatedAt: now, UpdatedAt: now,
			Metadata: map[string]any{"doc_id": docID, "records_route": true, "request_source": "inbox_record"}}
		project := types.ReplaceLifecycleActivationRequest{OwnerID: owner, ComputerID: computer, CommandID: "project-held", TrajectoryID: doc.TrajectoryID, AgentID: agent, Run: rec}
		project.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(project)
		if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAgentMutation(ctx, store.AgentMutation{DocID: docID, RunID: rec.RunID, OwnerID: owner, ComputerID: computer, State: "pending", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		write := func(identity, body string) {
			t.Helper()
			head, err := s.GetLifecycleDocument(ctx, owner, computer, docID)
			if err != nil {
				t.Fatal(err)
			}
			turn, _ := json.Marshal(yaegikernel.TextureTurn{BaseRevisionID: head.CurrentRevisionID, Write: &yaegikernel.TextureWrite{Edits: "@all\n# Merger may proceed\n\n" + body, Why: "report"}})
			if _, err := h.CommitCellTextureAuthor(ctx, &rec, string(turn), identity); err != nil {
				t.Fatalf("Write %s: %v", identity, err)
			}
		}
		filler := strings.Repeat("The harbor authority described the schedule, the cost and the people affected in plain terms, and neighbors said the change would be felt first on the morning commute. ", 4)
		court := filler + "\n\nThe court ruled that the merger may proceed {{cite https://example.org/court \"the court ruled that the merger may proceed\"}}."
		wire := " The regulator will not appeal {{cite https://wire.example.net/merger \"the regulator said it will not appeal\"}}."

		if got := agentcore.TextureFrameTextForTest(t, core, &rec); strings.Contains(got, holdLine) { // H2: the seed
			t.Fatalf("publish %q: the seed reads as held:\n%s", publish, got)
		}
		write("both", court+wire)
		if got := agentcore.TextureFrameTextForTest(t, core, &rec); strings.Contains(got, holdLine) { // H2: published
			t.Fatalf("publish %q: a version citing two outlets reads as held:\n%s", publish, got)
		}
		for _, err := range []error{errors.New("the capture store does not answer"), texturewrite.ErrNotCaptured} {
			core.SetTextureCaptures(failingCaptures{err})
			if got := agentcore.TextureFrameTextForTest(t, core, &rec); strings.Contains(got, holdLine) { // H3
				t.Fatalf("publish %q: captures failing with %v read as a hold:\n%s", publish, err, got)
			}
		}
		core.SetTextureCaptures(captures)

		write("one", court)
		got := agentcore.TextureFrameTextForTest(t, core, &rec)
		if publish == "" { // H2: no publish-auto story
			if strings.Contains(got, holdLine) {
				t.Fatalf("a document that does not publish reads as held:\n%s", got)
			}
			continue
		}
		if !strings.Contains(got, holdLine) || !strings.Contains(got, "1 outlet (example.org)") { // H1
			t.Fatalf("the frame does not say why its version is held:\n%s", got)
		}
		agentcore.ShowTextureFrameForTest(t, core, &rec)
		before := captures.reads.Load()
		if turns := agentcore.TextureFrameTurnsForTest(t, core, &rec); turns != 0 {
			t.Fatalf("an unchanged frame was shown again (%d turns)", turns)
		}
		// Building the frame reads the opening record's one capture; the
		// publish check would read the cited one twice more.
		if n := captures.reads.Load() - before; n != 1 { // H4
			t.Fatalf("an unchanged frame read %d captures, want 1", n)
		}
	}
}
