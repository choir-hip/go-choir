package agentcore_test

// Real turn-bundle mapping, failure list first. A control on current behavior
// (expected to pass): a Texture cell's Write goes through the reducer, the
// Texture owner's committer (early prominence write, receipt) and the bundle.
//
//  1. The early write does not happen, and the bundle's own emission hides it.
//  2. The bundle does not key on the committed revision's id.
//  3. A second forecast is stored for the revision.
//  4. The turn changes the story's settled calibration.

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/committer"
	contentowner "github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestTextureCellWriteBundlesUnderTheCommittedRevision(t *testing.T) {
	agentcore.DeskTestWorkerBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bundle.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewEventBus()
	core := agentcore.New(provideriface.Config{ComputerID: "autoputer-test", StorePath: dbPath, PromptRoot: filepath.Join(dir, "prompts"), ProviderTimeout: time.Second},
		s, bus, provider.NewStubProvider(0), agentcore.WithContentService(contentowner.NewService(s, bus)))
	core.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	if err := core.InstallDefaultAgentTools(); err != nil {
		t.Fatal(err)
	}
	h := textureowner.NewHandler(core)
	t.Cleanup(func() { core.Stop(); _ = s.Close() })
	if _, err := core.Committers().Register(agentcore.TextureRevisionKind, committer.Func(h.CommitCellTextureAuthor)); err != nil {
		t.Fatal(err)
	}

	owner, computer, doc := "owner-bundle", "autoputer-test", "doc-bundle"
	texture := agentprofile.Texture + ":" + doc
	now := time.Now().UTC()
	start := types.StartLifecycleRequest{
		OwnerID: owner, ComputerID: computer, CommandID: "start-bundle", TrajectoryID: "traj-bundle", Kind: types.TrajectoryKindDocument,
		SubjectRefs:     map[string]string{"artifact": "texture://documents/" + doc, "doc_id": doc},
		SettlementRule:  types.SettlementRule{Version: types.LifecycleReducerVersion, RequireNoOpenWorkItems: true, RequiredSubjectRefs: []string{"artifact"}},
		InitialWork:     types.WorkItemRecord{WorkItemID: "work-bundle", Objective: "write it", AssignedAgentID: texture, AuthorityProfile: agentprofile.Texture},
		InitialDocument: types.Document{DocID: doc, OwnerID: owner, ComputerID: computer, TrajectoryID: "traj-bundle", Title: "Storage", CreatedAt: now, UpdatedAt: now},
		InitialRevision: types.Revision{RevisionID: "rev-bundle-0", DocID: doc, OwnerID: owner, ComputerID: computer, TrajectoryID: "traj-bundle", AuthorKind: types.AuthorUser, AuthorLabel: owner, Content: "# Storage\n\nOpening line.", CreatedAt: now},
		Agent:           types.AgentRecord{AgentID: texture, OwnerID: owner, ComputerID: computer, Profile: agentprofile.Texture, Role: agentprofile.Texture, ChannelID: doc, CreatedAt: now, UpdatedAt: now},
	}
	start.StartRequestDigest, _ = store.ComputeStartLifecycleRequestDigest(start)
	if _, err := s.StartLifecycle(ctx, start); err != nil {
		t.Fatal(err)
	}
	run := types.RunRecord{RunID: "run-bundle", OwnerID: owner, ComputerID: computer, AgentID: texture, AgentProfile: agentprofile.Texture, AgentRole: agentprofile.Texture,
		ChannelID: doc, TrajectoryID: "traj-bundle", State: types.RunRunning, CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{"lifecycle_work_item_id": "work-bundle", "work_item_ids": []string{"work-bundle"}, "doc_id": doc}}
	project := types.ReplaceLifecycleActivationRequest{OwnerID: owner, ComputerID: computer, CommandID: "project-bundle", TrajectoryID: "traj-bundle", AgentID: texture, Run: run}
	project.CommandDigest, _ = store.ComputeReplaceLifecycleActivationDigest(project)
	if _, err := s.ReplaceLifecycleActivation(ctx, project); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAgentMutation(ctx, store.AgentMutation{DocID: doc, RunID: run.RunID, OwnerID: owner, ComputerID: computer, State: "pending", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// A settled miss before the turn, so calibration is not trivially zero.
	wmCtx := objectgraph.WithWriter(objectgraph.WithReader(ctx, objectgraph.WriterKernel), objectgraph.WriterKernel)
	wm := s.WorldMachine(owner, computer)
	if _, err := worldmachine.RecordStoryProminenceForecasts(wmCtx, wm, worldmachine.StoryProminenceInput{
		StoryDocID: doc, RevisionKey: "rev-old", AuthorEntityID: "entity:bundle-old", TopicalEntities: []string{"ent:grid_storage"},
		CreatedAt: now.Add(-time.Minute), Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: 0.9}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := wm.SettleAtHorizon(wmCtx, worldmachine.ProminenceForecastEventID(doc, "rev-old", 24), now.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	score := func() (worldmachine.StoryProminenceSummary, *worldmachine.Snapshot) {
		t.Helper()
		snap, err := wm.Snapshot(wmCtx)
		if err != nil {
			t.Fatal(err)
		}
		return worldmachine.StoryProminenceScore(snap, doc, time.Now().UTC()), snap
	}
	before, _ := score()

	tool, ok := core.ToolRegistryForProfile(agentprofile.Texture).Lookup("desk_go_eval")
	if !ok {
		t.Fatal("texture has no desk_go_eval")
	}
	payload, err := json.Marshal(map[string]any{"timeout_ms": 30000, "source": `choir.Write("@insert end\nGrid storage grew.", "record the growth", map[string]any{"entities": []string{"ent:grid_storage"}, "prominence_horizons": []map[string]any{{"horizon_hours": 24, "probability": 0.6}}})
choir.Done("answered")`})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tool.Func(toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{
		RunID: run.RunID, AgentID: texture, OwnerID: owner, ChannelID: doc, ComputerID: computer,
		Profile: agentprofile.Texture, Role: agentprofile.Texture, RunRecord: &run, ToolCallID: "call-bundle",
	}), payload)
	if err != nil {
		t.Fatalf("cell: %v\n%s", err, out)
	}
	head, err := s.GetLifecycleDocument(wmCtx, owner, computer, doc)
	if err != nil {
		t.Fatal(err)
	}
	revID := head.CurrentRevisionID
	if revID == "" || revID == "rev-bundle-0" {
		t.Fatalf("no revision committed: head %q\n%s", revID, out)
	}

	after, snap := score()
	var forecasts []string
	for id := range snap.Events {
		if strings.HasPrefix(id, "wm:prominence:"+doc+":") && id != worldmachine.ProminenceForecastEventID(doc, "rev-old", 24) {
			forecasts = append(forecasts, id)
		}
	}
	forecastID := worldmachine.ProminenceForecastEventID(doc, revID, 24)
	if len(forecasts) != 1 || forecasts[0] != forecastID {
		t.Fatalf("forecasts = %v, want only %s", forecasts, forecastID)
	}
	forecast := snap.Events[forecastID]
	revEvent, ok := snap.Events["wm:texture_rev:"+revID]
	if !ok {
		t.Fatalf("the bundle did not run under revision %s\n%s", revID, out)
	}
	if !forecast.Envelope.CreatedAt.Before(revEvent.Envelope.CreatedAt) {
		t.Fatalf("forecast at %v, bundle at %v; want the early write's event stored", forecast.Envelope.CreatedAt, revEvent.Envelope.CreatedAt)
	}
	if before.SettledCount != 1 || after.SettledCount != before.SettledCount || math.Abs(after.MeanBrier-before.MeanBrier) > 1e-9 {
		t.Fatalf("calibration moved: before %d/%v, after %d/%v", before.SettledCount, before.MeanBrier, after.SettledCount, after.MeanBrier)
	}
	// The run's labels decide whether this forecast is public; a private one
	// must leave the public score alone.
	want := 0.6 * (1 - 0.2*0.81)
	if worldmachine.IsOwnerPrivateEvent(forecast) {
		want = before.Score
	}
	if math.Abs(after.Score-want) > 1e-9 {
		t.Fatalf("score = %v, want %v", after.Score, want)
	}
}
