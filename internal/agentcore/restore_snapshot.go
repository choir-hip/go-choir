package agentcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// restoreTape is what recovery reads: the computer's own tape, and the sealed
// snapshot chunks the tape names (snapshot v1, internal/snapshot). Projection
// bases are gone; a snapshot plus the tape tail is the only start point other
// than genesis.
type restoreTape interface {
	snapshot.Source
	snapshot.ChunkStore
}

// platformRestoreTape reads the tape and the chunks over the guest's
// authenticated connection to the platform.
type platformRestoreTape struct {
	events *computerevent.HTTPClient
	chunks snapshot.HTTPChunks
}

func (p platformRestoreTape) EventsPage(ctx context.Context, computerID string, after uint64, size int) ([]computerevent.DurableEvent, error) {
	return p.events.EventsPage(ctx, computerID, after, size)
}

func (p platformRestoreTape) FetchPayload(ctx context.Context, computerID, digest string) ([]byte, error) {
	return p.events.FetchPayload(ctx, computerID, digest)
}

func (p platformRestoreTape) PutChunk(ctx context.Context, digest string, sealed []byte) error {
	return p.chunks.PutChunk(ctx, digest, sealed)
}

func (p platformRestoreTape) GetChunk(ctx context.Context, digest string) ([]byte, error) {
	return p.chunks.GetChunk(ctx, digest)
}

// HoldsChunks is what lets the install skip a snapshot the host has pruned
// before downloading any of it; it is part of snapshot.ChunkStore, so this
// wrapper cannot lack it.
func (p platformRestoreTape) HoldsChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return p.chunks.HoldsChunks(ctx, digests)
}

// RestorableChunks is what the install asks: held, or on S3.
func (p platformRestoreTape) RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error) {
	return p.chunks.RestorableChunks(ctx, digests)
}

// newPlatformRestoreTape is the one construction of the production restore tape
// (the runtime and the tests through the production wiring both use it).
func newPlatformRestoreTape(client *computerevent.HTTPClient, computerID string) platformRestoreTape {
	return platformRestoreTape{
		events: client,
		chunks: snapshot.HTTPChunks{BaseURL: client.BaseURL(), ComputerID: strings.TrimSpace(computerID), Capability: client.Capability()},
	}
}

// resolveRestoreTape returns the recovery source. An injected fake wins for
// tests; otherwise the platform source is built from the event client the
// runtime already holds. No source means no recovery: callers refuse.
func (rt *Runtime) resolveRestoreTape() (restoreTape, error) {
	if rt == nil || rt.eventAppender == nil {
		return nil, fmt.Errorf("%w: event projection authority is not configured", ErrRematerializeUnavailable)
	}
	if rt.restoreTape != nil {
		return rt.restoreTape, nil
	}
	client, ok := rt.eventPayloadReader.(*computerevent.HTTPClient)
	if !ok || client == nil {
		return nil, fmt.Errorf("%w: restore authority is not configured", ErrRematerializeUnavailable)
	}
	return newPlatformRestoreTape(client, rt.cfg.ComputerID), nil
}

// restoreCandidateBudget bounds the time spent starting candidates after a
// failed one, inside the restore's ten-minute request (scan and install of the
// winner took about four minutes on d@e, the replay and witness need the rest).
const restoreCandidateBudget = 2 * time.Minute

// restorePlan is how a restore reaches its target head: install the newest
// usable snapshot at or below the target and replay the tape after it, or
// replay from genesis when the tape holds none and the chain is short.
type restorePlan struct {
	sequence   uint64
	candidates []snapshot.Candidate
}

// planRestoreTarget resolves the target head to a sequence on the canonical
// chain and finds the snapshots at or below it, in one pass over the tape.
// The tape decides: a target that is not on the chain refuses, and a chain
// with no snapshot longer than the replay bound refuses rather than
// lifetime-replaying.
func planRestoreTarget(ctx context.Context, tape restoreTape, computerID, targetHead string) (restorePlan, error) {
	computerID = strings.TrimSpace(computerID)
	targetHead = strings.ToLower(strings.TrimSpace(targetHead))
	if !computerevent.IsSHA256(targetHead) || tape == nil || computerID == "" {
		return restorePlan{}, fmt.Errorf("%w: target resolution requires computer, source and head", recoveryplan.ErrBaseRefused)
	}
	var target uint64
	var found bool
	candidates, err := snapshot.ScanAll(ctx, tape, computerID, func(d computerevent.DurableEvent) bool {
		if d.Request.Next.CanonicalEventHead == targetHead {
			target, found = d.Request.Event.Sequence, true
			return true
		}
		return false
	})
	if err != nil {
		return restorePlan{}, err
	}
	if !found {
		return restorePlan{}, fmt.Errorf("%w: rematerialize: recovery target is not on the canonical chain", recoveryplan.ErrBaseRefused)
	}
	// Every snapshot event below the target within the recovery bound, not the
	// newest four: the host keeps a chain of older roots and prunes the ones
	// between, and the install probes the host for which are live.
	candidates = snapshot.PlanCandidates(candidates, target, recoveryplan.MaxRecoveryTailEvents)
	if len(candidates) == 0 && target > recoveryplan.MaxRecoveryTailEvents {
		return restorePlan{}, fmt.Errorf("%w: no snapshot at or below recovery target %d, which exceeds the %d-event replay bound", recoveryplan.ErrBaseRefused, target, recoveryplan.MaxRecoveryTailEvents)
	}
	return restorePlan{sequence: target, candidates: candidates}, nil
}

// openStagedStore opens the store replay will reconstruct into, under
// stagingRoot: the newest snapshot installed when the plan has one, a fresh
// store otherwise. The returned record is zero for a genesis replay.
func (rt *Runtime) openStagedStore(ctx context.Context, tape restoreTape, stagingRoot, markerName, computerID string, plan restorePlan) (*choirstore.Store, snapshot.Record, error) {
	marker := filepath.Join(stagingRoot, markerName)
	if len(plan.candidates) == 0 {
		staged, err := choirstore.OpenFresh(marker)
		if err != nil {
			return nil, snapshot.Record{}, fmt.Errorf("rematerialize: open staged workspace: %w", err)
		}
		return staged, snapshot.Record{}, nil
	}
	if rt.privateArtifactCipher == nil {
		return nil, snapshot.Record{}, fmt.Errorf("%w: private artifact cipher is not configured", ErrRematerializeUnavailable)
	}
	record, err := snapshot.Install(ctx, snapshot.RestoreConfig{
		ComputerID:  computerID,
		DestPath:    choirstore.StateDBPath(marker),
		Source:      tape,
		Chunks:      tape,
		Cipher:      rt.privateArtifactCipher,
		MaxSequence: plan.sequence,
		// The candidate phase must not starve the replay inside the ten-minute
		// request: failed candidates stop being started after two minutes. A
		// candidate the host pruned costs a record fetch and a probe that stops
		// at the first missing chunk (8 concurrent HEADs), not a download.
		CandidateBudget: restoreCandidateBudget,
		Budget:          inPlaceInstallBudget,
		Verify:          VerifySnapshotFile,
		// The staged workspace's partitions: the flip moves them with it.
		PartitionDir: choirstore.TelemetryPartitionDir(marker),
	}, plan.candidates)
	if err != nil {
		return nil, snapshot.Record{}, fmt.Errorf("%w: install snapshot: %w", recoveryplan.ErrBaseRefused, err)
	}
	// Carry the snapshot's captured minimum reader floor (and any permanent
	// feature floor its markers require, such as the shared-content reader)
	// into the restored workspace before Open can read a shared reference.
	fenceReg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return nil, snapshot.Record{}, fmt.Errorf("%w: version fence: %v", recoveryplan.ErrBaseRefused, err)
	}
	requiredFloor, err := versionfence.RequiredRestoreFloor(ctx, choirstore.StateDBPath(marker), record.StoreFloor, fenceReg)
	if err != nil {
		return nil, snapshot.Record{}, fmt.Errorf("%w: version fence: %v", recoveryplan.ErrBaseRefused, err)
	}
	if requiredFloor > 0 {
		workspace := choirstore.TextureWorkspacePath(marker)
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			return nil, snapshot.Record{}, fmt.Errorf("%w: restore floor workspace: %v", recoveryplan.ErrBaseRefused, err)
		}
		if err := storeschema.WriteFloor(workspace, requiredFloor, "snapshot restore minimum reader floor"); err != nil {
			return nil, snapshot.Record{}, fmt.Errorf("%w: restore floor: %v", recoveryplan.ErrBaseRefused, err)
		}
	}
	staged, err := choirstore.Open(marker)
	if err != nil {
		return nil, snapshot.Record{}, fmt.Errorf("rematerialize: open staged snapshot: %w", err)
	}
	return staged, record, nil
}

// telemetryPartitionSource is the store's telemetry partitions as the
// snapshot capture takes them (internal/store/telemetry_partition.go).
func telemetryPartitionSource(store *choirstore.Store) *snapshot.PartitionSource {
	return &snapshot.PartitionSource{
		Hold: store.HoldTelemetryPartitions,
		List: func(ctx context.Context, tx *sql.Tx) ([]snapshot.PartitionFile, error) {
			files, err := store.TelemetrySnapshotFiles(ctx, tx)
			if err != nil {
				return nil, err
			}
			out := make([]snapshot.PartitionFile, 0, len(files))
			for _, f := range files {
				out = append(out, snapshot.PartitionFile{Path: f.Path, DB: f.DB})
			}
			return out, nil
		},
	}
}

// VerifySnapshotFile checks the unsealed file before it is installed. Both
// install paths use it: the staged restore here and the boot install after a
// lost disk (autoputer/projection_base.go).
//
// A version 1 record names the logical witness of the file: it is recomputed
// over the whole store and compared. A version 2 record names a page digest,
// which the install has already checked against the pages as they were written
// (snapshot.restoreOne, before this runs); here only the head row of the
// restored file is read and compared with the record's head. No logical witness
// is computed for it.
func VerifySnapshotFile(ctx context.Context, record snapshot.Record, path string) error {
	// Version compatibility fence before the snapshot is installed or any
	// live state is replaced: the unsealed file's store markers, the record's
	// captured source floor and the exact single head row must agree with the
	// current reader before replay.
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return fmt.Errorf("version fence: %w", err)
	}
	snapshotID := strings.TrimSpace(record.Manifest.Root)
	hasHead := record.StoreHeadSequence > 0 || strings.TrimSpace(record.StoreHead) != ""
	if hasHead {
		if record.StoreHeadSequence == 0 || strings.TrimSpace(record.StoreHead) == "" {
			return fmt.Errorf("version fence: %w: snapshot record has a partial head identity", versionfence.ErrRestoreIdentity)
		}
		expected := versionfence.SnapshotRef{
			SnapshotID: snapshotID, ComputerID: record.ComputerID,
			CanonicalHead: record.StoreHead, Sequence: record.StoreHeadSequence,
		}
		if err := versionfence.CheckRestoreStorePath(ctx, path, "", snapshotID, expected, record.StoreFloor, reg); err != nil {
			return fmt.Errorf("version fence: %w", err)
		}
	} else if err := versionfence.CheckRestoreMarkersPath(ctx, path, "", record.StoreFloor, reg); err != nil {
		return fmt.Errorf("version fence: %w", err)
	}
	db, err := dbx.OpenSQLite(path, dbx.SQLiteOptions{ReadConns: 1})
	if err != nil {
		return fmt.Errorf("open unsealed snapshot: %w", err)
	}
	defer db.Close()
	switch record.Version {
	case snapshot.Version:
		witness, err := LiveStoreWitness(ctx, db.Read)
		if err != nil {
			return err
		}
		if witness.ContentRoot != record.WitnessRoot || witness.SchemaHash != record.SchemaHash {
			return fmt.Errorf("unsealed snapshot has witness root %s, the record names %s", witness.ContentRoot, record.WitnessRoot)
		}
		return nil
	case snapshot.VersionPageDigest:
		// The page digest proves the file is the pages the capture read, not
		// that those pages were a sound database: the witness of a version 1
		// record would have failed on a store already corrupt at capture, and
		// nothing else replaces it. quick_check(1) walks every b-tree and stops
		// at the first fault; it reads the whole file once (O(size)).
		if err := quickCheckSnapshot(ctx, db.Read); err != nil {
			return err
		}
		head, err := choirstore.ProjectionHeadOf(ctx, db.Read, record.ComputerID)
		if err != nil {
			return fmt.Errorf("read the head row of the unsealed snapshot: %w", err)
		}
		if head == nil {
			if record.StoreHeadSequence != 0 || record.StoreHead != "" {
				return fmt.Errorf("unsealed snapshot has no head row, the record names head %d (%s)", record.StoreHeadSequence, record.StoreHead)
			}
			return nil
		}
		if head.Sequence != record.StoreHeadSequence || head.CanonicalEventHead != record.StoreHead {
			return fmt.Errorf("unsealed snapshot has head %d (%s), the record names head %d (%s)", head.Sequence, head.CanonicalEventHead, record.StoreHeadSequence, record.StoreHead)
		}
		return nil
	}
	return fmt.Errorf("unsealed snapshot record is version %d, which this build does not verify", record.Version)
}

// replayStateExtractor is the one extractor configuration for live and
// replay witnesses (witness v3): a derived index is not state, and the event
// index and projection heads carry wall-clock columns a replay writes afresh.
func replayStateExtractor(db *sql.DB) computerversion.SQLiteStateExtractor {
	return computerversion.SQLiteStateExtractor{
		DB:       db,
		Database: "texture",
		// A derived index is not state (objectgraph.DerivedKeysTable).
		IgnoredTables: map[string]struct{}{objectgraph.DerivedKeysTable: {}},
		// A split store digests og_objects and choir_events as the one table
		// each was before the header/body split (store.WitnessLogicalTables
		// includes the objectgraph one), so table digests do not change.
		LogicalTables: choirstore.WitnessLogicalTables(),
		IgnoredContentColumns: map[string]map[string]struct{}{
			"computer_event_index": choirstore.EventIndexIgnoredColumns(),
			"computer_event_projection_heads": {
				"updated_at": {},
			},
		},
	}
}

// LiveStoreWitness is the witness v3 of the store behind db, with the same
// extractor configuration the checkpoint, replay probe and snapshot all use.
func LiveStoreWitness(ctx context.Context, db *sql.DB) (selfdevprotocol.VMLocalContentWitness, error) {
	return storeWitness(ctx, db, replayStateExtractor(db))
}

// storeWitness reads a v3 witness through the extractor's store in one read
// transaction, so every table digest is of one committed state.
func storeWitness(ctx context.Context, db *sql.DB, extractor computerversion.SQLiteStateExtractor) (selfdevprotocol.VMLocalContentWitness, error) {
	var empty selfdevprotocol.VMLocalContentWitness
	if db == nil {
		return empty, errors.New("self-development checkpoint: store is not open")
	}
	digests, err := extractor.Digests(ctx)
	if err != nil {
		return empty, err
	}
	return selfdevprotocol.WitnessFromDigests(digests)
}

// restoreReplayObserver counts recovery-critical replay work for tail-bounded
// cost evidence: every applied sequence must fall in (W,H] exactly once, and
// no page may enumerate from before W. The first tail page legitimately
// starts its cursor at W.
type restoreReplayObserver struct {
	mu              sync.Mutex
	applied         int
	appliedMin      uint64
	appliedMax      uint64
	pages           int
	pageAfterMin    uint64
	pageAfterMinSet bool
	commits         int
}

func (o *restoreReplayObserver) PageFetched(afterSequence uint64, count int) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.pages++
	if !o.pageAfterMinSet || afterSequence < o.pageAfterMin {
		o.pageAfterMin = afterSequence
		o.pageAfterMinSet = true
	}
}

func (o *restoreReplayObserver) RecordApplied(sequence uint64) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.applied++
	if o.applied == 1 || sequence < o.appliedMin {
		o.appliedMin = sequence
	}
	if sequence > o.appliedMax {
		o.appliedMax = sequence
	}
}

func (o *restoreReplayObserver) CheckpointCommitted(sequence uint64) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.commits++
}

// tailReceipt verifies the observed replay against the asserted tail bounds.
// It proves zero prefix work and exactly-once contiguous tail application.
func (o *restoreReplayObserver) tailReceipt(watermarkSequence uint64, targetSequence uint64) (applied int, err error) {
	if o == nil {
		return 0, fmt.Errorf("rematerialize: replay observer is required")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pageAfterMinSet && o.pageAfterMin < watermarkSequence {
		return 0, fmt.Errorf("%w: replay enumerated before watermark %d", recoveryplan.ErrBaseRefused, watermarkSequence)
	}
	if o.applied > 0 {
		if o.appliedMin <= watermarkSequence {
			return 0, fmt.Errorf("%w: replay applied prefix sequence %d", recoveryplan.ErrBaseRefused, o.appliedMin)
		}
		if o.appliedMax != targetSequence || o.applied != int(targetSequence-watermarkSequence) {
			return 0, fmt.Errorf("%w: tail application is not exactly-once (%d events, [%d,%d], want (%d,%d])", recoveryplan.ErrBaseRefused, o.applied, o.appliedMin, o.appliedMax, watermarkSequence, targetSequence)
		}
	} else if watermarkSequence != targetSequence {
		return 0, fmt.Errorf("%w: non-empty tail after watermark %d applied nothing", recoveryplan.ErrBaseRefused, watermarkSequence)
	}
	return o.applied, nil
}

var _ computerevent.ReplayObserver = (*restoreReplayObserver)(nil)

// quickCheckSnapshot runs PRAGMA quick_check(1) on the restored file and
// refuses anything but "ok". Its time is logged: it is the one restore step
// that grows with the store.
func quickCheckSnapshot(ctx context.Context, db *sql.DB) error {
	started := time.Now()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return fmt.Errorf("integrity check of the unsealed snapshot: %w", err)
	}
	log.Printf("restore: quick_check of the unsealed snapshot took %s", time.Since(started).Round(time.Millisecond))
	if result != "ok" {
		return fmt.Errorf("unsealed snapshot fails quick_check (the store was corrupt when it was captured): %s", result)
	}
	return nil
}

// inPlaceInstallAllowance is the time a snapshot may take to install inside
// the ten-minute rematerialize request: what is left after the replay bound
// (snapshotReplayBound, four minutes) and two minutes for the witness, the
// flip and margin.
const inPlaceInstallAllowance = restoreRequestBudget - snapshotReplayBound - 2*time.Minute

// inPlaceSafetyFactor multiplies the estimate: snapshot.RestoreAssumedRate
// already holds a factor of 1.7 against the measured 36 MB/s for the
// network and a loaded host, which is not a bound; a snapshot is refused
// unless it fits the allowance with that much again to spare (about 2.8 GiB).
const inPlaceSafetyFactor = 1.7

// inPlaceInstallBudget is the rematerialize's choice for a large store: it
// REFUSES, before anything is downloaded, a snapshot that cannot be installed
// in the allowance with the safety factor, rather than running it under a
// scaled deadline. The request is one blocking ten-minute call; a restore
// that outlasted it would be cut off mid-install with the request already
// abandoned. The refusal (ErrRestoreTooLarge inside recoveryplan.ErrBaseRefused:
// a 409 with the reason) names the size and the estimate. Its callers are
// Runtime.Rematerialize (internal/agentcore/rematerialize.go: removes its
// staging root and returns the error; the live store is untouched until the
// flip) and Runtime.ReplayCompleteness (replay_completeness.go: a read-only
// diagnostic over a disposable workspace); neither has touched the live
// computer when this refuses, and Install stops at it rather than trying an
// older snapshot. The rebuild of a store this size is the boot's (a lost
// disk), whose restore has a deadline scaled to the snapshot and a liveness
// gate for the host.
func inPlaceInstallBudget(size int64) (time.Duration, error) {
	// Clamped as snapshot.RestoreDeadline is: no claimed size overflows the estimate.
	clamped := min(max(size, 0), int64(inPlaceInstallAllowance/time.Second)*snapshot.RestoreAssumedRate*8)
	estimate := time.Duration(float64(clamped/snapshot.RestoreAssumedRate)*inPlaceSafetyFactor) * time.Second
	if estimate > inPlaceInstallAllowance {
		return 0, fmt.Errorf("%w: a %d-byte snapshot needs an estimated %s to install (at %d MiB/s with a safety factor of %.1f), the in-place rematerialize request leaves %s; rebuild it at boot", snapshot.ErrRestoreTooLarge, size, estimate.Round(time.Second), snapshot.RestoreAssumedRate>>20, inPlaceSafetyFactor, inPlaceInstallAllowance)
	}
	return inPlaceInstallAllowance, nil
}
