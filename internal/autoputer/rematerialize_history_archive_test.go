package autoputer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/updater"
)

func pinTestUpdaterRelease(t *testing.T, updaterRoot, computerID, html string) (string, selfdevprotocol.FrontendIdentity) {
	t.Helper()
	source := t.TempDir()
	files := map[string]string{
		"bin/choir":           "choir",
		"frontend/index.html": html,
	}
	for path, body := range files {
		full := filepath.Join(source, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := updater.BuildBaselineManifest(source, computerID, "code:sha256:"+strings.Repeat("d", 64), "artifact-program:sha256:"+strings.Repeat("e", 64))
	if err != nil {
		t.Fatal(err)
	}
	manifest.StoreSchemaVersion = storeschema.ReaderEpoch()
	manifest.MinStoreSchemaVersion = 1
	manifest, err = updater.FinalizeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	releaseDir := filepath.Join(updaterRoot, "releases", manifest.ContentDigest)
	if err := os.MkdirAll(releaseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range manifest.Files {
		src := filepath.Join(source, filepath.FromSlash(file.Path))
		dst := filepath.Join(releaseDir, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := computerevent.CanonicalJSON(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "release-manifest.json"), encoded, 0o644); err != nil {
		t.Fatal(err)
	}
	releaseFiles := make([]selfdevprotocol.ReleaseFile, 0, len(manifest.Files))
	for _, file := range manifest.Files {
		releaseFiles = append(releaseFiles, selfdevprotocol.ReleaseFile{Path: file.Path, SHA256: file.SHA256})
	}
	identity, err := selfdevprotocol.FrontendIdentityFromReleaseFiles(manifest.ContentDigest, releaseFiles)
	if err != nil {
		t.Fatal(err)
	}
	return manifest.ContentDigest, identity
}

func pointUpdaterCurrent(t *testing.T, updaterRoot, digest string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(updaterRoot, "releases"), 0o700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(updaterRoot, "current")
	_ = os.Remove(current)
	if err := os.Symlink(filepath.Join(updaterRoot, "releases", digest), current); err != nil {
		t.Fatal(err)
	}
}

func ownerRecoveryCheckpointForBind(t *testing.T, computerID string, bind agentcore.CheckpointBindReport) selfdevprotocol.Checkpoint {
	t.Helper()
	digest := func(b byte) string { return strings.Repeat(string(b), 64) }
	req := selfdevprotocol.CheckpointRequest{
		ComputerID: computerID, IdempotencyKey: "owner-recovery-" + bind.BoundEventHead,
		ComputerVersion: computerversion.ComputerVersion{
			CodeRef:            computerversion.CodeRef("code:sha256:" + digest('d')),
			ArtifactProgramRef: computerversion.ArtifactProgramRef("artifact-program:sha256:" + digest('e')),
		},
		AcceptedEventHead: bind.BoundEventHead, EffectiveEventHead: bind.BoundEventHead,
		EffectiveStateCommitment: digest('2'), EventHeadReceiptID: "receipt-test",
		ReleaseDigest: bind.ReleaseDigest, ReconstructionDigest: digest('3'),
		ReducerVersion: 1, OwnerRecovery: true,
		VMLocalContentWitness: bind.VMLocalContentWitness,
		FrontendIdentity:      bind.FrontendIdentity,
	}
	cp, _, err := selfdevprotocol.CheckpointFromRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func newRematerializeHistoryRuntime(t *testing.T, fx *historyGuestFixture, updaterRoot string, extra ...agentcore.RuntimeOption) (*agentcore.Runtime, *agentcore.APIHandler) {
	t.Helper()
	cfg := provideriface.Config{
		ComputerID: fx.computerID, StorePath: fx.storePath,
		PromptRoot: filepath.Join(fx.dir, "prompts"), ProviderTimeout: time.Second,
	}
	opts := []agentcore.RuntimeOption{
		agentcore.WithComputerEventAppender(fx.appender),
		agentcore.WithPrivateArtifactCipher(fx.cipher),
		agentcore.WithEventPayloadReader(fx.client),
		agentcore.WithSelfDevelopmentUpdater(nil, updaterRoot, fx.computerID, "realization-b2"),
	}
	if fx.archive != nil {
		opts = append(opts, fx.archive.RuntimeOption())
	}
	opts = append(opts, extra...)
	rt := agentcore.New(cfg, fx.store, events.NewEventBus(), provider.NewStubProvider(0), opts...)
	return rt, agentcore.NewAPIHandler(rt)
}

func reopenFreshGuestStore(t *testing.T, fx *historyGuestFixture) {
	t.Helper()
	if fx.archive != nil {
		if err := fx.archive.Close(); err != nil {
			t.Fatal(err)
		}
		fx.archive = nil
	}
	if err := fx.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(fx.storePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if err := fx.appender.RebindProjection(reopened); err != nil {
		t.Fatal(err)
	}
	if err := reopened.BindProjectionTape(fx.computerID, fx.appender); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SetProjectionSealer(fx.cipher); err != nil {
		t.Fatal(err)
	}
	reopened.SetEventSource(fx.client)
	fx.store = reopened
}

func appendNonBatchEvent(t *testing.T, ctx context.Context, fx *historyGuestFixture, key string) {
	t.Helper()
	evID, err := computerevent.NewEventID()
	if err != nil {
		t.Fatal(err)
	}
	ev := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: evID, ComputerID: fx.computerID,
		EventKind: computerevent.EventArtifactProduced, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		IdempotencyKey: key, ActorProfile: "management", AuthorityRef: "owner", PrivacyClass: "owner",
		PayloadCommitment: strings.Repeat("c", 64), ReducerVersion: computerevent.ReducerVersionV1,
	}
	if _, err := fx.appender.AppendNew(ctx, ev, computerevent.TransitionInput{}, nil); err != nil {
		t.Fatalf("append event %s: %v", key, err)
	}
}

// TestRematerializeFromTapeQuarantinesHistoryCatalogAndRebuildsWorker reproduces
// Helium review blocker B2 and proves restore parity across H2 -> H1:
//   - old history-catalog.db (+ -wal/-shm/-journal) is quarantined into
//     report.QuarantineDir and preserves H2 for inspection;
//   - old RunHistoryReader rejects direct calls without touching closed SQLite;
//   - fresh catalog and worker start on the long-lived service context even
//     after the rematerialize RPC context is canceled;
//   - archive-backed reads serve H1 with exact parity and zero ErrConflict,
//     while cross-owner authority isolation remains enforced;
//   - a second consecutive RematerializeFromTape and CloseHistoryArchive cleanly
//     manage every subsequent worker and catalog handle.
func TestRematerializeFromTapeQuarantinesHistoryCatalogAndRebuildsWorker(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-b2-remat", "user-b2"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	updaterRoot := filepath.Join(fx.dir, "updater")
	digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
	pointUpdaterCurrent(t, updaterRoot, digest1)

	rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot)

	fx.createRun(ownerID, fx.runID, fx.trajectory)
	h1Events := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
	head1, err := fx.store.Head(ctx, computerID)
	if err != nil || head1 == nil {
		t.Fatalf("head1: %v %+v", err, head1)
	}
	bind1, err := rt.BindCheckpointRestoreSet(ctx, computerID)
	if err != nil {
		t.Fatalf("bind checkpoint at H1: %v", err)
	}
	checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

	appendNonBatchEvent(t, ctx, fx, "b2-later-artifact")
	head2, err := fx.store.Head(ctx, computerID)
	if err != nil || head2 == nil || head2.Sequence <= head1.Sequence {
		t.Fatalf("head2=%+v want > head1=%+v (err=%v)", head2, head1, err)
	}

	reopenFreshGuestStore(t, fx)
	fx.archive, err = openHistoryArchive(HistoryCatalogPath(fx.storePath), computerID, fx.store, fx.client, fx.cipher, fx.keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.archive.Close() })
	rt, handler = newRematerializeHistoryRuntime(t, fx, updaterRoot)

	serviceCtx, cancelService := context.WithCancel(ctx)
	t.Cleanup(cancelService)
	if err := fx.archive.Start(serviceCtx, computerID); err != nil {
		t.Fatalf("start catch-up worker: %v", err)
	}
	waitCatalogHead(t, ctx, fx.archive.Catalog, computerID, head2.Sequence, head2.CanonicalEventHead)

	// Place a stray -journal sidecar beside the WAL catalog to verify all four
	// SQLite catalog files ("", -wal, -shm, -journal) are quarantined together.
	catalogBase := store.HistoryCatalogPath(fx.storePath)
	if err := os.WriteFile(catalogBase+"-journal", []byte("stale-journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldReader := fx.archive.Reader

	rpcCtx, cancelRPC := context.WithCancel(ctx)
	report, err := rt.RematerializeFromTape(rpcCtx, computerID, checkpoint1)
	cancelRPC()
	if err != nil {
		t.Fatalf("RematerializeFromTape to H1: %v", err)
	}
	if report.QuarantinedCatalog == "" {
		t.Fatal("expected QuarantinedCatalog in report")
	}

	// Direct calls on the pre-rematerialize RunHistoryReader must fail cleanly
	// without touching the closed/quarantined catalog.
	if _, err := oldReader.ReadRunEvents(ctx, historycatalog.Authz{
		ComputerID: computerID, OwnerID: ownerID, Capability: historycatalog.CapabilityRead,
	}, fx.runID, 0, 10, head1.Sequence, head1.CanonicalEventHead); !errors.Is(err, historycatalog.ErrUnavailable) {
		t.Fatalf("stale oldReader returned %v, want ErrUnavailable", err)
	}

	quarantinedCatalog := filepath.Join(report.QuarantineDir, filepath.Base(catalogBase))
	if _, err := os.Stat(quarantinedCatalog); err != nil {
		t.Fatalf("old history-catalog.db was not quarantined at %s: %v", quarantinedCatalog, err)
	}
	if raw, err := os.ReadFile(quarantinedCatalog + "-journal"); err != nil || string(raw) != "stale-journal" {
		t.Fatalf("old -journal sidecar not quarantined: %q err=%v", raw, err)
	}
	oldCat, err := historycatalog.Open(quarantinedCatalog)
	if err != nil {
		t.Fatalf("open quarantined catalog: %v", err)
	}
	t.Cleanup(func() { _ = oldCat.Close() })
	oldStep, found, err := oldCat.LastTapeStep(ctx, computerID)
	if err != nil || !found || oldStep.Sequence != head2.Sequence || oldStep.EventDigest != head2.CanonicalEventHead {
		t.Fatalf("quarantined catalog step=%+v found=%v err=%v, want H2 (%d/%s)", oldStep, found, err, head2.Sequence, head2.CanonicalEventHead)
	}

	// The restarted worker catches up the fresh catalog to H1 on serviceCtx.
	waitCatalogHead(t, ctx, fx.archive.Catalog, computerID, head1.Sequence, head1.CanonicalEventHead)

	gotEvents, err := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 100)
	if err != nil {
		t.Fatalf("ListRunEvents after catch-up to H1: %v", err)
	}
	if !reflect.DeepEqual(gotEvents, h1Events) {
		rawGot, _ := json.Marshal(gotEvents)
		rawWant, _ := json.Marshal(h1Events)
		t.Fatalf("ListRunEvents mismatch:\ngot:  %s\nwant: %s", rawGot, rawWant)
	}
	code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, h1Events) {
		t.Fatalf("GET /api/runs/%s/events code=%d body=%s", fx.runID, code, body)
	}
	// Authority isolation: a foreign owner cannot read this computer's archive.
	if foreignCode, _, _ := getRuntimeRunEvents(t, handler, fx.runID, "user-other", 0, 100); foreignCode != http.StatusNotFound {
		t.Fatalf("foreign owner status=%d, want 404", foreignCode)
	}
	if _, err := fx.archive.Reader.ReadRunEvents(ctx, historycatalog.Authz{
		ComputerID: "computer-other", OwnerID: ownerID, Capability: historycatalog.CapabilityRead,
	}, fx.runID, 0, 10, head1.Sequence, head1.CanonicalEventHead); !errors.Is(err, historycatalog.ErrForbidden) {
		t.Fatalf("cross-computer archive read=%v, want ErrForbidden", err)
	}

	// Second consecutive rematerialize in the same process must quarantine the
	// second catalog and reopen a third cleanly.
	report2, err := rt.RematerializeFromTape(ctx, computerID, checkpoint1)
	if err != nil {
		t.Fatalf("second RematerializeFromTape: %v", err)
	}
	if report2.QuarantinedCatalog == "" || report2.QuarantineDir == report.QuarantineDir {
		t.Fatalf("second rematerialize quarantine=%+v", report2)
	}
	waitCatalogHead(t, ctx, fx.archive.Catalog, computerID, head1.Sequence, head1.CanonicalEventHead)
	if err := rt.CloseHistoryArchive(); err != nil {
		t.Fatalf("CloseHistoryArchive: %v", err)
	}
}

// TestRematerializeFromTapeClearsDivergentCatalogSameSequenceDifferentDigest
// proves that a catalog at the SAME sequence H1 with a DIVERGENT event digest
// (which latches ErrConflict on the worker) is quarantined and rebuilt cleanly
// on RematerializeFromTape.
func TestRematerializeFromTapeClearsDivergentCatalogSameSequenceDifferentDigest(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-b2-divergent", "user-b2"

	// Build lineage A at H1.
	fxA := newHistoryGuestFixture(t, computerID, ownerID)
	updaterRoot := filepath.Join(fxA.dir, "updater")
	digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
	pointUpdaterCurrent(t, updaterRoot, digest1)
	rtA, _ := newRematerializeHistoryRuntime(t, fxA, updaterRoot)
	fxA.createRun(ownerID, fxA.runID, fxA.trajectory)
	wantEvents := fxA.appendRunEvents(fxA.runID, fxA.trajectory, types.EventRunStarted)
	headA, err := fxA.store.Head(ctx, computerID)
	if err != nil || headA == nil {
		t.Fatalf("headA: %v", err)
	}
	bindA, err := rtA.BindCheckpointRestoreSet(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	checkpointA := ownerRecoveryCheckpointForBind(t, computerID, bindA)

	// Build a second independent valid lineage B for the same computerID with the
	// exact same sequence number but a different canonical head digest.
	fxB := newHistoryGuestFixture(t, computerID, ownerID)
	for seq := uint64(1); seq < headA.Sequence; seq++ {
		appendNonBatchEvent(t, ctx, fxB, "diverge-"+string(rune('a'+seq)))
	}
	headB, err := fxB.store.Head(ctx, computerID)
	if err != nil || headB == nil || headB.Sequence != headA.Sequence || headB.CanonicalEventHead == headA.CanonicalEventHead {
		t.Fatalf("headB=%+v want same seq %d with different digest from %s (err=%v)", headB, headA.Sequence, headA.CanonicalEventHead, err)
	}
	if err := fxB.archive.Backfill(ctx, computerID, headB.Sequence, headB.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	if err := fxB.archive.Close(); err != nil {
		t.Fatal(err)
	}

	// Replace fxA's closed catalog with fxB's valid divergent catalog at the same
	// sequence, reopen fxA's store/archive, and confirm the worker latches ErrConflict.
	reopenFreshGuestStore(t, fxA)
	dstCat := store.HistoryCatalogPath(fxA.storePath)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(dstCat + suffix)
	}
	rawDiv, err := os.ReadFile(store.HistoryCatalogPath(fxB.storePath))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dstCat, rawDiv, 0o600); err != nil {
		t.Fatal(err)
	}
	fxA.archive, err = openHistoryArchive(dstCat, computerID, fxA.store, fxA.client, fxA.cipher, fxA.keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fxA.archive.Close() })
	rtA, handlerA := newRematerializeHistoryRuntime(t, fxA, updaterRoot)

	serviceCtx, cancelService := context.WithCancel(ctx)
	t.Cleanup(cancelService)
	if err := fxA.archive.Start(serviceCtx, computerID); err != nil {
		t.Fatal(err)
	}
	// Wait for the divergent catalog to surface ErrConflict on archive read.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := rtA.ListRunEvents(ctx, ownerID, fxA.runID, 0, 100)
		if errors.Is(err, historycatalog.ErrConflict) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected ErrConflict from divergent catalog before rematerialize, got %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// RematerializeFromTape quarantines the divergent catalog and rebuilds cleanly.
	report, err := rtA.RematerializeFromTape(ctx, computerID, checkpointA)
	if err != nil {
		t.Fatalf("RematerializeFromTape over divergent catalog: %v", err)
	}
	if report.QuarantinedCatalog == "" {
		t.Fatal("expected divergent catalog to be quarantined")
	}
	waitCatalogHead(t, ctx, fxA.archive.Catalog, computerID, headA.Sequence, headA.CanonicalEventHead)

	code, page, body := getRuntimeRunEvents(t, handlerA, fxA.runID, ownerID, 0, 100)
	if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
		t.Fatalf("post-rematerialize GET code=%d body=%s", code, body)
	}
}

// TestRematerializeFromTapeStartupRefusalRollbackAndRecovery proves that when
// startup installed a RefusingHistoryReader over a damaged catalog:
//   - a failed rematerialize keeps the damaged catalog and startup refusal intact;
//   - a verified rematerialize quarantines the damaged catalog, opens a clean
//     catalog, and the fresh catch-up worker actually catches up the catalog to
//     H1 and serves archive reads (hitting the host lookup, not hot fallback) in
//     BOTH orderings: BindHistoryArchiveStartContext before RematerializeFromTape
//     AND RematerializeFromTape before BindHistoryArchiveStartContext (HTTP
//     arriving before afterReplay), with no double start on repeated binds.
func TestRematerializeFromTapeStartupRefusalRollbackAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name               string
		bindBeforeRemat    bool
	}{
		{name: "bind-before-rematerialize", bindBeforeRemat: true},
		{name: "rematerialize-before-bind", bindBeforeRemat: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			computerID := "computer-b2-startup-" + tc.name
			const ownerID = "user-b2"
			fx := newHistoryGuestFixture(t, computerID, ownerID)
			updaterRoot := filepath.Join(fx.dir, "updater")
			digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
			pointUpdaterCurrent(t, updaterRoot, digest1)

			rt0, _ := newRematerializeHistoryRuntime(t, fx, updaterRoot)
			fx.createRun(ownerID, fx.runID, fx.trajectory)
			wantEvents := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
			head1, err := fx.store.Head(ctx, computerID)
			if err != nil || head1 == nil {
				t.Fatal(err)
			}
			if err := fx.archive.Backfill(ctx, computerID, head1.Sequence, head1.CanonicalEventHead); err != nil {
				t.Fatal(err)
			}
			bind1, err := rt0.BindCheckpointRestoreSet(ctx, computerID)
			if err != nil {
				t.Fatal(err)
			}
			checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

			// Close and damage history-catalog.db on disk to trigger startup refusal.
			reopenFreshGuestStore(t, fx)
			catalogPath := store.HistoryCatalogPath(fx.storePath)
			rawDB, err := sql.Open("sqlite", catalogPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := rawDB.Exec(`UPDATE history_catalog_tape_steps SET event_digest=? WHERE computer_id=? AND tape_seq=1`,
				strings.Repeat("f", 64), computerID); err != nil {
				_ = rawDB.Close()
				t.Fatal(err)
			}
			if err := rawDB.Close(); err != nil {
				t.Fatal(err)
			}

			archive, startupOpt, startupErr := historyArchiveStartupOption(catalogPath, computerID, fx.store, fx.client, fx.cipher, fx.keys)
			if startupErr == nil || archive != nil || startupOpt == nil {
				t.Fatalf("expected startup refusal option, got archive=%v opt=%v err=%v", archive, startupOpt != nil, startupErr)
			}
			rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot, startupOpt)
			t.Cleanup(func() { _ = rt.CloseHistoryArchive() })
			serviceCtx, cancelService := context.WithCancel(ctx)
			t.Cleanup(cancelService)
			if tc.bindBeforeRemat {
				if err := rt.BindHistoryArchiveStartContext(serviceCtx, computerID); err != nil {
					t.Fatalf("BindHistoryArchiveStartContext before rematerialize: %v", err)
				}
			}

			// Before rematerialize: visible refusal.
			if _, err := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 100); !errors.Is(err, historycatalog.ErrCorrupt) {
				t.Fatalf("before rematerialize err=%v, want ErrCorrupt", err)
			}

			// Failed rematerialize (bad witness) must preserve the damaged catalog and refusal.
			badWitness := bind1.VMLocalContentWitness
			badTables := map[string]string{}
			for k, v := range badWitness.Tables {
				badTables[k] = v
			}
			for k := range badTables {
				badTables[k] = strings.Repeat("0", 64)
				break
			}
			mutatedWitness, err := selfdevprotocol.WitnessFromDigestsCanonical(computerversion.StateDigests{
				Database: badWitness.Database, SchemaHash: badWitness.SchemaHash, Tables: badTables,
			}, badWitness.EventIndexTrimBoundary)
			if err != nil {
				t.Fatal(err)
			}
			badBind := bind1
			badBind.VMLocalContentWitness = mutatedWitness
			if _, err := rt.RematerializeFromTape(ctx, computerID, ownerRecoveryCheckpointForBind(t, computerID, badBind)); err == nil {
				t.Fatal("expected witness mismatch refusal")
			}
			if _, err := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 100); !errors.Is(err, historycatalog.ErrCorrupt) {
				t.Fatalf("after failed rematerialize err=%v, want preserved ErrCorrupt", err)
			}

			// Verified rematerialize quarantines the damaged catalog and opens a fresh one.
			rpcCtx, cancelRPC := context.WithCancel(ctx)
			report, err := rt.RematerializeFromTape(rpcCtx, computerID, checkpoint1)
			cancelRPC()
			if err != nil {
				t.Fatalf("verified RematerializeFromTape over startup refusal: %v", err)
			}
			if report.QuarantinedCatalog == "" {
				t.Fatal("damaged catalog was not quarantined")
			}
			if _, err := os.Stat(report.QuarantinedCatalog); err != nil {
				t.Fatalf("quarantined damaged catalog missing: %v", err)
			}

			if !tc.bindBeforeRemat {
				// Simulate afterReplay completing AFTER the early rematerialize RPC.
				if err := rt.BindHistoryArchiveStartContext(serviceCtx, computerID); err != nil {
					t.Fatalf("BindHistoryArchiveStartContext after rematerialize: %v", err)
				}
			}
			// A repeated bind must be idempotent (no double start).
			if err := rt.BindHistoryArchiveStartContext(serviceCtx, computerID); err != nil {
				t.Fatalf("repeated BindHistoryArchiveStartContext: %v", err)
			}

			// Verify the fresh catch-up worker ACTUALLY catches up the new on-disk
			// catalog to H1 (not merely hot-store fallback on ErrIncomplete).
			waitCatalogPathHead(t, ctx, catalogPath, computerID, head1.Sequence, head1.CanonicalEventHead)

			// Verify the HTTP route actually serves from the verified archive (host
			// lookup count increases) with exact H1 parity.
			historyCallsBefore := fx.client.CallCounts()["history"]
			code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
			if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
				t.Fatalf("recovered archive route did not serve H1: code=%d body=%s", code, body)
			}
			if fx.client.CallCounts()["history"] <= historyCallsBefore {
				t.Fatalf("GET /api/runs/%s/events did not consult verified archive (history calls stayed %d)", fx.runID, historyCallsBefore)
			}
		})
	}
}

func waitCatalogPathHead(t *testing.T, ctx context.Context, catalogPath, computerID string, wantSeq uint64, wantDigest string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last historycatalog.TapeStep
	var found bool
	var err error
	for {
		var cat *historycatalog.Catalog
		cat, err = historycatalog.Open(catalogPath)
		if err == nil {
			last, found, err = cat.LastTapeStep(ctx, computerID)
			_ = cat.Close()
			if err == nil && found && last.Sequence == wantSeq && last.EventDigest == wantDigest {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("catalog %s did not reach head %d/%s: last=%+v found=%v err=%v", catalogPath, wantSeq, wantDigest, last, found, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// TestRematerializeFromTapeFailsClosedOnFreshCatalogOpenError proves that if
// reopening the fresh catalog fails after a committed flip, the runtime
// installs RefusingHistoryReader (never silently dropping to hot fallback).
func TestRematerializeFromTapeFailsClosedOnFreshCatalogOpenError(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-b2-open-fail", "user-b2"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	updaterRoot := filepath.Join(fx.dir, "updater")
	digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
	pointUpdaterCurrent(t, updaterRoot, digest1)

	rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	_ = fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted)
	head1, err := fx.store.Head(ctx, computerID)
	if err != nil || head1 == nil {
		t.Fatal(err)
	}
	if err := fx.archive.Backfill(ctx, computerID, head1.Sequence, head1.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	bind1, err := rt.BindCheckpointRestoreSet(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

	origOpen := openHistoryCatalog
	t.Cleanup(func() { openHistoryCatalog = origOpen })
	openHistoryCatalog = func(string) (*historycatalog.Catalog, error) {
		return nil, errors.New("injected catalog open failure")
	}

	_, err = rt.RematerializeFromTape(ctx, computerID, checkpoint1)
	if err == nil || !strings.Contains(err.Error(), "injected catalog open failure") {
		t.Fatalf("expected injected catalog open failure, got %v", err)
	}
	if _, rerr := rt.ListRunEvents(ctx, ownerID, fx.runID, 0, 100); !errors.Is(rerr, historycatalog.ErrCorrupt) {
		t.Fatalf("ListRunEvents after reopen error = %v, want ErrCorrupt refusal", rerr)
	}
	if code, _, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100); code != http.StatusInternalServerError {
		t.Fatalf("HTTP route after reopen error = %d body=%s, want 500 refusal", code, body)
	}
}

// TestRematerializeFromTapeE2EQuiescesConcurrentArchiveRead proves end-to-end
// with a real Postgres platform server and HTTP lookup hook that
// RematerializeFromTape never renames history-catalog.db while a real
// archive-backed HTTP read is in flight.
func TestRematerializeFromTapeE2EQuiescesConcurrentArchiveRead(t *testing.T) {
	ctx := context.Background()
	const computerID, ownerID = "computer-b2-e2e-quiesce", "user-b2"
	fx := newHistoryGuestFixture(t, computerID, ownerID)
	updaterRoot := filepath.Join(fx.dir, "updater")
	digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
	pointUpdaterCurrent(t, updaterRoot, digest1)

	rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot)
	fx.createRun(ownerID, fx.runID, fx.trajectory)
	wantEvents := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
	head1, err := fx.store.Head(ctx, computerID)
	if err != nil || head1 == nil {
		t.Fatal(err)
	}
	bind1, err := rt.BindCheckpointRestoreSet(ctx, computerID)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

	reopenFreshGuestStore(t, fx)
	fx.archive, err = openHistoryArchive(HistoryCatalogPath(fx.storePath), computerID, fx.store, fx.client, fx.cipher, fx.keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.archive.Close() })
	if err := fx.archive.Backfill(ctx, computerID, head1.Sequence, head1.CanonicalEventHead); err != nil {
		t.Fatal(err)
	}
	rt, handler = newRematerializeHistoryRuntime(t, fx, updaterRoot)

	var once sync.Once
	entered := make(chan struct{})
	release := make(chan struct{})
	fx.platform.setHistoryLookupHook(func(*http.Request) {
		once.Do(func() {
			close(entered)
			<-release
		})
	})

	type httpRes struct {
		code int
		page struct {
			Events []types.EventRecord `json:"events"`
		}
		body string
	}
	readDone := make(chan httpRes, 1)
	go func() {
		code, p, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
		readDone <- httpRes{code: code, page: struct {
			Events []types.EventRecord `json:"events"`
		}{Events: p.Events}, body: body}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight HTTP archive read never reached host lookup")
	}

	rematDone := make(chan error, 1)
	go func() {
		_, err := rt.RematerializeFromTape(ctx, computerID, checkpoint1)
		rematDone <- err
	}()

	// While the archive read is blocked in the host lookup, history-catalog.db
	// must NOT be renamed/removed out from under the open handle.
	catalogPath := store.HistoryCatalogPath(fx.storePath)
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case err := <-rematDone:
			close(release)
			t.Fatalf("RematerializeFromTape finished while archive read was in flight: %v", err)
		default:
		}
		if _, err := os.Stat(catalogPath); err != nil {
			close(release)
			t.Fatalf("history-catalog.db disappeared while archive read was in flight: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	fx.platform.setHistoryLookupHook(nil)
	close(release)

	res := <-readDone
	if res.code != http.StatusOK || !reflect.DeepEqual(res.page.Events, wantEvents) {
		t.Fatalf("in-flight HTTP archive read failed: code=%d body=%s", res.code, res.body)
	}
	if err := <-rematDone; err != nil {
		t.Fatalf("RematerializeFromTape after quiescence: %v", err)
	}
}

func TestHistoryArchiveLifecycleStateTrackingAndConcurrency(t *testing.T) {
	t.Run("unpaused-resume-and-reopen-refuse-without-leaking-handles", func(t *testing.T) {
		const computerID, ownerID = "computer-b2-unpaused", "user-b2"
		fx := newHistoryGuestFixture(t, computerID, ownerID)
		origCatalog, origWorker := fx.archive.Catalog, fx.archive.Worker
		if _, err := fx.archive.ResumeAfterRollback(computerID); err == nil {
			t.Fatal("ResumeAfterRollback while not paused succeeded")
		}
		if _, err := fx.archive.ReopenAfterRematerialize(computerID); err == nil {
			t.Fatal("ReopenAfterRematerialize while not paused succeeded")
		}
		if fx.archive.Catalog != origCatalog || fx.archive.Worker != origWorker {
			t.Fatal("unpaused resume/reopen replaced active handles")
		}
	})

	t.Run("fail-rematerialize-clears-pause-and-refuses-start", func(t *testing.T) {
		const computerID, ownerID = "computer-b2-fail-remat", "user-b2"
		fx := newHistoryGuestFixture(t, computerID, ownerID)
		if err := fx.archive.PauseForRematerialize(computerID); err != nil {
			t.Fatalf("PauseForRematerialize: %v", err)
		}
		cause := errors.New("rollback reopen failed")
		refusal := fx.archive.FailRematerialize(computerID, cause)
		if refusal == nil {
			t.Fatal("FailRematerialize returned nil reader")
		}
		if err := fx.archive.Start(context.Background(), computerID); !errors.Is(err, historycatalog.ErrCorrupt) {
			t.Fatalf("Start after FailRematerialize = %v, want ErrCorrupt refusal", err)
		}
		if _, err := fx.archive.ResumeAfterRollback(computerID); err == nil {
			t.Fatal("ResumeAfterRollback succeeded after FailRematerialize cleared pause")
		}
	})

	t.Run("healthy-archive-rematerialized-before-start-then-started", func(t *testing.T) {
		ctx := context.Background()
		const computerID, ownerID = "computer-b2-healthy-early", "user-b2"
		fx := newHistoryGuestFixture(t, computerID, ownerID)
		updaterRoot := filepath.Join(fx.dir, "updater")
		digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
		pointUpdaterCurrent(t, updaterRoot, digest1)

		rt0, _ := newRematerializeHistoryRuntime(t, fx, updaterRoot)
		fx.createRun(ownerID, fx.runID, fx.trajectory)
		wantEvents := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted, types.EventRunProgress)
		head1, err := fx.store.Head(ctx, computerID)
		if err != nil || head1 == nil {
			t.Fatal(err)
		}
		bind1, err := rt0.BindCheckpointRestoreSet(ctx, computerID)
		if err != nil {
			t.Fatal(err)
		}
		checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

		reopenFreshGuestStore(t, fx)
		fx.archive, err = openHistoryArchive(HistoryCatalogPath(fx.storePath), computerID, fx.store, fx.client, fx.cipher, fx.keys)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fx.archive.Close() })
		rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot)

		// Rematerialize BEFORE afterReplay calls fx.archive.Start.
		if _, err := rt.RematerializeFromTape(ctx, computerID, checkpoint1); err != nil {
			t.Fatalf("early RematerializeFromTape: %v", err)
		}
		serviceCtx, cancelService := context.WithCancel(ctx)
		t.Cleanup(cancelService)
		if err := fx.archive.Start(serviceCtx, computerID); err != nil {
			t.Fatalf("Start after early rematerialize: %v", err)
		}
		// Repeated Start must be idempotent (no double start).
		if err := fx.archive.Start(serviceCtx, computerID); err != nil {
			t.Fatalf("repeated Start: %v", err)
		}
		waitCatalogHead(t, ctx, fx.archive.Catalog, computerID, head1.Sequence, head1.CanonicalEventHead)
		historyCallsBefore := fx.client.CallCounts()["history"]
		code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
		if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
			t.Fatalf("GET after early rematerialize + Start: code=%d body=%s", code, body)
		}
		if fx.client.CallCounts()["history"] <= historyCallsBefore {
			t.Fatalf("GET did not use verified archive (history calls stayed %d)", historyCallsBefore)
		}
	})

	t.Run("concurrent-bind-during-startup-refused-rematerialize", func(t *testing.T) {
		ctx := context.Background()
		const computerID, ownerID = "computer-b2-concurrent-bind", "user-b2"
		fx := newHistoryGuestFixture(t, computerID, ownerID)
		updaterRoot := filepath.Join(fx.dir, "updater")
		digest1, _ := pinTestUpdaterRelease(t, updaterRoot, computerID, "<html>v1</html>")
		pointUpdaterCurrent(t, updaterRoot, digest1)

		rt0, _ := newRematerializeHistoryRuntime(t, fx, updaterRoot)
		fx.createRun(ownerID, fx.runID, fx.trajectory)
		wantEvents := fx.appendRunEvents(fx.runID, fx.trajectory, types.EventRunStarted)
		head1, err := fx.store.Head(ctx, computerID)
		if err != nil || head1 == nil {
			t.Fatal(err)
		}
		if err := fx.archive.Backfill(ctx, computerID, head1.Sequence, head1.CanonicalEventHead); err != nil {
			t.Fatal(err)
		}
		bind1, err := rt0.BindCheckpointRestoreSet(ctx, computerID)
		if err != nil {
			t.Fatal(err)
		}
		checkpoint1 := ownerRecoveryCheckpointForBind(t, computerID, bind1)

		reopenFreshGuestStore(t, fx)
		catalogPath := store.HistoryCatalogPath(fx.storePath)
		rawDB, err := sql.Open("sqlite", catalogPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rawDB.Exec(`UPDATE history_catalog_tape_steps SET event_digest=? WHERE computer_id=? AND tape_seq=1`,
			strings.Repeat("f", 64), computerID); err != nil {
			_ = rawDB.Close()
			t.Fatal(err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatal(err)
		}
		_, startupOpt, startupErr := historyArchiveStartupOption(catalogPath, computerID, fx.store, fx.client, fx.cipher, fx.keys)
		if startupErr == nil || startupOpt == nil {
			t.Fatalf("expected startup refusal, got err=%v", startupErr)
		}
		rt, handler := newRematerializeHistoryRuntime(t, fx, updaterRoot, startupOpt)
		t.Cleanup(func() { _ = rt.CloseHistoryArchive() })

		serviceCtx, cancelService := context.WithCancel(ctx)
		t.Cleanup(cancelService)

		var wg sync.WaitGroup
		bindErrs := make(chan error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				bindErrs <- rt.BindHistoryArchiveStartContext(serviceCtx, computerID)
			}()
		}
		if _, err := rt.RematerializeFromTape(ctx, computerID, checkpoint1); err != nil {
			t.Fatalf("RematerializeFromTape: %v", err)
		}
		wg.Wait()
		close(bindErrs)
		for err := range bindErrs {
			if err != nil {
				t.Fatalf("concurrent BindHistoryArchiveStartContext err: %v", err)
			}
		}

		waitCatalogPathHead(t, ctx, catalogPath, computerID, head1.Sequence, head1.CanonicalEventHead)
		historyCallsBefore := fx.client.CallCounts()["history"]
		code, page, body := getRuntimeRunEvents(t, handler, fx.runID, ownerID, 0, 100)
		if code != http.StatusOK || !reflect.DeepEqual(page.Events, wantEvents) {
			t.Fatalf("GET after concurrent bind + rematerialize: code=%d body=%s", code, body)
		}
		if fx.client.CallCounts()["history"] <= historyCallsBefore {
			t.Fatalf("GET did not consult verified archive (history calls stayed %d)", historyCallsBefore)
		}
	})
}
