package storeoffline

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"modernc.org/sqlite/vfs"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	"github.com/yusefmosiah/go-choir/internal/storetables"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// SealedChunkSchema and SealedChunkSchemaVersion identify an offline
// measurement produced directly over a pinned read-only directory of sealed
// snapshot chunks without materializing a plaintext SQLite file on disk.
const (
	SealedChunkSchema        = "choir.store-offline-sealed-chunk-measurement"
	SealedChunkSchemaVersion = 1

	// DefaultSealedCacheChunks bounds plaintext chunk cache memory to 16 chunks
	// (64 MiB for 4 MiB snapshot cuts) by default.
	DefaultSealedCacheChunks = 16
	// MaxSealedCacheChunks caps caller-configured cache memory to 64 chunks
	// (256 MiB for 4 MiB cuts) so offline measurement cannot exhaust host RAM.
	MaxSealedCacheChunks = 64

	// DefaultSealedSQLiteCacheKiB bounds SQLite's own page cache to 2 MiB.
	DefaultSealedSQLiteCacheKiB = 2048
	// MaxSealedSQLiteCacheKiB caps SQLite's page cache to 64 MiB.
	MaxSealedSQLiteCacheKiB = 65536
)

// SealedChunkOptions configures one bounded, read-only offline measurement
// directly over an isolated, pinned directory of sealed v2 snapshot chunks.
// No plaintext SQLite copy is ever assembled on disk.
type SealedChunkOptions struct {
	// SealedDir is the isolated read-only directory holding "record" (the
	// encrypted snapshot.Record envelope) and the exact manifest chunk files
	// named by lowercase SHA-256. Required.
	SealedDir string
	// ComputerID is the computer whose sealed snapshot is being measured.
	// Required; must match the authenticated record and SQLite head.
	ComputerID string
	// RecordEventID is the event ID under which the snapshot record envelope
	// was encrypted (computerevent.PrivateArtifactCipher AAD). Required.
	RecordEventID string
	// ExpectedRecordSHA256 is the independently trusted lowercase SHA-256 of
	// the encrypted "record" file bytes. Required; changes fail closed.
	ExpectedRecordSHA256 string
	// Key is the 32-byte computer DEK used to open the record envelope and
	// chunks. Copied internally and zeroed on return. Required unless Cipher
	// is supplied.
	Key []byte
	// Cipher optionally provides a pre-built PrivateArtifactCipher (tests).
	// When nil, one is built from ComputerID and Key.
	Cipher *computerevent.PrivateArtifactCipher

	// ExpectedHeadSequence and ExpectedHead optionally verify the store's
	// recorded projection head in addition to matching the snapshot record.
	ExpectedHeadSequence uint64
	ExpectedHead         string

	// CacheChunks is the bounded plaintext LRU chunk cache capacity.
	// Zero defaults to DefaultSealedCacheChunks; values above
	// MaxSealedCacheChunks are refused.
	CacheChunks int
	// SQLiteCacheKiB is the bounded SQLite page cache in KiB.
	// Zero defaults to DefaultSealedSQLiteCacheKiB; values above
	// MaxSealedSQLiteCacheKiB are refused.
	SQLiteCacheKiB int
	// BatchRows bounds row batches in the logical walks (default 2000).
	BatchRows int
	// Now is the clock (tests). Nil means time.Now.
	Now func() time.Time

	// afterScan is an internal test hook executed between the SQLite read
	// transaction commit and the final verification pass.
	afterScan func()
}

// SealedIOStats records the bounded I/O and cache behavior of one sealed-chunk
// measurement run. CiphertextReadBytes includes both full authentication sweeps
// plus all SQLite VFS reads.
type SealedIOStats struct {
	PlaintextBytes      int64   `json:"plaintext_bytes"`
	CiphertextReadBytes int64   `json:"ciphertext_read_bytes"`
	ChunkCount          int     `json:"chunk_count"`
	ChunkOpens          int     `json:"chunk_opens"`
	CacheCapacityChunks int     `json:"cache_capacity_chunks"`
	CachePeakChunks     int     `json:"cache_peak_chunks"`
	CacheHits           int64   `json:"cache_hits"`
	CacheMisses         int64   `json:"cache_misses"`
	Amplification       float64 `json:"amplification"`
}

// SealedChunkResult is the validated result of RunSealedChunks.
type SealedChunkResult struct {
	Report *Report
	// Raw is the canonical JSON encoding of Report (validated by
	// DecodeAndValidateSealedChunkReport).
	Raw []byte
	IO  SealedIOStats
}

type chunkCacheEntry struct {
	index int
	plain []byte
}

// chunkView serves a single read-only SQLite VFS view directly over
// authenticated sealed chunks with a strictly bounded, zero-on-evict LRU
// plaintext cache. Only snapshot.StateFileName is visible; sidecars return
// fs.ErrNotExist.
type chunkView struct {
	ctx        context.Context
	record     snapshot.Record
	source     *pinnedSource
	key        []byte
	cut        int64
	cacheCap   int
	lru        *list.List
	entries    map[int]*list.Element
	peakCached int
	opens      int
	hits       int64
	misses     int64
}

func newChunkView(ctx context.Context, record snapshot.Record, source *pinnedSource, key []byte, cut int64, cacheCap int) *chunkView {
	if cacheCap < 1 {
		cacheCap = 1
	}
	return &chunkView{
		ctx:      ctx,
		record:   record,
		source:   source,
		key:      key,
		cut:      cut,
		cacheCap: cacheCap,
		lru:      list.New(),
		entries:  make(map[int]*list.Element, cacheCap),
	}
}

type viewSize int64

func (s viewSize) Name() string       { return snapshot.StateFileName }
func (s viewSize) Size() int64        { return int64(s) }
func (s viewSize) Mode() fs.FileMode  { return 0400 }
func (s viewSize) ModTime() time.Time { return time.Time{} }
func (s viewSize) IsDir() bool        { return false }
func (s viewSize) Sys() any           { return nil }

type viewFile struct{ *io.SectionReader }

func (f viewFile) Stat() (fs.FileInfo, error) { return viewSize(f.Size()), nil }
func (f viewFile) Close() error               { return nil }

func (v *chunkView) Open(name string) (fs.File, error) {
	if name != snapshot.StateFileName {
		return nil, fs.ErrNotExist
	}
	return viewFile{io.NewSectionReader(v, 0, v.record.PlaintextSize)}, nil
}

// discard zeroes and releases every cached plaintext chunk buffer.
func (v *chunkView) discard() {
	if v == nil || v.lru == nil {
		return
	}
	for elem := v.lru.Front(); elem != nil; elem = elem.Next() {
		entry := elem.Value.(*chunkCacheEntry)
		clear(entry.plain)
		entry.plain = nil
	}
	v.lru.Init()
	clear(v.entries)
}

func (v *chunkView) fetchAuthenticated(i int) ([]byte, error) {
	if err := v.ctx.Err(); err != nil {
		return nil, err
	}
	if i < 0 || i >= len(v.record.Manifest.Files[0].Chunks) {
		return nil, errors.New("storeoffline: chunk index out of range")
	}
	id := v.record.Manifest.Files[0].Chunks[i]
	// One cut plus framing: sealed chunk ciphertext is bounded by cut + framing.
	b, err := v.source.get(id, v.cut+4096)
	if err != nil {
		return nil, err
	}
	plain, err := filecas.OpenChunk(v.key, v.record.ComputerID, id, b)
	if err != nil {
		return nil, err
	}
	wantLen := min(v.cut, v.record.PlaintextSize-int64(i)*v.cut)
	if int64(len(plain)) != wantLen {
		clear(plain)
		return nil, errors.New("storeoffline: wrong decrypted chunk length")
	}
	v.opens++
	return plain, nil
}

func (v *chunkView) load(i int) ([]byte, error) {
	if err := v.ctx.Err(); err != nil {
		return nil, err
	}
	if v.lru == nil {
		v.lru = list.New()
	}
	if v.entries == nil {
		v.entries = make(map[int]*list.Element, max(v.cacheCap, 1))
	}
	if v.cacheCap < 1 {
		v.cacheCap = 1
	}
	if elem, ok := v.entries[i]; ok {
		v.lru.MoveToFront(elem)
		v.hits++
		return elem.Value.(*chunkCacheEntry).plain, nil
	}
	v.misses++
	plain, err := v.fetchAuthenticated(i)
	if err != nil {
		return nil, err
	}
	for v.lru.Len() >= v.cacheCap {
		oldest := v.lru.Back()
		if oldest == nil {
			break
		}
		v.lru.Remove(oldest)
		evicted := oldest.Value.(*chunkCacheEntry)
		delete(v.entries, evicted.index)
		clear(evicted.plain)
		evicted.plain = nil
	}
	elem := v.lru.PushFront(&chunkCacheEntry{index: i, plain: plain})
	v.entries[i] = elem
	if v.lru.Len() > v.peakCached {
		v.peakCached = v.lru.Len()
	}
	return plain, nil
}

func (v *chunkView) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	n := 0
	for n < len(p) {
		if off >= v.record.PlaintextSize {
			return n, io.EOF
		}
		plain, err := v.load(int(off / v.cut))
		if err != nil {
			return n, err
		}
		k := copy(p[n:], plain[off%v.cut:])
		off += int64(k)
		n += k
	}
	return n, nil
}

// verify authenticates every chunk in manifest order directly from the pinned
// source (bypassing and clearing the LRU cache so cached bytes can never mask
// an on-disk tamper or an unread corrupt page), verifies the v2 PageDigest,
// and returns the lowercase SHA-256 of the full plaintext stream.
func (v *chunkView) verify() (string, error) {
	v.discard()
	defer v.discard()
	pages := snapshot.NewPageDigest(v.record.PageSize, v.record.PageCount)
	content := sha256.New()
	for i := range v.record.Manifest.Files[0].Chunks {
		plain, err := v.fetchAuthenticated(i)
		if err != nil {
			return "", fmt.Errorf("storeoffline: verify chunk %d: %w", i, err)
		}
		_, _ = pages.Write(plain)
		_, _ = content.Write(plain)
		clear(plain)
	}
	if pages.Sum() != v.record.PageDigest {
		return "", errors.New("storeoffline: page digest mismatch")
	}
	return hex.EncodeToString(content.Sum(nil)), nil
}

// RunSealedChunks measures a standalone v2 sealed snapshot directly from an
// isolated, pinned read-only directory of encrypted chunks without writing any
// plaintext SQLite file to disk.
func RunSealedChunks(ctx context.Context, opts SealedChunkOptions) (*SealedChunkResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(opts.SealedDir)
	if dir == "" {
		return nil, errors.New("storeoffline: sealed directory is required")
	}
	computer := strings.TrimSpace(opts.ComputerID)
	if computer == "" {
		return nil, errors.New("storeoffline: computer id is required")
	}
	recordEventID := strings.TrimSpace(opts.RecordEventID)
	if recordEventID == "" {
		return nil, errors.New("storeoffline: record event id is required")
	}
	wantPinHex := strings.TrimSpace(opts.ExpectedRecordSHA256)
	if !validSHA256(wantPinHex) {
		return nil, errors.New("storeoffline: expected record sha256 must be a 64-char lowercase SHA-256")
	}
	pinBytes, err := hex.DecodeString(wantPinHex)
	if err != nil || len(pinBytes) != 32 {
		return nil, errors.New("storeoffline: invalid expected record sha256")
	}
	var pin [32]byte
	copy(pin[:], pinBytes)

	cacheChunks := opts.CacheChunks
	if cacheChunks == 0 {
		cacheChunks = DefaultSealedCacheChunks
	}
	if cacheChunks < 1 || cacheChunks > MaxSealedCacheChunks {
		return nil, fmt.Errorf("storeoffline: cache chunks %d outside [1, %d]", cacheChunks, MaxSealedCacheChunks)
	}
	sqliteCacheKiB := opts.SQLiteCacheKiB
	if sqliteCacheKiB == 0 {
		sqliteCacheKiB = DefaultSealedSQLiteCacheKiB
	}
	if sqliteCacheKiB < 256 || sqliteCacheKiB > MaxSealedSQLiteCacheKiB {
		return nil, fmt.Errorf("storeoffline: sqlite cache %d KiB outside [256, %d]", sqliteCacheKiB, MaxSealedSQLiteCacheKiB)
	}
	batch := opts.BatchRows
	if batch <= 0 {
		batch = 2000
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	cipher := opts.Cipher
	var keyCopy []byte
	if cipher == nil {
		if len(opts.Key) != 32 {
			return nil, errors.New("storeoffline: 32-byte key is required")
		}
		keyCopy = append([]byte(nil), opts.Key...)
		defer clear(keyCopy)
		cipher, err = computerevent.NewPrivateArtifactCipher(computer, keyCopy)
		if err != nil {
			return nil, fmt.Errorf("storeoffline: init cipher: %w", err)
		}
	}

	logicalStart := nowFn().UTC()
	wallStart := time.Now()
	src, err := pinDirectory(dir)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	if err := src.pin("record"); err != nil {
		return nil, err
	}
	envelope, err := src.get("record", computerevent.MaxPrivatePlaintextBytes)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(envelope) != pin {
		return nil, errors.New("storeoffline: sealed record digest does not match expected pin")
	}
	rawRecord, meta, err := cipher.Decrypt(ctx, envelope, computer, recordEventID)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: decrypt record: %w", err)
	}
	var r snapshot.Record
	if err := json.Unmarshal(rawRecord, &r); err != nil {
		return nil, fmt.Errorf("storeoffline: decode snapshot record: %w", err)
	}
	if meta.MediaType != snapshot.RecordMediaType || r.Version != snapshot.VersionPageDigest || len(r.Partitions) != 0 {
		return nil, errors.New("storeoffline: expected standalone v2 state record without partitions")
	}
	if err := r.CheckForm(computer); err != nil {
		return nil, fmt.Errorf("storeoffline: snapshot record form: %w", err)
	}
	cut, err := r.StateChunkBytes()
	if err != nil {
		return nil, fmt.Errorf("storeoffline: snapshot chunk bytes: %w", err)
	}
	entry := r.Manifest.Files[0]
	// Bound both factors before trusting the cut. SQLite permits only
	// power-of-two pages from 512 through 65536 bytes.
	if entry.Size <= 0 || r.PageSize < 512 || r.PageSize > 65536 || r.PageSize&(r.PageSize-1) != 0 ||
		r.PagesPerChunk > 2*snapshot.ChunkSize/r.PageSize || r.PageCount != entry.Size/int64(r.PageSize) {
		return nil, errors.New("storeoffline: invalid SQLite page geometry")
	}
	if err := src.bind(entry.Chunks); err != nil {
		return nil, err
	}
	dek, err := cipher.ExportKeyForEscrow(ctx, computer)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: export key: %w", err)
	}
	defer clear(dek)

	view := newChunkView(ctx, r, src, dek, cut, cacheChunks)
	defer view.discard()
	hash, err := view.verify()
	if err != nil {
		return nil, err
	}
	vfsName, reg, err := vfs.New(view)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: register vfs: %w", err)
	}
	defer reg.Close()

	dsn := fmt.Sprintf("file:%s?mode=ro&immutable=1&vfs=%s&_pragma=query_only(1)&_pragma=temp_store(memory)&_pragma=cache_size(-%d)",
		snapshot.StateFileName, vfsName, sqliteCacheKiB)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: open sealed vfs: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("storeoffline: begin read-only tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var readOnly, tempStore int
	if err := tx.QueryRowContext(ctx, "PRAGMA query_only").Scan(&readOnly); err != nil {
		return nil, fmt.Errorf("storeoffline: check query_only: %w", err)
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&tempStore); err != nil {
		return nil, fmt.Errorf("storeoffline: check temp_store: %w", err)
	}
	if readOnly != 1 || tempStore != 2 {
		return nil, errors.New("storeoffline: unsafe SQLite connection settings")
	}
	var check string
	if err := tx.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check); err != nil {
		return nil, fmt.Errorf("storeoffline: quick_check: %w", err)
	}
	if check != "ok" {
		return nil, fmt.Errorf("storeoffline: quick_check failed: %s", check)
	}
	head, err := readSnapshotHead(ctx, tx, wantPinHex)
	if err != nil {
		return nil, err
	}
	if err := checkExpected(head, Options{
		ExpectedComputerID:   computer,
		ExpectedHeadSequence: r.StoreHeadSequence,
		ExpectedHead:         r.StoreHead,
	}); err != nil {
		return nil, err
	}
	if err := checkExpected(head, Options{
		ExpectedHeadSequence: opts.ExpectedHeadSequence,
		ExpectedHead:         opts.ExpectedHead,
	}); err != nil {
		return nil, err
	}
	regFence, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return nil, fmt.Errorf("storeoffline: store version registry: %w", err)
	}
	markers, _, err := versionfence.ReadStoreMarkers(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: read store markers: %w", err)
	}
	expectedRef := versionfence.SnapshotRef{SnapshotID: r.Manifest.Root, ComputerID: computer, Sequence: r.StoreHeadSequence, CanonicalHead: r.StoreHead}
	actualRef := versionfence.SnapshotRef{SnapshotID: r.Manifest.Root, ComputerID: head.ComputerID, Sequence: head.HeadSequence, CanonicalHead: head.CanonicalEventHead}
	if err := regFence.CheckRestore(versionfence.RestoreManifest{Snapshot: actualRef, Floor: r.StoreFloor, Markers: markers}, expectedRef); err != nil {
		return nil, fmt.Errorf("storeoffline: compatibility fence: %w", err)
	}
	reading, err := storetables.ReadComplete(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: complete physical reading: %w", err)
	}
	if reading.Header.PageSize != int64(r.PageSize) || reading.Header.PageCount != r.PageCount {
		return nil, errors.New("storeoffline: SQLite header geometry mismatch")
	}
	physical, err := buildPhysical(reading, entry.Size)
	if err != nil {
		return nil, err
	}
	logical, err := collectLogical(ctx, tx, logicalStart, batch)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("storeoffline: commit read-only tx: %w", err)
	}
	if opts.afterScan != nil {
		opts.afterScan()
	}
	endHash, err := view.verify()
	if err != nil {
		return nil, err
	}
	if endHash != hash {
		return nil, errors.New("storeoffline: sealed chunks changed during reading")
	}
	if err := src.check(); err != nil {
		return nil, err
	}
	finalEnv, err := src.get("record", computerevent.MaxPrivatePlaintextBytes)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(finalEnv) != pin {
		return nil, errors.New("storeoffline: sealed record changed during reading")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	head.ContentSHA256 = hash
	finished := logicalStart.Add(time.Since(wallStart)).UTC()
	bounds := Bounds{
		StartedAt:        logicalStart,
		FinishedAt:       finished,
		ElapsedMillis:    finished.Sub(logicalStart).Milliseconds(),
		PerTreeCapMillis: 0,
		ReadTransaction:  "single read-only immutable transaction over sealed chunks",
		Complete:         true,
		InputUnchanged:   true,
		SidecarsAbsent:   true,
		BatchRows:        batch,
	}
	if deadline, ok := ctx.Deadline(); ok {
		bounds.Deadline = deadline.UTC()
	}
	rep := &Report{
		Schema:        SealedChunkSchema,
		SchemaVersion: SealedChunkSchemaVersion,
		State:         StateComplete,
		Snapshot:      head,
		Bounds:        bounds,
		Scope:         Scope,
		ReadingNotes:  append([]string(nil), ReadingNotes...),
		Physical:      physical,
		Logical:       logical,
	}
	rep.ReportSHA256, err = CanonicalReportSHA256(rep)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(rep)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: encode sealed report: %w", err)
	}
	validated, err := DecodeAndValidateSealedChunkReport(encoded)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: validate sealed report: %w", err)
	}
	if validated.ReportSHA256 != rep.ReportSHA256 {
		return nil, errors.New("storeoffline: encoded sealed report digest changed")
	}
	if err := src.check(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	amp := 0.0
	if r.PlaintextSize > 0 {
		amp = float64(src.read) / float64(r.PlaintextSize)
	}
	return &SealedChunkResult{
		Report: validated,
		Raw:    encoded,
		IO: SealedIOStats{
			PlaintextBytes:      r.PlaintextSize,
			CiphertextReadBytes: src.read,
			ChunkCount:          len(entry.Chunks),
			ChunkOpens:          view.opens,
			CacheCapacityChunks: cacheChunks,
			CachePeakChunks:     view.peakCached,
			CacheHits:           view.hits,
			CacheMisses:         view.misses,
			Amplification:       amp,
		},
	}, nil
}

// ValidateSealedChunkReport enforces the sealed-chunk report contract: known
// schema, no invented regular-file stamp, valid record SHA-256 snapshot ID,
// exact physical reconciliation, complete logical coverage and matching digest.
func ValidateSealedChunkReport(rep *Report) error {
	if rep == nil {
		return errors.New("storeoffline: nil report")
	}
	if rep.Schema != SealedChunkSchema || rep.SchemaVersion != SealedChunkSchemaVersion {
		return fmt.Errorf("storeoffline: report schema %q version %d is not %q version %d", rep.Schema, rep.SchemaVersion, SealedChunkSchema, SealedChunkSchemaVersion)
	}
	if rep.Snapshot.File != (FileStamp{}) {
		return errors.New("storeoffline: sealed-chunk report must not carry a regular-file stamp")
	}
	if !validSHA256(rep.Snapshot.ID) {
		return errors.New("storeoffline: sealed-chunk report snapshot id must be a lowercase SHA-256 record pin")
	}
	return validateReportBody(rep, rep.Physical.FileBytes)
}

// DecodeAndValidateSealedChunkReport decodes strict JSON and validates a
// sealed-chunk report.
func DecodeAndValidateSealedChunkReport(raw []byte) (*Report, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var rep Report
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("storeoffline: decode sealed-chunk report: %w", err)
	}
	if dec.More() {
		return nil, errors.New("storeoffline: sealed-chunk report has trailing JSON")
	}
	if err := ValidateSealedChunkReport(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// DecodeAndValidateAnyReport decodes strict JSON and validates either a
// file-backed report (SchemaName v2) or a sealed-chunk report
// (SealedChunkSchema v1), refusing any unknown schema or version.
func DecodeAndValidateAnyReport(raw []byte) (*Report, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var rep Report
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("storeoffline: decode report: %w", err)
	}
	if dec.More() {
		return nil, errors.New("storeoffline: report has trailing JSON")
	}
	if err := ValidateAnyReport(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// ValidateAnyReport dispatches validation by explicit schema name.
func ValidateAnyReport(rep *Report) error {
	if rep == nil {
		return errors.New("storeoffline: nil report")
	}
	switch rep.Schema {
	case SchemaName:
		return ValidateReport(rep)
	case SealedChunkSchema:
		return ValidateSealedChunkReport(rep)
	default:
		return fmt.Errorf("storeoffline: unknown report schema %q version %d", rep.Schema, rep.SchemaVersion)
	}
}
