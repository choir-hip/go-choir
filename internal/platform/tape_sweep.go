package platform

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// The tape sweep extends the artifact GC to the event tape namespaces the
// reachability sweep excludes (computer-event, computer-event-payload,
// pin-receipts). It has two sweeps, both owner-approved (owner notes §26):
//
//   - orphans: tape files no append receipt, event, closure, program or
//     checkpoint names, older than grace (pins whose head CAS never landed);
//   - destroyed: every tape file of a computer proven destroyed.
//
// A dry-run (the default) writes a hashed manifest. Apply names the dry-run's
// run id and manifest hash, re-checks every item at delete time, archives
// before it deletes, tombstones destroyed computers, and logs every unlink in
// the GC deletion log
// (docs/problems/tape-sweeps-destroyed-and-orphans-2026-10-20.md).

const (
	TapeSweepActionDryRun      = "dry-run"
	TapeSweepActionApply       = "apply"
	TapeSweepActionUntombstone = "untombstone"
	TapeSweepActionPrune       = "prune-archives"

	TapeSweepOrphans   = "orphans"
	TapeSweepDestroyed = "destroyed"

	// TapeSweepMinGrace is the floor on the orphan and destroyed grace: an
	// in-flight append pins minutes before its head CAS.
	TapeSweepMinGrace = 24 * time.Hour
	// DefaultTapeSweepQuiet is how long a destroyed computer's head must not
	// have moved.
	DefaultTapeSweepQuiet = 7 * 24 * time.Hour
	// TapeSweepMinArchiveAge is the floor on archive pruning.
	TapeSweepMinArchiveAge = 7 * 24 * time.Hour

	DefaultTapeSweepBatch            = 256
	DefaultTapeSweepPause            = 250 * time.Millisecond
	DefaultTapeSweepMaxDeletes       = 2_000_000
	DefaultTapeSweepMaxBytes   int64 = 8 << 30

	tapeSweepArchiveDirName = "tape-sweep-archive"
	tapeSweepSeqChunk       = 1000
)

const (
	tapeNSEvent   = "computer-event"
	tapeNSPayload = "computer-event-payload"
	tapeNSReceipt = "pin-receipts"
)

// tapeNamespaces is the classification order; deletion within a destroyed
// computer runs payloads, then receipts, then events, so a capped run never
// removes an event before the payloads it names.
var tapeNamespaces = []string{tapeNSPayload, tapeNSReceipt, tapeNSEvent}

var (
	errTapeSweepActiveNotConfigured = errors.New("tape sweep: apply is not enabled (PLATFORM_TAPE_SWEEP_MODE=active)")
	errTapeSweepBusy                = errors.New("tape sweep: a run is in progress")
	hex64RE                         = regexp.MustCompile(`[0-9a-f]{64}`)
	tapeSweepRunIDRE                = regexp.MustCompile(`^ts-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
)

// ComputerRegistry is the ownership authority the destroyed proof queries.
// LookupComputer reports whether any ownership record exists for the
// computer; ListComputerIDs lists every registry entry in every state.
type ComputerRegistry interface {
	LookupComputer(ctx context.Context, computerID string) (bool, error)
	ListComputerIDs(ctx context.Context) ([]string, error)
}

type vmctlComputerRegistry struct{ client *vmctl.Client }

// NewVmctlComputerRegistry adapts the vmctl client to ComputerRegistry.
func NewVmctlComputerRegistry(client *vmctl.Client) ComputerRegistry {
	if client == nil {
		return nil
	}
	return vmctlComputerRegistry{client: client}
}

func (r vmctlComputerRegistry) LookupComputer(ctx context.Context, computerID string) (bool, error) {
	own, err := r.client.LookupComputerByIDContext(ctx, computerID)
	if err != nil {
		return false, err
	}
	return own != nil, nil
}

func (r vmctlComputerRegistry) ListComputerIDs(ctx context.Context) ([]string, error) {
	owns, err := r.client.ListOwnershipsContext(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(owns))
	for _, own := range owns {
		out = append(out, own.ComputerID)
	}
	return out, nil
}

// TapeSweepPolicy is the configured policy. Mode gates apply; ArchiveDir is
// where archives go (default <artifacts_root>/tape-sweep-archive, inside
// corpusd's systemd ReadWritePaths).
type TapeSweepPolicy struct {
	Mode       string `json:"mode"`
	ArchiveDir string `json:"archive_dir"`
}

// TapeSweepRequest is one POST to /internal/platform/artifact-gc/tape.
// Durations are Go duration strings ("24h", "168h").
type TapeSweepRequest struct {
	Action string   `json:"action"`
	Sweeps []string `json:"sweeps,omitempty"`
	Grace  string   `json:"grace,omitempty"`
	Quiet  string   `json:"quiet,omitempty"`
	// AcceptUnrecordedForkLineage acknowledges that no fork-lineage record
	// exists to check. Without it on both dry-run and apply, no destroyed
	// computer's file is listed or deleted.
	AcceptUnrecordedForkLineage bool `json:"accept_unrecorded_fork_lineage,omitempty"`
	// NoArchive skips the archive of a destroyed computer's files and rows
	// (test computers). It does not cover the orphan sweep: applyOrphans
	// always archives the pins it deletes, so an apply that includes orphans
	// writes a small archive under tape-sweep-archive whatever this says. The
	// archive is local (decision D1: no tape leaves Node B). The scheduled
	// pass runs the destroyed sweep only and never sets this. The default is
	// to archive. The dry-run records it in
	// the manifest and apply must repeat it exactly.
	NoArchive      bool   `json:"no_archive,omitempty"`
	RunID          string `json:"run_id,omitempty"`
	ManifestSHA256 string `json:"manifest_sha256,omitempty"`
	MaxDeletes     int    `json:"max_deletes,omitempty"`
	MaxBytes       int64  `json:"max_bytes,omitempty"`
	BatchSize      int    `json:"batch_size,omitempty"`
	Pause          string `json:"pause,omitempty"`
	ComputerID     string `json:"computer_id,omitempty"`
	OlderThan      string `json:"older_than,omitempty"`
	// ComputerIDs names the exact computers a destroyed sweep may delete (at
	// most tapeSweepMaxNamed). With it the dry run refuses, loudly, any named
	// computer it cannot delete (an ownership record, a registry entry, a
	// route, the protected list, no head, a head inside the quiet window), and
	// lists no computer nobody named. The list is in the manifest header, so
	// the hash covers it, and apply must repeat it exactly. It needs
	// sweeps=["destroyed"] and the fork-lineage acknowledgement.
	ComputerIDs []string `json:"computer_ids,omitempty"`
	// AcceptUnrecordedForkLineageFor is the fork-lineage acknowledgement of a
	// named sweep, per computer: exactly the same ids as ComputerIDs. The
	// global flag is refused for a named sweep, so no tool can hardcode it.
	AcceptUnrecordedForkLineageFor []string `json:"accept_unrecorded_fork_lineage_for,omitempty"`
}

// tapeSweepMaxNamed bounds a named list: it is a hand-written list of
// removed computers, never a way to name everything.
const tapeSweepMaxNamed = 64

type tapeSweepParams struct {
	action      string
	orphans     bool
	destroyed   bool
	grace       time.Duration
	quiet       time.Duration
	forkAck     bool
	noArchive   bool
	runID       string
	manifestSHA string
	maxDeletes  int
	maxBytes    int64
	batch       int
	pause       time.Duration
	computerID  string
	olderThan   time.Duration
	// named is the sorted, unique ids of a named destroyed sweep; nil when
	// the sweep takes every computer it proves destroyed.
	named []string
}

// TapeSweepComputerProof is the destroyed proof recorded for one computer.
type TapeSweepComputerProof struct {
	ComputerID         string `json:"computer_id"`
	HeadSequence       uint64 `json:"head_sequence"`
	CanonicalEventHead string `json:"canonical_event_head"`
	HeadUpdatedAt      string `json:"head_updated_at"`
	OwnershipLookup    string `json:"ownership_lookup"` // not_found | found
	InRegistryList     bool   `json:"in_registry_list"`
	HasRoute           bool   `json:"has_route"`
	Quiet              bool   `json:"quiet"`
	// ForkLineage is always "unrecorded": no fork-lineage store exists.
	ForkLineage                 string `json:"fork_lineage"`
	AcceptUnrecordedForkLineage bool   `json:"accept_unrecorded_fork_lineage"`
	Tombstone                   string `json:"tombstone,omitempty"`
	Destroyed                   bool   `json:"destroyed"`
	Deletable                   bool   `json:"deletable"`
	Reason                      string `json:"reason"`
	Files                       int    `json:"files"`
	Bytes                       int64  `json:"bytes"`
	SharedPayloadsKept          int    `json:"shared_payloads_kept,omitempty"`
	// Classes is what apply would delete, by class (tape-seg, file-cas-chunks,
	// file-cas-roots, and the loose tape namespaces), with bytes.
	Classes map[string]TapeSweepClassCounts `json:"classes,omitempty"`
	// SnapshotChunkFiles counts the files under the computer's own
	// file-cas-chunks directory (its snapshot chunks are among them), and
	// SnapshotChunksSharedWithLiving how many of those digests a living
	// computer's snapshot root also names. A chunk file lives under one
	// computer's directory (fileCASChunkRef), so the living computer's copy is
	// a different file apply never lists; the count is the proof that shared
	// content was met and left alone.
	SnapshotChunkFiles             int `json:"snapshot_chunk_files,omitempty"`
	SnapshotChunksSharedWithLiving int `json:"snapshot_chunks_shared_with_living,omitempty"`
	// Rows is the computer's rows apply removes from the per-computer tables.
	Rows      int64 `json:"rows,omitempty"`
	NoArchive bool  `json:"no_archive,omitempty"`
}

// TapeSweepNamespaceCounts is one namespace's orphan classification.
type TapeSweepNamespaceCounts struct {
	Scanned       int    `json:"scanned"`
	Referenced    int    `json:"referenced"`
	Unrecognized  int    `json:"unrecognized"`
	InGrace       int    `json:"in_grace"`
	Eligible      int    `json:"eligible"`
	EligibleBytes int64  `json:"eligible_bytes"`
	Refused       string `json:"refused,omitempty"`
}

// TapeSweepReport is the receipt for one dry-run or apply.
type TapeSweepReport struct {
	RunID                       string   `json:"run_id"`
	Action                      string   `json:"action"`
	Mode                        string   `json:"mode"`
	Grace                       string   `json:"grace"`
	Quiet                       string   `json:"quiet,omitempty"`
	Sweeps                      []string `json:"sweeps"`
	AcceptUnrecordedForkLineage bool     `json:"accept_unrecorded_fork_lineage"`
	ManifestPath                string   `json:"manifest_path,omitempty"`
	ManifestSHA256              string   `json:"manifest_sha256,omitempty"`
	ReportPath                  string   `json:"report_path,omitempty"`
	// Failure is why an apply stopped; what it deleted before is in Apply.
	Failure     string `json:"failure,omitempty"`
	Computers   int    `json:"computers"`
	ChainEvents uint64 `json:"chain_events"`
	// ChainEventsResumed are chain rows whose references came from stored
	// progress; ChainEventsWalked are rows read from the chain this run.
	ChainEventsResumed        uint64                              `json:"chain_events_resumed"`
	ChainEventsWalked         uint64                              `json:"chain_events_walked"`
	Orphans                   map[string]TapeSweepNamespaceCounts `json:"orphans,omitempty"`
	OrphanFiles               int                                 `json:"orphan_files"`
	OrphanBytes               int64                               `json:"orphan_bytes"`
	OrphansRefused            string                              `json:"orphans_refused,omitempty"`
	DestroyedRefused          string                              `json:"destroyed_refused,omitempty"`
	DestroyedComputers        int                                 `json:"destroyed_computers"`
	DestroyedBlockedByLineage int                                 `json:"destroyed_blocked_by_fork_lineage"`
	DestroyedListed           int                                 `json:"destroyed_listed"`
	DestroyedFiles            int                                 `json:"destroyed_files"`
	DestroyedBytes            int64                               `json:"destroyed_bytes"`
	DestroyedRows             int64                               `json:"destroyed_rows"`
	DestroyedClasses          map[string]TapeSweepClassCounts     `json:"destroyed_classes,omitempty"`
	NoArchive                 bool                                `json:"no_archive,omitempty"`
	DestroyedProofs           []TapeSweepComputerProof            `json:"destroyed_proofs,omitempty"`
	// ComputerIDs is the exact list a named sweep was made for (dry run and
	// apply alike): the receipt says which computers it concerned.
	ComputerIDs []string `json:"computer_ids,omitempty"`
	// ForkLineageAcknowledgedFor is whom the operator acknowledged unrecorded
	// fork lineage for, by name; RegistryComputers is how many computers the
	// ownership registry listed when the proof was made.
	ForkLineageAcknowledgedFor []string              `json:"fork_lineage_acknowledged_for,omitempty"`
	RegistryComputers          int                   `json:"registry_computers"`
	Apply                      *TapeSweepApplyCounts `json:"apply,omitempty"`
	Warnings                   []string              `json:"warnings,omitempty"`
	StartedAt                  time.Time             `json:"started_at"`
	DurationMs                 int64                 `json:"duration_ms"`
}

// TapeSweepApplyCounts are the apply outcomes, by the GC log's op names.
type TapeSweepApplyCounts struct {
	Deleted             int      `json:"deleted"`
	BytesDeleted        int64    `json:"bytes_deleted"`
	Gone                int      `json:"gone"`
	KeptRefreshed       int      `json:"kept_refreshed"`
	KeptReferenced      int      `json:"kept_referenced"`
	KeptNotDestroyed    int      `json:"kept_not_destroyed"`
	KeptUnverified      int      `json:"kept_unverified"`
	DeferredByCap       int      `json:"deferred_by_cap"`
	Errors              int      `json:"errors"`
	ComputersTombstoned int      `json:"computers_tombstoned"`
	ComputersDeleted    int      `json:"computers_deleted"`
	ComputersSkipped    int      `json:"computers_skipped"`
	Archives            []string `json:"archives,omitempty"`
	ArchivesPruned      int      `json:"archives_pruned,omitempty"`
	// Classes is what apply deleted, by class (see TapeSweepClassCounts).
	Classes map[string]TapeSweepClassCounts `json:"classes,omitempty"`
}

// TapeSweepJob is the asynchronous run state GET returns.
type TapeSweepJob struct {
	JobID      string           `json:"job_id"`
	Action     string           `json:"action"`
	RunID      string           `json:"run_id,omitempty"`
	State      string           `json:"state"` // running | done | failed
	Phase      string           `json:"phase,omitempty"`
	Error      string           `json:"error,omitempty"`
	StartedAt  time.Time        `json:"started_at"`
	FinishedAt *time.Time       `json:"finished_at,omitempty"`
	Report     *TapeSweepReport `json:"report,omitempty"`
}

// tapeSweepState is the sweep's run lock, policy, registry and jobs. The run
// lock is not artifactGCMu: that lock also serializes the artifact GC sweep,
// and a tape classification reads every event file.
type tapeSweepState struct {
	mu       sync.Mutex
	running  bool
	policy   TapeSweepPolicy
	registry ComputerRegistry
	jobs     map[string]*TapeSweepJob
	order    []string
	// beforeDelete is a test hook run before each item's locked unlink.
	beforeDelete func(item tapeSweepItem)
	// walkViewDone is a test hook run when a chain walk that reads events
	// ends; view is nil when the computer's view could not be opened.
	walkViewDone func(computerID string, view *tapestore.SegmentView)
	// afterReferences is a test hook run after the dry-run's chain walk and
	// before the append-receipt check, to simulate live appends during the walk.
	afterReferences func()
	// beforeRowsDelete is a test hook run before a computer's rows
	// transaction; an error stands in for a crash between files and rows.
	beforeRowsDelete func(computerID string) error
	// refChunkEvents is the events per persisted reference chunk; 0 means
	// defaultTapeRefChunkEvents. Test-only.
	refChunkEvents int
	// refCompactAfter is the chunk count that triggers compaction; 0 means
	// defaultTapeRefCompactAfter. Test-only.
	refCompactAfter int
	// refCompactMaxEvents caps a merged chunk's rows; 0 means
	// defaultTapeRefCompactMaxEvents. Test-only.
	refCompactMaxEvents int
	// afterRefChunk is a test hook run after each reference chunk is
	// persisted; an error stands in for a restart at that point.
	afterRefChunk func(computerID string, to uint64) error
	// extraRefsMax caps the unique digests the extra-refs route holds and
	// answers; 0 means defaultTapeExtraRefsMax. Test-only: set before the
	// route is called and never written in production, so it is read without
	// the sweep lock.
	extraRefsMax int
	// passMu makes a scheduled pass (a dry run and the apply of its manifest,
	// repeated) one unit: a second schedule in the process never starts
	// while one holds it. A hand-started job is stopped by running instead.
	passMu sync.Mutex
	// schedForkAck, schedMaxDeletes, schedMaxBytes and schedMaxRounds are
	// test-only overrides of the scheduled pass (see tape_sweep_schedule.go).
	// Production never sets them: the schedule never acknowledges unrecorded
	// fork lineage, and uses the sweep's own caps and a fixed round bound.
	schedForkAck    bool
	schedMaxDeletes int
	schedMaxBytes   int64
	schedMaxRounds  int
	// schedAfterDry runs after each scheduled dry run (test-only).
	schedAfterDry func()
}

// SetTapeSweepPolicy records the configured policy.
func (s *Service) SetTapeSweepPolicy(policy TapeSweepPolicy) {
	if s == nil {
		return
	}
	policy.Mode = strings.TrimSpace(policy.Mode)
	switch policy.Mode {
	case ArtifactGCModeActive, ArtifactGCModeOff:
	default:
		policy.Mode = ArtifactGCModeDryRun
	}
	s.tapeSweep.mu.Lock()
	s.tapeSweep.policy = policy
	s.tapeSweep.mu.Unlock()
}

// SetComputerRegistry installs the ownership authority the destroyed proof
// needs. Without it the destroyed sweep is refused.
func (s *Service) SetComputerRegistry(registry ComputerRegistry) {
	if s == nil {
		return
	}
	s.tapeSweep.mu.Lock()
	s.tapeSweep.registry = registry
	s.tapeSweep.mu.Unlock()
}

func (s *Service) tapeSweepPolicy() (TapeSweepPolicy, ComputerRegistry) {
	s.tapeSweep.mu.Lock()
	defer s.tapeSweep.mu.Unlock()
	policy := s.tapeSweep.policy
	if policy.Mode == "" {
		policy.Mode = ArtifactGCModeDryRun
	}
	if strings.TrimSpace(policy.ArchiveDir) == "" {
		policy.ArchiveDir = filepath.Join(s.artifactsRoot, tapeSweepArchiveDirName)
	}
	return policy, s.tapeSweep.registry
}

func parseTapeSweepDuration(raw string, def time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("tape sweep: invalid duration %q", raw)
	}
	return d, nil
}

// clampTapeSweepRequest validates a request against the policy. Grace and
// quiet are clamped up to their floors, never down; apply and prune need the
// active mode; apply needs a run id and manifest hash.
func (s *Service) clampTapeSweepRequest(req TapeSweepRequest) (tapeSweepParams, error) {
	policy, _ := s.tapeSweepPolicy()
	p := tapeSweepParams{action: strings.TrimSpace(req.Action), forkAck: req.AcceptUnrecordedForkLineage, noArchive: req.NoArchive}
	if p.action == "" {
		p.action = TapeSweepActionDryRun
	}
	if policy.Mode == ArtifactGCModeOff {
		return p, errors.New("tape sweep: disabled (PLATFORM_TAPE_SWEEP_MODE=off)")
	}
	var err error
	if p.grace, err = parseTapeSweepDuration(req.Grace, TapeSweepMinGrace); err != nil {
		return p, err
	}
	if p.grace < TapeSweepMinGrace {
		p.grace = TapeSweepMinGrace
	}
	if p.quiet, err = parseTapeSweepDuration(req.Quiet, DefaultTapeSweepQuiet); err != nil {
		return p, err
	}
	if p.quiet < p.grace {
		p.quiet = p.grace
	}
	if p.pause, err = parseTapeSweepDuration(req.Pause, DefaultTapeSweepPause); err != nil {
		return p, err
	}
	if p.pause < 0 {
		p.pause = 0
	}
	p.batch = req.BatchSize
	if p.batch <= 0 || p.batch > 4096 {
		p.batch = DefaultTapeSweepBatch
	}
	// The defaults bound an unnamed run. A named run is the owner's exact list,
	// checked whole against the caps in phase one, so an explicit cap above the
	// default is honored (a larger list could never be applied otherwise).
	named := len(req.ComputerIDs) > 0
	p.maxDeletes = req.MaxDeletes
	if p.maxDeletes <= 0 || (p.maxDeletes > DefaultTapeSweepMaxDeletes && !named) {
		p.maxDeletes = DefaultTapeSweepMaxDeletes
	}
	p.maxBytes = req.MaxBytes
	if p.maxBytes <= 0 || (p.maxBytes > DefaultTapeSweepMaxBytes && !named) {
		p.maxBytes = DefaultTapeSweepMaxBytes
	}
	if len(req.Sweeps) == 0 {
		p.orphans, p.destroyed = true, true
	}
	for _, sw := range req.Sweeps {
		switch strings.TrimSpace(sw) {
		case TapeSweepOrphans:
			p.orphans = true
		case TapeSweepDestroyed:
			p.destroyed = true
		default:
			return p, fmt.Errorf("tape sweep: unknown sweep %q", sw)
		}
	}
	if len(req.ComputerIDs) > 0 {
		if p.named, err = namedTapeSweepIDs(req, p); err != nil {
			return p, err
		}
		// The acknowledgement was checked above, per computer; the rest of
		// the sweep reads it as the one flag it always did.
		p.forkAck = true
	}
	switch p.action {
	case TapeSweepActionDryRun:
	case TapeSweepActionApply:
		if policy.Mode != ArtifactGCModeActive {
			return p, errTapeSweepActiveNotConfigured
		}
		p.runID = strings.TrimSpace(req.RunID)
		p.manifestSHA = strings.ToLower(strings.TrimSpace(req.ManifestSHA256))
		if !tapeSweepRunIDRE.MatchString(p.runID) || !validHexDigest(p.manifestSHA) {
			return p, errors.New("tape sweep: apply needs the dry-run's run_id and manifest_sha256")
		}
	case TapeSweepActionUntombstone:
		p.computerID = strings.TrimSpace(req.ComputerID)
		if p.computerID == "" {
			return p, errors.New("tape sweep: untombstone needs computer_id")
		}
	case TapeSweepActionPrune:
		if policy.Mode != ArtifactGCModeActive {
			return p, errTapeSweepActiveNotConfigured
		}
		if p.olderThan, err = parseTapeSweepDuration(req.OlderThan, TapeSweepMinArchiveAge); err != nil {
			return p, err
		}
		if p.olderThan < TapeSweepMinArchiveAge {
			p.olderThan = TapeSweepMinArchiveAge
		}
	default:
		return p, fmt.Errorf("tape sweep: unknown action %q", p.action)
	}
	return p, nil
}

// namedTapeSweepIDs validates a named list: destroyed sweep only, the
// acknowledgement given, plain ids, no duplicates, a bounded count.
func namedTapeSweepIDs(req TapeSweepRequest, p tapeSweepParams) ([]string, error) {
	if p.action != TapeSweepActionDryRun && p.action != TapeSweepActionApply {
		return nil, fmt.Errorf("tape sweep: computer_ids belong to dry-run and apply, not %s", p.action)
	}
	if len(req.Sweeps) != 1 || strings.TrimSpace(req.Sweeps[0]) != TapeSweepDestroyed {
		return nil, errors.New(`tape sweep: computer_ids need sweeps ["destroyed"] alone`)
	}
	if req.AcceptUnrecordedForkLineage {
		return nil, errors.New("tape sweep: a named sweep takes accept_unrecorded_fork_lineage_for, per computer, not the global flag")
	}
	if len(req.ComputerIDs) > tapeSweepMaxNamed {
		return nil, fmt.Errorf("tape sweep: computer_ids names %d computers, the most is %d", len(req.ComputerIDs), tapeSweepMaxNamed)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(req.ComputerIDs))
	for _, raw := range req.ComputerIDs {
		id := strings.TrimSpace(raw)
		if id == "" || id != raw || !purgeIDOK(id) {
			return nil, fmt.Errorf("tape sweep: computer_ids holds %q, which is not a computer id", raw)
		}
		if seen[id] {
			return nil, fmt.Errorf("tape sweep: computer_ids names %s twice", id)
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	acked := append([]string(nil), req.AcceptUnrecordedForkLineageFor...)
	sort.Strings(acked)
	if !sameStringList(acked, out) {
		return nil, fmt.Errorf("tape sweep: accept_unrecorded_fork_lineage_for must name exactly the computers in computer_ids (%v), not %v", out, acked)
	}
	return out, nil
}

func sameStringList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// StartTapeSweep validates the request and starts it in the background. One
// run at a time; the job is read back with TapeSweepJobStatus.
func (s *Service) StartTapeSweep(req TapeSweepRequest) (TapeSweepJob, error) {
	if s == nil || s.store == nil || s.artifactsRoot == "" {
		return TapeSweepJob{}, errors.New("tape sweep: platform store and artifacts root are required")
	}
	params, err := s.clampTapeSweepRequest(req)
	if err != nil {
		return TapeSweepJob{}, err
	}
	// The route deletes only an exact, named list: an unnamed destroyed apply
	// would delete every computer the proof finds destroyed.
	if params.action == TapeSweepActionApply && params.destroyed && len(params.named) == 0 {
		return TapeSweepJob{}, errors.New("tape sweep: a destroyed apply needs computer_ids: it deletes only the computers named, never every destroyed computer")
	}
	s.tapeSweep.mu.Lock()
	if s.tapeSweep.running {
		s.tapeSweep.mu.Unlock()
		return TapeSweepJob{}, errTapeSweepBusy
	}
	s.tapeSweep.running = true
	job := &TapeSweepJob{JobID: newTapeSweepRunID(time.Now()), Action: params.action, RunID: params.runID, State: "running", StartedAt: time.Now().UTC()}
	if params.action == TapeSweepActionDryRun {
		job.RunID = job.JobID
	}
	if s.tapeSweep.jobs == nil {
		s.tapeSweep.jobs = map[string]*TapeSweepJob{}
	}
	s.tapeSweep.jobs[job.JobID] = job
	s.tapeSweep.order = append(s.tapeSweep.order, job.JobID)
	if len(s.tapeSweep.order) > 32 {
		delete(s.tapeSweep.jobs, s.tapeSweep.order[0])
		s.tapeSweep.order = s.tapeSweep.order[1:]
	}
	snapshot := *job
	s.tapeSweep.mu.Unlock()
	go func() {
		report, err := s.runTapeSweep(context.Background(), job.JobID, params)
		s.finishTapeSweepJob(job.JobID, report, err)
	}()
	return snapshot, nil
}

// RunTapeSweep runs one request synchronously (tests and the job runner).
func (s *Service) RunTapeSweep(ctx context.Context, req TapeSweepRequest) (TapeSweepReport, error) {
	params, err := s.clampTapeSweepRequest(req)
	if err != nil {
		return TapeSweepReport{}, err
	}
	s.tapeSweep.mu.Lock()
	if s.tapeSweep.running {
		s.tapeSweep.mu.Unlock()
		return TapeSweepReport{}, errTapeSweepBusy
	}
	s.tapeSweep.running = true
	s.tapeSweep.mu.Unlock()
	defer func() {
		s.tapeSweep.mu.Lock()
		s.tapeSweep.running = false
		s.tapeSweep.mu.Unlock()
	}()
	return s.runTapeSweep(ctx, newTapeSweepRunID(time.Now()), params)
}

func (s *Service) finishTapeSweepJob(jobID string, report TapeSweepReport, err error) {
	s.tapeSweep.mu.Lock()
	defer s.tapeSweep.mu.Unlock()
	s.tapeSweep.running = false
	job := s.tapeSweep.jobs[jobID]
	if job == nil {
		return
	}
	now := time.Now().UTC()
	job.FinishedAt = &now
	job.Report = &report
	job.Phase = ""
	if err != nil {
		job.State = "failed"
		job.Error = err.Error()
		return
	}
	job.State = "done"
}

func (s *Service) setTapeSweepPhase(jobID, phase string) {
	s.tapeSweep.mu.Lock()
	if job := s.tapeSweep.jobs[jobID]; job != nil {
		job.Phase = phase
	}
	s.tapeSweep.mu.Unlock()
	log.Printf("tape sweep: job=%s phase=%s", jobID, phase)
}

// TapeSweepJobStatus returns a job by id, or the latest job when id is empty.
func (s *Service) TapeSweepJobStatus(jobID string) (TapeSweepJob, bool) {
	s.tapeSweep.mu.Lock()
	defer s.tapeSweep.mu.Unlock()
	if jobID == "" && len(s.tapeSweep.order) > 0 {
		jobID = s.tapeSweep.order[len(s.tapeSweep.order)-1]
	}
	job := s.tapeSweep.jobs[jobID]
	if job == nil {
		return TapeSweepJob{}, false
	}
	return *job, true
}

func newTapeSweepRunID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "ts-" + now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

func (s *Service) runTapeSweep(ctx context.Context, jobID string, p tapeSweepParams) (TapeSweepReport, error) {
	switch p.action {
	case TapeSweepActionDryRun:
		return s.tapeSweepDryRun(ctx, jobID, p)
	case TapeSweepActionApply:
		return s.tapeSweepApply(ctx, jobID, p)
	case TapeSweepActionUntombstone:
		report := TapeSweepReport{RunID: jobID, Action: p.action, StartedAt: time.Now().UTC()}
		err := s.store.removeTapeTombstone(ctx, p.computerID)
		if err == nil {
			log.Printf("tape sweep: untombstoned computer=%s", p.computerID)
		}
		return report, err
	case TapeSweepActionPrune:
		return s.pruneTapeSweepArchives(p)
	}
	return TapeSweepReport{}, fmt.Errorf("tape sweep: unknown action %q", p.action)
}

// --- digest prefix sets --------------------------------------------------

// digestPrefixSet holds 8-byte digest prefixes, sorted. A prefix collision
// can only keep a file (a false "referenced"), never delete one, and keeps
// the full-store reference set near 8 bytes per digest.
type digestPrefixSet struct{ v []uint64 }

func digestPrefix(digest string) (uint64, bool) {
	if len(digest) != 64 || !hexDigestRE.MatchString(digest) {
		return 0, false
	}
	v, err := strconv.ParseUint(digest[:16], 16, 64)
	return v, err == nil
}

func (p *digestPrefixSet) add(digest string) {
	if v, ok := digestPrefix(digest); ok {
		p.v = append(p.v, v)
	}
}

func (p *digestPrefixSet) addAllHex(text string) {
	for _, m := range tapeHexRefs(text) {
		p.add(m)
	}
}

func (p *digestPrefixSet) seal() {
	sort.Slice(p.v, func(i, j int) bool { return p.v[i] < p.v[j] })
	out := p.v[:0]
	for i, v := range p.v {
		if i == 0 || v != p.v[i-1] {
			out = append(out, v)
		}
	}
	p.v = out
}

func (p *digestPrefixSet) has(digest string) bool {
	v, ok := digestPrefix(digest)
	if !ok {
		return false
	}
	i := sort.Search(len(p.v), func(i int) bool { return p.v[i] >= v })
	return i < len(p.v) && p.v[i] == v
}

// --- chain reading -------------------------------------------------------

type tapeHead struct {
	ComputerID string    `json:"computer_id"`
	Sequence   uint64    `json:"sequence"`
	Canonical  string    `json:"canonical_event_head"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (s *Service) tapeHeads(ctx context.Context) (map[string]tapeHead, error) {
	rows, err := s.store.db.QueryContext(ctx, `SELECT computer_id, sequence, canonical_event_head, updated_at FROM computer_event_heads`)
	if err != nil {
		return nil, fmt.Errorf("tape sweep: read heads: %w", err)
	}
	defer rows.Close()
	out := map[string]tapeHead{}
	for rows.Next() {
		var h tapeHead
		if err := rows.Scan(&h.ComputerID, &h.Sequence, &h.Canonical, &h.UpdatedAt); err != nil {
			return nil, fmt.Errorf("tape sweep: scan heads: %w", err)
		}
		out[h.ComputerID] = h
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tape sweep: iterate heads: %w", err)
	}
	return out, nil
}

// tapeReceiptsMatchSnapshot is the orphan sweep's completeness check on the
// append-receipt table, bounded by the same head snapshot the walk used. The
// walk takes minutes on a live host, so a global receipt count would never
// match: live computers append meanwhile. Instead, per computer, the receipts
// at or below the snapshot head must equal the rows the walk saw. A receipt
// above the snapshot head is allowed only when it is at or below the
// computer's current head (a live append: its files are inside the grace
// window and apply re-checks references in its delta phase). A receipt above
// the current head, or for a computer with no head row, is a leftover and
// refuses. It returns a non-empty refusal reason, or an error when the
// check itself could not run.
func (s *Service) tapeReceiptsMatchSnapshot(ctx context.Context, heads map[string]tapeHead, ids []string, walked map[string]uint64) (string, error) {
	// Highest receipt sequence per computer, read before the current heads so
	// every receipt seen here is covered by a head at least as new.
	type maxSeq struct {
		computerID string
		sequence   uint64
	}
	var maxes []maxSeq
	rows, err := s.store.db.QueryContext(ctx, `SELECT computer_id, MAX(sequence) FROM computer_event_append_receipts GROUP BY computer_id ORDER BY computer_id`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var m maxSeq
		if err := rows.Scan(&m.computerID, &m.sequence); err != nil {
			rows.Close()
			return "", err
		}
		maxes = append(maxes, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()

	for _, id := range ids {
		var bounded uint64
		if err := s.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM computer_event_append_receipts WHERE computer_id=? AND sequence<=?`, id, heads[id].Sequence).Scan(&bounded); err != nil {
			return "", err
		}
		// Rows moved to cold storage (receipt_archive.go) are still part of
		// the chain: each archive row says how many it holds, and the walk
		// counted the sequences those rows cover.
		archived, err := s.archivedReceiptRows(ctx, id, heads[id].Sequence)
		if err != nil {
			return "", err
		}
		if bounded+archived != walked[id] {
			return fmt.Sprintf("computer %s: append receipts (%d, plus %d archived) up to snapshot head sequence %d do not match the head-bounded chain (%d)", id, bounded, archived, heads[id].Sequence, walked[id]), nil
		}
	}
	for _, m := range maxes {
		snap, known := heads[m.computerID]
		if !known {
			return fmt.Sprintf("computer %s has append receipts (up to sequence %d) but no head row", m.computerID, m.sequence), nil
		}
		if m.sequence <= snap.Sequence {
			continue
		}
		var current uint64
		err := s.store.db.QueryRowContext(ctx, `SELECT sequence FROM computer_event_heads WHERE computer_id=?`, m.computerID).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if m.sequence > current {
			return fmt.Sprintf("computer %s has an append receipt at sequence %d above its current head sequence %d", m.computerID, m.sequence, current), nil
		}
	}
	return "", nil
}

func sortedHeadIDs(heads map[string]tapeHead) []string {
	ids := make([]string, 0, len(heads))
	for id := range heads {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// tapeChainRow is one append receipt's tape references.
type tapeChainRow struct {
	Sequence      uint64
	EventDigest   string
	EventPin      string
	PayloadPins   []string
	PayloadRefs   []string // every 64-hex digest the event file names
	EventReadable bool
}

// walkTapeChain visits rows from+1..to of a computer's gapless chain by
// indexed sequence point lookups (event_replay.go), reading each event file
// when readEvents is set. A gap or an unreadable row is an error: a partial
// chain must never pass for a complete one.
//
// Events are read through one tapestore view per computer walk: the directory
// is listed and the indexes validated once, and, when the walk reads at least
// tapeWalkIndexMinEvents events, the view also holds a digest index of the
// event namespace, so a read probes the one or two segments that hold the
// digest, wherever they are, and none for an absent one (the repack scatters
// a chain across segments by digest byte). The rows are the ones the
// per-event Reader.Read gave. A computer whose view cannot be opened is
// walked with the per-event reads.
func (s *Service) walkTapeChain(ctx context.Context, computerID string, from, to uint64, readEvents bool, visit func(tapeChainRow) error) error {
	var wv *tapeWalkView
	if readEvents {
		var events uint64
		if to > from {
			events = to - from
		}
		wv = s.openTapeWalkView(computerID, events)
		defer wv.finish(from, to)
	}
	skipped, err := s.walkTapeChainWith(ctx, wv, computerID, from, to, readEvents, visit)
	if err != nil {
		return err
	}
	// A caller of this walk reads every row of the range (the destroyed
	// listing, the apply pass's delta); rows in cold storage were not read, so
	// the walk does not pass quietly (receipt_archive.go): the receipts are
	// rehydrated first.
	if skipped > 0 {
		return fmt.Errorf("tape sweep: chain %s (%d,%d]: %d archived append receipts were not walked; rehydrate them first (choir-cold-tier rehydrate-receipts)", computerID, from, to, skipped)
	}
	return nil
}

// tapeWalkIndexMinEvents is the walk length from which the view builds its
// digest index: building it reads every sealed index file once (about the
// cost of probing a few hundred scattered events), so a short walk (the
// apply pass's delta) does not.
var tapeWalkIndexMinEvents uint64 = 1000

// tapeWalkView is the view of one computer shared by the chunks of one walk.
// A nil *tapeWalkView, or one without a view, reads events one by one.
type tapeWalkView struct {
	s    *Service
	id   string
	view *tapestore.SegmentView
}

func (s *Service) openTapeWalkView(computerID string, events uint64) *tapeWalkView {
	var v *tapestore.SegmentView
	var err error
	if events >= tapeWalkIndexMinEvents {
		v, err = s.tapeReader().OpenIndexedView(computerID, tapestore.NSEvent)
	} else {
		v, err = s.tapeReader().OpenView(computerID)
	}
	if err != nil {
		log.Printf("tape sweep: computer %s: segment view not opened, reading events one by one: %v", computerID, err)
		v = nil
	}
	return &tapeWalkView{s: s, id: computerID, view: v}
}

// finish reports what the walk cost. A view holds no open files, so there is
// nothing to close.
func (w *tapeWalkView) finish(from, to uint64) {
	if w == nil {
		return
	}
	if v := w.view; v != nil {
		log.Printf("tape sweep: computer %s walk (%d,%d]: %d segments, %d probes (%d sealed), %d reloads, %d reader fallbacks, %d absent or legacy-only reads (%d listings skipped), digest index %d entries (%d bytes)", w.id, from, to, v.Segments(), v.Probes(), v.SealedProbes(), v.Reloads(), v.Fallbacks(), v.Absent(), v.ListingsSkipped(), v.IndexEntries(), v.IndexBytes())
	}
	if w.s.tapeSweep.walkViewDone != nil {
		w.s.tapeSweep.walkViewDone(w.id, w.view)
	}
}

// walkTapeChainWith is walkTapeChain over a shared view. It also returns how
// many sequences of (from, to] it did not visit because a
// computer_event_receipt_archives row covers them (receipt_archive.go): the
// rows were moved to cold storage whole, so their absence is not a gap, and
// their references are not seen by this walk (the caller decides what that
// means). A sequence absent from the table and covered by no archive row is
// still a gap, and an archive row may cover no more absent sequences than the
// rows it holds.
func (s *Service) walkTapeChainWith(ctx context.Context, wv *tapeWalkView, computerID string, from, to uint64, readEvents bool, visit func(tapeChainRow) error) (uint64, error) {
	var view *tapestore.SegmentView
	if wv != nil {
		view = wv.view
	}
	cover := &receiptArchiveCover{s: s, computerID: computerID, from: from, to: to}
	for start := from + 1; start <= to; start += tapeSweepSeqChunk {
		end := min(to, start+tapeSweepSeqChunk-1)
		args := []any{computerID}
		for seq := start; seq <= end; seq++ {
			args = append(args, seq)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)-1), ",")
		rows, err := s.store.db.QueryContext(ctx, `SELECT `+appendReceiptRowColumns+` FROM computer_event_append_receipts WHERE computer_id=? AND sequence IN (`+placeholders+`) ORDER BY sequence`, args...)
		if err != nil {
			return cover.skipped, fmt.Errorf("tape sweep: chain %s: %w", computerID, err)
		}
		expected := start
		var batch []tapeChainRow
		for rows.Next() {
			var row tapeChainRow
			stored, rawReceipt, err := scanExpandedAppendReceipt(rows)
			if err != nil {
				rows.Close()
				return cover.skipped, fmt.Errorf("tape sweep: chain %s: %w", computerID, err)
			}
			row.Sequence, row.EventDigest, row.EventPin = stored.Sequence, stored.EventDigest, stored.EventPinReceiptDigest
			if row.Sequence < expected {
				rows.Close()
				return cover.skipped, fmt.Errorf("tape sweep: chain %s: gap at sequence %d", computerID, expected)
			}
			// Sequences below this row that the table does not hold must be
			// archived ones; anything else is a gap.
			for ; expected < row.Sequence; expected++ {
				if err := cover.skip(ctx, expected); err != nil {
					rows.Close()
					return cover.skipped, err
				}
			}
			expected++
			var receipt computerevent.Receipt
			if err := json.Unmarshal(rawReceipt, &receipt); err != nil {
				rows.Close()
				return cover.skipped, fmt.Errorf("tape sweep: chain %s sequence %d: decode receipt: %w", computerID, row.Sequence, err)
			}
			if pins, ok := receiptPinDigests(receipt.KindFields); ok && len(pins) > 1 {
				row.PayloadPins = hex64RE.FindAllString(strings.Join(pins[1:], " "), -1)
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return cover.skipped, fmt.Errorf("tape sweep: chain %s: %w", computerID, err)
		}
		rows.Close()
		for ; expected <= end; expected++ {
			if err := cover.skip(ctx, expected); err != nil {
				return cover.skipped, err
			}
		}
		for _, row := range batch {
			if readEvents {
				// Segment first, legacy second. A corrupt segment is not
				// "unreadable, no references": it stops the walk, so no
				// caller can read it as an empty reference set.
				var raw []byte
				var err error
				if view != nil {
					raw, _, err = view.ReadObject(tapestore.NSEvent, row.EventDigest)
				} else {
					raw, _, err = s.tapeReader().Read(computerID, tapestore.NSEvent, row.EventDigest)
				}
				if errors.Is(err, tapestore.ErrCorrupt) {
					return cover.skipped, fmt.Errorf("tape sweep: chain %s sequence %d: %w", computerID, row.Sequence, err)
				}
				if err == nil && computerevent.DigestBytes(raw) == row.EventDigest {
					row.EventReadable = true
					row.PayloadRefs = hex64RE.FindAllString(string(raw), -1)
				}
			}
			if err := visit(row); err != nil {
				return cover.skipped, err
			}
		}
	}
	return cover.skipped, nil
}

// tapeExtraRefQueries are the non-chain records that may name a tape digest.
// Every 64-hex substring counts as a reference (over-retention is safe).
var tapeExtraRefQueries = []string{
	`SELECT closure_json FROM computer_version_code_closures`,
	`SELECT program_json FROM computer_version_artifact_programs`,
	`SELECT checkpoint_json FROM computer_checkpoints`,
	`SELECT receipt_json FROM computer_checkpoints`,
	`SELECT certificate_json FROM computer_route_projection_certificates`,
}

// tapeHexRefs is the one extraction of digests from a database value: every
// 64-hex substring counts as a reference. The sweep's live set, the apply
// pass's delta and the extra-refs route all call it, so the route lists
// exactly what the sweep keeps.
func tapeHexRefs(text string) []string {
	return hex64RE.FindAllString(text, -1)
}

func (s *Service) tapeExtraRefs(ctx context.Context, add func(string)) error {
	for _, q := range tapeExtraRefQueries {
		if err := scanStrings(ctx, s.store.db, q, add); err != nil {
			return fmt.Errorf("tape sweep: extra refs (%s): %w", q, err)
		}
	}
	return nil
}

// tapeSweepFileName maps a namespace entry name to its digest; ok is false
// for a name the sweep does not recognize (never deleted).
func tapeSweepFileName(ns, name string) (string, bool) {
	if ns == tapeNSReceipt {
		if !strings.HasSuffix(name, ".json") {
			return "", false
		}
		name = strings.TrimSuffix(name, ".json")
	}
	if len(name) != 64 || !hexDigestRE.MatchString(name) {
		return "", false
	}
	return name, true
}

func tapeSweepRel(ns, digest string) string {
	if ns == tapeNSReceipt {
		return "sha256/" + ns + "/" + digest + ".json"
	}
	return "sha256/" + ns + "/" + digest
}

// --- manifest ------------------------------------------------------------

type tapeSweepManifestHeader struct {
	Kind                        string   `json:"kind"` // header
	RunID                       string   `json:"run_id"`
	CreatedAt                   string   `json:"created_at"`
	Grace                       string   `json:"grace"`
	Quiet                       string   `json:"quiet"`
	Sweeps                      []string `json:"sweeps"`
	AcceptUnrecordedForkLineage bool     `json:"accept_unrecorded_fork_lineage"`
	NoArchive                   bool     `json:"no_archive,omitempty"`
	// Computers is the named list, sorted; absent for an unnamed sweep.
	Computers []string `json:"computers,omitempty"`
	// ForkLineageAcknowledgedFor is whom the operator named for the fork
	// lineage acknowledgement (always the same ids as Computers).
	ForkLineageAcknowledgedFor []string            `json:"fork_lineage_acknowledged_for,omitempty"`
	Heads                      map[string]tapeHead `json:"heads"`
}

type tapeSweepItem struct {
	Kind      string `json:"kind"` // item
	Sweep     string `json:"sweep"`
	Computer  string `json:"computer,omitempty"`
	Sequence  uint64 `json:"sequence,omitempty"`
	Namespace string `json:"ns"`
	Digest    string `json:"digest"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	MTime     string `json:"mtime"`
	Reason    string `json:"reason"`
}

type tapeSweepManifestComputer struct {
	Kind  string                 `json:"kind"` // computer
	Proof TapeSweepComputerProof `json:"proof"`
}

func (s *Service) tapeSweepLogDir() string {
	return filepath.Join(s.artifactsRoot, artifactGCLogDir)
}

func (s *Service) tapeSweepManifestPath(runID string) string {
	return filepath.Join(s.tapeSweepLogDir(), "tape-sweep-"+runID+".manifest.jsonl")
}

type manifestWriter struct {
	file   *os.File
	buf    *bufio.Writer
	hash   io.Writer
	digest func() string
}

func newManifestWriter(path string) (*manifestWriter, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	return &manifestWriter{file: f, buf: bufio.NewWriterSize(io.MultiWriter(f, h), 1<<16), hash: h, digest: func() string { return hex.EncodeToString(h.Sum(nil)) }}, nil
}

func (w *manifestWriter) line(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.buf.Write(append(b, '\n'))
	return err
}

func (w *manifestWriter) close() (string, error) {
	if err := w.buf.Flush(); err != nil {
		w.file.Close()
		return "", err
	}
	if err := w.file.Sync(); err != nil {
		w.file.Close()
		return "", err
	}
	if err := w.file.Close(); err != nil {
		return "", err
	}
	return w.digest(), nil
}

func writeJSONFileSync(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- dry-run -------------------------------------------------------------

// tapeSweepDryRun classifies the tape and writes the manifest. Nothing is
// deleted.
func (s *Service) tapeSweepDryRun(ctx context.Context, jobID string, p tapeSweepParams) (TapeSweepReport, error) {
	started := time.Now()
	policy, registry := s.tapeSweepPolicy()
	report := TapeSweepReport{RunID: jobID, Action: p.action, Mode: policy.Mode, Grace: p.grace.String(), Quiet: p.quiet.String(), AcceptUnrecordedForkLineage: p.forkAck, NoArchive: p.noArchive, ComputerIDs: p.named, ForkLineageAcknowledgedFor: p.named, Orphans: map[string]TapeSweepNamespaceCounts{}, StartedAt: started.UTC()}
	if p.orphans {
		report.Sweeps = append(report.Sweeps, TapeSweepOrphans)
	}
	if p.destroyed {
		report.Sweeps = append(report.Sweeps, TapeSweepDestroyed)
	}
	defer func() { report.DurationMs = time.Since(started).Milliseconds() }()
	cutoff := started.Add(-p.grace)

	s.setTapeSweepPhase(jobID, "heads")
	heads, err := s.tapeHeads(ctx)
	if err != nil {
		return report, err
	}
	report.Computers = len(heads)
	ids := sortedHeadIDs(heads)
	if err := s.store.loadTapeTombstones(ctx); err != nil {
		return report, err
	}

	// Destroyed proof, per computer. Any registry or route failure refuses
	// the whole destroyed sweep (fail closed); the orphan sweep still runs,
	// with every computer's references in its set.
	proofs := map[string]*TapeSweepComputerProof{}
	if p.destroyed {
		s.setTapeSweepPhase(jobID, "destroyed-proof")
		proofs, report.RegistryComputers, err = s.tapeDestroyedProofs(ctx, registry, heads, ids, started, p)
		if err != nil {
			report.DestroyedRefused = err.Error()
			report.Warnings = append(report.Warnings, "destroyed sweep refused: "+err.Error())
			proofs = map[string]*TapeSweepComputerProof{}
		}
	}
	deletable := func(id string) bool { pr := proofs[id]; return pr != nil && pr.Deletable }
	// A named sweep fails loudly, before it reads any chain: every named
	// computer must have a head here and a proof that says it can be deleted.
	if err := namedTapeSweepRefusal(p.named, heads, proofs, report.DestroyedRefused); err != nil {
		return report, err
	}

	// Reference sets. live holds every reference of every computer that is
	// not deletable plus every extra record; doomed holds the deletable
	// computers' references. Orphans are named by neither; a deletable
	// computer's payload is kept when live also names it.
	s.setTapeSweepPhase(jobID, "references")
	var live, doomed digestPrefixSet
	orphansIncomplete := ""
	// livingUnreadable is the first thing about a computer that is not being
	// deleted that the sweep could not read: its payload references are then
	// missing from the live set, so no destroyed computer's payload is safe to
	// delete (fail closed).
	livingUnreadable := ""
	walkedRows := map[string]uint64{}
	tombstoned := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		h := heads[id]
		report.ChainEvents += h.Sequence
		set := &live
		if deletable(id) {
			set = &doomed
		}
		tomb, hasTomb, err := s.store.TapeTombstone(ctx, id)
		if err != nil {
			return report, err
		}
		// A tombstoned computer's event files may be gone: its payload refs
		// are unknown, so an unfinished one refuses the payload sweep.
		// A computer this run does not delete is read as a living one even
		// when it has a tombstone: its event files are read, and an event
		// that cannot be read refuses the destroyed sweep. A cached reference
		// chunk counts only when it was made with event reads.
		readEvents := !hasTomb || !deletable(id)
		purged := false
		if hasTomb {
			tombstoned++
			if purged, err = s.tapeChainPurged(ctx, id); err != nil {
				return report, err
			}
			if tomb.Status != tapeTombstoneDeleted && !deletable(id) && !purged {
				orphansIncomplete = fmt.Sprintf("computer %s has an unfinished tape deletion (tombstone %s)", id, tomb.Status)
			}
		}
		if purged {
			// Its append receipts were purged with it: there is no chain to
			// walk and nothing of it to reference (not a gap).
			continue
		}
		walk, err := s.walkTapeRefs(ctx, id, h.Sequence, readEvents || deletable(id), readEvents, set, func(row tapeChainRow) {
			if orphansIncomplete == "" {
				orphansIncomplete = fmt.Sprintf("event %s (computer %s sequence %d) is unreadable; its payload references are unknown", row.EventDigest, id, row.Sequence)
			}
			if !deletable(id) && livingUnreadable == "" {
				livingUnreadable = fmt.Sprintf("event %s (computer %s sequence %d) is unreadable; its payload references are unknown", row.EventDigest, id, row.Sequence)
			}
		})
		walkedRows[id] = walk.Resumed + walk.Walked + walk.Skipped
		if walk.Skipped > 0 {
			// The walk passed over append receipts that sit in cold storage:
			// it cannot see the files their events name, and a live file must
			// never be listed as an orphan because its only reference was not
			// read. Orphan deletion refuses until the archive is rehydrated;
			// a resumed walk, whose stored chunks already hold those
			// references, never lands here.
			reason := fmt.Sprintf("computer %s: %d archived append receipts were not walked; the references of their events are unknown until they are rehydrated (choir-cold-tier rehydrate-receipts)", id, walk.Skipped)
			if report.OrphansRefused == "" {
				report.OrphansRefused = reason
			}
			report.Warnings = append(report.Warnings, reason)
			// A payload a destroyed computer shares with this one may be
			// named only by an archived receipt of this one: the live set is
			// incomplete, so no destroyed computer's payload is safe to
			// delete (the same refusal as an unreadable living chain).
			if !deletable(id) && livingUnreadable == "" {
				livingUnreadable = reason
			}
		}
		report.ChainEventsResumed += walk.Resumed
		report.ChainEventsWalked += walk.Walked
		var persistErr *tapeRefPersistError
		if errors.As(err, &persistErr) || ctx.Err() != nil {
			return report, err
		}
		if err != nil {
			if !deletable(id) && livingUnreadable == "" {
				livingUnreadable = "computer " + id + " chain is unreadable: " + err.Error()
			}
			report.OrphansRefused = err.Error()
			report.Warnings = append(report.Warnings, err.Error())
			if pr := proofs[id]; pr != nil && pr.Deletable {
				pr.Deletable, pr.Reason = false, "chain unreadable: "+err.Error()
			}
		}
	}
	if hook := s.tapeSweep.afterReferences; hook != nil {
		hook()
	}
	// Keep the first refusal: a chain that failed to read already says why
	// the counts differ.
	if refusal, err := s.tapeReceiptsMatchSnapshot(ctx, heads, ids, walkedRows); err != nil {
		report.OrphansRefused = "count append receipts: " + err.Error()
		if livingUnreadable == "" {
			livingUnreadable = "the append receipts could not be matched to the chains: unreadable: " + err.Error()
		}
	} else if refusal != "" {
		if report.OrphansRefused == "" {
			report.OrphansRefused = refusal
		}
		if livingUnreadable == "" {
			livingUnreadable = "the append receipts do not match the chains (unreadable): " + refusal
		}
	}
	extraErr := s.tapeExtraRefs(ctx, func(text string) { live.addAllHex(text) })
	if extraErr != nil {
		report.OrphansRefused = extraErr.Error()
		if p.destroyed && report.DestroyedRefused == "" {
			report.DestroyedRefused = extraErr.Error()
			for _, pr := range proofs {
				pr.Deletable = false
			}
		}
	}
	if p.destroyed && livingUnreadable != "" && report.DestroyedRefused == "" {
		report.DestroyedRefused = livingUnreadable
		report.Warnings = append(report.Warnings, "destroyed sweep refused: "+livingUnreadable)
		for _, pr := range proofs {
			pr.Deletable = false
		}
	}
	// A named sweep that cannot do what it was told fails, before a manifest
	// exists, never as an empty one with a hash.
	if len(p.named) > 0 && report.DestroyedRefused != "" {
		return report, fmt.Errorf("tape sweep: named sweep refused: %s", report.DestroyedRefused)
	}
	live.seal()
	doomed.seal()

	// Manifest.
	if err := os.MkdirAll(s.tapeSweepLogDir(), 0o700); err != nil {
		return report, fmt.Errorf("tape sweep: log dir: %w", err)
	}
	manifestPath := s.tapeSweepManifestPath(jobID)
	mw, err := newManifestWriter(manifestPath)
	if err != nil {
		return report, fmt.Errorf("tape sweep: manifest: %w", err)
	}
	header := tapeSweepManifestHeader{Kind: "header", RunID: jobID, CreatedAt: started.UTC().Format(time.RFC3339Nano), Grace: p.grace.String(), Quiet: p.quiet.String(), Sweeps: report.Sweeps, AcceptUnrecordedForkLineage: p.forkAck, NoArchive: p.noArchive, Computers: p.named, ForkLineageAcknowledgedFor: p.named, Heads: heads}
	if err := mw.line(header); err != nil {
		mw.close()
		return report, err
	}

	// Destroyed items, per deletable computer: payloads, receipts, events.
	if p.destroyed && report.DestroyedRefused == "" {
		s.setTapeSweepPhase(jobID, "destroyed-items")
		listedPayloads := map[string]bool{}
		chunkDigests := map[string][]string{} // each listed computer's file-cas-chunks digests
		for _, id := range ids {
			pr := proofs[id]
			if pr == nil {
				continue
			}
			if pr.Destroyed {
				report.DestroyedComputers++
			}
			if pr.Destroyed && !pr.Deletable && pr.Reason == "fork lineage unrecorded; not acknowledged" {
				report.DestroyedBlockedByLineage++
			}
			if !pr.Deletable {
				continue
			}
			items, shared, err := s.tapeDestroyedItems(ctx, id, heads[id], &live, listedPayloads, cutoff)
			if err != nil {
				pr.Deletable, pr.Reason = false, err.Error()
				report.Warnings = append(report.Warnings, err.Error())
				continue
			}
			purgeItems, purgeDirs, purgeRows, err := s.tapePurgeListing(ctx, id, cutoff)
			if err != nil {
				pr.Deletable, pr.Reason = false, err.Error()
				report.Warnings = append(report.Warnings, err.Error())
				continue
			}
			items = append(items, purgeItems...)
			if len(items) == 0 && len(purgeRows) == 0 && pr.Tombstone == tapeTombstoneDeleted {
				pr.Deletable, pr.Reason = false, "already deleted"
				continue
			}
			pr.SharedPayloadsKept = shared
			pr.NoArchive = p.noArchive
			for _, it := range items {
				pr.Files++
				pr.Bytes += it.Size
				pr.Classes = addClass(pr.Classes, it.Namespace, 1, it.Size, 0)
				report.DestroyedClasses = addClass(report.DestroyedClasses, it.Namespace, 1, it.Size, 0)
				if it.Namespace == tapeNSFileCASChunks {
					pr.SnapshotChunkFiles++
					chunkDigests[id] = append(chunkDigests[id], it.Digest)
				}
			}
			tables := make([]string, 0, len(purgeRows))
			for table, n := range purgeRows {
				pr.Rows += n
				tables = append(tables, table)
				report.DestroyedClasses = addClass(report.DestroyedClasses, "rows:"+table, 0, 0, n)
			}
			sort.Strings(tables)
			if err := mw.line(tapeSweepManifestComputer{Kind: "computer", Proof: *pr}); err != nil {
				mw.close()
				return report, err
			}
			for _, it := range items {
				if err := mw.line(it); err != nil {
					mw.close()
					return report, err
				}
			}
			for _, d := range purgeDirs {
				if err := mw.line(tapeSweepDirLine{Kind: "dir", Computer: id, Path: d}); err != nil {
					mw.close()
					return report, err
				}
			}
			for _, table := range tables {
				if err := mw.line(tapeSweepRowsLine{Kind: "rows", Computer: id, Table: table, Count: purgeRows[table]}); err != nil {
					mw.close()
					return report, err
				}
			}
			report.DestroyedListed++
			report.DestroyedFiles += pr.Files
			report.DestroyedBytes += pr.Bytes
			report.DestroyedRows += pr.Rows
		}
		for _, id := range ids {
			if pr := proofs[id]; pr != nil && pr.Destroyed && (len(p.named) == 0 || slices.Contains(p.named, id)) {
				report.DestroyedProofs = append(report.DestroyedProofs, *pr)
			}
		}
		// What the doomed computers' snapshot chunks may share with something
		// that is not being deleted in this run: any such digest refuses the
		// run (the files are per computer, but a refusal costs one more dry
		// run and a miss costs a living computer's snapshot).
		var listedIDs []string
		for _, id := range ids {
			if pr := proofs[id]; pr != nil && pr.Deletable {
				listedIDs = append(listedIDs, id)
			}
		}
		if len(chunkDigests) > 0 {
			living, err := s.livingChunkDigests(ctx, listedIDs)
			if err != nil {
				mw.close()
				return report, err
			}
			for _, id := range listedIDs {
				n := 0
				for _, d := range chunkDigests[id] {
					if living[d] {
						n++
					}
				}
				proofs[id].SnapshotChunksSharedWithLiving = n
				if n > 0 {
					mw.close()
					return report, fmt.Errorf("tape sweep: computer %s: %d snapshot chunk digests are also named by a snapshot, an in-flight snapshot registration or a file root of a computer this run does not delete; nothing was listed", id, n)
				}
			}
		}
		// A computer can stop being deletable while its files are listed (an
		// unreadable chain, a stray entry): a named sweep does not go on
		// without it. One already deleted is nothing left to do, not a refusal.
		for _, id := range p.named {
			if pr := proofs[id]; pr != nil && !pr.Deletable && pr.Reason != "already deleted" {
				mw.close()
				return report, fmt.Errorf("tape sweep: named computer %s cannot be deleted: %s", id, pr.Reason)
			}
		}
	}

	// Orphan items.
	if p.orphans {
		if report.OrphansRefused != "" {
			report.Warnings = append(report.Warnings, "orphan sweep refused: "+report.OrphansRefused)
		} else {
			s.setTapeSweepPhase(jobID, "orphan-items")
			for _, ns := range tapeNamespaces {
				counts := TapeSweepNamespaceCounts{}
				if ns == tapeNSPayload && orphansIncomplete != "" {
					counts.Refused = orphansIncomplete
					report.Orphans[ns] = counts
					report.Warnings = append(report.Warnings, "orphan payload sweep refused: "+orphansIncomplete)
					continue
				}
				err := s.tapeOrphanItems(ctx, ns, &live, &doomed, cutoff, &counts, func(it tapeSweepItem) error {
					report.OrphanFiles++
					report.OrphanBytes += it.Size
					return mw.line(it)
				})
				report.Orphans[ns] = counts
				if err != nil {
					mw.close()
					return report, err
				}
			}
		}
	}
	digest, err := mw.close()
	if err != nil {
		return report, fmt.Errorf("tape sweep: manifest: %w", err)
	}
	if err := os.WriteFile(manifestPath+".sha256", []byte(digest+"  "+filepath.Base(manifestPath)+"\n"), 0o600); err != nil {
		return report, err
	}
	report.ManifestPath, report.ManifestSHA256 = manifestPath, digest
	report.ReportPath = filepath.Join(s.tapeSweepLogDir(), "tape-sweep-"+jobID+".report.json")
	report.DurationMs = time.Since(started).Milliseconds()
	if err := writeJSONFileSync(report.ReportPath, report); err != nil {
		return report, err
	}
	log.Printf("tape sweep: dry-run run=%s manifest_sha256=%s computers=%d destroyed=%d listed=%d blocked_by_fork_lineage=%d destroyed_files=%d destroyed_bytes=%d orphan_files=%d orphan_bytes=%d tombstoned=%d warnings=%d",
		jobID, digest, report.Computers, report.DestroyedComputers, report.DestroyedListed, report.DestroyedBlockedByLineage, report.DestroyedFiles, report.DestroyedBytes, report.OrphanFiles, report.OrphanBytes, tombstoned, len(report.Warnings))
	return report, nil
}

// namedTapeSweepRefusal is the dry run's refusal of a named list: an id with
// no head, or whose proof is not deletable, names itself and the reason.
func namedTapeSweepRefusal(named []string, heads map[string]tapeHead, proofs map[string]*TapeSweepComputerProof, destroyedRefused string) error {
	for _, id := range named {
		if _, ok := heads[id]; !ok {
			return fmt.Errorf("tape sweep: named computer %s has no head on this host; nothing was listed", id)
		}
		if destroyedRefused != "" {
			return fmt.Errorf("tape sweep: named computer %s: the destroyed proof was refused: %s", id, destroyedRefused)
		}
		pr := proofs[id]
		if pr == nil {
			return fmt.Errorf("tape sweep: named computer %s has no destroyed proof", id)
		}
		if !pr.Deletable && pr.Reason != "already deleted" {
			return fmt.Errorf("tape sweep: named computer %s cannot be deleted: %s", id, pr.Reason)
		}
	}
	return nil
}

// livingChunkDigests is every chunk digest that something not deleted in this
// run names: the snapshot roots of every computer outside doomed, the
// registrations in flight (snapshotPending), and the file-root manifests of
// every computer outside doomed (any 64-hex string in them counts). A failure
// to read any of these is an error: the sweep does not guess.
func (s *Service) livingChunkDigests(ctx context.Context, doomed []string) (map[string]bool, error) {
	return s.livingChunkDigestsWith(ctx, doomed, true)
}

// livingChunkDigestsWith reads the snapshot-root rows and the registrations in
// flight always, and the file-root manifests on disk only when withFiles: the
// disk walk is slow and not behind the tombstone gate, so the apply does it
// before taking the gate and repeats only the rows under it.
func (s *Service) livingChunkDigestsWith(ctx context.Context, doomed []string, withFiles bool) (map[string]bool, error) {
	gone := map[string]bool{}
	for _, id := range doomed {
		gone[id] = true
	}
	out := map[string]bool{}
	rows, err := s.store.db.QueryContext(ctx, `SELECT computer_id, chunks FROM computer_snapshot_roots`)
	if err != nil {
		return nil, fmt.Errorf("tape sweep: snapshot roots: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, err
		}
		if gone[id] {
			continue
		}
		var chunks []string
		if err := json.Unmarshal([]byte(encoded), &chunks); err != nil {
			return nil, fmt.Errorf("tape sweep: snapshot root of %s is unreadable: %w", id, err)
		}
		for _, c := range chunks {
			out[c] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, key := range s.store.snapshotPending.keys() {
		if id, digest, ok := strings.Cut(key, "/"); ok && !gone[id] {
			out[digest] = true
		}
	}
	if !withFiles {
		return out, nil
	}
	rootsDir := filepath.Join(s.artifactsRoot, "sha256", tapeNSFileCASRoots)
	computers, err := os.ReadDir(rootsDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("tape sweep: file roots: %w", err)
	}
	for _, c := range computers {
		if !c.IsDir() || gone[c.Name()] {
			continue
		}
		err := filepath.WalkDir(filepath.Join(rootsDir, c.Name()), func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				return nil
			}
			body, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			for _, h := range tapeHexRefs(string(body)) {
				out[h] = true
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("tape sweep: file roots of %s: %w", c.Name(), err)
		}
	}
	return out, nil
}

// tapeDestroyedProofs evaluates the destroyed proof for every head. It fails
// (refusing the destroyed sweep) when the registry is missing or any registry
// or route query fails.
func (s *Service) tapeDestroyedProofs(ctx context.Context, registry ComputerRegistry, heads map[string]tapeHead, ids []string, now time.Time, p tapeSweepParams) (map[string]*TapeSweepComputerProof, int, error) {
	if registry == nil {
		return nil, 0, errors.New("computer registry (vmctl) is not configured")
	}
	listed, err := registry.ListComputerIDs(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("registry list: %w", err)
	}
	if reason := registryRefusal(listed, heads); reason != "" {
		return nil, len(listed), errors.New(reason)
	}
	pendingOps, err := s.computersWithPendingLifecycleOps(ctx)
	if err != nil {
		return nil, len(listed), err
	}
	inList := map[string]bool{}
	for _, id := range listed {
		inList[strings.TrimSpace(id)] = true
	}
	routed, err := s.tapeRoutedComputers(ctx)
	if err != nil {
		return nil, len(listed), err
	}
	out := map[string]*TapeSweepComputerProof{}
	for _, id := range ids {
		h := heads[id]
		pr := &TapeSweepComputerProof{ComputerID: id, HeadSequence: h.Sequence, CanonicalEventHead: h.Canonical, HeadUpdatedAt: h.UpdatedAt.UTC().Format(time.RFC3339Nano), InRegistryList: inList[id], HasRoute: routed[id], ForkLineage: "unrecorded", AcceptUnrecordedForkLineage: p.forkAck}
		pr.Quiet = !h.UpdatedAt.IsZero() && now.Sub(h.UpdatedAt) >= p.quiet
		if t, ok, err := s.store.TapeTombstone(ctx, id); err != nil {
			return nil, len(listed), err
		} else if ok {
			pr.Tombstone = t.Status
		}
		out[id] = pr
		switch {
		case tapeSweepProtected(id) != nil:
			pr.Reason = "protected computer: hard refusal list"
			continue
		case pr.InRegistryList:
			pr.Reason = "in registry list"
			continue
		case pr.HasRoute:
			pr.Reason = "has route slot"
			continue
		case pendingOps[id]:
			pr.Reason = "a lifecycle operation is pending"
			continue
		}
		found, err := registry.LookupComputer(ctx, id)
		if err != nil {
			return nil, len(listed), fmt.Errorf("registry lookup %s: %w", id, err)
		}
		if found {
			pr.OwnershipLookup, pr.Reason = "found", "ownership record exists"
			continue
		}
		pr.OwnershipLookup = "not_found"
		if !pr.Quiet {
			pr.Reason = "head moved within the quiet window"
			continue
		}
		pr.Destroyed = true
		if !p.forkAck {
			pr.Reason = "fork lineage unrecorded; not acknowledged"
			if pr.Tombstone == tapeTombstoneDeleted {
				pr.Reason = "already deleted"
			}
			continue
		}
		// A tombstone in status deleted may still have rows or directories
		// to purge (a computer deleted before the purge existed): the
		// listing stage decides, and reports "already deleted" when nothing
		// remains.
		pr.Deletable, pr.Reason = true, "destroyed: no ownership, not listed, no route, quiet; fork lineage unrecorded (acknowledged)"
		if len(p.named) > 0 && !slices.Contains(p.named, id) {
			pr.Deletable, pr.Reason = false, "not named in this run"
		}
	}
	return out, len(listed), nil
}

// registryRefusal is the fail-closed reading of the ownership registry: a
// registry that lists nobody while event heads exist, or that does not list a
// protected computer that has a head, is missing, empty or stale, and "not in
// the registry" then proves nothing.
func registryRefusal(listed []string, heads map[string]tapeHead) string {
	if len(heads) > 0 && len(listed) == 0 {
		return "the ownership registry lists no computer while event heads exist; it is missing, empty or stale, so no computer is proven unowned"
	}
	in := map[string]bool{}
	for _, id := range listed {
		in[strings.TrimSpace(id)] = true
	}
	for id := range heads {
		if tapeSweepProtected(id) != nil && !in[id] {
			return fmt.Sprintf("the ownership registry does not list protected computer %s, which has a head; it is stale or incomplete", id)
		}
	}
	return ""
}

// computersWithPendingLifecycleOps is the computers with an open lifecycle
// operation (a restore, resume or replace in flight): never deletable.
func (s *Service) computersWithPendingLifecycleOps(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	if err := scanStrings(ctx, s.store.db, `SELECT DISTINCT computer_id FROM computer_lifecycle_operations WHERE status='pending'`, func(id string) { out[strings.TrimSpace(id)] = true }); err != nil {
		return nil, fmt.Errorf("pending lifecycle operations: %w", err)
	}
	return out, nil
}

// computerIDForRouteSlot is the id of the computer a route slot realizes.
// A route slot is computer:<owner>:<desktop> (routeledger.RouteSlotID, made at
// every caller from the owner and the desktop); the computer's id is made from
// that pair the way vmctl makes it (stableComputerID), not read from the slot.
// Reading the slot's third segment as the computer id, as this file once did,
// made the guard test the desktop's name ("primary") and never refuse.
func computerIDForRouteSlot(owner, desktop string) string {
	desktop = strings.TrimSpace(desktop)
	if desktop == "" {
		desktop = "primary"
	}
	return "computer-" + computerevent.DigestBytes([]byte(strings.TrimSpace(owner) + "\x00" + desktop))[:32]
}

// tapeRoutedComputers returns every computer with a route slot. An unparseable
// slot id fails closed.
func (s *Service) tapeRoutedComputers(ctx context.Context) (map[string]bool, error) {
	routed := map[string]bool{}
	var bad string
	err := scanStrings(ctx, s.store.db, `SELECT route_slot_id FROM computer_version_route_slots`, func(slot string) {
		parts := strings.Split(slot, ":")
		if len(parts) != 3 || parts[0] != "computer" || parts[1] == "" || parts[2] == "" {
			bad = slot
			return
		}
		routed[computerIDForRouteSlot(parts[1], parts[2])] = true
	})
	if err != nil {
		return nil, fmt.Errorf("route slots: %w", err)
	}
	if bad != "" {
		return nil, fmt.Errorf("route slots: unparseable slot id %q", bad)
	}
	return routed, nil
}

// tapeDestroyedItems lists one deletable computer's tape files, payloads
// first. A payload any live record names is kept (shared).
func (s *Service) tapeDestroyedItems(ctx context.Context, id string, h tapeHead, live *digestPrefixSet, listedPayloads map[string]bool, cutoff time.Time) ([]tapeSweepItem, int, error) {
	if purged, err := s.tapeChainPurged(ctx, id); err != nil {
		return nil, 0, err
	} else if purged {
		return nil, 0, nil // receipts purged: no chain, no loose files named
	}
	var payloads, receipts, events []tapeSweepItem
	shared := 0
	seen := map[string]bool{}
	add := func(dst *[]tapeSweepItem, ns, digest string, seq uint64, reason string) {
		key := ns + "/" + digest
		if seen[key] {
			return
		}
		seen[key] = true
		rel := tapeSweepRel(ns, digest)
		info, err := os.Lstat(filepath.Join(s.artifactsRoot, filepath.FromSlash(rel)))
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			return
		}
		*dst = append(*dst, tapeSweepItem{Kind: "item", Sweep: TapeSweepDestroyed, Computer: id, Sequence: seq, Namespace: ns, Digest: digest, Path: rel, Size: info.Size(), MTime: info.ModTime().UTC().Format(time.RFC3339Nano), Reason: reason})
	}
	err := s.walkTapeChain(ctx, id, 0, h.Sequence, true, func(row tapeChainRow) error {
		add(&events, tapeNSEvent, row.EventDigest, row.Sequence, "destroyed computer event")
		add(&receipts, tapeNSReceipt, row.EventPin, row.Sequence, "destroyed computer event pin receipt")
		for _, d := range row.PayloadPins {
			add(&receipts, tapeNSReceipt, d, row.Sequence, "destroyed computer payload pin receipt")
		}
		for _, d := range row.PayloadRefs {
			if d == row.EventDigest || seen[tapeNSPayload+"/"+d] {
				continue
			}
			if _, err := os.Lstat(filepath.Join(s.artifactsRoot, "sha256", tapeNSPayload, d)); err != nil {
				continue // not a payload file (another digest the event names)
			}
			if live.has(d) {
				seen[tapeNSPayload+"/"+d] = true
				shared++
				continue
			}
			if listedPayloads[d] {
				continue
			}
			listedPayloads[d] = true
			add(&payloads, tapeNSPayload, d, row.Sequence, "destroyed computer payload")
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	out := append(append(payloads, receipts...), events...)
	return out, shared, nil
}

// tapeOrphanItems streams one namespace directory and emits every
// recognized, unreferenced file older than cutoff.
func (s *Service) tapeOrphanItems(ctx context.Context, ns string, live, doomed *digestPrefixSet, cutoff time.Time, counts *TapeSweepNamespaceCounts, emit func(tapeSweepItem) error) error {
	dir := filepath.Join(s.artifactsRoot, "sha256", ns)
	f, err := os.Open(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tape sweep: open %s: %w", ns, err)
	}
	defer f.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := f.ReadDir(4096)
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			counts.Scanned++
			digest, ok := tapeSweepFileName(ns, entry.Name())
			if !ok {
				counts.Unrecognized++
				continue
			}
			if live.has(digest) || doomed.has(digest) {
				counts.Referenced++
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if !info.ModTime().Before(cutoff) {
				counts.InGrace++
				continue
			}
			counts.Eligible++
			counts.EligibleBytes += info.Size()
			item := tapeSweepItem{Kind: "item", Sweep: TapeSweepOrphans, Computer: s.tapeFileComputer(ns, digest), Namespace: ns, Digest: digest, Path: tapeSweepRel(ns, digest), Size: info.Size(), MTime: info.ModTime().UTC().Format(time.RFC3339Nano), Reason: "unreferenced pin past grace"}
			if err := emit(item); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("tape sweep: read %s: %w", ns, err)
		}
	}
}

// tapeFileComputer attributes an orphan to its computer, best effort, for
// the manifest (receipts and events carry computer_id; private payloads
// carry it in their envelope).
func (s *Service) tapeFileComputer(ns, digest string) string {
	raw, err := os.ReadFile(filepath.Join(s.artifactsRoot, filepath.FromSlash(tapeSweepRel(ns, digest))))
	if err != nil {
		return ""
	}
	switch ns {
	case tapeNSReceipt:
		var r computerevent.Receipt
		if json.Unmarshal(raw, &r) != nil {
			return ""
		}
		id, _ := r.KindFields["computer_id"].(string)
		return id
	case tapeNSEvent:
		var e struct {
			ComputerID string `json:"computer_id"`
		}
		_ = json.Unmarshal(raw, &e)
		return e.ComputerID
	default:
		if meta, err := computerevent.InspectPrivateArtifactEnvelope(raw); err == nil {
			return meta.ComputerID
		}
	}
	return ""
}
