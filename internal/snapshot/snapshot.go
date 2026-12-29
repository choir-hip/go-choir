// Package snapshot is the guest SQLite store streamed page by page from one
// read snapshot, sealed under the computer's key, stored chunk by chunk in the
// platform's file content store, and named on the tape by a synchronous
// snapshot_recorded event
// (docs/design/data-system-build-sheet-2026-10-30.md, decision 7). It replaces
// the projection bases.
//
// Capture opens one read-only transaction on the store's read pool and reads
// the event head as its first statement, so the head belongs to the
// transaction's WAL snapshot. It then reads every database page of that
// snapshot through SQLite's sqlite_dbpage virtual table (pages as the snapshot
// sees them, WAL included), keeps a running page digest, and hands the pages
// to the chunker as they arrive: nothing is copied to the guest's disk, so the
// capture needs no free space beside the store. The transaction ends when the
// last page has been read; writers and appends never wait for it, but it pins
// the WAL until then, so the capture has a time budget and a bound on the
// log's growth (Config.WALGrowthLimit). The telemetry partitions are streamed
// afterwards, each from its own read transaction.
//
// Storage reuses the file CAS: the page stream is cut into chunks of a fixed
// number of pages (ChunkSize / page size, so 1024 pages of 4 KiB: chunk i is
// pages [i*N, (i+1)*N)), each sealed with filecas.SealChunk (deterministic per
// key and plaintext, so a range of pages that did not change yields the same
// sealed bytes and the same digest) and PUT under the computer's chunk
// namespace unless the host already holds that digest. The chunks concatenated
// are exactly the SQLite file, byte for byte as a size-ChunkSize cut of it.
// The manifest of chunk digests, with the store head sequence, the file-tree
// root and the page digest, is the private payload of the snapshot_recorded
// event (computerevent.PrivateArtifactCipher), so the sealed artifact digest on
// the tape names the snapshot and nothing readable leaves the computer.
//
// Records are of two versions. Version 2 (VersionPageDigest) is what Capture
// writes: the page digest and the head row, checked by the restore as the
// pages are written and when the file is opened. Version 1 (Version), made by
// the capture that copied the store to a scratch file and witnessed the copy,
// is still read and verified by its witness.
//
// Boot reads the computer's own disk. A missing disk is rebuilt by Restore:
// the newest snapshot_recorded on the tape is fetched and unsealed, installed
// as the state file, and the existing tape replay applies the events after its
// sequence.
package snapshot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/filecas"
)

const (
	// Version is the format version of a record that carries the logical
	// witness (WitnessRoot, SchemaHash) and no page digest: the records of the
	// capture that copied the store to a scratch file. They are read, never
	// written.
	Version = 1
	// VersionPageDigest is the format version of a record that carries a
	// PageDigest and no witness: what the capture writes. A binary that does
	// not know it refuses the record (restoreOne) and restores an older
	// snapshot.
	VersionPageDigest = 2
	// RecordMediaType is the media type of the sealed snapshot record.
	RecordMediaType = "application/vnd.choir.snapshot-record+json"
	// StateFileName is the manifest path of the SQLite file.
	StateFileName = "state.db"
	// ChunkSize is the plaintext size of one snapshot chunk (a whole number
	// of pages of any SQLite page size).
	ChunkSize = 4 << 20

	authorityRef = "authority:guest-snapshot"
	// scanPageSize is the replay page size Restore scans the tape with.
	scanPageSize = computerevent.EventReplayPageSize
	// uploadWorkers seal, probe and upload chunks while the reader keeps
	// reading pages.
	uploadWorkers = 4
)

// DefaultWALWatchEvery is the default period of the WAL watchdog: 10 seconds,
// so the log can pass its bound by at most ten seconds of writes (the paper's
// estimated 5 to 12 MB/s is 50 to 120 MB against a bound of GiB) before the
// capture ends.
const DefaultWALWatchEvery = 10 * time.Second

// ErrTimeBudget means the stream and the upload did not finish within
// Config.MaxDuration. The read transaction is rolled back, nothing is
// registered and no event is appended.
var ErrTimeBudget = errors.New("snapshot: exceeded the time budget")

// The restore's deadline scales with the snapshot: a fixed 30 minutes cannot
// install an 82 GiB store, and a deadline that is too long only delays the
// failure of a restore that has stopped (the host watches liveness separately).
//
//	deadline = RestoreDeadlineFloor + size / RestoreAssumedRate, at most
//	RestoreDeadlineCeiling.
//
// RestoreDeadlineFloor is the boot's own budget before this change (30
// minutes), kept for a small store. RestoreAssumedRate is 20 MiB/s: a restore
// downloads, unseals, hashes and writes every chunk and then reads the whole
// file once more for PRAGMA quick_check. Measured on the Mac, with the chunks
// in memory and the machine loaded (2026-12-08, a 1.3 GB store): the write and
// digest took 19 s and quick_check 17 s, 36 s in all, 36 MB/s. 20 MiB/s is
// about 0.6 of that, a safety factor of 1.7 for a real network, which is not
// measured (the capture's upload measured 213 MB/s on 2026-11-22). At that
// rate the deadline is 30 m + 51 s for 1 GiB, 100 minutes for 82 GiB (the
// estimate at the measured rate is 40) and 7.6 hours for 500 GiB.
// RestoreDeadlineCeiling is 12 hours: generous, but a restore that has not
// finished by then is stuck. It is a deadline, not a retry cap.
const (
	RestoreDeadlineFloor   = 30 * time.Minute
	RestoreAssumedRate     = 20 << 20 // bytes per second
	RestoreDeadlineCeiling = 12 * time.Hour
)

// RestoreDeadline is the time a restore of a size-byte state file may take.
// size is the record's PlaintextSize, which restoreOne has checked equals the
// manifest entry's and (for a version 2 record) page size times page count, the
// geometry the page digest covers; the record itself is sealed under the
// computer's key. The size is clamped before the multiply so no size can
// overflow the arithmetic.
func RestoreDeadline(size int64) time.Duration {
	size = min(max(size, 0), restoreCeilingBytes)
	d := RestoreDeadlineFloor + time.Duration(size/RestoreAssumedRate)*time.Second
	return min(d, RestoreDeadlineCeiling)
}

// restoreCeilingBytes is the size at which the deadline reaches its ceiling.
const restoreCeilingBytes = int64(RestoreDeadlineCeiling-RestoreDeadlineFloor) / int64(time.Second) * RestoreAssumedRate

// RestoreVerifyRate is the rate the integrity check of the restored file is
// given: 25 MiB/s against the 76 MB/s PRAGMA quick_check measured on a 1.3 GB
// store (2026-12-08), a safety factor of 3. RestoreVerifyFloor is its fixed
// allowance. The check has its own deadline, RestoreVerifyDeadline(size), and
// reports a heartbeat only while it runs inside it, so a hung check stops
// advancing the host's liveness and ends at that deadline: at 82 GiB it is
// 10 m + 56 m, at 200 GiB 10 m + 2 h 16 m.
const (
	RestoreVerifyRate  = 25 << 20
	RestoreVerifyFloor = 10 * time.Minute
)

// RestoreVerifyDeadline is the time the integrity check of a size-byte file may take.
func RestoreVerifyDeadline(size int64) time.Duration {
	size = min(max(size, 0), restoreCeilingBytes)
	return min(RestoreVerifyFloor+time.Duration(size/RestoreVerifyRate)*time.Second, RestoreDeadlineCeiling)
}

// RestoreStepTimeout bounds each remote step of a restore that is not a
// download of a whole chunk set: the record fetch, the held-chunks probe and
// each chunk GET. A host that accepts a request and never answers ends the
// restore here, not at the deadline of the whole.
const RestoreStepTimeout = 5 * time.Minute

// The restore reads these as variables so a test can shorten them.
var (
	chunkGetAttempts   = 2 // one retry
	chunkGetBackoff    = 2 * time.Second
	restoreStepTimeout = RestoreStepTimeout
	restoreCeiling     = RestoreDeadlineCeiling
	verifyDeadlineFor  = RestoreVerifyDeadline
)

// ErrRestoreDeadline means a restore ran past RestoreDeadline (or the budget
// RestoreConfig.Budget gave it). The staging file is removed and no state file
// is installed; Install does not go on to an older snapshot, which would be
// another download of the same size.
var ErrRestoreDeadline = errors.New("snapshot: the restore ran past its deadline")

// ErrRestoreTooLarge means RestoreConfig.Budget refused a snapshot before any
// download: it cannot be installed in the time the caller has.
var ErrRestoreTooLarge = errors.New("snapshot: too large to install in the time available")

// ErrNoSnapshot means the tape holds no usable snapshot_recorded event.
var ErrNoSnapshot = errors.New("snapshot: no snapshot on the tape")

// Record is the sealed payload a snapshot_recorded event cites.
type Record struct {
	Version    int    `json:"version"`
	ComputerID string `json:"computer_id"`
	CreatedAt  string `json:"created_at"`
	// StoreHeadSequence and StoreHead are the event head the file captures:
	// replay resumes with the event after StoreHeadSequence.
	StoreHeadSequence uint64 `json:"store_head_sequence"`
	StoreHead         string `json:"store_head"`
	// StoreFloor is the source store's persisted floor when the snapshot was
	// captured (0 when the store had no floor / is a legacy record). Restore
	// refuses a snapshot whose captured floor is above the reader epoch.
	StoreFloor uint64 `json:"store_floor,omitempty"`
	// PlaintextSize is the size of the SQLite file in bytes.
	PlaintextSize int64 `json:"plaintext_size"`
	// PageSize, PageCount and PagesPerChunk describe the page-range cut of a
	// streamed snapshot: PlaintextSize = PageSize * PageCount, and chunk i
	// holds pages [i*PagesPerChunk, (i+1)*PagesPerChunk). Snapshots recorded
	// from a VACUUM INTO copy (before the page stream) do not carry them; they
	// are cut at ChunkSize bytes, which is the same cut.
	PageSize      int   `json:"page_size,omitempty"`
	PageCount     int64 `json:"page_count,omitempty"`
	PagesPerChunk int   `json:"pages_per_chunk,omitempty"`
	// FileTreeRoot is the file CAS root of the Files tree at the snapshot,
	// when the computer has one.
	FileTreeRoot string `json:"file_tree_root,omitempty"`
	// WitnessRoot and SchemaHash are the witness v3 content root and schema
	// hash of the captured file. A Version record carries both; a
	// VersionPageDigest record carries neither.
	WitnessRoot string `json:"witness_root,omitempty"`
	SchemaHash  string `json:"schema_hash,omitempty"`
	// PageDigest is the lowercase hex of NewPageDigest over the file's pages in
	// page order. A VersionPageDigest record carries it (and its page geometry);
	// a Version record does not.
	PageDigest string `json:"page_digest,omitempty"`
	// Manifest addresses the sealed chunks of the file (one entry,
	// StateFileName).
	Manifest filecas.Manifest `json:"manifest"`
	// Partitions are the store's telemetry partition files at the snapshot
	// (internal/store/telemetry_partition.go), each streamed like the state
	// file from its own read transaction. They are outside the manifest, so a
	// reader that does not know them installs the state file alone (and its
	// replay lacks the partitions' rows below the head: telemetry, never
	// semantic state). A closed partition's chunks are the same bytes in
	// every snapshot, so a repeat snapshot uploads none of them.
	Partitions []PartitionEntry `json:"partitions,omitempty"`
}

// pageDigestDomain separates the page digest from every other SHA-256 here.
const pageDigestDomain = "choir.snapshot.page-digest.v1\x00"

// PageDigest is the running digest of a state file's pages: SHA-256 over a
// domain tag, the page size (4 bytes, big endian), the page count (8 bytes,
// big endian) and then the plaintext pages in page order. The geometry is
// inside the digest, so the same bytes under another page size do not match.
type PageDigest struct{ h hash.Hash }

// NewPageDigest starts the digest of a file of pageCount pages of pageSize bytes.
func NewPageDigest(pageSize int, pageCount int64) *PageDigest {
	h := sha256.New()
	var head [12]byte
	binary.BigEndian.PutUint32(head[:4], uint32(pageSize))
	binary.BigEndian.PutUint64(head[4:], uint64(pageCount))
	h.Write([]byte(pageDigestDomain))
	h.Write(head[:])
	return &PageDigest{h: h}
}

// Write adds plaintext pages; it never fails.
func (d *PageDigest) Write(p []byte) (int, error) { return d.h.Write(p) }

// Sum is the digest as lowercase hex.
func (d *PageDigest) Sum() string { return hex.EncodeToString(d.h.Sum(nil)) }

// PartitionEntry is one partition file of a snapshot.
type PartitionEntry struct {
	// Path is the file's path under the store workspace,
	// "telemetry/<name>.db".
	Path          string   `json:"path"`
	Size          int64    `json:"size"`
	PageSize      int      `json:"page_size"`
	PageCount     int64    `json:"page_count"`
	PagesPerChunk int      `json:"pages_per_chunk"`
	Chunks        []string `json:"chunks"`
}

// PartitionDirName is the directory every PartitionEntry.Path is in.
const PartitionDirName = "telemetry"

// PartitionFile is one partition the store hands the capture: its snapshot
// path and a read pool on it.
type PartitionFile struct {
	Path string
	DB   *sql.DB
}

// PartitionSource is the store's partition set as the capture sees it. Hold
// is called before the read transaction begins and its release after the last
// partition is read, so no file the head calls live is deleted under the
// stream; List runs inside the read transaction.
type PartitionSource struct {
	Hold func() (release func())
	List func(ctx context.Context, tx *sql.Tx) ([]PartitionFile, error)
}

// validPartitionPath reports whether path names a file directly inside
// PartitionDirName.
func validPartitionPath(path string) bool {
	name, ok := strings.CutPrefix(path, PartitionDirName+"/")
	return ok && name != "" && !strings.ContainsAny(name, `/\`) && name != "." && name != ".." && strings.HasSuffix(name, ".db")
}

// Stats is what one capture did, for the producer's log.
type Stats struct {
	Pages    int64
	PageSize int
	// Chunks is the number of chunks in the manifest. ChunksUploaded were
	// PUT, ChunksHeld were already on the host (skipped), ChunksRepeated
	// repeat an earlier chunk of this snapshot.
	Chunks         int
	ChunksUploaded int
	ChunksHeld     int
	ChunksRepeated int
	// ProbeErrors counts existence checks that failed; the chunk was
	// uploaded instead.
	ProbeErrors   int
	BytesUploaded int64
	// PartitionFiles is the telemetry partitions streamed; their pages and
	// chunks are in the counts above.
	PartitionFiles int
	// PinTime is the interval with an open reader on the state store, timed
	// from the transaction's start to its release; StreamTime is the page
	// stream (the same span, as the stream ends the pin) and UploadTime what
	// the uploads still needed after the last page was read. PinWALStart and
	// PinWALEnd are the WAL file's size at both ends of the pin
	// (Config.WALBytes), PinEvents the events appended during it (filled by the
	// producer).
	PinTime, StreamTime, UploadTime time.Duration
	PinWALStart, PinWALEnd          int64
	PinEvents                       uint64
}

// Ref names a recorded snapshot.
type Ref struct {
	// ArtifactDigest is the sealed record's digest: the snapshot_recorded
	// event's payload commitment.
	ArtifactDigest string
	// EventID is the snapshot_recorded event.
	EventID string
	Record  Record
	Stats   Stats
}

// ChunkStore moves sealed chunks to and from the platform's file CAS and asks
// which of a list of chunks the host already holds (HTTPChunks: POST
// files/held-chunks, the one place that falls back to a probe per chunk for an
// older host). HoldsChunks is required, not optional, so a wrapper or a store
// without it does not compile instead of silently taking a per-chunk path.
// HoldsChunks returns the digests held, for at most filecas.HeldChunksBatch
// digests per call; an error means the answer is unknown (the uploader fails
// the snapshot, the restore lets the download decide).
type ChunkStore interface {
	PutChunk(ctx context.Context, digest string, sealed []byte) error
	GetChunk(ctx context.Context, digest string) ([]byte, error)
	HoldsChunks(ctx context.Context, digests []string) (map[string]bool, error)
	// RestorableChunks is HoldsChunks plus what the host can read back from S3;
	// only a restore asks it (an uploader must send those chunks again).
	RestorableChunks(ctx context.Context, digests []string) (map[string]bool, error)
}

// RootRegistrar is implemented by a ChunkStore whose host sweeps unreferenced
// chunks (HTTPChunks): TakeSnapshot declares the snapshot's chunk digests
// through it, before the snapshot_recorded event is appended, because the host
// cannot read the sealed manifest and would otherwise collect the chunks.
type RootRegistrar interface {
	RegisterSnapshotRoot(ctx context.Context, root string, headSequence uint64, chunks []string) error
}

// Appender is the slice of computerevent.ComputerEventAppender TakeSnapshot
// needs. It does not include HoldAppends: the capture takes no append hold.
type Appender interface {
	AppendNewPrivatePayload(ctx context.Context, event computerevent.Event, input computerevent.TransitionInput, plaintext []byte, mediaType string, cipher *computerevent.PrivateArtifactCipher) (computerevent.Receipt, string, error)
}

// Config is what TakeSnapshot needs.
type Config struct {
	ComputerID string
	// DB is the live store's READ pool (dbx SQLiteDB.Read, mode=ro), never the
	// single write connection: the capture holds one read transaction on it
	// for the whole stream while writers keep committing, so a 30 GB store
	// blocks no write and no append.
	DB *sql.DB
	// Head reads the event head inside tx. It is the FIRST statement of the
	// read transaction, which fixes the transaction's WAL snapshot at the
	// state the head names (the projection head commits with the rows it
	// summarizes). It returns nil for an empty store. The restore reads the
	// head row of the installed file and compares it with this one.
	Head func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error)
	// FileTreeRoot optionally names the Files tree root to record.
	FileTreeRoot func(ctx context.Context) (string, error)
	// Partitions, when set, adds the store's telemetry partitions.
	Partitions *PartitionSource
	Cipher     *computerevent.PrivateArtifactCipher
	Chunks     ChunkStore
	Appender   Appender
	// StoreFloor is the source store's persisted floor at capture (0 absent).
	// It is recorded in the snapshot record so restore can refuse a snapshot
	// whose source needed a newer reader than the restoring binary.
	StoreFloor uint64
	// MaxDuration, when positive, bounds the whole capture: the copy (which pins
	// the WAL), the witness and the uploads. The capture aborts with
	// ErrTimeBudget, which leaves no root and no event.
	MaxDuration time.Duration
	// FreeSpace, when set, is checked every FreeSpaceEvery (default a minute)
	// while the capture runs and every sourceDropBytes of the stream: the
	// pinned WAL grows on the guest's disk. A non-nil result ends the capture
	// with that error as its cause, so a snapshot cannot push the guest to
	// ENOSPC.
	FreeSpace      func() error
	FreeSpaceEvery time.Duration
	// WALWatchEvery is the period of the watchdog that checks the WAL's growth
	// against WALGrowthLimit whatever the stream is doing (default
	// DefaultWALWatchEvery). A stalled uploader stops the page stream and its
	// guard, and the log keeps growing; the watchdog does not wait for it. The
	// worst overshoot of the bound is the log's growth in one period.
	WALWatchEvery time.Duration
	// WALBytes reports the state store's WAL file size, for the pin's growth.
	WALBytes func() int64
	// WALGrowthLimit, when positive and WALBytes is set, is the most the WAL
	// file may grow beyond its size at the start of the pin: the capture ends
	// with ErrWALBound once it has, or once the growth so far projects past it
	// at the end of the stream. The producer sets it from the free space.
	WALGrowthLimit int64
	// Now overrides the clock in tests.
	Now func() time.Time

	// pageHook, when set, runs in the reader before each page is taken (tests
	// commit writes in the middle of the stream).
	pageHook func(pgno int64)

	// ReadReleased runs once, from the transaction's release, on every path
	// (success, error, cancellation, budget). It runs in its own goroutine with
	// a context the caller cannot cancel and, when MaxDuration is positive, a
	// fresh MaxDuration deadline; the stream does not wait for it and the
	// capture joins it before returning. A timeout is the hook's own concern:
	// it never fails the attempt.
	ReadReleased func(ctx context.Context)
}

func (c Config) validate() error {
	switch {
	case strings.TrimSpace(c.ComputerID) == "":
		return errors.New("snapshot: computer id is required")
	case c.DB == nil:
		return errors.New("snapshot: store is required")
	case c.Head == nil:
		return errors.New("snapshot: a head reader is required")
	case c.Cipher == nil || c.Chunks == nil || c.Appender == nil:
		return errors.New("snapshot: cipher, chunk store and appender are required")
	}
	return nil
}

// TakeSnapshot streams the store's pages from one read snapshot on the read
// pool, seals and stores the chunks the host does not already hold, and
// appends the snapshot_recorded event. Nothing is held: writers and appends
// continue while the pages are read. The head, the pages and the witness are
// all of the one transaction's snapshot, and the events committed after it are
// the tape tail Restore replays.
func TakeSnapshot(ctx context.Context, cfg Config) (Ref, error) {
	if err := cfg.validate(); err != nil {
		return Ref{}, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	dek, err := cfg.Cipher.ExportKeyForEscrow(ctx, cfg.ComputerID)
	if err != nil {
		return Ref{}, fmt.Errorf("snapshot: export key: %w", err)
	}
	defer clear(dek)

	got, err := capture(ctx, cfg, dek)
	if err != nil {
		return Ref{}, err
	}
	entry := got.entry
	manifest, err := filecas.BuildManifest(cfg.ComputerID, []filecas.FileEntry{entry}, now())
	if err != nil {
		return Ref{}, fmt.Errorf("snapshot: build manifest: %w", err)
	}
	record := Record{
		Version:       VersionPageDigest,
		ComputerID:    cfg.ComputerID,
		CreatedAt:     now().UTC().Format(time.RFC3339Nano),
		StoreFloor:    cfg.StoreFloor,
		PlaintextSize: entry.Size,
		PageSize:      got.pageSize,
		PageCount:     got.pageCount,
		PagesPerChunk: got.pagesPerChunk,
		PageDigest:    got.pageDigest,
		Manifest:      *manifest,
		Partitions:    got.partitions,
	}
	if got.head != nil {
		record.StoreHeadSequence = got.head.Sequence
		record.StoreHead = got.head.CanonicalEventHead
	}
	if cfg.FileTreeRoot != nil {
		root, err := cfg.FileTreeRoot(ctx)
		if err != nil {
			return Ref{}, fmt.Errorf("snapshot: file tree root: %w", err)
		}
		record.FileTreeRoot = root
	}
	if registrar, ok := cfg.Chunks.(RootRegistrar); ok {
		chunks := append([]string(nil), manifest.Files[0].Chunks...)
		for _, part := range got.partitions {
			chunks = append(chunks, part.Chunks...)
		}
		if err := registrar.RegisterSnapshotRoot(ctx, manifest.Root, record.StoreHeadSequence, chunks); err != nil {
			return Ref{}, fmt.Errorf("snapshot: register snapshot root: %w", err)
		}
	}
	plaintext, err := json.Marshal(record)
	if err != nil {
		return Ref{}, fmt.Errorf("snapshot: encode record: %w", err)
	}
	eventID, err := computerevent.NewEventID()
	if err != nil {
		return Ref{}, err
	}
	event := computerevent.Event{
		SchemaVersion:  computerevent.SchemaVersionV1,
		EventID:        eventID,
		ComputerID:     cfg.ComputerID,
		EventKind:      computerevent.EventSnapshotRecorded,
		OccurredAt:     now().UTC().Format(time.RFC3339Nano),
		IdempotencyKey: "snapshot:" + manifest.Root,
		ActorProfile:   deskmanifest.AdmitterName(),
		AuthorityRef:   authorityRef,
		PrivacyClass:   "private",
		ReducerVersion: computerevent.ReducerVersionV1,
	}
	_, artifactDigest, err := cfg.Appender.AppendNewPrivatePayload(ctx, event, computerevent.TransitionInput{}, plaintext, RecordMediaType, cfg.Cipher)
	if err != nil {
		return Ref{}, fmt.Errorf("snapshot: append snapshot_recorded: %w", err)
	}
	return Ref{ArtifactDigest: artifactDigest, EventID: eventID, Record: record, Stats: got.stats}, nil
}

// captured is what the read transaction yields.
type captured struct {
	head          *computerevent.Head
	pageDigest    string
	entry         filecas.FileEntry
	pageSize      int
	pageCount     int64
	pagesPerChunk int
	partitions    []PartitionEntry
	stats         Stats
}

// chunkJob is one page range handed from the reader to an upload worker.
type chunkJob struct {
	index int
	data  []byte
}

// chunkUploader seals, probes and uploads chunks on its workers.
type chunkUploader struct {
	cfg     Config
	dek     []byte
	jobs    chan chunkJob
	free    chan []byte
	digests []string
	seen    sync.Map
	wg      sync.WaitGroup
	cancel  context.CancelCauseFunc

	// Workers seal and queue (digest, sealed) on ship, and one shipper asks
	// the host for a batch at a time, then uploads what it lacks.
	ship   chan shipItem
	gate   *byteGate // sealed bytes between a worker and the end of its batch
	shipWG sync.WaitGroup

	uploaded, held, repeated, probeErrs atomic.Int64 // probeErrs stays 0: a failed question fails the snapshot
	bytesUploaded                       atomic.Int64

	closeOnce sync.Once
	shipOnce  sync.Once
}

func newChunkUploader(cfg Config, dek []byte, chunkBytes, chunkCount int, cancel context.CancelCauseFunc) *chunkUploader {
	u := &chunkUploader{
		cfg:     cfg,
		dek:     dek,
		jobs:    make(chan chunkJob, uploadWorkers),
		free:    make(chan []byte, 2*uploadWorkers+1),
		digests: make([]string, chunkCount),
		cancel:  cancel,
	}
	u.ship = make(chan shipItem)
	u.gate = newByteGate(shipQueueBytes)
	for i := 0; i < cap(u.free); i++ {
		u.free <- make([]byte, 0, chunkBytes)
	}
	return u
}

func (u *chunkUploader) start(ctx context.Context) {
	u.shipWG.Add(1)
	go func() {
		defer u.shipWG.Done()
		u.shipper(ctx)
	}()
	for i := 0; i < uploadWorkers; i++ {
		u.wg.Add(1)
		go func() {
			defer u.wg.Done()
			for job := range u.jobs {
				if ctx.Err() == nil {
					if err := u.handle(ctx, job); err != nil {
						u.cancel(err)
					}
				}
				u.free <- job.data[:0]
			}
		}()
	}
}

func (u *chunkUploader) handle(ctx context.Context, job chunkJob) error {
	sealed, digest, err := filecas.SealChunk(u.dek, u.cfg.ComputerID, job.data)
	if err != nil {
		return fmt.Errorf("snapshot: seal chunk %d: %w", job.index, err)
	}
	u.digests[job.index] = digest
	if _, repeat := u.seen.LoadOrStore(digest, struct{}{}); repeat {
		u.repeated.Add(1)
		return nil
	}
	// Block until the sealed bytes in flight fit the bound; they are
	// released when the chunk's batch is done.
	if err := u.gate.acquire(ctx, len(sealed)); err != nil {
		return nil
	}
	select {
	case u.ship <- shipItem{digest: digest, sealed: sealed}:
		return nil
	case <-ctx.Done():
		u.gate.release(len(sealed))
		return nil
	}
}

// finish ends the job stream and waits for the workers.
func (u *chunkUploader) finish() {
	u.closeOnce.Do(func() { close(u.jobs) })
	u.wg.Wait()
	u.shipOnce.Do(func() { close(u.ship) })
	u.shipWG.Wait()
}

// shipItem is a sealed chunk waiting for the host's answer to the batch question.
type shipItem struct {
	digest string
	sealed []byte
}

const (
	// shipBatchChunks and shipBatchBytes bound one batch: the digests the host
	// is asked about in one request (the client sends at most
	// filecas.HeldChunksBatch per request) and the sealed bytes kept in memory
	// until its answer comes. 4 MiB chunks reach the byte bound first.
	shipBatchChunks = filecas.HeldChunksBatch
	shipBatchBytes  = 64 << 20
	// shipQueueBytes bounds every sealed byte between a worker's seal and the
	// end of its batch's uploads: one batch being asked and uploaded
	// (shipBatchBytes) and the next being collected. The queue is not counted
	// in chunks: 1024 chunks of 4 MiB would be 4 GiB.
	shipQueueBytes = 2 * shipBatchBytes
)

// shipMaxWait is how long the oldest chunk of a batch may wait for the
// batch to fill before it is asked about anyway.
//
// The rule: a batch is asked about when it is full (shipBatchChunks digests
// or shipBatchBytes), when the stream has ended, when workers wait on the
// byte gate and this batch holds every byte in flight, or when its oldest
// chunk has waited shipMaxWait.
//
// The bound: questions <= ceil(chunks / k) + duration / shipMaxWait + 1, with
// k = min(1024, floor(64 MiB / sealed size) + 1), the chunks in a full batch
// (a batch closes once it reaches 64 MiB, so it can hold one chunk more than
// fits: 16 or 17 for 4 MiB chunks; 16 is the conservative value, 1,269 batches
// for 20,300 chunks). The time term is the worst case of a stalled
// producer, at most 360 over a 30 minute budget; a producer that keeps up
// never meets it. Time spent shipping (asking and uploading while the next
// batch fills) only lowers the count: it lets batches fill. The stall rule
// matters only when the gate is smaller than about two batches (it is two,
// 128 MiB, so in production a batch reaches 64 MiB first); it is what stops
// a smaller gate from waiting out shipMaxWait with workers blocked.
var shipMaxWait = 5 * time.Second // a variable only so a test can lengthen or shorten it

// shipper collects sealed chunks into batches, asks the host which it holds,
// and uploads the rest, uploadWorkers at a time.
func (u *chunkUploader) shipper(ctx context.Context) {
	for {
		item, ok := <-u.ship
		if !ok {
			return
		}
		batch, bytes := []shipItem{item}, len(item.sealed)
		wait := time.NewTimer(shipMaxWait)
	collect:
		for len(batch) < shipBatchChunks && bytes < shipBatchBytes {
			select {
			case next, ok := <-u.ship:
				if !ok {
					break collect
				}
				batch = append(batch, next)
				bytes += len(next.sealed)
				if u.gate.stalled(bytes) {
					break collect
				}
			case <-wait.C:
				break collect
			case <-u.gate.blocked:
				// Workers wait on the byte bound. Ask now only if this batch
				// holds all the bytes: otherwise an earlier batch's release
				// will admit them, and flushing here would shrink every batch.
				if u.gate.stalled(bytes) {
					break collect
				}
			case <-ctx.Done():
				break collect
			}
		}
		wait.Stop()
		if ctx.Err() == nil {
			if err := u.shipBatch(ctx, batch); err != nil && ctx.Err() == nil {
				u.cancel(err)
			}
		} // after a cancel the batch is drained, not sent
		u.gate.release(bytes)
	}
}

func (u *chunkUploader) shipBatch(ctx context.Context, batch []shipItem) error {
	digests := make([]string, len(batch))
	for i, item := range batch {
		digests[i] = item.digest
	}
	held, err := u.cfg.Chunks.HoldsChunks(ctx, digests)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("snapshot: ask which chunks the host holds: %w", err)
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, uploadWorkers)
	var mu sync.Mutex
	var first error
	for _, item := range batch {
		if held[item.digest] {
			u.held.Add(1)
			continue
		}
		sem <- struct{}{}
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop { // the first refusal ends the batch: no burst of refused probes
			<-sem
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := u.put(ctx, item.digest, item.sealed); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return first
}

// byteGate bounds a byte count in flight: acquire blocks until n more bytes
// fit under the limit (a lone item larger than the limit is let through when
// nothing else is held, so it cannot deadlock), release returns them.
type byteGate struct {
	mu      sync.Mutex
	limit   int
	used    int
	peak    int
	changed chan struct{}
	// blocked is signalled (never blocking) when an acquire has to wait, so
	// a shipper holding a batch that cannot fill asks about it now.
	blocked chan struct{}
	waiting int
}

func newByteGate(limit int) *byteGate {
	return &byteGate{limit: limit, changed: make(chan struct{}), blocked: make(chan struct{}, 1)}
}

func (g *byteGate) acquire(ctx context.Context, n int) error {
	for {
		g.mu.Lock()
		if g.used == 0 || g.used+n <= g.limit {
			g.used += n
			g.peak = max(g.peak, g.used)
			g.mu.Unlock()
			return nil
		}
		wait := g.changed
		g.waiting++
		g.mu.Unlock()
		select {
		case g.blocked <- struct{}{}:
		default:
		}
		var err error
		select {
		case <-wait:
		case <-ctx.Done():
			err = ctx.Err()
		}
		g.mu.Lock()
		g.waiting--
		g.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

// stalled reports workers waiting on the bound while the batch of the given
// size holds every byte in flight: nothing else will release them.
func (g *byteGate) stalled(batchBytes int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.waiting > 0 && g.used <= batchBytes
}

func (g *byteGate) release(n int) {
	g.mu.Lock()
	g.used -= n
	close(g.changed)
	g.changed = make(chan struct{})
	g.mu.Unlock()
}

// put uploads one chunk the host does not hold.
//
// A refused or failed PUT is retried with the same sealed bytes, which are
// still in memory: the page stream is never read again for a retry (it would
// be another transaction), and the run's deadline bounds the whole.
func (u *chunkUploader) put(ctx context.Context, digest string, sealed []byte) error {
	var err error
	for attempt := 0; attempt < putAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(putBackoff << (attempt - 1)):
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		}
		if err = u.cfg.Chunks.PutChunk(ctx, digest, sealed); err == nil {
			u.uploaded.Add(1)
			u.bytesUploaded.Add(int64(len(sealed)))
			return nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
	}
	return fmt.Errorf("snapshot: store chunk %s (after %d attempts): %w", digest, putAttempts, err)
}

// putAttempts and putBackoff are the PUT of one sealed chunk's retries: the
// backoff after a provider's real refusal, doubling. Vars so a test is fast.
var (
	putAttempts = 4
	putBackoff  = 2 * time.Second
)

// capture opens the one read transaction, takes the head (first statement) and
// the partition list, streams every page of the transaction's snapshot from
// sqlite_dbpage straight into the chunker, the sealer and the uploader with a
// running page digest, and ends the transaction the moment the last page is in
// memory. No byte of the store is written to the guest's disk: the pin lasts
// the page stream (a chunk is read only when a sealing worker is free, so a
// slow upload slows the reader, and the pin, with it), not the upload's tail.
//
// The retry of a chunk reads nothing again: a sealed chunk is held in memory
// until the host has confirmed it (PutChunk retries the same bytes), and a
// capture that cannot confirm a chunk aborts whole. The record is built only
// after the stream, every chunk, and the page count agree; the page digest it
// carries is taken over exactly the bytes handed to the sealer, and every
// restore recomputes it over the unsealed chunks.
func capture(ctx context.Context, cfg Config, dek []byte) (out captured, retErr error) {
	budgetCtx := ctx
	if cfg.MaxDuration > 0 {
		var stop context.CancelFunc
		budgetCtx, stop = context.WithTimeoutCause(ctx, cfg.MaxDuration, ErrTimeBudget)
		defer stop()
	}
	runCtx, cancel := context.WithCancelCause(budgetCtx)
	defer cancel(nil)
	// The watchdog runs independently of page progress: upload back-pressure
	// blocks the reader, and with it the stream's guard. It checks the log's
	// growth against its bound every WALWatchEvery and the volume's free space
	// every FreeSpaceEvery (default a minute).
	var pinnedWALStart atomic.Int64
	var pinned atomic.Bool
	if cfg.FreeSpace != nil || (cfg.WALBytes != nil && cfg.WALGrowthLimit > 0) {
		watchEvery := cfg.WALWatchEvery
		if watchEvery <= 0 {
			watchEvery = DefaultWALWatchEvery
		}
		freeEvery := cfg.FreeSpaceEvery
		if freeEvery <= 0 {
			freeEvery = time.Minute
		}
		guardDone := make(chan struct{})
		defer close(guardDone)
		go func() {
			tick := time.NewTicker(watchEvery)
			defer tick.Stop()
			lastFree := time.Now()
			for {
				select {
				case <-guardDone:
					return
				case <-runCtx.Done():
					return
				case <-tick.C:
					if pinned.Load() && cfg.WALBytes != nil && cfg.WALGrowthLimit > 0 {
						if grown := cfg.WALBytes() - pinnedWALStart.Load(); grown > cfg.WALGrowthLimit {
							cancel(fmt.Errorf("%w: it grew %d bytes, the bound is %d (seen by the watchdog while the stream made no progress or none was needed)", ErrWALBound, grown, cfg.WALGrowthLimit))
							return
						}
					}
					if cfg.FreeSpace != nil && time.Since(lastFree) >= freeEvery {
						lastFree = time.Now()
						if err := cfg.FreeSpace(); err != nil {
							cancel(err)
							return
						}
					}
				}
			}
		}()
	}
	// cause is why the run ended: the budget, a worker's failure, or the
	// caller's cancellation.
	cause := func(err error) error {
		if c := context.Cause(runCtx); c != nil {
			return c
		}
		return err
	}

	// The partitions stay in place from before the read transaction until the
	// last one is read.
	if cfg.Partitions != nil && cfg.Partitions.Hold != nil {
		release := cfg.Partitions.Hold()
		defer release()
	}

	// The read-released hook is joined before capture returns. This defer is
	// registered before the rollback's, so it runs after it.
	var hookWG sync.WaitGroup
	defer hookWG.Wait()

	tx, err := cfg.DB.BeginTx(runCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, fmt.Errorf("snapshot: begin read transaction: %w", cause(err))
	}
	pinStart := time.Now()
	txOpen := true
	// rollback is the one place the transaction ends, on every return. It takes
	// PinTime first, then starts the hook, so the hook is outside the timed span.
	rollback := func() {
		if !txOpen {
			return
		}
		txOpen = false
		pinned.Store(false) // nothing pins the log after this: the watchdog has nothing to bound
		_ = tx.Rollback()
		out.stats.PinTime = time.Since(pinStart)
		if cfg.WALBytes != nil {
			out.stats.PinWALEnd = cfg.WALBytes()
		}
		if cfg.ReadReleased != nil {
			hookWG.Add(1)
			go func() {
				defer hookWG.Done()
				hookCtx := context.WithoutCancel(ctx)
				if cfg.MaxDuration > 0 {
					var stop context.CancelFunc
					hookCtx, stop = context.WithTimeout(hookCtx, cfg.MaxDuration)
					defer stop()
				}
				cfg.ReadReleased(hookCtx)
			}()
		}
	}
	defer rollback()

	// The head is the transaction's first statement: it fixes the WAL
	// snapshot, so the head names the state the pages are read from.
	if out.head, err = cfg.Head(runCtx, tx); err != nil {
		return out, fmt.Errorf("snapshot: read head: %w", cause(err))
	}
	// The pin is in force once the head is read (the first read fixes the
	// snapshot), so the log's baseline is taken here: sampled before, a
	// checkpoint in between would start the growth negative.
	if cfg.WALBytes != nil {
		out.stats.PinWALStart = cfg.WALBytes()
		pinnedWALStart.Store(out.stats.PinWALStart)
	}
	pinned.Store(true)
	var parts []PartitionFile
	if cfg.Partitions != nil && cfg.Partitions.List != nil {
		if parts, err = cfg.Partitions.List(runCtx, tx); err != nil {
			return out, fmt.Errorf("snapshot: list telemetry partitions: %w", cause(err))
		}
		for _, part := range parts {
			if !validPartitionPath(part.Path) || part.DB == nil {
				return out, fmt.Errorf("snapshot: unusable telemetry partition %q", part.Path)
			}
		}
	}

	// The guard runs after every chunk: the pinned WAL's growth against its
	// bound, and the volume's free space every sourceDropBytes.
	var lastFreeCheck int64
	overProjected := 0
	guard := func(pages, total int64, pageSize int) error {
		if err := walGrowthWithinBound(cfg, out.stats.PinWALStart, pages, total, &overProjected); err != nil {
			return err
		}
		if cfg.FreeSpace != nil {
			if read := pages * int64(pageSize); read-lastFreeCheck >= sourceDropBytes {
				lastFreeCheck = read
				if err := cfg.FreeSpace(); err != nil {
					return fmt.Errorf("snapshot: stream aborted after %d of %d pages: %w", pages, total, err)
				}
			}
		}
		return nil
	}

	streamStart := time.Now()
	fs, err := streamFile(runCtx, cfg, dek, cancel, cause, tx, streamOpts{pageDigest: true, guard: guard})
	out.stats.StreamTime = time.Since(streamStart)
	// The pin ends here: every page of the snapshot is in memory or sealed.
	// What remains is the upload of chunks already cut.
	rollback()
	if err != nil {
		return out, err
	}
	uploadStart := time.Now()
	if err := fs.finish(runCtx); err != nil {
		return out, err
	}
	out.stats.UploadTime = time.Since(uploadStart)
	if err := fs.confirmed(runCtx, cause); err != nil {
		return out, err
	}
	out.pageSize, out.pageCount, out.pagesPerChunk = fs.pageSize, fs.pageCount, fs.pagesPerChunk
	out.pageDigest = fs.pageDigest
	out.entry = filecas.FileEntry{Path: StateFileName, Mode: 0o600, Size: int64(fs.pageSize) * fs.pageCount, Chunks: fs.up.digests}
	out.stats.Pages = fs.pageCount
	out.stats.PageSize = fs.pageSize
	fs.addStats(&out.stats)

	// The partitions, each from its own read transaction, begun after the
	// state file's: a partition commits before the state file does, so each
	// holds every row at or below the head (and maybe rows above it, which
	// Open drops at the restore and the replay writes again).
	for _, part := range parts {
		entry, err := capturePartition(runCtx, cfg, dek, cancel, cause, part)
		if err != nil {
			return out, err
		}
		out.partitions = append(out.partitions, entry.entry)
		entry.stream.addStats(&out.stats)
		out.stats.Pages += entry.stream.pageCount
		out.stats.PartitionFiles++
	}
	return out, nil
}

// ErrWALBound means the write-ahead log, which the capture's read transaction
// keeps from being checkpointed, grew (or was on course to grow) past
// Config.WALGrowthLimit. The transaction is rolled back, the checkpoint that
// follows every release resumes, nothing is registered and no event is appended.
var ErrWALBound = errors.New("snapshot: the pinned write-ahead log outgrew its bound")

// walProjectFromFraction is the share of the stream (one in this many pages)
// read before the log's growth is extrapolated to the end of the stream.
const walProjectFromFraction = 20

// walGrowthWithinBound is the stream guard's WAL bound. The log grows by what
// writers commit while the transaction pins it, so its growth is roughly
// linear in time, and the stream's time is roughly linear in pages. The exact
// check is immediate: growth so far past the limit ends the capture. The
// projection ends it early, but only after two consecutive checks (the first
// at a twentieth of the pages or later, the second at a tenth or later) both
// project the growth so far past the limit at the end of the stream: one cold
// first chunk must not refuse a capture that would fit. over counts the
// consecutive projections over the limit.
func walGrowthWithinBound(cfg Config, walStart, pages, total int64, over *int) error {
	if cfg.WALBytes == nil || cfg.WALGrowthLimit <= 0 || pages <= 0 {
		return nil
	}
	grown := cfg.WALBytes() - walStart
	if grown > cfg.WALGrowthLimit {
		return fmt.Errorf("%w: it grew %d bytes after %d of %d pages, the bound is %d", ErrWALBound, grown, pages, total, cfg.WALGrowthLimit)
	}
	if pages*walProjectFromFraction < total {
		return nil
	}
	projected := float64(grown) * float64(total) / float64(pages)
	if projected <= float64(cfg.WALGrowthLimit) {
		*over = 0
		return nil
	}
	*over++
	if *over >= 2 && pages*10 >= total {
		return fmt.Errorf("%w: it grew %d bytes in the first %d of %d pages, on course for %.0f at two checks in a row, the bound is %d", ErrWALBound, grown, pages, total, projected, cfg.WALGrowthLimit)
	}
	return nil
}

// sourceDropBytes is how much of the page stream is read between drops of the
// source file's page cache.
const sourceDropBytes = 64 << 20

// dropSourceCache drops the clean page cache of the source database file's
// byte range [off, off+n); n 0 is the whole file, and then its WAL too. A var
// so a test can see the calls. Mid-stream it drops only the range just read
// (the stream reads in page order), so the daemon's hot pages elsewhere stay
// until the end; tradeoff: DONTNEED drops hot pages in the range too, which
// the daemon refaults from disk; the owner chose more disk reads over held
// cache ("More disk reads, less memory usage"). Best effort.
var dropSourceCache = func(path string, off, n int64) {
	adviseDropFileCache(path, off, n)
	if n == 0 {
		adviseDropFileCache(path+"-wal", 0, 0)
	}
}

// sourcePath is the main database file behind tx ("" when unknown, e.g. an
// in-memory database).
func sourcePath(ctx context.Context, tx *sql.Tx) string {
	rows, err := tx.QueryContext(ctx, `PRAGMA database_list`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if rows.Scan(&seq, &name, &file) == nil && name == "main" {
			return file
		}
	}
	return ""
}

// fileStream is one SQLite file's page stream: its geometry and the uploader
// sealing its chunks.
type fileStream struct {
	up            *chunkUploader
	pageSize      int
	pageCount     int64
	pagesPerChunk int
	chunkCount    int
	cut           int
	// pageDigest is the running digest of the pages as they were handed to
	// the sealer (streamOpts.pageDigest), lowercase hex.
	pageDigest string
}

// streamOpts are what the state file's stream adds to a partition's.
type streamOpts struct {
	// pageDigest takes the page digest over the stream (the state file's).
	pageDigest bool
	// guard runs after every chunk is handed over, with the pages read so far;
	// an error ends the stream.
	guard func(pages, total int64, pageSize int) error
}

// streamFile reads every page of tx's database snapshot (a telemetry partition's)
// into chunks handed to a new uploader. On an error it stops and drains the uploader itself; on
// success the caller finishes it (fileStream.finish).
func streamFile(runCtx context.Context, cfg Config, dek []byte, cancel context.CancelCauseFunc, cause func(error) error, tx *sql.Tx, opts streamOpts) (*fileStream, error) {
	fs := &fileStream{}
	if err := tx.QueryRowContext(runCtx, `PRAGMA page_size`).Scan(&fs.pageSize); err != nil {
		return nil, fmt.Errorf("snapshot: page size: %w", cause(err))
	}
	if err := tx.QueryRowContext(runCtx, `PRAGMA page_count`).Scan(&fs.pageCount); err != nil {
		return nil, fmt.Errorf("snapshot: page count: %w", cause(err))
	}
	pageSize := fs.pageSize
	if pageSize <= 0 || pageSize > ChunkSize || ChunkSize%pageSize != 0 || fs.pageCount <= 0 {
		return nil, fmt.Errorf("snapshot: unusable store geometry: %d pages of %d bytes", fs.pageCount, pageSize)
	}
	fs.pagesPerChunk = ChunkSize / pageSize
	fs.chunkCount = int((fs.pageCount + int64(fs.pagesPerChunk) - 1) / int64(fs.pagesPerChunk))
	var digest *PageDigest
	if opts.pageDigest {
		digest = NewPageDigest(pageSize, fs.pageCount)
	}

	up := newChunkUploader(cfg, dek, ChunkSize, fs.chunkCount, cancel)
	up.start(runCtx)
	fs.up = up
	fail := func(err error) (*fileStream, error) {
		cancel(err)
		up.finish()
		return nil, err
	}

	streamStart := time.Now()
	var pages int64
	progress := func(err error) error {
		return fmt.Errorf("%w (%d of %d pages read, %s into the stream)", cause(err), pages, fs.pageCount, time.Since(streamStart).Round(time.Second))
	}
	src := sourcePath(runCtx, tx)
	var dropFrom int64
	defer func() { // the end, and every failure path
		if src != "" {
			dropSourceCache(src, 0, 0)
		}
	}()
	rows, err := tx.QueryContext(runCtx, `SELECT pgno, data FROM sqlite_dbpage`)
	if err != nil {
		return fail(fmt.Errorf("snapshot: read pages: %w", progress(err)))
	}
	buf := <-up.free
	chunkIndex := 0
	flush := func() error {
		select {
		case up.jobs <- chunkJob{index: chunkIndex, data: buf}:
		case <-runCtx.Done():
			return runCtx.Err()
		}
		chunkIndex++
		select {
		case buf = <-up.free:
		case <-runCtx.Done():
			return runCtx.Err()
		}
		return nil
	}
	for rows.Next() {
		var pgno int64
		var data sql.RawBytes
		if err := rows.Scan(&pgno, &data); err != nil {
			_ = rows.Close()
			return fail(fmt.Errorf("snapshot: scan page: %w", progress(err)))
		}
		if pgno != pages+1 || len(data) != pageSize {
			_ = rows.Close()
			return fail(fmt.Errorf("snapshot: page stream out of order or short: got page %d of %d bytes after %d pages (page size %d)", pgno, len(data), pages, pageSize))
		}
		if digest != nil && cfg.pageHook != nil {
			cfg.pageHook(pgno)
		}
		buf = append(buf, data...)
		if digest != nil {
			_, _ = digest.Write(data)
		}
		pages++
		if read := pages * int64(pageSize); src != "" && read-dropFrom >= sourceDropBytes {
			dropSourceCache(src, dropFrom, read-dropFrom)
			dropFrom = read
		}
		if len(buf) == fs.pagesPerChunk*pageSize {
			if err := flush(); err != nil {
				_ = rows.Close()
				return fail(fmt.Errorf("snapshot: %w", progress(err)))
			}
			if opts.guard != nil {
				if err := opts.guard(pages, fs.pageCount, pageSize); err != nil {
					_ = rows.Close()
					return fail(err)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fail(fmt.Errorf("snapshot: read pages: %w", progress(err)))
	}
	_ = rows.Close()
	if pages != fs.pageCount {
		return fail(fmt.Errorf("snapshot: the page stream held %d pages, the snapshot has %d", pages, fs.pageCount))
	}
	if len(buf) > 0 {
		if err := flush(); err != nil {
			return fail(fmt.Errorf("snapshot: %w", progress(err)))
		}
	}
	fs.cut = chunkIndex
	if digest != nil {
		fs.pageDigest = digest.Sum()
	}
	return fs, nil
}

// confirmed is the last check before a root can be recorded. The run must not
// have been cancelled (a cancelled PUT is not an upload), the stream cut every
// chunk, every chunk has a digest, and every chunk is accounted for: uploaded
// by this run, already held by the host, or a repeat of one that was. A chunk
// a cancelled worker dropped is none of the three.
func (fs *fileStream) confirmed(runCtx context.Context, cause func(error) error) error {
	if err := runCtx.Err(); err != nil {
		return fmt.Errorf("snapshot: the run ended before every chunk was confirmed: %w", cause(err))
	}
	if fs.cut != fs.chunkCount || len(fs.up.digests) != fs.chunkCount {
		return fmt.Errorf("snapshot: cut %d chunks, expected %d", fs.cut, fs.chunkCount)
	}
	for i, d := range fs.up.digests {
		if d == "" {
			return fmt.Errorf("snapshot: chunk %d was never sealed", i)
		}
	}
	if got := fs.up.uploaded.Load() + fs.up.held.Load() + fs.up.repeated.Load(); got != int64(fs.chunkCount) {
		return fmt.Errorf("snapshot: %d of %d chunks are confirmed on the host", got, fs.chunkCount)
	}
	return nil
}

// finish waits for the uploader and checks the cut.
func (fs *fileStream) finish(runCtx context.Context) error {
	fs.up.finish()
	if err := runCtx.Err(); err != nil {
		if c := context.Cause(runCtx); c != nil {
			err = c
		}
		return fmt.Errorf("snapshot: %w (after %d of %d chunks)", err, fs.cut, fs.chunkCount)
	}
	if fs.cut != fs.chunkCount {
		return fmt.Errorf("snapshot: cut %d chunks, expected %d", fs.cut, fs.chunkCount)
	}
	return nil
}

func (fs *fileStream) addStats(st *Stats) {
	st.Chunks += fs.chunkCount
	st.ChunksUploaded += int(fs.up.uploaded.Load())
	st.ChunksHeld += int(fs.up.held.Load())
	st.ChunksRepeated += int(fs.up.repeated.Load())
	st.ProbeErrors += int(fs.up.probeErrs.Load())
	st.BytesUploaded += fs.up.bytesUploaded.Load()
}

type capturedPartition struct {
	entry  PartitionEntry
	stream *fileStream
}

// capturePartition streams one partition from its own read transaction.
func capturePartition(runCtx context.Context, cfg Config, dek []byte, cancel context.CancelCauseFunc, cause func(error) error, part PartitionFile) (capturedPartition, error) {
	ptx, err := part.DB.BeginTx(runCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return capturedPartition{}, fmt.Errorf("snapshot: begin read of %s: %w", part.Path, cause(err))
	}
	// The first statement fixes the partition's read snapshot.
	var one int
	if err := ptx.QueryRowContext(runCtx, `SELECT 1`).Scan(&one); err != nil {
		_ = ptx.Rollback()
		return capturedPartition{}, fmt.Errorf("snapshot: read %s: %w", part.Path, cause(err))
	}
	fs, err := streamFile(runCtx, cfg, dek, cancel, cause, ptx, streamOpts{})
	_ = ptx.Rollback()
	if err != nil {
		return capturedPartition{}, fmt.Errorf("%s: %w", part.Path, err)
	}
	if err := fs.finish(runCtx); err != nil {
		return capturedPartition{}, fmt.Errorf("%s: %w", part.Path, err)
	}
	return capturedPartition{
		entry: PartitionEntry{
			Path: part.Path, Size: int64(fs.pageSize) * fs.pageCount, PageSize: fs.pageSize, PageCount: fs.pageCount,
			PagesPerChunk: fs.pagesPerChunk, Chunks: fs.up.digests,
		},
		stream: fs,
	}, nil
}

// Source is the tape access Restore needs; *computerevent.HTTPClient
// satisfies it.
type Source interface {
	EventsPage(ctx context.Context, computerID string, afterSequence uint64, pageSize int) ([]computerevent.DurableEvent, error)
	FetchPayload(ctx context.Context, computerID, artifactDigest string) ([]byte, error)
}

// RestoreConfig is what Restore needs.
type RestoreConfig struct {
	ComputerID string
	// DestPath is the state file to install (store.StateDBPath). Restore
	// refuses to replace an existing file.
	DestPath string
	Source   Source
	Chunks   ChunkStore
	Cipher   *computerevent.PrivateArtifactCipher
	// MaxSequence, when set, restricts the choice to snapshots whose store
	// head sequence is at or below it (a restore to an earlier point).
	MaxSequence uint64
	// Verify checks the unsealed file before it is installed: a version 1
	// record's witness against Record.WitnessRoot, a version 2 record's head row
	// against Record.StoreHeadSequence and StoreHead (the page digest is checked
	// by the install itself). Optional for a version 1 record; a version 2
	// record is refused when it is nil, because the head tie would be skipped.
	Verify func(ctx context.Context, record Record, path string) error
	// PartitionDir is the store's telemetry partition directory
	// (store.TelemetryPartitionDir). When set, whatever it holds is removed
	// and the snapshot's partitions are installed there before the state
	// file. A snapshot with partitions and no PartitionDir is refused: its
	// telemetry below the head would be lost without a word.
	PartitionDir string
	// CandidateBudget, when set, stops Install starting another candidate once
	// this long has passed since it began and a candidate has failed: a long
	// list of failures must not use the request the replay needs. The candidate
	// being installed is never cut off by it.
	CandidateBudget time.Duration
	// Budget, when set, decides the time a snapshot of size bytes may take to
	// install, or refuses it (ErrRestoreTooLarge) before anything is downloaded.
	// Nil: RestoreDeadline(size). A caller with a shorter request (the in-place
	// rematerialize) refuses what its request cannot hold.
	Budget func(size int64) (time.Duration, error)
	// Progress, when set, is told the phase and the bytes done at most every
	// ProgressEvery (default 30 s) and at each phase's start; the restore also
	// logs it, so a long restore is not mistaken for a hang.
	Progress      func(RestoreProgress)
	ProgressEvery time.Duration
}

// RestoreProgress is one report of a restore in progress.
type RestoreProgress struct {
	// Phase is "scan" (Done events seen), "download" (Done bytes written),
	// "probe" (a batch of the held-chunks question answered), "retry" (a chunk
	// GET is being tried again), "verify" (the check began) or "verify-beat"
	// (the check has not returned and is inside its own deadline: a timer, not
	// work observed). Every other report is work done.
	Phase      string
	Done, Size int64
}

// report logs a report and passes it on.
func (c RestoreConfig) report(p RestoreProgress) {
	log.Printf("snapshot: restore %s: %d of %d", p.Phase, p.Done, p.Size)
	c.notify(p)
}

// notify passes a report on without logging it (one per chunk).
func (c RestoreConfig) notify(p RestoreProgress) {
	if c.Progress != nil {
		c.Progress(p)
	}
}

// Candidate is a snapshot_recorded event seen on the tape.
type Candidate struct {
	EventID  string
	Digest   string
	Sequence uint64
}

// Restore installs the newest usable snapshot at cfg.DestPath and returns its
// record. It returns ErrNoSnapshot when the tape has none. The caller opens the
// store and lets the tape replay apply the events after
// Record.StoreHeadSequence.
func Restore(ctx context.Context, cfg RestoreConfig) (Record, error) {
	candidates, err := Scan(ctx, cfg.Source, cfg.ComputerID, nil)
	if err != nil {
		return Record{}, err
	}
	return Install(ctx, cfg, candidates)
}

// Install installs the newest usable of candidates (oldest first, as Scan
// returns them).
func Install(ctx context.Context, cfg RestoreConfig, candidates []Candidate) (Record, error) {
	if strings.TrimSpace(cfg.ComputerID) == "" || strings.TrimSpace(cfg.DestPath) == "" || cfg.Source == nil || cfg.Chunks == nil || cfg.Cipher == nil {
		return Record{}, errors.New("snapshot: computer id, destination, source, chunk store and cipher are required")
	}
	if _, err := os.Lstat(cfg.DestPath); err == nil {
		return Record{}, fmt.Errorf("snapshot: refusing to replace existing state file %s", cfg.DestPath)
	}
	if len(candidates) == 0 {
		return Record{}, ErrNoSnapshot
	}
	// One ceiling around every candidate: the per-candidate deadline scales with
	// its size, but however many candidates are tried the whole is bounded.
	var stopCeiling context.CancelFunc
	ctx, stopCeiling = context.WithTimeoutCause(ctx, restoreCeiling, fmt.Errorf("%w: the %s ceiling over every candidate", ErrRestoreDeadline, restoreCeiling))
	defer stopCeiling()
	var failures []error
	began := time.Now()
	for i := len(candidates) - 1; i >= 0; i-- {
		if cfg.CandidateBudget > 0 && len(failures) > 0 && time.Since(began) > cfg.CandidateBudget {
			failures = append(failures, fmt.Errorf("the %s candidate budget is spent after %d failed candidates; %d older ones were not tried", cfg.CandidateBudget, len(failures), i+1))
			break
		}
		record, err := restoreOne(ctx, cfg, candidates[i])
		if err == nil {
			return record, nil
		}
		if ctx.Err() != nil {
			if c := context.Cause(ctx); errors.Is(c, ErrRestoreDeadline) {
				return Record{}, c
			}
			return Record{}, ctx.Err()
		}
		if errors.Is(err, ErrRestoreDeadline) || errors.Is(err, ErrRestoreTooLarge) {
			return Record{}, fmt.Errorf("snapshot event %s (sequence %d): %w", candidates[i].EventID, candidates[i].Sequence, err)
		}
		failures = append(failures, fmt.Errorf("snapshot event %s (sequence %d): %w", candidates[i].EventID, candidates[i].Sequence, err))
	}
	return Record{}, fmt.Errorf("snapshot: no usable snapshot: %w", errors.Join(failures...))
}

// maxCandidates bounds the snapshots kept while scanning; older ones are only
// reached if the newer ones are unusable.
const maxCandidates = 4

// MaxCandidates is the number of newest snapshots a restore considers. The
// platform keeps at least this many snapshot roots live for a small store (two
// for a store over 8 GiB; internal/platform snapshot_roots.go), so the newest
// candidates' chunks survive.
const MaxCandidates = maxCandidates

// MaxRestoreAttempts caps how many snapshot events a staged restore tries
// (PlanCandidates keeps the newest). A candidate the host no longer holds
// costs one record fetch and a few probes, not a download.
//
// The cap is not what bounds the work: the time budget (RestoreConfig.
// CandidateBudget) is. The cap only keeps the list finite. A base up to the
// chain gap (360,000 events) below a checkpoint is reached within it iff the
// cadence inside the window is at least 360,000/1024 = 352 events; the
// producer's fastest cadence is the tick bound (10 minutes of appends, about
// 1,100 events at d@e's 1.8/s) or four minutes of replay at the measured rate,
// whichever is later.
const MaxRestoreAttempts = 1024

// Scan reads the tape from its start and returns the newest snapshot_recorded
// events (oldest first). visit, when set, sees every event in order and stops
// the scan by returning true; the stopping event itself is still considered.
func Scan(ctx context.Context, src Source, computerID string, visit func(computerevent.DurableEvent) (stop bool)) ([]Candidate, error) {
	return scan(ctx, src, computerID, maxCandidates, visit)
}

// ScanAll is Scan without the newest-four cut: every snapshot_recorded event
// the tape holds up to the stop (oldest first). The host prunes snapshot roots
// the tape keeps naming, so which of them is usable is for the install to find
// out (it probes the host), not for the scan to guess.
func ScanAll(ctx context.Context, src Source, computerID string, visit func(computerevent.DurableEvent) (stop bool)) ([]Candidate, error) {
	return scan(ctx, src, computerID, 0, visit)
}

// PlanCandidates is the restore's candidate list: the snapshot events at or
// below target and not further than bound events behind it (a base further
// back is a replay recovery refuses), oldest first, at most the newest
// MaxRestoreAttempts. The tape alone supplies them: a host cannot add one.
func PlanCandidates(all []Candidate, target, bound uint64) []Candidate {
	var out []Candidate
	for _, c := range all {
		if c.Sequence > target || (target > bound && c.Sequence < target-bound) {
			continue
		}
		out = append(out, c)
	}
	if len(out) > MaxRestoreAttempts {
		out = out[len(out)-MaxRestoreAttempts:]
	}
	return out
}

func scan(ctx context.Context, src Source, computerID string, limit int, visit func(computerevent.DurableEvent) (stop bool)) ([]Candidate, error) {
	if src == nil || strings.TrimSpace(computerID) == "" {
		return nil, errors.New("snapshot: source and computer id are required")
	}
	var candidates []Candidate
	after := uint64(0)
	for {
		page, err := src.EventsPage(ctx, computerID, after, scanPageSize)
		if err != nil {
			return nil, fmt.Errorf("snapshot: scan tape after %d: %w", after, err)
		}
		if len(page) == 0 {
			return candidates, nil
		}
		for _, durable := range page {
			event := durable.Request.Event
			after = event.Sequence
			if event.EventKind == computerevent.EventSnapshotRecorded && computerevent.IsSHA256(event.PayloadCommitment) {
				candidates = append(candidates, Candidate{EventID: event.EventID, Digest: event.PayloadCommitment, Sequence: event.Sequence})
				if limit > 0 && len(candidates) > limit {
					candidates = candidates[1:]
				}
			}
			if visit != nil && visit(durable) {
				return candidates, nil
			}
		}
	}
}

func restoreOne(ctx context.Context, cfg RestoreConfig, f Candidate) (rec Record, retErr error) {
	var deadlineCtx context.Context
	defer func() {
		if retErr != nil && deadlineCtx != nil {
			if c := context.Cause(deadlineCtx); errors.Is(c, ErrRestoreDeadline) {
				retErr = fmt.Errorf("%w (%v)", c, retErr)
			}
		}
	}()
	fetchCtx, stopFetch := context.WithTimeout(ctx, restoreStepTimeout)
	envelope, err := cfg.Source.FetchPayload(fetchCtx, cfg.ComputerID, f.Digest)
	stopFetch()
	if err != nil {
		return Record{}, fmt.Errorf("fetch record: %w", err)
	}
	plaintext, _, err := cfg.Cipher.Decrypt(ctx, envelope, cfg.ComputerID, f.EventID)
	if err != nil {
		return Record{}, fmt.Errorf("unseal record: %w", err)
	}
	var record Record
	if err := json.Unmarshal(plaintext, &record); err != nil {
		return Record{}, fmt.Errorf("decode record: %w", err)
	}
	if err := record.CheckForm(cfg.ComputerID); err != nil {
		return Record{}, err
	}
	// The head tie of a page-digest record is Verify's (the install does not
	// know the store's schema), so an install without one would skip it.
	if record.Version == VersionPageDigest && cfg.Verify == nil {
		return Record{}, errors.New("a version 2 record needs a Verify that checks its head row")
	}
	if cfg.MaxSequence != 0 && record.StoreHeadSequence > cfg.MaxSequence {
		return Record{}, fmt.Errorf("snapshot head %d is above the restore point %d", record.StoreHeadSequence, cfg.MaxSequence)
	}
	chunkBytes, err := record.StateChunkBytes()
	if err != nil {
		return Record{}, err
	}
	entry := record.Manifest.Files[0]

	// The deadline is the snapshot's own: known now, before anything is
	// downloaded. A shorter caller context still wins.
	budget := RestoreDeadline(entry.Size)
	if cfg.Budget != nil {
		var err error
		if budget, err = cfg.Budget(entry.Size); err != nil {
			return Record{}, err
		}
	}
	var stopDeadline context.CancelFunc
	ctx, stopDeadline = context.WithTimeoutCause(ctx, budget, fmt.Errorf("%w: %s for a %d-byte snapshot", ErrRestoreDeadline, budget, entry.Size))
	defer stopDeadline()
	deadlineCtx = ctx

	// A snapshot the host has pruned fails here, before a chunk is downloaded:
	// the restore tries the next older one, which may be a root the host keeps.
	// One request per filecas.HeldChunksBatch (1,024) digests, one after the
	// other: 21 requests for the paper's 20,992 chunks, 0.5 s at 25 ms a round
	// trip. Each has its own step timeout and counts as progress.
	err = probeChunksBatch(ctx, cfg.Chunks, recordChunkDigests(record), func() { cfg.notify(RestoreProgress{Phase: "probe"}) })
	if err != nil {
		return Record{}, err
	}

	dek, err := cfg.Cipher.ExportKeyForEscrow(ctx, cfg.ComputerID)
	if err != nil {
		return Record{}, fmt.Errorf("export key: %w", err)
	}
	defer clear(dek)

	if len(record.Partitions) > 0 && strings.TrimSpace(cfg.PartitionDir) == "" {
		return Record{}, errors.New("the snapshot holds telemetry partitions and the restore names no partition directory")
	}
	for _, part := range record.Partitions {
		if !validPartitionPath(part.Path) || part.PageSize <= 0 || part.PageCount <= 0 || part.PagesPerChunk <= 0 ||
			int64(part.PageSize)*part.PageCount != part.Size ||
			int64(part.PageSize)*int64(part.PagesPerChunk) > 2*ChunkSize ||
			int64(len(part.Chunks)) != (part.PageCount+int64(part.PagesPerChunk)-1)/int64(part.PagesPerChunk) {
			return Record{}, fmt.Errorf("partition %q geometry does not describe its chunks", part.Path)
		}
	}

	dir := filepath.Dir(cfg.DestPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Record{}, fmt.Errorf("create state directory: %w", err)
	}
	temp, err := os.CreateTemp(dir, ".snapshot-restore-*")
	if err != nil {
		return Record{}, fmt.Errorf("create staging file: %w", err)
	}
	tempPath := temp.Name()
	installed := false
	defer func() {
		if !installed {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()
	// A page-digest record is checked as the pages are written, before
	// anything opens the file (Verify included).
	var pages *PageDigest
	var sum io.Writer // stays a nil interface for a version 1 record
	if record.Version == VersionPageDigest {
		pages = NewPageDigest(record.PageSize, record.PageCount)
		sum = pages
	}
	if err := assemble(ctx, cfg, dek, entry.Chunks, entry.Size, chunkBytes, record.PageSize, temp, sum); err != nil {
		return Record{}, err
	}
	if pages != nil && pages.Sum() != record.PageDigest {
		return Record{}, errors.New("the restored pages do not match the record's page digest")
	}
	if cfg.Verify != nil {
		cfg.report(RestoreProgress{Phase: "verify", Done: entry.Size, Size: entry.Size})
		verifyErr := verifyWithHeartbeat(ctx, cfg, record, tempPath, entry.Size)
		if err := verifyErr; err != nil {
			return Record{}, fmt.Errorf("verify: %w", err)
		}
	}
	// The partitions go in before the state file: the state file's presence
	// is the restore's completion, and a stale partition of another lineage
	// never survives a restore.
	if strings.TrimSpace(cfg.PartitionDir) != "" {
		if err := installPartitions(ctx, cfg, dek, record.Partitions); err != nil {
			return Record{}, fmt.Errorf("install telemetry partitions: %w", err)
		}
	}
	// A stale WAL beside the destination would be applied to the new file.
	_ = os.Remove(cfg.DestPath + "-wal")
	_ = os.Remove(cfg.DestPath + "-shm")
	if err := os.Rename(tempPath, cfg.DestPath); err != nil {
		return Record{}, fmt.Errorf("install state file: %w", err)
	}
	installed = true
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return record, nil
}

// StateChunkBytes verifies the state manifest and its page cut. Call CheckForm
// first. Neither check authenticates the envelope, chunks or projection head.
func (record Record) StateChunkBytes() (int64, error) {
	if err := record.Manifest.VerifyRoot(); err != nil {
		return 0, fmt.Errorf("manifest: %w", err)
	}
	if len(record.Manifest.Files) != 1 || record.Manifest.Files[0].Path != StateFileName || record.Manifest.ComputerID != record.ComputerID {
		return 0, errors.New("manifest does not describe one state file of this computer")
	}
	entry := record.Manifest.Files[0]
	if entry.Size != record.PlaintextSize {
		return 0, errors.New("manifest size does not match the record")
	}
	// A page-cut record states its geometry: the chunks are page ranges of
	// pagesPerChunk pages and the file is pageCount pages. A record from the
	// VACUUM INTO era states none; its chunks are ChunkSize byte cuts, the
	// same cut, and are checked by the manifest size alone.
	chunkBytes := int64(ChunkSize)
	if record.PageSize != 0 || record.PageCount != 0 || record.PagesPerChunk != 0 {
		if record.PageSize <= 0 || record.PageCount <= 0 || record.PagesPerChunk <= 0 ||
			int64(record.PageSize)*record.PageCount != record.PlaintextSize ||
			int64(record.PageSize)*int64(record.PagesPerChunk) > 2*ChunkSize ||
			int64(len(entry.Chunks)) != (record.PageCount+int64(record.PagesPerChunk)-1)/int64(record.PagesPerChunk) {
			return 0, errors.New("record page geometry does not describe its manifest")
		}
		chunkBytes = int64(record.PageSize) * int64(record.PagesPerChunk)
	}

	return chunkBytes, nil
}

// CheckForm refuses a record whose form disagrees with its version, or
// that carries neither form: a Version record holds the logical witness and no
// page digest, a VersionPageDigest record holds the page digest, its geometry
// and no witness. It is the install's own check, so it does not depend on
// RestoreConfig.Verify, which may be absent.
func (record Record) CheckForm(computerID string) error {
	if (record.Version != Version && record.Version != VersionPageDigest) || record.ComputerID != computerID {
		return fmt.Errorf("record is version %d of computer %q", record.Version, record.ComputerID)
	}
	switch record.Version {
	case Version:
		if record.PageDigest != "" {
			return errors.New("a version 1 record carries a page digest")
		}
		if record.WitnessRoot == "" || record.SchemaHash == "" {
			return errors.New("a version 1 record carries no witness")
		}
	case VersionPageDigest:
		if record.WitnessRoot != "" || record.SchemaHash != "" {
			return errors.New("a version 2 record carries a witness")
		}
		if !computerevent.IsSHA256(record.PageDigest) {
			return errors.New("a version 2 record carries no valid page digest")
		}
		if record.PageSize <= 0 || record.PageCount <= 0 || record.PagesPerChunk <= 0 {
			return errors.New("a version 2 record states no page geometry")
		}
	}
	return nil
}

// recordChunkDigests is every chunk an install fetches: the state file's and
// the telemetry partitions'.
func recordChunkDigests(record Record) []string {
	var out []string
	for _, f := range record.Manifest.Files {
		out = append(out, f.Chunks...)
	}
	for _, part := range record.Partitions {
		out = append(out, part.Chunks...)
	}
	return out
}

var errChunkPruned = errors.New("the host no longer holds a chunk the root names: the root was pruned")

// probeChunksBatch asks the host which of the root's chunks it holds, in
// batches. A digest the host answers as not held prunes the root, even when a
// later batch fails; a cancelled context is an error; any other failure
// before a miss is "unknown", as a failed per-chunk probe always was: the
// download decides, and a transient fault does not drop the restore to an
// older snapshot.
func probeChunksBatch(ctx context.Context, store ChunkStore, chunks []string, onBatch func()) error {
	unique := make([]string, 0, len(chunks))
	seen := make(map[string]struct{}, len(chunks))
	for _, c := range chunks {
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			unique = append(unique, c)
		}
	}
	for start := 0; start < len(unique); start += filecas.HeldChunksBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		group := unique[start:min(start+filecas.HeldChunksBatch, len(unique))]
		stepCtx, stopStep := context.WithTimeout(ctx, restoreStepTimeout)
		held, err := store.RestorableChunks(stepCtx, group)
		stopStep()
		if onBatch != nil {
			onBatch()
		}
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			continue // unknown for this group; a miss in another still prunes
		}
		for _, c := range group {
			if !held[c] {
				return fmt.Errorf("the host no longer holds chunk %s: %w", c, errChunkPruned)
			}
		}
	}
	return nil
}

// assemble fetches, opens and writes the chunks of one file to w, checking
// the cut, and syncs and closes w.
func assemble(ctx context.Context, cfg RestoreConfig, dek []byte, chunks []string, size, chunkBytes int64, pageSize int, w *os.File, sum io.Writer) error {
	var written int64
	every := cfg.ProgressEvery
	if every <= 0 {
		every = 30 * time.Second
	}
	cfg.report(RestoreProgress{Phase: "download", Size: size})
	lastReport := time.Now()
	for i, digest := range chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Since(lastReport) >= every {
			lastReport = time.Now()
			cfg.report(RestoreProgress{Phase: "download", Done: written, Size: size})
		}
		// One retry of a GET that failed or timed out: a single network stall
		// must not discard a restore that is nearly done and fall back a
		// snapshot generation. The retry is progress the host can see.
		var sealed []byte
		var err error
		for attempt := 0; attempt < chunkGetAttempts; attempt++ {
			if attempt > 0 {
				cfg.notify(RestoreProgress{Phase: "retry", Done: written, Size: size})
				select {
				case <-time.After(chunkGetBackoff):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			stepCtx, stopStep := context.WithTimeout(ctx, restoreStepTimeout)
			sealed, err = cfg.Chunks.GetChunk(stepCtx, digest)
			stopStep()
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return fmt.Errorf("fetch chunk %s: %w", digest, err)
		}
		plain, err := filecas.OpenChunk(dek, cfg.ComputerID, digest, sealed)
		if err != nil {
			return fmt.Errorf("open chunk %s: %w", digest, err)
		}
		// Every chunk but the last is a whole range; the last is the rest.
		last := i == len(chunks)-1
		if int64(len(plain)) > chunkBytes || (!last && int64(len(plain)) != chunkBytes) {
			return fmt.Errorf("chunk %d has %d bytes, the cut is %d", i, len(plain), chunkBytes)
		}
		if pageSize != 0 && len(plain)%pageSize != 0 {
			return fmt.Errorf("chunk %d has %d bytes, not a whole number of %d-byte pages", i, len(plain), pageSize)
		}
		if sum != nil {
			_, _ = sum.Write(plain)
		}
		n, err := w.Write(plain)
		written += int64(n)
		if err != nil {
			return fmt.Errorf("write %s: %w", w.Name(), err)
		}
		cfg.notify(RestoreProgress{Phase: "download", Done: written, Size: size})
	}
	if written != size {
		return fmt.Errorf("restored %d bytes, the manifest has %d", written, size)
	}
	if err := w.Chmod(0o600); err != nil {
		return err
	}
	if err := w.Sync(); err != nil {
		return err
	}
	return w.Close()
}

// installPartitions empties cfg.PartitionDir and writes the snapshot's
// partitions into it.
func installPartitions(ctx context.Context, cfg RestoreConfig, dek []byte, parts []PartitionEntry) error {
	dir := cfg.PartitionDir
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if len(parts) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, part := range parts {
		name := strings.TrimPrefix(part.Path, PartitionDirName+"/")
		temp, err := os.CreateTemp(dir, ".partition-restore-*")
		if err != nil {
			return err
		}
		if err := assemble(ctx, cfg, dek, part.Chunks, part.Size, int64(part.PageSize)*int64(part.PagesPerChunk), part.PageSize, temp, nil); err != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
			return fmt.Errorf("%s: %w", part.Path, err)
		}
		if err := os.Rename(temp.Name(), filepath.Join(dir, name)); err != nil {
			_ = os.Remove(temp.Name())
			return err
		}
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// verifyHeartbeatEvery paces the verify heartbeat (a var for tests).
var verifyHeartbeatEvery = 5 * time.Second

// verifyWithHeartbeat runs cfg.Verify under RestoreVerifyDeadline(size) and
// reports a "verify-beat" every verifyHeartbeatEvery until the check returns
// or that deadline passes. The beat is deadline-bounded, NOT tied to the
// check making progress: the pure-Go SQLite driver (modernc.org/sqlite
// v1.49.0) offers no progress handler to beat from, so a check that hangs
// keeps the host's liveness until its own deadline ends it, the worst being
// RestoreVerifyDeadline: 1 h 6 m at 82 GiB, 2 h 26 m at 200 GiB. The host's
// 25-minute stall rule does not catch a hung check; the deadline does.
func verifyWithHeartbeat(ctx context.Context, cfg RestoreConfig, record Record, path string, size int64) error {
	// The check ends in exactly three ways: it returns, its deadline passes,
	// or the caller's context ends. Each of them first sets stopped under mu
	// and only then lets the check see its context end (cancel), and a beat
	// is reported with mu held. So every beat completes before the check can
	// observe the end of its context, and no beat starts after stopped is
	// set: "no beat after the check ended" is an ordering, not a timing.
	// cfg.notify must not take mu or call back here (the one consumer sets an
	// atomic counter; internal/autoputer/store_split_gate.go bump).
	deadline := verifyDeadlineFor(size)
	vctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var mu sync.Mutex
	var stopped, timedOut bool
	stop := func(pastDeadline bool) {
		mu.Lock()
		if pastDeadline && !stopped {
			timedOut = true
		}
		stopped = true
		mu.Unlock()
		cancel()
	}
	timer := time.AfterFunc(deadline, func() { stop(true) })
	defer timer.Stop()
	unhook := context.AfterFunc(ctx, func() { stop(false) })
	defer unhook()
	defer cancel()
	done := make(chan struct{})
	beats := make(chan struct{})
	go func() {
		defer close(beats)
		t := time.NewTicker(verifyHeartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-vctx.Done():
				return
			case <-t.C:
				mu.Lock()
				if stopped {
					mu.Unlock()
					return
				}
				cfg.notify(RestoreProgress{Phase: "verify-beat", Done: size, Size: size})
				mu.Unlock()
			}
		}
	}()
	// Every way out of this function, a panic of Verify included, ends the
	// beat first and joins its goroutine.
	defer func() {
		stop(false)
		close(done)
		<-beats
	}()
	err := cfg.Verify(vctx, record, path)
	mu.Lock()
	late := timedOut
	mu.Unlock()
	if err != nil && late {
		return fmt.Errorf("the integrity check ran past its %s deadline: %w", deadline, err)
	}
	return err
}
