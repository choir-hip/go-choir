package autoputer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/historyarchive"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation:
//   - catalog entries or coverage are fabricated instead of produced from the
//     production guest projection apply/backfill path and verified host tape;
//   - an empty-for-a-stream batch, a multi-op batch, or a non-batch genesis
//     leaves a coverage gap or drops a run event row;
//   - coverage advances without both signed pin receipts, exact previous-head
//     lineage, or the exact requested head digest;
//   - the runtime route uses a test-injected fake instead of the real reader
//     and authorized opaque HTTP transport built in autoputer;
//   - the reader returns different pages/records than Store.ListEventsAfter,
//     ListEventsByTrajectory, ListRunEventsOfKind, ListEventsByOwnerAfter or
//     ListEventsByOwner;
//   - losing the guest catalog or host index fails to rebuild to identical
//     handles/rows; a corrupt index or tape is silently treated as absent;
//   - a cold-tiered segmented tape record is unavailable or differs from the
//     hot record; or a failed read is reported as an empty successful page.

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(dbxtest.Main(m))
}

type historyPlatformFixture struct {
	svc               *platform.Service
	server            *httptest.Server
	key               *platform.SigningKey
	token             string
	artifacts         string
	controlDSN        string
	graphDSN          string
	historyHookMu     sync.Mutex
	historyLookupHook func(*http.Request)
}

func (f *historyPlatformFixture) setHistoryLookupHook(hook func(*http.Request)) {
	f.historyHookMu.Lock()
	f.historyLookupHook = hook
	f.historyHookMu.Unlock()
}

func newHistoryPlatformFixture(t *testing.T, computerID string) *historyPlatformFixture {
	t.Helper()
	controlDSN := dbxtest.PostgresDSN(t)
	graphDSN := dbxtest.PostgresDSN(t)
	control, err := dbx.OpenPostgres(controlDSN, dbx.PGOptions{})
	if err != nil {
		t.Fatalf("open control: %v", err)
	}
	graph, err := dbx.OpenPostgres(graphDSN, dbx.PGOptions{})
	if err != nil {
		_ = control.Close()
		t.Fatalf("open graph: %v", err)
	}
	ps := platform.NewStore(control, graph)
	if err := ps.Bootstrap(context.Background()); err != nil {
		_ = ps.Close()
		t.Fatalf("platform bootstrap: %v", err)
	}
	t.Cleanup(func() { _ = ps.Close() })
	root := t.TempDir()
	signingPath := filepath.Join(root, "signing.key")
	key, err := platform.LoadOrCreateSigningKey(signingPath)
	if err != nil {
		t.Fatal(err)
	}
	artifacts := filepath.Join(root, "artifacts")
	svc := platform.NewService(ps, artifacts, signingPath)
	svc.SetTapeSegmentsMode("write")
	cas, artifactsSvc, auth, err := svc.ComputerEventRuntime()
	if err != nil {
		t.Fatal(err)
	}
	handler := platform.NewHandler(svc)
	if err := handler.ConfigureComputerEvents(cas, artifactsSvc, auth); err != nil {
		t.Fatal(err)
	}
	fx := &historyPlatformFixture{
		svc: svc, key: key, artifacts: artifacts,
		controlDSN: controlDSN, graphDSN: graphDSN,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/computers/events/head", handler.HandleComputerEventHead)
	mux.HandleFunc("/internal/computers/events/pin", handler.HandleComputerEventPin)
	mux.HandleFunc("/internal/computers/events/append", handler.HandleComputerEventAppend)
	mux.HandleFunc("/internal/computers/events/payload", handler.HandleComputerEventPayload)
	mux.HandleFunc("/internal/computers/events/replay", handler.HandleComputerEventReplay)
	mux.HandleFunc("/internal/computers/events/history", func(w http.ResponseWriter, r *http.Request) {
		fx.historyHookMu.Lock()
		hook := fx.historyLookupHook
		fx.historyHookMu.Unlock()
		if hook != nil {
			hook(r)
		}
		handler.HandleComputerEventHistory(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	now := time.Now().UTC()
	token, err := platform.MintComputerCapability(platform.ComputerCapability{
		Version: 1, ComputerID: computerID,
		Scopes:    []string{"event:read", "event:pin", "event:append"},
		ExpiresAt: now.Add(5 * time.Minute).Format(time.RFC3339Nano), Nonce: "history-e2e",
	}, key.Private)
	if err != nil {
		t.Fatal(err)
	}
	fx.server = srv
	fx.token = token
	return fx
}

type historyGuestFixture struct {
	t          *testing.T
	dir        string
	storePath  string
	computerID string
	ownerID    string
	store      *store.Store
	cipher     *computerevent.PrivateArtifactCipher
	appender   *computerevent.ComputerEventAppender
	client     *computerevent.HTTPClient
	keys       computerevent.KeyResolver
	archive    *historyArchiveRuntime
	platform   *historyPlatformFixture
	runID      string
	run2ID     string
	trajectory string
}

func newHistoryGuestFixture(t *testing.T, computerID, ownerID string) *historyGuestFixture {
	t.Helper()
	pf := newHistoryPlatformFixture(t, computerID)
	dir := t.TempDir()
	storePath := filepath.Join(dir, "state.db")
	gs, err := store.OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open guest store: %v", err)
	}
	t.Cleanup(func() { _ = gs.Close() })
	cipher, err := computerevent.LoadGuestPrivateArtifactCipher(filepath.Join(dir, "privacy-key"), computerID, true)
	if err != nil {
		t.Fatal(err)
	}
	client, err := computerevent.NewHTTPClient(pf.server.URL, pf.server.Client(), func(context.Context) (string, error) {
		return pf.token, nil
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	keys := selfdev.PlatformKeyResolver{ComputerID: computerID, KeyID: pf.key.KeyID, PublicKey: pf.key.Public}
	appender, err := computerevent.NewComputerEventAppender(
		computerID, client, gs, client, computerevent.EventHeadReceiptVerifier{Keys: keys},
	)
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(client, cipher)
	if err := gs.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	if err := gs.SetProjectionSealer(cipher); err != nil {
		t.Fatal(err)
	}
	gs.SetEventSource(client)
	archive, err := openHistoryArchive(HistoryCatalogPath(storePath), computerID, gs, client, cipher, keys)
	if err != nil {
		t.Fatalf("open history archive: %v", err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	fx := &historyGuestFixture{
		t: t, dir: dir, storePath: storePath, computerID: computerID, ownerID: ownerID,
		store: gs, cipher: cipher, appender: appender, client: client, keys: keys,
		archive: archive, platform: pf, runID: "run-e2e-1", run2ID: "run-e2e-2", trajectory: "traj-e2e",
	}
	fx.appendGenesis()
	return fx
}

func (f *historyGuestFixture) appendGenesis() {
	f.t.Helper()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	eventID, err := computerevent.NewEventID()
	if err != nil {
		f.t.Fatal(err)
	}
	commitment := strings.Repeat("1", 64)
	event := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: f.computerID,
		Sequence: 1, PreviousHead: computerevent.ZeroHead, EventKind: computerevent.EventGenesisImported,
		OccurredAt: now, IdempotencyKey: "genesis-" + eventID, ActorProfile: "trusted-core",
		AuthorityRef: "authority:test", ModelPolicyRefs: []string{}, InputArtifactRefs: []string{},
		OutputArtifactRefs: []string{}, PayloadCommitment: computerevent.ZeroHead, PrivacyClass: "private",
		VerifierRefs: []string{}, ReducerVersion: computerevent.ReducerVersionV1,
		ExpectedDesiredEventHead: computerevent.ZeroHead, ExpectedEffectiveEventHead: computerevent.ZeroHead,
		ExpectedDesiredStateCommitment: computerevent.ZeroHead, ExpectedEffectiveStateCommitment: computerevent.ZeroHead,
		ResultingEffectiveCommitment: commitment,
	}
	if _, err := f.appender.AppendNew(context.Background(), event, computerevent.TransitionInput{TargetStateCommitment: commitment}, nil); err != nil {
		f.t.Fatalf("append genesis: %v", err)
	}
}

func (f *historyGuestFixture) appendRunEvents(runID, trajectory string, kinds ...types.EventKind) []types.EventRecord {
	f.t.Helper()
	var out []types.EventRecord
	for i, kind := range kinds {
		payload, _ := json.Marshal(map[string]any{"index": i, "run": runID})
		rec := &types.EventRecord{
			EventID: fmt.Sprintf("%s-ev-%03d", runID, i), Timestamp: time.Date(2026, 12, 27, 12, 0, i, 0, time.UTC),
			RunID: runID, OwnerID: f.ownerID, AgentID: "agent-1", TrajectoryID: trajectory,
			Kind: kind, Payload: payload,
		}
		if err := f.store.AppendEvent(context.Background(), rec); err != nil {
			f.t.Fatalf("append event %d: %v", i, err)
		}
		out = append(out, *rec)
	}
	return out
}

func (f *historyGuestFixture) appendMultiOpBatch(runID, trajectory string, events ...types.EventRecord) {
	f.t.Helper()
	ops := make([]computerevent.ProjectionOp, 0, len(events))
	for i := range events {
		ev := events[i]
		if ev.OwnerID == "" {
			ev.OwnerID = f.ownerID
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Date(2026, 12, 27, 13, 0, i, 0, time.UTC)
		}
		if err := f.store.AllocateEventSeq(context.Background(), &ev); err != nil {
			f.t.Fatal(err)
		}
		body, err := json.Marshal(ev)
		if err != nil {
			f.t.Fatal(err)
		}
		meta, err := objectgraph.NormalizeMetadata(map[string]any{
			"event_id": ev.EventID, "seq": ev.Seq, "stream_seq": ev.StreamSeq, "run_id": ev.RunID,
			"agent_id": ev.AgentID, "channel_id": ev.ChannelID, "trajectory_id": ev.TrajectoryID,
			"kind": string(ev.Kind), "phase": ev.Phase, "timestamp": ev.Timestamp.UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			f.t.Fatal(err)
		}
		contentHash := objectgraph.ContentHash("choir.event", body, meta)
		cid, err := objectgraph.BuildCanonicalID("choir.event", ev.OwnerID, objectgraph.StableSuffixFromContent(contentHash))
		if err != nil {
			f.t.Fatal(err)
		}
		obj := objectgraph.Object{
			CanonicalID: cid, ObjectKind: "choir.event", OwnerID: ev.OwnerID, ComputerID: f.computerID,
			ContentHash: contentHash, Body: body, Metadata: meta, CreatedAt: ev.Timestamp, UpdatedAt: ev.Timestamp,
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			f.t.Fatal(err)
		}
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: cid, Body: raw})
	}
	if err := f.store.AppendProjectionOps(context.Background(), ops); err != nil {
		f.t.Fatalf("append multi-op batch: %v", err)
	}
}

func (f *historyGuestFixture) createRun(ownerID, runID, trajectory string) {
	f.t.Helper()
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	rec := types.RunRecord{
		RunID: runID, AgentID: "agent-1", OwnerID: ownerID, ComputerID: f.computerID,
		TrajectoryID: trajectory, State: types.RunRunning, Prompt: "history e2e " + runID,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := f.store.CreateRun(context.Background(), rec); err != nil {
		f.t.Fatalf("create run %s: %v", runID, err)
	}
}

type runEventsPage struct {
	Events    []types.EventRecord `json:"events"`
	NextAfter int64               `json:"next_after"`
}

func getRuntimeRunEvents(t *testing.T, h *agentcore.APIHandler, runID, owner string, after, limit int) (int, runEventsPage, string) {
	t.Helper()
	path := fmt.Sprintf("/api/runs/%s/events?after=%d&limit=%d", runID, after, limit)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Authenticated-User", owner)
	w := httptest.NewRecorder()
	h.HandleRunResource(w, req)
	var page runEventsPage
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s: %v body=%s", path, err, w.Body.String())
		}
	}
	return w.Code, page, w.Body.String()
}

func (f *historyGuestFixture) runtimeHandler() (*agentcore.Runtime, *agentcore.APIHandler) {
	f.t.Helper()
	cfg := provideriface.Config{
		ComputerID: f.computerID, StorePath: f.storePath,
		PromptRoot: filepath.Join(f.dir, "prompts"), ProviderTimeout: time.Second,
	}
	rt := agentcore.New(cfg, f.store, events.NewEventBus(), provider.NewStubProvider(0), f.archive.RuntimeOption())
	return rt, agentcore.NewAPIHandler(rt)
}

func TestRuntimeHistoryArchiveEndToEndParityRebuildAndCorruption(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-e2e-history"
	ownerID := "user-alice"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
	// A batch with two run-event ops in one projection event.
	e3 := types.EventRecord{EventID: fx.runID + "-multi-1", Timestamp: time.Date(2026, 12, 27, 12, 30, 0, 0, time.UTC),
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1", TrajectoryID: fx.trajectory, Kind: types.EventRunProgress, Payload: json.RawMessage(`{"m":1}`)}
	e4 := types.EventRecord{EventID: fx.runID + "-multi-2", Timestamp: time.Date(2026, 12, 27, 12, 31, 0, 0, time.UTC),
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1", TrajectoryID: fx.trajectory, Kind: types.EventRunProgress, Payload: json.RawMessage(`{"m":2}`)}
	fx.appendMultiOpBatch(fx.runID, fx.trajectory, e3, e4)
	// Another run's events make the target run's coverage cross batches with
	// no rows for it (empty-for-the-stream batches).
	fx.createRun("user-bob", fx.run2ID, "traj-other")
	fx.appendRunEvents(fx.run2ID, "traj-other", types.EventRunStarted)
	fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunCompleted)

	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("store head = %v, %v", head, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("backfill at head: %v", err)
	}
	// The catalog covers exactly the store head with all steps, no gap.
	last, found, err := fx.archive.Catalog.LastTapeStep(ctx, computerID)
	if err != nil || !found || last.Sequence != head.Sequence || last.EventDigest != head.CanonicalEventHead {
		t.Fatalf("catalog head = %+v found=%v err=%v; store head seq=%d digest=%s", last, found, err, head.Sequence, head.CanonicalEventHead)
	}
	auth := historycatalog.Authz{ComputerID: computerID, OwnerID: ownerID, Capability: historycatalog.CapabilityRead}
	if err := fx.archive.Catalog.TapeCoverageStatus(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("tape coverage: %v", err)
	}
	identity := historycatalog.LogicalIdentity{Kind: historyread.RunEventsKind, Schema: historyread.RunEventsSchema, ComputerID: computerID, OwnerID: ownerID, StreamKey: fx.runID}
	count, err := fx.archive.Catalog.EntryCount(ctx, identity)
	if err != nil {
		t.Fatal(err)
	}
	baselineAll, err := fx.store.ListEventsAfter(ctx, fx.runID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if count != len(baselineAll) || len(baselineAll) != 5 {
		t.Fatalf("catalog run entries = %d, baseline = %d, want 5", count, len(baselineAll))
	}
	// Multi-op batch entries share the event handle but have distinct op ordinals.
	entries, err := fx.archive.Catalog.LookupPage(ctx, auth, identity, 0, 100, head.Sequence, head.CanonicalEventHead)
	if err != nil {
		t.Fatal(err)
	}
	opIndexes := map[int]bool{}
	for _, e := range entries.Entries {
		if e.LogicalEventID == e3.EventID || e.LogicalEventID == e4.EventID {
			opIndexes[e.Ordinal.OpIndex] = true
		}
	}
	if !opIndexes[0] || !opIndexes[1] {
		t.Fatalf("multi-op entries missing ordinals: %+v", opIndexes)
	}

	// Real runtime construction (same helper Run uses) with the real reader.
	rt, handler := fx.runtimeHandler()
	cases := []struct{ after, limit int }{
		{0, 100}, {0, 2}, {2, 2}, {4, 2}, {0, 1}, {1, 1}, {3, 10}, {5, 10}, {999, 10}, {0, 1000},
	}
	historyCallsBefore := fx.client.CallCounts()["history"]
	for _, tc := range cases {
		want, err := fx.store.ListEventsAfter(ctx, fx.runID, int64(tc.after), tc.limit)
		if err != nil {
			t.Fatal(err)
		}
		code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, tc.after, tc.limit)
		if code != http.StatusOK {
			t.Fatalf("after=%d limit=%d status=%d body=%s", tc.after, tc.limit, code, body)
		}
		if !reflect.DeepEqual(page.Events, want) {
			t.Fatalf("after=%d limit=%d archive=%s want=%s", tc.after, tc.limit, mustJSON(t, page.Events), mustJSON(t, want))
		}
		look, err := fx.store.ListEventsAfter(ctx, fx.runID, int64(tc.after), tc.limit+1)
		if err != nil {
			t.Fatal(err)
		}
		wantNext := int64(0)
		if len(look) > tc.limit {
			wantNext = look[tc.limit-1].Seq
		}
		if page.NextAfter != wantNext {
			t.Fatalf("after=%d limit=%d next_after=%d want %d", tc.after, tc.limit, page.NextAfter, wantNext)
		}
	}
	if fx.client.CallCounts()["history"] <= historyCallsBefore {
		t.Fatal("runtime route did not use the authorized opaque host transport")
	}
	// Full paging returns every event exactly once.
	var paged []types.EventRecord
	var after int64
	for i := 0; i < 20; i++ {
		code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, int(after), 2)
		if code != http.StatusOK {
			t.Fatalf("page status=%d body=%s", code, body)
		}
		paged = append(paged, page.Events...)
		if page.NextAfter == 0 {
			break
		}
		after = page.NextAfter
	}
	if !reflect.DeepEqual(paged, baselineAll) {
		t.Fatalf("paged=%s baseline=%s", mustJSON(t, paged), mustJSON(t, baselineAll))
	}
	// Wrong owner is refused by the route before archive lookup.
	code, _, _ := getRuntimeRunEvents(t, handler, fx.runID, "user-bob", 0, 10)
	if code != http.StatusNotFound {
		t.Fatalf("foreign owner status=%d", code)
	}
	// Archived reader parity for the additional migrated reader shapes.
	wantKind, err := fx.store.ListRunEventsOfKind(ctx, ownerID, fx.runID, types.EventRunStarted)
	if err != nil {
		t.Fatal(err)
	}
	gotKind, err := fx.archive.Reader.ReadRunEventsOfKind(ctx, auth, fx.runID, string(types.EventRunStarted), head.Sequence, head.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotKind, wantKind) {
		t.Fatalf("kind parity err=%v got=%s want=%s", err, mustJSON(t, gotKind), mustJSON(t, wantKind))
	}
	wantTraj, err := fx.store.ListEventsByTrajectory(ctx, ownerID, fx.trajectory, 3000)
	if err != nil {
		t.Fatal(err)
	}
	gotTraj, err := fx.archive.Reader.ReadTrajectoryEvents(ctx, auth, fx.trajectory, 3000, head.Sequence, head.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotTraj, wantTraj) {
		t.Fatalf("trajectory parity err=%v got=%s want=%s", err, mustJSON(t, gotTraj), mustJSON(t, wantTraj))
	}
	wantOwnerAfter, err := fx.store.ListEventsByOwnerAfter(ctx, ownerID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	gotOwnerAfter, err := fx.archive.Reader.ReadOwnerEventsAfter(ctx, auth, ownerID, 0, 100, head.Sequence, head.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotOwnerAfter, wantOwnerAfter) {
		t.Fatalf("owner-after parity err=%v got=%s want=%s", err, mustJSON(t, gotOwnerAfter), mustJSON(t, wantOwnerAfter))
	}
	wantOwnerNewest, err := fx.store.ListEventsByOwner(ctx, ownerID, 100)
	if err != nil {
		t.Fatal(err)
	}
	gotOwnerNewest, err := fx.archive.Reader.ReadOwnerEventsNewest(ctx, auth, ownerID, 100, head.Sequence, head.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(gotOwnerNewest, wantOwnerNewest) {
		t.Fatalf("owner-newest parity err=%v got=%s want=%s", err, mustJSON(t, gotOwnerNewest), mustJSON(t, wantOwnerNewest))
	}
	// The runtime's remaining migrated reader call surface (installed real
	// reader) matches the hot store too.
	if got, err := rt.ListRunEventsOfKind(ctx, ownerID, fx.runID, types.EventRunStarted); err != nil || !reflect.DeepEqual(got, wantKind) {
		t.Fatalf("runtime kind parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantKind))
	}
	if got, err := rt.ListTrajectoryEvents(ctx, ownerID, fx.trajectory, 3000); err != nil || !reflect.DeepEqual(got, wantTraj) {
		t.Fatalf("runtime trajectory parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantTraj))
	}
	if got, err := rt.ListOwnerEventsAfter(ctx, ownerID, 0, 100); err != nil || !reflect.DeepEqual(got, wantOwnerAfter) {
		t.Fatalf("runtime owner-after parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantOwnerAfter))
	}
	if got, err := rt.ListOwnerEventsNewest(ctx, ownerID, 100); err != nil || !reflect.DeepEqual(got, wantOwnerNewest) {
		t.Fatalf("runtime owner-newest parity err=%v got=%s want=%s", err, mustJSON(t, got), mustJSON(t, wantOwnerNewest))
	}
	// The opaque host route refuses an unauthenticated caller and never
	// returns logical identity, owner or plaintext in the response.
	handle := entries.Entries[0].OpaqueHandle
	if _, crossErr := fx.platform.svc.LookupHistoryRecord(ctx, "computer-other", handle); !errors.Is(crossErr, historyarchive.ErrForbidden) {
		t.Fatalf("cross-computer opaque handle error = %v, want ErrForbidden", crossErr)
	}
	historyURL := fx.platform.server.URL + "/internal/computers/events/history?computer_id=" + computerID + "&handle=" + handle
	resp, err := http.Get(historyURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthenticated history route status=%d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, historyURL, nil)
	req.Header.Set("Authorization", "Bearer "+fx.platform.token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawRecord, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorized history route status=%d body=%s", resp.StatusCode, rawRecord)
	}
	for _, leaked := range []string{ownerID, fx.runID, fx.trajectory, "SECRET"} {
		if strings.Contains(string(rawRecord), leaked) {
			t.Fatalf("host history response leaked %q", leaked)
		}
	}

	// Host index loss: preserve the file aside (no deletion), then the same
	// request rebuilds the disposable index to identical handles and rows.
	indexPath := filepath.Join(fx.platform.artifacts, "history-index", computerID+".json")
	rawIndex, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("host index after lookups: %v", err)
	}
	if strings.Contains(string(rawIndex), ownerID) || strings.Contains(string(rawIndex), fx.runID) || strings.Contains(string(rawIndex), fx.trajectory) || strings.Contains(string(rawIndex), "SECRET") {
		t.Fatal("host index leaked logical identity or plaintext")
	}
	if err := os.Rename(indexPath, indexPath+".lost"); err != nil {
		t.Fatal(err)
	}
	code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, baselineAll) {
		t.Fatalf("after host index loss code=%d body=%s", code, body)
	}
	if _, err := os.Stat(indexPath); err != nil {
		t.Fatalf("host index was not rebuilt: %v", err)
	}
	// Corrupt host index is a visible refusal (HTTP 500), not an empty page.
	validIndex, _ := os.ReadFile(indexPath)
	if err := os.WriteFile(indexPath, []byte("{not json"), 0o640); err != nil {
		t.Fatal(err)
	}
	code, _, body = getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusInternalServerError {
		t.Fatalf("corrupt host index status=%d body=%s", code, body)
	}
	// Restore the preserved index bytes (move aside and rename backup) and the
	// route recovers.
	if err := os.Rename(indexPath, indexPath+".corrupt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, validIndex, 0o640); err != nil {
		t.Fatal(err)
	}
	code, page, body = getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, baselineAll) {
		t.Fatalf("after index corruption recovery code=%d body=%s", code, body)
	}

	// Guest catalog loss: close, move aside (no deletion), rebuild physically
	// through the production backfill from the host replay page and lookup,
	// then install the real reader through runtime construction again.
	catalogPath := HistoryCatalogPath(fx.storePath)
	if err := fx.archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(catalogPath, catalogPath+".lost"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(catalogPath + suffix); err == nil {
			if err := os.Rename(catalogPath+suffix, catalogPath+suffix+".lost"); err != nil {
				t.Fatal(err)
			}
		}
	}
	rebuilt, err := openHistoryArchive(catalogPath, computerID, fx.store, fx.client, fx.cipher, fx.keys)
	if err != nil {
		t.Fatalf("reopen history archive: %v", err)
	}
	t.Cleanup(func() { _ = rebuilt.Close() })
	fx.archive = rebuilt
	if err := rebuilt.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("rebuild backfill: %v", err)
	}
	rebuiltLast, found, err := rebuilt.Catalog.LastTapeStep(ctx, computerID)
	if err != nil || !found || rebuiltLast.Sequence != head.Sequence || rebuiltLast.EventDigest != head.CanonicalEventHead {
		t.Fatalf("rebuilt catalog head = %+v found=%v err=%v", rebuiltLast, found, err)
	}
	_, handler2 := fx.runtimeHandler()
	code, page, body = getRuntimeRunEvents(t, handler2, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, baselineAll) {
		t.Fatalf("after guest catalog rebuild code=%d body=%s", code, body)
	}
	// A missing coverage tail refuses incomplete and falls back to the hot
	// store, never returning an empty page.
	if err := rebuilt.Catalog.TapeCoverageStatus(ctx, computerID, head.Sequence+1, head.CanonicalEventHead); !errors.Is(err, historycatalog.ErrIncomplete) {
		t.Fatalf("head beyond coverage = %v", err)
	}

	// Tape corruption: corrupt the sealed event record bytes of the latest
	// segment while preserving a copy, and require a visible 500 refusal.
	segDir := filepath.Join(fx.platform.artifacts, tapestore.SegDirName, computerID)
	entriesDir, err := os.ReadDir(segDir)
	if err != nil {
		t.Fatal(err)
	}
	var segPath string
	for _, entry := range entriesDir {
		if strings.HasPrefix(entry.Name(), "seg-") && strings.HasSuffix(entry.Name(), ".seg") {
			segPath = filepath.Join(segDir, entry.Name())
		}
	}
	if segPath == "" {
		t.Fatal("no sealed tape segment found")
	}
	origSeg, err := os.ReadFile(segPath)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), origSeg...)
	corrupt[len(corrupt)/2] ^= 0xff
	if err := os.WriteFile(segPath, corrupt, 0o640); err != nil {
		t.Fatal(err)
	}
	// New server reader (a fresh handler would keep a cache? Service reader
	// reads segment bytes through its verified reader; corrupt causes refusal).
	code, _, body = getRuntimeRunEvents(t, handler2, fx.runID, ownerID, 0, 100)
	if code != http.StatusInternalServerError {
		t.Fatalf("corrupt tape status=%d body=%s", code, body)
	}
	if err := os.WriteFile(segPath, origSeg, 0o640); err != nil {
		t.Fatal(err)
	}
	code, page, body = getRuntimeRunEvents(t, handler2, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, baselineAll) {
		t.Fatalf("after tape restore code=%d body=%s", code, body)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f *historyGuestFixture) newRunEventRecord(runID, trajectory string, kind types.EventKind, index int) *types.EventRecord {
	payload, _ := json.Marshal(map[string]any{"index": index, "run": runID})
	return &types.EventRecord{
		EventID: fmt.Sprintf("%s-ev-%03d", runID, index), Timestamp: time.Date(2026, 12, 27, 12, 0, index, 0, time.UTC),
		RunID: runID, OwnerID: f.ownerID, AgentID: "agent-1", TrajectoryID: trajectory,
		Kind: kind, Payload: payload,
	}
}

func (f *historyGuestFixture) appendRunEvent(rec *types.EventRecord) error {
	return f.store.AppendEvent(context.Background(), rec)
}

func TestHistoryCatchUpPausedFetchAllowsCommittedWritesAndRuntimeReadiness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	const computerID, ownerID = "computer-e2e-paused-fetch", "user-paused-fetch"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	if err := fx.appendRunEvent(fx.newRunEventRecord(fx.runID, fx.trajectory, types.EventRunStarted, 0)); err != nil {
		t.Fatalf("append initial event: %v", err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFetch := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseFetch)
	var enterOnce sync.Once
	fx.platform.setHistoryLookupHook(func(r *http.Request) {
		enterOnce.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	if err := fx.archive.Start(ctx, computerID); err != nil {
		t.Fatalf("start catch-up worker: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("catch-up worker never reached the paused host fetch")
	}
	pausedCalls := fx.client.CallCounts()["history"]
	if pausedCalls < 1 {
		t.Fatalf("paused history lookup was not counted: %d", pausedCalls)
	}
	// Canonical writes must commit promptly while the history fetch is paused
	// and must not issue any history lookup themselves.
	for i := 1; i <= 3; i++ {
		rec := fx.newRunEventRecord(fx.runID, fx.trajectory, types.EventRunProgress, i)
		done := make(chan error, 1)
		go func() { done <- fx.appendRunEvent(rec) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("append %d while fetch paused: %v", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("canonical write %d blocked behind the paused history fetch", i)
		}
	}
	if got := fx.client.CallCounts()["history"]; got != pausedCalls {
		t.Fatalf("canonical writes issued history lookups while paused: before=%d after=%d", pausedCalls, got)
	}
	headAfterWrite, err := fx.store.Head(ctx, computerID)
	if err != nil || headAfterWrite == nil {
		t.Fatalf("head after paused writes: %+v err=%v", headAfterWrite, err)
	}
	if last, found, err := fx.archive.Catalog.LastTapeStep(ctx, computerID); err != nil || (found && last.Sequence >= headAfterWrite.Sequence) {
		t.Fatalf("catalog advanced past paused fetch: last=%+v found=%v err=%v head=%d", last, found, err, headAfterWrite.Sequence)
	}
	// Runtime construction and route readiness do not wait for catch-up: with
	// incomplete coverage the exact-head check falls back to the hot store.
	rt, handler := fx.runtimeHandler()
	wantEvents, err := fx.store.ListEventsAfter(ctx, fx.runID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
		t.Fatalf("fallback route while fetch paused code=%d body=%s want=%s", code, body, mustJSON(t, wantEvents))
	}
	if got := fx.client.CallCounts()["history"]; got != pausedCalls {
		t.Fatalf("incomplete-coverage fallback performed a history lookup: before=%d after=%d", pausedCalls, got)
	}
	started := make(chan struct{})
	go func() {
		rt.Start(ctx)
		close(started)
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("runtime Start waited for the paused history catch-up fetch")
	}
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head before release: %+v err=%v", head, err)
	}
	// Release the paused fetch: the one worker catches up all committed writes
	// (including those committed during the pause) to the exact head.
	releaseFetch()
	waitCatalogHead(t, ctx, fx.archive.Catalog, computerID, head.Sequence, head.CanonicalEventHead)
	callsAfterCatchup := fx.client.CallCounts()["history"]
	if callsAfterCatchup <= pausedCalls {
		t.Fatalf("catch-up made no further history lookups after release: before=%d after=%d", pausedCalls, callsAfterCatchup)
	}
	code, page, body = getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
		t.Fatalf("archive route after catch-up code=%d body=%s want=%s", code, body, mustJSON(t, wantEvents))
	}
	if got := fx.client.CallCounts()["history"]; got <= callsAfterCatchup {
		t.Fatalf("covered route did not use the archive: before=%d after=%d", callsAfterCatchup, got)
	}
}

func TestHistoryCatchUpInterruptedRestartResumesFromDurableCursor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	const computerID, ownerID = "computer-e2e-interrupted", "user-interrupted"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	for i := 0; i < 4; i++ {
		kind := types.EventRunProgress
		if i == 0 {
			kind = types.EventRunStarted
		}
		if i == 3 {
			kind = types.EventRunCompleted
		}
		if err := fx.appendRunEvent(fx.newRunEventRecord(fx.runID, fx.trajectory, kind, i)); err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
	}
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %+v err=%v", head, err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFetch := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseFetch)
	var calls atomic.Int32
	fx.platform.setHistoryLookupHook(func(r *http.Request) {
		if calls.Add(1) == 2 {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
	})
	oldArchive := fx.archive
	if err := oldArchive.Start(ctx, computerID); err != nil {
		t.Fatalf("start worker: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("worker never reached the second history lookup")
	}
	last, found, err := oldArchive.Catalog.LastTapeStep(ctx, computerID)
	if err != nil || !found || last.Sequence == 0 || last.Sequence >= head.Sequence {
		t.Fatalf("expected a durable partial cursor while interrupted: last=%+v found=%v err=%v head=%d", last, found, err, head.Sequence)
	}
	// Cancel and join the paused worker, then unblock the HTTP handler.
	closeDone := make(chan error, 1)
	go func() { closeDone <- oldArchive.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("close interrupted archive: %v", err)
		}
	case <-time.After(10 * time.Second):
		releaseFetch()
		t.Fatal("Close did not cancel and join the interrupted catch-up worker")
	}
	releaseFetch()
	// A fresh archive runtime reopens the same guest catalog from disk (the
	// restart path) and resumes from the durable verified cursor.
	fx.platform.setHistoryLookupHook(nil)
	reopened, err := openHistoryArchive(HistoryCatalogPath(fx.storePath), computerID, fx.store, fx.client, fx.cipher, fx.keys)
	if err != nil {
		t.Fatalf("reopen history archive after interruption: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.Start(ctx, computerID); err != nil {
		t.Fatalf("start resumed worker: %v", err)
	}
	waitCatalogHead(t, ctx, reopened.Catalog, computerID, head.Sequence, head.CanonicalEventHead)
	if err := reopened.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("idempotent backfill at resumed head: %v", err)
	}
	want, err := fx.store.ListEventsAfter(ctx, fx.runID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	auth := historycatalog.Authz{ComputerID: computerID, OwnerID: ownerID, Capability: historycatalog.CapabilityRead}
	got, err := reopened.Reader.ReadRunEvents(ctx, auth, fx.runID, 0, 100, head.Sequence, head.CanonicalEventHead)
	if err != nil || !reflect.DeepEqual(got.Events, want) {
		t.Fatalf("resumed archive parity err=%v got=%s want=%s", err, mustJSON(t, got.Events), mustJSON(t, want))
	}
}

func TestRuntimeHistoryArchiveCatalogMutationRefusesVisibleNotFallback(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-e2e-catalog-corruption", "user-catalog-corruption"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress, types.EventRunCompleted)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %+v err=%v", head, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	_, handler := fx.runtimeHandler()
	code, _, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK {
		t.Fatalf("baseline archive route code=%d body=%s", code, body)
	}
	// Mutate the guest catalog outside RecordBatch. The trigger invalidates the
	// durable cursor; the route must show a visible refusal, not fall back to
	// the hot store or return an empty page.
	raw, err := sql.Open("sqlite", HistoryCatalogPath(fx.storePath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_tape_steps WHERE tape_seq = (SELECT MAX(tape_seq) - 1 FROM history_catalog_tape_steps)`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	code, _, body = getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusInternalServerError {
		t.Fatalf("mutated catalog route code=%d body=%s, want visible 500", code, body)
	}
	if _, _, err := fx.archive.Catalog.LastTapeStep(ctx, computerID); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("last step after catalog mutation = %v, want ErrCorrupt", err)
	}
	if err := fx.archive.Catalog.TapeCoverageStatus(ctx, computerID, head.Sequence, head.CanonicalEventHead); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Fatalf("tape coverage after catalog mutation = %v, want ErrCorrupt", err)
	}
}

func TestRuntimeHistoryArchiveDedupsSameHandleFetchesPerPage(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-e2e-handle-dedup", "user-handle-dedup"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	e1 := types.EventRecord{EventID: fx.runID + "-multi-a", Timestamp: time.Date(2026, 12, 27, 12, 30, 0, 0, time.UTC),
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1", TrajectoryID: fx.trajectory, Kind: types.EventRunProgress, Payload: json.RawMessage(`{"m":1}`)}
	e2 := types.EventRecord{EventID: fx.runID + "-multi-b", Timestamp: time.Date(2026, 12, 27, 12, 31, 0, 0, time.UTC),
		RunID: fx.runID, OwnerID: ownerID, AgentID: "agent-1", TrajectoryID: fx.trajectory, Kind: types.EventRunCompleted, Payload: json.RawMessage(`{"m":2}`)}
	fx.appendMultiOpBatch(fx.runID, fx.trajectory, e1, e2)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %+v err=%v", head, err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	_, handler := fx.runtimeHandler()
	before := fx.client.CallCounts()["history"]
	code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK {
		t.Fatalf("multi-op page code=%d body=%s", code, body)
	}
	want, err := fx.store.ListEventsAfter(ctx, fx.runID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 2 || !reflect.DeepEqual(page.Events, want) {
		t.Fatalf("multi-op page=%s want=%s", mustJSON(t, page.Events), mustJSON(t, want))
	}
	if delta := fx.client.CallCounts()["history"] - before; delta != 1 {
		t.Fatalf("two same-handle ops cost %d host fetches, want 1 per page", delta)
	}
}

func waitCatalogHead(t *testing.T, ctx context.Context, catalog *historycatalog.Catalog, computerID string, wantSeq uint64, wantDigest string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last historycatalog.TapeStep
	var found bool
	var err error
	for {
		last, found, err = catalog.LastTapeStep(ctx, computerID)
		if err == nil && found && last.Sequence == wantSeq && last.EventDigest == wantDigest {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("catalog did not reach head %d/%s: last=%+v found=%v err=%v", wantSeq, wantDigest, last, found, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// historyColdFetcher serves tiered segments from a memory map keyed by s3_key.
type historyColdFetcher struct {
	beforeFirst func()
	objects     map[string][]byte
	fetches     int
}

func (f *historyColdFetcher) Fetch(_ context.Context, s3Key, dstPath, expectedSHA256 string) (int64, error) {
	f.fetches++
	if f.fetches == 1 && f.beforeFirst != nil {
		f.beforeFirst()
	}
	raw, ok := f.objects[s3Key]
	if !ok {
		return 0, fmt.Errorf("cold object %s missing", s3Key)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return 0, err
	}
	if err := os.WriteFile(dstPath, raw, 0o640); err != nil {
		return 0, err
	}
	return int64(len(raw)), nil
}

func TestRuntimeHistoryArchiveReplayApplyProducesCatalog(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-e2e-replay"
	ownerID := "user-replay"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	wantEvents := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress, types.EventRunCompleted)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("source head: %v", err)
	}
	// A fresh production-schema guest store with no prior catalog; replay the
	// host tape through the real appender. FinalizeReplayBatch's store hook must
	// produce the same catalog entries and contiguous steps as live apply.
	replayDir := t.TempDir()
	storePath := filepath.Join(replayDir, "state.db")
	replayStore, err := store.OpenFresh(storePath)
	if err != nil {
		fatal := t.Fatalf
		fatal("open replay store: %v", err)
	}
	t.Cleanup(func() { _ = replayStore.Close() })
	appender, err := computerevent.NewComputerEventAppender(
		computerID, fx.client, replayStore, fx.client, computerevent.EventHeadReceiptVerifier{Keys: fx.keys},
	)
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(fx.client, fx.cipher)
	if err := replayStore.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	if err := replayStore.SetProjectionSealer(fx.cipher); err != nil {
		t.Fatal(err)
	}
	replayStore.SetEventSource(fx.client)
	replayArchive, err := openHistoryArchive(HistoryCatalogPath(storePath), computerID, replayStore, fx.client, fx.cipher, fx.keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replayArchive.Close() })
	appender.SetReplayMode(true)
	err = appender.Reconstruct(ctx, fx.client)
	appender.SetReplayMode(false)
	if err != nil {
		t.Fatalf("replay reconstruct: %v", err)
	}
	replayHead, err := replayStore.Head(ctx, computerID)
	if err != nil || replayHead == nil || replayHead.Sequence != head.Sequence || replayHead.CanonicalEventHead != head.CanonicalEventHead {
		t.Fatalf("replay head=%+v err=%v want %+v", replayHead, err, head)
	}
	// Replay canonical writes only coalesce a wake; they never perform the
	// external history lookup synchronously. The worker catches up afterwards.
	if _, found, err := replayArchive.Catalog.LastTapeStep(ctx, computerID); err != nil || found {
		t.Fatalf("replay wrote catalog synchronously: found=%v err=%v", found, err)
	}
	if err := replayArchive.Start(ctx, computerID); err != nil {
		t.Fatalf("start replay catch-up worker: %v", err)
	}
	waitCatalogHead(t, ctx, replayArchive.Catalog, computerID, head.Sequence, head.CanonicalEventHead)
	last, found, err := replayArchive.Catalog.LastTapeStep(ctx, computerID)
	if err != nil || !found || last.Sequence != head.Sequence || last.EventDigest != head.CanonicalEventHead {
		t.Fatalf("replay catalog head=%+v found=%v err=%v", last, found, err)
	}
	got, err := replayStore.ListEventsAfter(ctx, fx.runID, 0, 100)
	if err != nil || !reflect.DeepEqual(got, wantEvents) {
		t.Fatalf("replay events=%s want=%s err=%v", mustJSON(t, got), mustJSON(t, wantEvents), err)
	}
	// The replayed store serves the runtime route from its own verified archive.
	fx.store = replayStore
	fx.storePath = storePath
	fx.archive = replayArchive
	_, handler := fx.runtimeHandler()
	code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
		t.Fatalf("replay runtime route code=%d body=%s want=%s", code, body, mustJSON(t, wantEvents))
	}
}

func TestRuntimeHistoryArchiveColdTieredSegmentParity(t *testing.T) {
	ctx := context.Background()
	computerID := "computer-e2e-cold"
	ownerID := "user-cold"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	baseline := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress, types.EventRunCompleted)
	head, err := fx.store.Head(ctx, computerID)
	if err != nil || head == nil {
		t.Fatalf("head: %v", err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head.Sequence, head.CanonicalEventHead); err != nil {
		t.Fatalf("backfill before cold tiering: %v", err)
	}
	// Seal the open segment and tier the sealed file to the fake cold store,
	// leaving the .idx and .tiered.json sidecar locally (the production cold
	// layout). The service's tape reader is configured with its cold fetcher.
	helperAppender := tapestore.NewAppender(fx.platform.artifacts)
	if err := helperAppender.AppendFunc(computerID, func() ([]tapestore.Item, error) { return nil, nil }); err != nil {
		t.Fatalf("seal unowned segment: %v", err)
	}
	segDir := filepath.Join(fx.platform.artifacts, tapestore.SegDirName, computerID)
	entries, err := os.ReadDir(segDir)
	if err != nil {
		t.Fatal(err)
	}
	var segNames []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".seg") {
			if _, ierr := os.Stat(filepath.Join(segDir, strings.TrimSuffix(e.Name(), ".seg")+".idx")); ierr == nil {
				segNames = append(segNames, e.Name())
			}
		}
	}
	if len(segNames) == 0 {
		t.Fatal("no sealed segment to tier")
	}
	fetcher := &historyColdFetcher{objects: map[string][]byte{}}
	for _, name := range segNames {
		segPath := filepath.Join(segDir, name)
		raw, err := os.ReadFile(segPath)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		shaHex := hex.EncodeToString(sum[:])
		s3Key := "cold/" + computerID + "/" + name
		fetcher.objects[s3Key] = raw
		meta := tapestore.TieredMeta{Version: 1, S3Key: s3Key, SHA256: shaHex, Size: int64(len(raw)), TieredAt: time.Now().UTC().Format(time.RFC3339Nano)}
		metaRaw, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(segPath+tapestore.TieredSidecarSuffix, append(metaRaw, '\n'), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(segPath, segPath+".coldlocal"); err != nil {
			t.Fatal(err)
		}
	}
	fx.platform.svc.SetTapeColdFetcher(fetcher)
	coldAuth := historycatalog.Authz{ComputerID: computerID, OwnerID: ownerID, Capability: historycatalog.CapabilityRead}
	coldID := historycatalog.LogicalIdentity{Kind: historyread.RunEventsKind, Schema: historyread.RunEventsSchema, ComputerID: computerID, OwnerID: ownerID, StreamKey: fx.runID}
	coldEntries, cerr := fx.archive.Catalog.LookupPage(ctx, coldAuth, coldID, 0, 10, head.Sequence, head.CanonicalEventHead)
	if cerr != nil || len(coldEntries.Entries) == 0 {
		t.Fatalf("cold catalog page = %+v err=%v", coldEntries, cerr)
	}
	// Failure case: one computer fetching cold data must not block another's lookup.
	handle := coldEntries.Entries[0].OpaqueHandle
	entered, release := make(chan struct{}), make(chan struct{})
	fetcher.beforeFirst = func() { close(entered); <-release }
	coldDone := make(chan error, 1)
	go func() { _, err := fx.platform.svc.LookupHistoryRecord(ctx, computerID, handle); coldDone <- err }()
	select {
	case <-entered:
	case err := <-coldDone:
		t.Fatalf("cold fetch skipped: %v", err)
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("cold fetch never started")
	}
	otherDone := make(chan error, 1)
	go func() { _, err := fx.platform.svc.LookupHistoryRecord(ctx, "computer-other", handle); otherDone <- err }()
	select {
	case err := <-otherDone:
		if !errors.Is(err, historyarchive.ErrForbidden) {
			t.Errorf("wrong scope result: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("unrelated computer stalled behind cold history fetch")
	}
	close(release)
	select {
	case err := <-coldDone:
		if err != nil {
			t.Fatalf("direct cold host lookup: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cold fetch did not finish")
	}
	// The route read must fetch the tiered segment through the cold store.
	_, handler := fx.runtimeHandler()
	for _, tc := range []struct{ after, limit int }{{0, 100}, {0, 1}, {1, 1}, {2, 1}} {
		want, err := fx.store.ListEventsAfter(ctx, fx.runID, int64(tc.after), tc.limit)
		if err != nil {
			t.Fatal(err)
		}
		code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, tc.after, tc.limit)
		if code != http.StatusOK || !reflect.DeepEqual(page.Events, want) {
			t.Fatalf("cold after=%d limit=%d code=%d body=%s want=%s", tc.after, tc.limit, code, body, mustJSON(t, want))
		}
	}
	if fetcher.fetches == 0 {
		t.Fatal("cold fetcher was never used")
	}
	_ = baseline
}
