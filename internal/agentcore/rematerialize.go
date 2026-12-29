package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/routeledger"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/updater"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

var ErrRematerializeUnavailable = errors.New("tape rematerialize unavailable")

type RematerializeReport struct {
	ComputerID           string `json:"computer_id"`
	CheckpointDigest     string `json:"checkpoint_digest"`
	Method               string `json:"method"`
	QuarantineDir        string `json:"quarantine_dir"`
	QuarantinedMarker    string `json:"quarantined_marker"`
	QuarantinedWorkspace string `json:"quarantined_workspace"`
	QuarantinedCatalog   string `json:"quarantined_catalog,omitempty"`
	WitnessMatched       bool   `json:"witness_matched"`
	OriginalDenied       bool   `json:"original_denied"`
	FrontendRestaged     bool   `json:"frontend_restaged"`
	StoreClosed          bool   `json:"store_closed"`
	PinCheckoutUsed      bool   `json:"pin_checkout_used"`
	// ExecChanged: the restored release execs a different binary than the
	// one serving (a layered self-development release restored away, or
	// back). RestartScheduled: the computer was idle and the planned marker
	// is durable; the runtime restarts into it shortly after this answer
	// (P5 R1, R6). RestartDeferred: why it did not (a busy computer restarts
	// at its next idle moment, R5).
	ExecChanged        bool   `json:"exec_changed,omitempty"`
	RestartScheduled   bool   `json:"restart_scheduled,omitempty"`
	RestartDeferred    string `json:"restart_deferred,omitempty"`
	BaseSequence       uint64 `json:"base_sequence"`
	BaseBlobSHA256     string `json:"base_blob_sha256"`
	TailTargetSequence uint64 `json:"tail_target_sequence"`
	TailEventsApplied  int    `json:"tail_events_applied"`
	TailPagesFetched   int    `json:"tail_pages_fetched"`
}

type rematerializeAPIRequest struct {
	Checkpoint selfdevprotocol.Checkpoint `json:"checkpoint"`
}

type restoreAPIRequest struct {
	Checkpoint    selfdevprotocol.Checkpoint `json:"checkpoint"`
	OperandScopes []string                   `json:"operand_scopes"`
}

func (rt *Runtime) RematerializeFromTape(ctx context.Context, computerID string, checkpoint selfdevprotocol.Checkpoint) (RematerializeReport, error) {
	var report RematerializeReport
	report.Method = selfdevprotocol.RematerializeMethodTape
	if rt == nil || rt.store == nil || rt.eventAppender == nil {
		return report, fmt.Errorf("%w: event projection authority is not configured", ErrRematerializeUnavailable)
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != strings.TrimSpace(rt.cfg.ComputerID) {
		return report, fmt.Errorf("%w: computer binding does not match runtime", ErrRematerializeUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}

	rt.workspaceReplaceMu.Lock()
	defer rt.workspaceReplaceMu.Unlock()
	// The restore restages `current`: one writer at a time (PM13).
	rt.currentReleaseMu.Lock()
	defer rt.currentReleaseMu.Unlock()
	if rt.store == nil {
		return report, fmt.Errorf("%w: runtime store is not configured", ErrRematerializeUnavailable)
	}

	originalMarker := strings.TrimSpace(rt.store.Path())
	originalWorkspace := strings.TrimSpace(rt.store.TexturePath())
	if originalMarker == "" || originalWorkspace == "" {
		return report, fmt.Errorf("%w: original realization paths are required", ErrRematerializeUnavailable)
	}
	// Version compatibility fence before staging or flipping anything: the
	// live state markers/receipt/floor must be compatible with this reader;
	// the restored snapshot is fenced inside VerifySnapshotFile before the
	// staged file is installed.
	fenceReg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return report, err
	}
	if err := versionfence.CheckStorePath(ctx, rt.store.StatePath(), originalWorkspace, fenceReg); err != nil {
		return report, fmt.Errorf("rematerialize: live store version fence: %w", err)
	}
	// Fail closed before staging or restaging anything if an active history
	// archive reader has no lifecycle controller (no rename under a live
	// handle) or if the lifecycle's computer/catalog binding disagrees with
	// this store's authority. Re-checked under runHistoryMu.Lock() before flip.
	rt.runHistoryMu.RLock()
	_, preflightArchiveErr := rt.validateHistoryArchiveForRematerializeLocked(computerID, choirstore.HistoryCatalogPath(rt.store.StatePath()))
	rt.runHistoryMu.RUnlock()
	if preflightArchiveErr != nil {
		return report, preflightArchiveErr
	}
	stagingRoot := filepath.Join(filepath.Dir(originalMarker), "rematerialize-staging-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	stagedMarker := filepath.Join(stagingRoot, filepath.Base(originalMarker))
	request := selfdevprotocol.RematerializeRequest{
		ComputerID:            computerID,
		Checkpoint:            checkpoint,
		Method:                selfdevprotocol.RematerializeMethodTape,
		OriginalMarkerPath:    originalMarker,
		OriginalWorkspacePath: originalWorkspace,
		StagedMarkerPath:      stagedMarker,
		StagedWorkspacePath:   filepath.Join(stagingRoot, filepath.Base(originalWorkspace)+"-pending"),
	}
	if err := selfdevprotocol.RematerializeFromRequest(request); err != nil {
		return report, err
	}
	// RematerializeFromRequest rebuilt the checkpoint, which validates its
	// witness: a version this release does not judge was refused there.
	priorReleaseDigest, err := rt.verifyPinnedFrontend(checkpoint)
	if err != nil {
		return report, err
	}

	targetHead := strings.TrimSpace(checkpoint.Request.AcceptedEventHead)
	if !computerevent.IsSHA256(targetHead) {
		return report, fmt.Errorf("%w: recovery target head is required", ErrRematerializeUnavailable)
	}
	tape, err := rt.resolveRestoreTape()
	if err != nil {
		return report, err
	}
	plan, err := planRestoreTarget(ctx, tape, computerID, targetHead)
	if err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	targetSequence := plan.sequence
	// The staged store starts from the newest snapshot at or below the target,
	// or from genesis when the tape holds none and the chain is inside the
	// replay bound (planRestoreTarget refuses otherwise).
	staged, record, err := rt.openStagedStore(ctx, tape, stagingRoot, filepath.Base(stagedMarker), computerID, plan)
	if err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	if len(plan.candidates) > 0 {
		// The install plan is the snapshot-path gate: an empty staged store
		// must resolve to a tail inside the bound.
		if _, err := recoveryplan.PlanRecovery(true, record.StoreHeadSequence, true, record.StoreHeadSequence, targetSequence); err != nil {
			_ = staged.Close()
			_ = os.RemoveAll(stagingRoot)
			return report, err
		}
	}
	// The staged store replaces the live one: keep the deposit mode the live
	// store has, so the witness below compares like with like.
	if _, err := matchLiveDepositMode(rt.store, staged); err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: %w", err)
	}
	report.BaseSequence = record.StoreHeadSequence
	report.BaseBlobSHA256 = record.Manifest.Root
	report.TailTargetSequence = targetSequence
	request.StagedWorkspacePath = staged.TexturePath()
	if err := selfdevprotocol.RematerializeFromRequest(request); err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	observer := &restoreReplayObserver{}
	rt.eventAppender.SetReplayObserver(observer)
	reconstructErr := rt.eventAppender.ReconstructThroughTarget(ctx, staged, targetHead)
	rt.eventAppender.SetReplayObserver(nil)
	if reconstructErr != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: reconstruct through target: %w", reconstructErr)
	}
	applied, err := observer.tailReceipt(record.StoreHeadSequence, targetSequence)
	if err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	report.TailEventsApplied = applied
	report.TailPagesFetched = observer.pages
	// The form the checkpoint names decides how the reconstructed store is
	// read: a checkpoint without the canonical form is compared strictly.
	got, err := reconstructedWitness(ctx, staged.ReadDB(), checkpoint.Request.VMLocalContentWitness, targetSequence)
	if err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: extract reconstructed witness: %w", err)
	}
	if err := selfdevprotocol.WitnessContentMatches(got, checkpoint.Request.VMLocalContentWitness); err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	// Vocabulary cutover: the staged store was reconstructed from the V1 tape
	// byte-identically, so forward-migrate and fence it before the flip makes
	// it live. Failure leaves the original realization untouched.
	if _, err := staged.MigrateAndFenceServingVocabulary(ctx, true, nil); err != nil {
		_ = staged.Close()
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: vocabulary migration refused: %w", err)
	}
	stagedWorkspace := staged.TexturePath()
	if err := staged.Close(); err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: close staged realization: %w", err)
	}
	// The reconstructed workspace holds the lease as of the target; the live
	// process may have published numbers after it that exist only on the tape.
	// The marker goes into the staged workspace before the flip, so the next
	// boot takes the exact seed (docs/problems/stream-seq-high-water-mark-design-2026-10-23.md,
	// section 3).
	if err := storeschema.WriteLeaseUntrusted(stagedWorkspace, "rematerialize"); err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: lease untrust marker: %w", err)
	}

	// Both floors: the live workspace carries the floor; the staged one gets it
	// only if Open found rows, and on the genesis-replay path the stamped ops
	// arrive after Open (bunch 152, Devin 1).
	if err := updater.RestagePinnedRelease(rt.selfdevUpdaterRoot, checkpoint.Request.ReleaseDigest,
		filepath.Join(originalWorkspace, storeschema.File), filepath.Join(stagedWorkspace, storeschema.File)); err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, fmt.Errorf("rematerialize: restage served SPA: %w", err)
	}
	keepRestaged := false
	defer func() {
		if keepRestaged || priorReleaseDigest == "" || priorReleaseDigest == checkpoint.Request.ReleaseDigest {
			return
		}
		// The prior release was current on this computer before the restage;
		// putting it back is not a step toward an older binary.
		_ = updater.RestagePinnedReleaseBestEffort(rt.selfdevUpdaterRoot, priorReleaseDigest)
	}()

	// Quiesce every in-flight archive-backed read on Runtime and serialize the
	// archive pause, store close, reversible realization flip (including
	// history-catalog.db and its WAL/SHM/journal), store reopen, and archive
	// reopen (or rollback) under runHistoryMu.Lock().
	rt.runHistoryMu.Lock()
	defer rt.runHistoryMu.Unlock()
	if err := ctx.Err(); err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	originalState := rt.store.StatePath()
	originalCatalog := choirstore.HistoryCatalogPath(originalState)
	lifecycle, err := rt.validateHistoryArchiveForRematerializeLocked(computerID, originalCatalog)
	if err != nil {
		_ = os.RemoveAll(stagingRoot)
		return report, err
	}
	if lifecycle != nil {
		if err := lifecycle.PauseForRematerialize(computerID); err != nil {
			// A failed pause/close may leave a live catalog handle; refuse
			// before closing rt.store or renaming any file, and fail archive
			// reads closed instead of leaving a half-closed reader live.
			rt.runHistory = historyread.NewRefusingHistoryReader(err)
			_ = os.RemoveAll(stagingRoot)
			return report, fmt.Errorf("rematerialize: pause history archive: %w", err)
		}
	}
	resumeHistoryAfterRollback := func() error {
		if lifecycle == nil {
			return nil
		}
		restoredReader, rerr := lifecycle.ResumeAfterRollback(computerID)
		if restoredReader != nil {
			rt.runHistory = restoredReader
		} else if rerr != nil {
			rt.runHistory = historyread.NewRefusingHistoryReader(rerr)
		}
		return rerr
	}

	quarantineDir := filepath.Join(filepath.Dir(originalMarker), "rematerialize-quarantine-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	if err := rt.store.Close(); err != nil {
		rbErr := resumeHistoryAfterRollback()
		_ = os.RemoveAll(stagingRoot)
		if rbErr != nil {
			return report, errors.Join(
				fmt.Errorf("rematerialize: close original realization: %w", err),
				fmt.Errorf("rematerialize: resume history archive after rollback: %w", rbErr),
			)
		}
		return report, fmt.Errorf("rematerialize: close original realization: %w", err)
	}
	rollbackClosedStore := func(cause error) (RematerializeReport, error) {
		errs := []error{cause}
		if reopenErr := rt.store.Reopen(originalMarker); reopenErr != nil {
			errs = append(errs, fmt.Errorf("rematerialize: reopen original realization after rollback: %w", reopenErr))
			if lifecycle != nil {
				rt.runHistory = historyread.NewRefusingHistoryReader(reopenErr)
			}
			return report, errors.Join(errs...)
		}
		if rebindErr := rt.eventAppender.RebindProjection(rt.store); rebindErr != nil {
			errs = append(errs, fmt.Errorf("rematerialize: rebind original event projection after rollback: %w", rebindErr))
			if lifecycle != nil {
				rt.runHistory = historyread.NewRefusingHistoryReader(rebindErr)
			}
			return report, errors.Join(errs...)
		}
		if rbErr := resumeHistoryAfterRollback(); rbErr != nil {
			errs = append(errs, fmt.Errorf("rematerialize: resume history archive after rollback: %w", rbErr))
		}
		return report, errors.Join(errs...)
	}
	if err := os.Mkdir(quarantineDir, 0o755); err != nil {
		_ = os.RemoveAll(stagingRoot)
		return rollbackClosedStore(fmt.Errorf("rematerialize: create quarantine: %w", err))
	}
	quarantinedMarker := filepath.Join(quarantineDir, filepath.Base(originalMarker))
	quarantinedWorkspace := filepath.Join(quarantineDir, filepath.Base(originalWorkspace))
	stagedState := choirstore.StateDBPath(stagedMarker)
	quarantinedState := filepath.Join(quarantineDir, filepath.Base(originalState))
	quarantinedCatalog := filepath.Join(quarantineDir, filepath.Base(originalCatalog))
	// The original realization (including its guest history catalog and SQLite
	// sidecars) goes to quarantine, and the staged realization takes its place.
	// A source that does not exist is skipped; a failure undoes every rename
	// already made so rollback preserves both the original store and catalog.
	flip := []renameStep{
		{originalMarker, quarantinedMarker}, {originalWorkspace, quarantinedWorkspace},
		{originalState, quarantinedState}, {originalState + "-wal", quarantinedState + "-wal"}, {originalState + "-shm", quarantinedState + "-shm"},
		{originalCatalog, quarantinedCatalog}, {originalCatalog + "-wal", quarantinedCatalog + "-wal"}, {originalCatalog + "-shm", quarantinedCatalog + "-shm"}, {originalCatalog + "-journal", quarantinedCatalog + "-journal"},
		{stagedMarker, originalMarker}, {stagedWorkspace, originalWorkspace},
		{stagedState, originalState}, {stagedState + "-wal", originalState + "-wal"}, {stagedState + "-shm", originalState + "-shm"},
	}
	doneRenames, flipErr, undoErr := applyRenamesRecorded(flip)
	if flipErr != nil {
		if undoErr != nil {
			if lifecycle != nil {
				rt.runHistory = historyread.NewRefusingHistoryReader(undoErr)
			}
			return report, errors.Join(
				fmt.Errorf("rematerialize: flip staged realization: %w", flipErr),
				fmt.Errorf("rematerialize: undo realization flip: %w", undoErr),
			)
		}
		_ = os.Remove(quarantineDir)
		_ = os.RemoveAll(stagingRoot)
		return rollbackClosedStore(fmt.Errorf("rematerialize: flip staged realization: %w", flipErr))
	}

	var reopenErr error
	if rt.rematerializeBeforeReopenHook != nil {
		reopenErr = rt.rematerializeBeforeReopenHook()
	}
	if reopenErr == nil {
		reopenErr = rt.store.Reopen(originalMarker)
	}
	if reopenErr != nil {
		undoErr := undoRenames(doneRenames)
		if undoErr != nil {
			if lifecycle != nil {
				rt.runHistory = historyread.NewRefusingHistoryReader(undoErr)
			}
			return report, errors.Join(
				fmt.Errorf("rematerialize: reopen flipped realization: %w", reopenErr),
				fmt.Errorf("rematerialize: undo realization flip: %w", undoErr),
			)
		}
		_ = os.Remove(quarantineDir)
		_ = os.RemoveAll(stagingRoot)
		return rollbackClosedStore(fmt.Errorf("rematerialize: reopen flipped realization: %w", reopenErr))
	}
	_ = os.RemoveAll(stagingRoot)

	if err := rt.eventAppender.RebindProjection(rt.store); err != nil {
		if lifecycle != nil {
			rt.runHistory = historyread.NewRefusingHistoryReader(err)
		}
		return report, fmt.Errorf("rematerialize: rebind event projection: %w", err)
	}
	// The restored store is open and bound: keep the restaged SPA aligned with
	// the flipped realization from this point on.
	keepRestaged = true
	// PM27: `current` now names the restored release, which this process
	// does not run; no migration moves it before the restart into it.
	rt.restoreRestaged.Store(true)
	// The restored store has its own newest snapshot and head: the producer
	// reads them again rather than believing the pre-restore ones.
	rt.snapshots.forget()
	if operations, err := selfdev.NewStore(rt.store, rt.store); err == nil {
		rt.selfdevOperations = operations
		if rt.store.ProjectionTapeBound() {
			operations.BindProjectionSink(rt.store)
		}
	}
	if lifecycle != nil {
		freshReader, reopenArchiveErr := lifecycle.ReopenAfterRematerialize(computerID)
		if reopenArchiveErr != nil {
			if freshReader != nil {
				rt.runHistory = freshReader
			} else {
				rt.runHistory = historyread.NewRefusingHistoryReader(reopenArchiveErr)
			}
			return report, fmt.Errorf("rematerialize: reopen history archive: %w", reopenArchiveErr)
		}
		rt.runHistory = freshReader
	}

	report.ComputerID = computerID
	report.CheckpointDigest = checkpoint.Digest
	report.QuarantineDir = quarantineDir
	report.QuarantinedMarker = quarantinedMarker
	report.QuarantinedWorkspace = quarantinedWorkspace
	for _, step := range doneRenames {
		if step.to == quarantinedCatalog || strings.HasPrefix(step.to, quarantinedCatalog+"-") {
			report.QuarantinedCatalog = quarantinedCatalog
			break
		}
	}
	report.WitnessMatched = true
	report.OriginalDenied = true
	report.FrontendRestaged = true
	report.StoreClosed = false
	report.PinCheckoutUsed = false
	report.ExecChanged = rt.restoreExecChanged(checkpoint.Request.ReleaseDigest)
	return report, nil
}

func (h *APIHandler) rematerializeComputerFromTape(w http.ResponseWriter, r *http.Request, computerID string) {
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.rt == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "tape rematerialize authority unavailable"})
		return
	}
	var request rematerializeAPIRequest
	if r.Body != nil {
		defer r.Body.Close()
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid rematerialize request"})
			return
		}
	}
	report, err := h.rt.RematerializeFromTape(r.Context(), computerID, request.Checkpoint)
	if err != nil {
		writeAPIJSON(w, rematerializeRefusalStatus(err), apiError{Error: err.Error()})
		return
	}
	if report.ExecChanged {
		report.RestartScheduled, report.RestartDeferred = h.rt.requestRestoreRestart(r.Context(), request.Checkpoint.Digest)
	}
	writeAPIJSON(w, http.StatusOK, report)
}

func (h *APIHandler) restoreComputer(w http.ResponseWriter, r *http.Request, computerID string) {
	if r.Method != http.MethodPost {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if h == nil || h.rt == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "tape restore authority unavailable"})
		return
	}
	var request restoreAPIRequest
	if r.Body != nil {
		defer r.Body.Close()
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "invalid restore request"})
			return
		}
	}
	scopes := request.OperandScopes
	if len(scopes) == 0 {
		scopes = []string{selfdevprotocol.RestoreScopeVMLocal, selfdevprotocol.RestoreScopeFrontend}
	}
	if err := selfdevprotocol.RestoreFromRequest(selfdevprotocol.RestoreRequest{
		ComputerID:       computerID,
		CheckpointDigest: request.Checkpoint.Digest,
		OperandScopes:    scopes,
	}, request.Checkpoint); err != nil {
		// A witness of a version this release does not judge is a refusal of
		// the checkpoint (409), refused before anything is written: a refused
		// restore leaves no restore intent on the tape. Any other malformed
		// request is a 400.
		status := http.StatusBadRequest
		if errors.Is(err, selfdevprotocol.ErrWitnessVersionRefused) {
			status = http.StatusConflict
		}
		writeAPIJSON(w, status, apiError{Error: err.Error()})
		return
	}
	if err := h.rt.appendRestoreIntent(r.Context(), computerID, request.Checkpoint); err != nil {
		writeAPIJSON(w, rematerializeRefusalStatus(err), apiError{Error: err.Error()})
		return
	}
	report, err := h.rt.RematerializeFromTape(r.Context(), computerID, request.Checkpoint)
	if err != nil {
		writeAPIJSON(w, rematerializeRefusalStatus(err), apiError{Error: err.Error()})
		return
	}
	if report.ExecChanged {
		report.RestartScheduled, report.RestartDeferred = h.rt.requestRestoreRestart(r.Context(), request.Checkpoint.Digest)
	}
	writeAPIJSON(w, http.StatusOK, report)
}

// rematerializeRefusalStatus maps recovery failures to visible refusals: a
// refused required base is a conflict the operator resolves by publishing or
// selecting a compatible base, never a server error to retry blindly.
func rematerializeRefusalStatus(err error) int {
	// A witness mismatch and a witness version this release does not judge are
	// refusals of the checkpoint, answered with their reason; not server errors.
	if errors.Is(err, recoveryplan.ErrBaseRefused) || errors.Is(err, ErrCheckpointNotDerivable) ||
		errors.Is(err, selfdevprotocol.ErrWitnessMismatch) || errors.Is(err, selfdevprotocol.ErrWitnessVersionRefused) {
		return http.StatusConflict
	}
	if errors.Is(err, ErrRematerializeUnavailable) {
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func (rt *Runtime) appendRestoreIntent(ctx context.Context, computerID string, checkpoint selfdevprotocol.Checkpoint) error {
	if rt == nil || rt.eventAppender == nil {
		return fmt.Errorf("%w: event projection authority is not configured", ErrRematerializeUnavailable)
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != strings.TrimSpace(rt.cfg.ComputerID) {
		return fmt.Errorf("%w: computer binding does not match runtime", ErrRematerializeUnavailable)
	}
	idempotency := "restore-intent-" + strings.TrimSpace(checkpoint.Digest)
	if rt.store != nil {
		if _, found, err := rt.store.EventByIdempotency(ctx, computerID, idempotency); err != nil {
			return fmt.Errorf("restore: lookup restore intent: %w", err)
		} else if found {
			return nil
		}
	}
	eventID, err := computerevent.NewEventID()
	if err != nil {
		return err
	}
	event := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: computerID,
		EventKind: computerevent.EventRestoreRequested, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		IdempotencyKey: idempotency, RequestCommitment: computerevent.ZeroHead,
		ActorProfile: "owner", AuthorityRef: "platform-control:restore",
		PayloadCommitment: computerevent.ZeroHead, PrivacyClass: "owner",
		ProposedEffectRef: checkpoint.Digest, DecisionRef: checkpoint.Request.AcceptedEventHead,
		ReducerVersion: computerevent.ReducerVersionV1,
	}
	if _, err := rt.eventAppender.AppendNew(ctx, event, computerevent.TransitionInput{}, nil); err != nil {
		return fmt.Errorf("restore: append restore intent: %w", err)
	}
	return nil
}

type CheckpointBindReport struct {
	ComputerID string `json:"computer_id"`
	// CheckpointEligible is false only when the host has judged the checkpoint
	// not_derivable. The bind no longer proves derivability (no replay): the
	// host does, after the publish (docs/archive/design/apply-checkpoint-without-replay-2026-10-26.md,
	// slice 2), and restore enforces it again whenever the checkpoint is used.
	CheckpointEligible bool `json:"checkpoint_eligible"`
	// CheckpointVerdict is the host's verdict at the time of the answer:
	// pending right after a publish (the host judges later), verified,
	// not_derivable or unverified once it has. Empty when nothing was
	// published or the platform did not answer.
	CheckpointVerdict     string                                `json:"checkpoint_verdict,omitempty"`
	ReleaseDigest         string                                `json:"release_digest"`
	VMLocalContentWitness selfdevprotocol.VMLocalContentWitness `json:"vm_local_content_witness"`
	FrontendIdentity      selfdevprotocol.FrontendIdentity      `json:"frontend_identity"`
	// BoundEventHead is the head the witness was taken at (and, when
	// published, the checkpoint's accepted head).
	BoundEventHead string `json:"bound_event_head,omitempty"`
	// BoundSequence is the event sequence of BoundEventHead.
	BoundSequence       uint64                              `json:"bound_sequence,omitempty"`
	PublishedCheckpoint *selfdevprotocol.CheckpointResponse `json:"published_checkpoint,omitempty"`
}

func (rt *Runtime) BindCheckpointRestoreSet(ctx context.Context, computerID string) (CheckpointBindReport, error) {
	var report CheckpointBindReport
	if rt == nil || rt.store == nil || rt.eventAppender == nil {
		return report, fmt.Errorf("%w: event projection authority is not configured", ErrRematerializeUnavailable)
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != strings.TrimSpace(rt.cfg.ComputerID) {
		return report, fmt.Errorf("%w: computer binding does not match runtime", ErrRematerializeUnavailable)
	}
	manifest, err := rt.ensureCheckpointReleaseManifest(ctx, computerID)
	if err != nil {
		return report, err
	}
	// No platform control credential wired: this remains a bind report.
	var publish checkpointPublishFunc
	if rt.ownerRecoveryControl != nil {
		publish = func(ctx context.Context, binding checkpointBinding) (selfdevprotocol.CheckpointResponse, error) {
			return rt.publishOwnerRecoveryCheckpoint(ctx, computerID, manifest, binding)
		}
	}
	binding, published, err := rt.bindCheckpoint(ctx, computerID, manifest.ContentDigest, manifest.Files, publish)
	if err != nil {
		return report, err
	}
	report.ComputerID = computerID
	// The host keeps no projection bases and rebuilds no checkpoint, so there
	// is no host verdict to read: restore's own reconstruction gate judges.
	report.CheckpointEligible = true
	report.ReleaseDigest = manifest.ContentDigest
	report.VMLocalContentWitness = binding.Witness
	report.FrontendIdentity = binding.Frontend
	report.BoundEventHead = headDigest(binding.Head)
	if binding.Head != nil {
		report.BoundSequence = binding.Head.Sequence
	}
	report.PublishedCheckpoint = published
	return report, nil
}

// publishOwnerRecoveryCheckpoint publishes the owner-recovery evidence class
// checkpoint for an accumulated computer: verifier fields absent, canonical
// head bound as the restore target, effective head as the projection head.
// The VM-local witness is attested here; restore-time tape reconstruction
// enforces that it is true. Idempotency is head-scoped so the same head can be
// re-published (lookup replays the stored response) but a moved head cannot
// overwrite the record. It runs under bindCheckpointAtHead's append hold and
// names the binding's head, the one its witness was taken at.
func (rt *Runtime) publishOwnerRecoveryCheckpoint(ctx context.Context, computerID string, manifest updater.ReleaseManifest, binding checkpointBinding) (selfdevprotocol.CheckpointResponse, error) {
	head, witness, frontend := binding.Head, binding.Witness, binding.Frontend
	if head == nil {
		return selfdevprotocol.CheckpointResponse{}, fmt.Errorf("self-development checkpoint: live projection head unavailable")
	}
	headEvent, found, err := rt.store.EventByDigest(ctx, computerID, head.CanonicalEventHead)
	if err != nil || !found {
		return selfdevprotocol.CheckpointResponse{}, fmt.Errorf("self-development checkpoint: head event unavailable")
	}
	headReceipt, found, err := rt.store.EventReceiptByIdempotency(ctx, computerID, headEvent.IdempotencyKey)
	if err != nil || !found {
		return selfdevprotocol.CheckpointResponse{}, fmt.Errorf("self-development checkpoint: head event receipt unavailable")
	}
	reconstruction, err := selfdevprotocol.Digest(struct {
		ReleaseDigest string `json:"release_digest"`
		EffectiveHead string `json:"effective_event_head"`
	}{
		manifest.ContentDigest, head.EffectiveEventHead,
	})
	if err != nil {
		return selfdevprotocol.CheckpointResponse{}, err
	}
	return rt.ownerRecoveryControl.PublishCheckpoint(ctx, selfdevprotocol.CheckpointRequest{
		ComputerID: computerID, IdempotencyKey: "owner-recovery-" + head.CanonicalEventHead,
		ComputerVersion:   checkpointComputerVersion(manifest),
		AcceptedEventHead: head.CanonicalEventHead, EffectiveEventHead: head.EffectiveEventHead,
		EffectiveStateCommitment: head.EffectiveStateCommitment,
		EventHeadReceiptID:       headReceipt.ReceiptID,
		ReleaseDigest:            manifest.ContentDigest,
		ReconstructionDigest:     reconstruction,
		ReducerVersion:           head.ReducerVersion,
		OwnerRecovery:            true,
		VMLocalContentWitness:    witness,
		FrontendIdentity:         frontend,
		DepositMode:              binding.DepositMode,
	})
}

func trustedBaselineReleaseRoot() string {
	root := filepath.Clean(strings.TrimSpace(os.Getenv("CHOIR_BASELINE_RELEASE_ROOT")))
	if strings.HasPrefix(root, "/nix/store/") {
		return root
	}
	return ""
}

func checkpointComputerVersion(manifest updater.ReleaseManifest) computerversion.ComputerVersion {
	codeRef := strings.TrimSpace(manifest.CodeRef)
	artifact := strings.TrimSpace(manifest.ArtifactProgramRef)
	if codeRef != "" && !strings.HasPrefix(codeRef, "code:") {
		codeRef = "code:sha256:" + codeRef
	}
	if artifact != "" && !strings.HasPrefix(artifact, "artifact-program:") {
		artifact = "artifact-program:sha256:" + artifact
	}
	return computerversion.ComputerVersion{
		CodeRef:            computerversion.CodeRef(codeRef),
		ArtifactProgramRef: computerversion.ArtifactProgramRef(artifact),
	}
}

// EnsureComputerSurface restores only a missing immutable baseline serving
// join. It never appends an event, records a self-development operation,
// publishes a checkpoint, changes mode, or arms an effect.
func (rt *Runtime) EnsureComputerSurface(ctx context.Context) error {
	if rt == nil || strings.TrimSpace(rt.selfdevUpdaterRoot) == "" {
		return nil
	}
	_, err := rt.ensureServingBaselineAtBoot(ctx, strings.TrimSpace(rt.cfg.ComputerID), trustedBaselineReleaseRoot())
	return err
}

func (rt *Runtime) ensureCheckpointReleaseManifest(ctx context.Context, computerID string) (updater.ReleaseManifest, error) {
	return rt.ensureServingBaseline(ctx, computerID, trustedBaselineReleaseRoot())
}

// ensureServingBaseline is the common read-and-repair path for boot and
// checkpoint binding. baselineRoot is passed separately so the production
// caller can enforce the immutable /nix/store trust boundary before any
// updater mutation is attempted.
func (rt *Runtime) ensureServingBaseline(ctx context.Context, computerID, baselineRoot string) (updater.ReleaseManifest, error) {
	return rt.ensureServingBaselineWith(ctx, computerID, baselineRoot, false)
}

// ensureServingBaselineAtBoot is ensureServingBaseline plus the boot-only
// follow step: a `current` that is a pure base import whose served frontend
// differs from the booted baseline's is restaged from the baseline, so the
// frontend follows the backend across deploys (docs/problems/
// stale-frontend-after-base-restore-2026-11-09.md). It never runs on the
// checkpoint path, where a release digest may already be bound.
func (rt *Runtime) ensureServingBaselineAtBoot(ctx context.Context, computerID, baselineRoot string) (updater.ReleaseManifest, error) {
	return rt.ensureServingBaselineWith(ctx, computerID, baselineRoot, true)
}

func (rt *Runtime) ensureServingBaselineWith(ctx context.Context, computerID, baselineRoot string, followBase bool) (updater.ReleaseManifest, error) {
	var empty updater.ReleaseManifest
	if rt == nil || strings.TrimSpace(rt.selfdevUpdaterRoot) == "" {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || computerID != strings.TrimSpace(rt.cfg.ComputerID) {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	// `current` is read and, when missing, imported under one lock (PM13,
	// PM26): a migration's swap cannot land between the read and the import.
	rt.currentReleaseMu.Lock()
	defer rt.currentReleaseMu.Unlock()
	manifest, err := updater.VerifyCurrentRelease(rt.selfdevUpdaterRoot)
	if err == nil {
		if strings.TrimSpace(manifest.ComputerID) != computerID {
			return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable (current release is bound to another computer)")
		}
		if followBase {
			manifest = rt.followBootedBase(ctx, computerID, baselineRoot, manifest)
		}
		rt.recordStartupManifest(manifest)
		return manifest, nil
	}
	if strings.TrimSpace(baselineRoot) == "" || rt.selfdevUpdater == nil || strings.TrimSpace(rt.selfdevRealizationID) == "" {
		// Name why: the verify error is the only clue to which release
		// layout refused (layered-release-spa-underivable-2026-10-09).
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable (current release: %v; trusted baseline root: %t)", err, strings.TrimSpace(baselineRoot) != "")
	}
	manifest, err = rt.servingBaselineManifest(ctx, computerID, baselineRoot)
	if err != nil {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	importRequest := updater.BaselineImportRequest{
		ComputerID: computerID, RealizationID: rt.selfdevRealizationID,
		IdempotencyKey: "checkpoint-baseline-" + computerID, SourceDir: baselineRoot, Manifest: manifest,
	}
	importRequest.RequestCommitment, err = updater.ComputeBaselineImportCommitment(importRequest)
	if err != nil {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	manifest, err = rt.selfdevUpdater.ImportBaseline(ctx, importRequest)
	if err != nil {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	if strings.TrimSpace(manifest.ComputerID) != computerID {
		return empty, fmt.Errorf("self-development checkpoint: served SPA is underivable")
	}
	rt.recordStartupManifest(manifest)
	return manifest, nil
}

// followBootedBase restages `current` from the booted baseline when it is a
// pure base import (marker genesis-baseline, zero accepted head, no layering
// entrypoint, this computer) whose served content, the frontend/ tree, differs
// from the baseline's. Content equality, not release-digest equality: every
// deploy stamps the binary and build.json, so whole-release digests always
// differ, and an unchanged frontend needs no copy (the recorded release then
// names an older build stamp than the running binary; EffectiveRelease reads
// the source tree from the binary's commit for a base release, so nothing
// compares the two). The caller holds currentReleaseMu. Any refusal or
// failure keeps the verified `current` it was given: a computer that serves
// an older frontend must still boot.
func (rt *Runtime) followBootedBase(ctx context.Context, computerID, baselineRoot string, current updater.ReleaseManifest) updater.ReleaseManifest {
	baselineRoot = strings.TrimSpace(baselineRoot)
	if baselineRoot == "" || !isPureBaseImportManifest(current, computerID) {
		return current
	}
	bootedFrontend := updater.FrontendDigestOfDir(filepath.Join(baselineRoot, "frontend"))
	if bootedFrontend == "" || bootedFrontend == updater.FrontendDigestOfManifest(current) {
		return current
	}
	if journal, unsettled := updater.UnsettledApply(rt.selfdevUpdaterRoot); unsettled {
		log.Printf("runtime: base frontend follow deferred: apply journal %s is unsettled or unreadable", journal)
		return current
	}
	// The target carries the refs `current` already records: a plain base
	// copy's code and artifact refs do not change when its frontend is
	// refreshed, and the route cannot be read at boot (vmctl does not count
	// the computer live yet, so it answers 403). Genesis refs stay genesis.
	target, err := updater.BuildBaselineManifest(baselineRoot, computerID, current.CodeRef, current.ArtifactProgramRef)
	if err != nil {
		log.Printf("runtime: base frontend follow skipped: the booted baseline manifest: %v", err)
		return current
	}
	floor := rt.storeFloorPath()
	if err := updater.StageBaselineRelease(rt.selfdevUpdaterRoot, baselineRoot, target, floor); err != nil {
		log.Printf("runtime: base frontend follow refused at stage: %v", err)
		return current
	}
	if rt.followBaseAt != nil {
		rt.followBaseAt()
	}
	// currentReleaseMu is in-process only. The updater daemon is another
	// process: it can take an apply key and swap `current` while this staged
	// (seconds). Re-check right before the swap; what remains is the window
	// between this check and the rename (see the problem doc).
	if journal, unsettled := updater.UnsettledApply(rt.selfdevUpdaterRoot); unsettled {
		log.Printf("runtime: base frontend follow deferred before the swap: apply state %s (the staged release stays pinned)", journal)
		return rt.liveCurrentOr(current)
	}
	if now, err := readCurrentManifestIdentity(rt.selfdevUpdaterRoot); err != nil || now.ContentDigest != current.ContentDigest {
		log.Printf("runtime: base frontend follow not swapped: current moved from %s while the baseline was staged (%v)", shortDigest(current.ContentDigest), err)
		return rt.liveCurrentOr(current)
	}
	if err := updater.RestagePinnedRelease(rt.selfdevUpdaterRoot, target.ContentDigest, floor); err != nil {
		log.Printf("runtime: base frontend follow refused at swap: %v", err)
		return rt.liveCurrentOr(current)
	}
	log.Printf("runtime: base frontend follow: current restaged %s -> %s", shortDigest(current.ContentDigest), shortDigest(target.ContentDigest))
	return target
}

// liveCurrentOr reads and verifies the `current` actually served, so the
// startup record names it; fallback when it cannot be read.
func (rt *Runtime) liveCurrentOr(fallback updater.ReleaseManifest) updater.ReleaseManifest {
	if live, err := updater.VerifyCurrentRelease(rt.selfdevUpdaterRoot); err == nil {
		return live
	}
	return fallback
}

// servingBaselineManifest is the baseline release manifest of baselineRoot as
// this computer imports it: its code and artifact refs are the route's
// current ones, or genesis when no route answers. The boot import and the
// forced-modularity migration name the same release through it.
func (rt *Runtime) servingBaselineManifest(ctx context.Context, computerID, baselineRoot string) (updater.ReleaseManifest, error) {
	codeRef := "code:genesis"
	artifactRef := "artifact-program:genesis"
	if rt.selfdevRoute != nil {
		slotID, err := routeledger.RouteSlotID(rt.selfdevRouteOwnerID, rt.selfdevRouteDesktopID)
		if err == nil {
			if resolution, err := rt.selfdevRoute.ResolveComputerVersionRouteOrAbsent(ctx, slotID); err == nil && !resolution.RouteAbsent {
				if rCode := string(resolution.Slot.Current.CodeRef); rCode != "" {
					codeRef = rCode
				}
				if rArt := string(resolution.Slot.Current.ArtifactProgramRef); rArt != "" {
					artifactRef = rArt
				}
			}
		}
	}
	return updater.BuildBaselineManifest(baselineRoot, computerID, codeRef, artifactRef)
}

// isPureBaseImportManifest is releaseIsPureBaseImport's test on a manifest
// already in hand.
func isPureBaseImportManifest(manifest updater.ReleaseManifest, computerID string) bool {
	return manifest.Marker == "genesis-baseline" && manifest.AcceptedEventHead == computerevent.ZeroHead &&
		manifest.LayeringEntrypoint == "" && strings.TrimSpace(manifest.ComputerID) == computerID
}

// startupManifestFacts is one consistent read of the startup-manifest fields.
type startupManifestFacts struct {
	Marker      string
	Digest      string
	EventSchema uint64
	Reducer     uint64
	Release     *effectiveReleaseIdentity
}

// setStartupManifest records the manifest this computer serves. release is
// P5's private boot-time identity (restoredExecDiffers compares the restored
// layer with it); nil leaves it as it was, because a restore restages
// `current` but the process still runs the layer it booted with.
func (rt *Runtime) setStartupManifest(manifest updater.ReleaseManifest, release *effectiveReleaseIdentity) {
	rt.selfdevStartupMu.Lock()
	defer rt.selfdevStartupMu.Unlock()
	rt.selfdevStartupMarker = manifest.Marker
	rt.selfdevStartupReleaseDigest = manifest.ContentDigest
	rt.selfdevStartupEventSchema = manifest.EventSchemaVersion
	rt.selfdevStartupReducer = manifest.ReducerVersion
	if release != nil {
		rt.selfdevStartupRelease = release
	}
}

// startupManifest reads the startup-manifest fields under one lock.
func (rt *Runtime) startupManifest() startupManifestFacts {
	rt.selfdevStartupMu.RLock()
	defer rt.selfdevStartupMu.RUnlock()
	return startupManifestFacts{
		Marker: rt.selfdevStartupMarker, Digest: rt.selfdevStartupReleaseDigest,
		EventSchema: rt.selfdevStartupEventSchema, Reducer: rt.selfdevStartupReducer,
		Release: rt.selfdevStartupRelease,
	}
}

func (rt *Runtime) recordStartupManifest(manifest updater.ReleaseManifest) {
	if rt == nil {
		return
	}
	rt.setStartupManifest(manifest, nil)
	// P6: a restore or rematerialize changed what this computer serves.
	rt.reportEffectiveReleaseAsync("restaged")
}
func (rt *Runtime) verifyPinnedFrontend(checkpoint selfdevprotocol.Checkpoint) (string, error) {
	if rt == nil || strings.TrimSpace(rt.selfdevUpdaterRoot) == "" {
		return "", fmt.Errorf("rematerialize: served SPA is underivable")
	}
	identity, err := pinnedFrontendIdentity(rt.selfdevUpdaterRoot, checkpoint.Request.ReleaseDigest)
	if err != nil {
		return "", err
	}
	if identity != checkpoint.Request.FrontendIdentity {
		return "", fmt.Errorf("rematerialize: restaged SPA does not match checkpoint")
	}
	current, err := updater.ReadCurrentManifest(rt.selfdevUpdaterRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("rematerialize: served SPA is underivable")
	}
	return current.ContentDigest, nil
}

func pinnedFrontendIdentity(root, releaseDigest string) (selfdevprotocol.FrontendIdentity, error) {
	manifest, _, err := updater.ReadPinnedManifest(root, releaseDigest)
	if err != nil {
		return selfdevprotocol.FrontendIdentity{}, fmt.Errorf("rematerialize: served SPA is underivable")
	}
	files := make([]selfdevprotocol.ReleaseFile, 0, len(manifest.Files))
	for _, file := range manifest.Files {
		files = append(files, selfdevprotocol.ReleaseFile{Path: file.Path, SHA256: file.SHA256})
	}
	identity, err := selfdevprotocol.FrontendIdentityFromReleaseFiles(releaseDigest, files)
	if err != nil {
		return selfdevprotocol.FrontendIdentity{}, err
	}
	return identity, nil
}

// rematerializeRename is os.Rename, a seam for testing rename rollback paths.
var rematerializeRename = os.Rename

// renameStep is one rename of the realization flip.
type renameStep struct{ from, to string }

// applyRenamesRecorded performs the steps in order, skipping a source that
// does not exist, returning the executed steps on success or undoing them when
// a step fails.
func applyRenamesRecorded(steps []renameStep) ([]renameStep, error, error) {
	var done []renameStep
	for _, step := range steps {
		if _, err := os.Lstat(step.from); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			undoErr := undoRenames(done)
			return nil, err, undoErr
		}
		if err := rematerializeRename(step.from, step.to); err != nil {
			undoErr := undoRenames(done)
			return nil, err, undoErr
		}
		done = append(done, step)
	}
	return done, nil, nil
}

func undoRenames(done []renameStep) error {
	var errs []error
	for i := len(done) - 1; i >= 0; i-- {
		if err := rematerializeRename(done[i].to, done[i].from); err != nil {
			errs = append(errs, fmt.Errorf("undo rename %s -> %s: %w", done[i].to, done[i].from, err))
		}
	}
	return errors.Join(errs...)
}
