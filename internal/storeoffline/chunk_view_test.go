package storeoffline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"modernc.org/sqlite/vfs"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	"github.com/yusefmosiah/go-choir/internal/storetables"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// Single connection, synthetic ciphertext source. Only the state file is
// visible. SectionReader gives each SQLite open an independent seek cursor.
type chunkView struct {
	ctx    context.Context
	record snapshot.Record
	source *pinnedSource
	key    []byte
	cut    int64
	cached int
	plain  []byte
	opens  int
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

func (v *chunkView) discard() { clear(v.plain); v.plain = nil }
func (v *chunkView) load(i int) error {
	if err := v.ctx.Err(); err != nil {
		return err
	}
	if v.plain != nil && i == v.cached {
		return nil
	}
	v.discard()
	id := v.record.Manifest.Files[0].Chunks[i]
	// One cut plus framing. The synthetic source never stores larger
	// ciphertext than the existing raw chunk format.
	b, err := v.source.get(id, v.cut+4096)
	if err != nil {
		return err
	}
	plain, err := filecas.OpenChunk(v.key, v.record.ComputerID, id, b)
	if err != nil {
		return err
	}
	if int64(len(plain)) != min(v.cut, v.record.PlaintextSize-int64(i)*v.cut) {
		clear(plain)
		return errors.New("wrong chunk length")
	}
	v.opens++
	v.cached, v.plain = i, plain
	return nil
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
		if err := v.load(int(off / v.cut)); err != nil {
			return n, err
		}
		k := copy(p[n:], v.plain[off%v.cut:])
		off += int64(k)
		n += k
	}
	return n, nil
}

// Authenticate even pages SQLite never reads. Both passes bypass the cache.
func (v *chunkView) verify() (string, error) {
	v.discard()
	defer v.discard()
	pages := snapshot.NewPageDigest(v.record.PageSize, v.record.PageCount)
	content := sha256.New()
	for i := range v.record.Manifest.Files[0].Chunks {
		if err := v.load(i); err != nil {
			return "", fmt.Errorf("chunk %d: %w", i, err)
		}
		pages.Write(v.plain)
		content.Write(v.plain)
	}
	if pages.Sum() != v.record.PageDigest {
		return "", errors.New("page digest mismatch")
	}
	return fmt.Sprintf("%x", content.Sum(nil)), nil
}

const chunkSchema = "choir.synthetic-chunk-measurement"

type syntheticReading struct {
	raw   []byte
	opens int
	read  int64
}

// This independent schema has no file stamp. ID pins the entire encrypted
// record, including the authenticated manifest, geometry and page digest.
func decodeChunkReport(raw []byte, pin [32]byte, r snapshot.Record, contentSHA string) (*Report, error) {
	var rep Report
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("trailing report data")
	}
	canonical, err := json.Marshal(rep)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, errors.New("noncanonical chunk report")
	}
	h := rep.Snapshot
	if rep.Schema != chunkSchema || rep.SchemaVersion != 1 || h.File != (FileStamp{}) ||
		h.ID != fmt.Sprintf("%x", pin) || !validSHA256(contentSHA) ||
		rep.Physical.PageSize != int64(r.PageSize) || rep.Physical.PageCount != r.PageCount {
		return nil, errors.New("report does not match pinned source")
	}
	if err := checkExpected(h, Options{ExpectedComputerID: r.ComputerID, ExpectedHead: r.StoreHead, ExpectedHeadSequence: r.StoreHeadSequence, ExpectedContentSHA256: contentSHA}); err != nil {
		return nil, err
	}
	if err := validateReportBody(&rep, r.PlaintextSize); err != nil {
		return nil, err
	}
	return &rep, nil
}

// The synthetic event and trusted record hash are supplied independently
// of the source. There is no lookup, fallback root, install or tape replay.
func measureSynthetic(ctx context.Context, cipher *computerevent.PrivateArtifactCipher, computer, dir string, pin [32]byte, now time.Time, afterScan func()) (*syntheticReading, error) {
	// Use the same logical clock as the reference, measuring only this run.
	started := time.Now()
	src, err := pinDirectory(dir)
	if err != nil {
		return nil, err
	}
	defer src.root.Close()
	if err := src.pin("record"); err != nil {
		return nil, err
	}
	envelope, err := src.get("record", computerevent.MaxPrivatePlaintextBytes)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(envelope) != pin {
		return nil, errors.New("record changed")
	}
	raw, meta, err := cipher.Decrypt(ctx, envelope, computer, "synthetic-event")
	if err != nil {
		return nil, err
	}
	var r snapshot.Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if meta.MediaType != snapshot.RecordMediaType || r.Version != snapshot.VersionPageDigest || len(r.Partitions) != 0 {
		return nil, errors.New("expected standalone v2 state record")
	}
	if err := r.CheckForm(computer); err != nil {
		return nil, err
	}
	cut, err := r.StateChunkBytes()
	if err != nil {
		return nil, err
	}
	entry := r.Manifest.Files[0]
	// Bound both factors before trusting the cut. SQLite permits only
	// power-of-two pages from 512 through 65536 bytes.
	if entry.Size <= 0 || r.PageSize < 512 || r.PageSize > 65536 || r.PageSize&(r.PageSize-1) != 0 ||
		r.PagesPerChunk > 2*snapshot.ChunkSize/r.PageSize || r.PageCount != entry.Size/int64(r.PageSize) {
		return nil, errors.New("invalid SQLite page geometry")
	}
	if err := src.bind(entry.Chunks); err != nil {
		return nil, err
	}
	key, err := cipher.ExportKeyForEscrow(ctx, computer)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	view := &chunkView{ctx: ctx, record: r, source: src, key: key, cut: cut}
	defer view.discard()
	hash, err := view.verify()
	if err != nil {
		return nil, err
	}
	name, reg, err := vfs.New(view)
	if err != nil {
		return nil, err
	}
	defer reg.Close()
	db, err := sql.Open("sqlite", "file:"+snapshot.StateFileName+"?mode=ro&immutable=1&vfs="+name+"&_pragma=query_only(1)&_pragma=temp_store(memory)&_pragma=cache_size(-2048)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var readOnly, tempStore int
	if err := tx.QueryRowContext(ctx, "PRAGMA query_only").Scan(&readOnly); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&tempStore); err != nil {
		return nil, err
	}
	if readOnly != 1 || tempStore != 2 {
		return nil, errors.New("unsafe SQLite connection settings")
	}
	var check string
	if err := tx.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check); err != nil {
		return nil, err
	}
	if check != "ok" {
		return nil, errors.New("quick_check failed")
	}
	head, err := readSnapshotHead(ctx, tx, fmt.Sprintf("%x", pin))
	if err != nil {
		return nil, err
	}
	regFence, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return nil, err
	}
	markers, _, err := versionfence.ReadStoreMarkers(ctx, tx)
	if err != nil {
		return nil, err
	}
	expected := versionfence.SnapshotRef{SnapshotID: r.Manifest.Root, ComputerID: computer, Sequence: r.StoreHeadSequence, CanonicalHead: r.StoreHead}
	actual := versionfence.SnapshotRef{SnapshotID: r.Manifest.Root, ComputerID: head.ComputerID, Sequence: head.HeadSequence, CanonicalHead: head.CanonicalEventHead}
	if err := regFence.CheckRestore(versionfence.RestoreManifest{Snapshot: actual, Floor: r.StoreFloor, Markers: markers}, expected); err != nil {
		return nil, err
	}
	reading, err := storetables.ReadComplete(ctx, tx)
	if err != nil {
		return nil, err
	}
	if reading.Header.PageSize != int64(r.PageSize) || reading.Header.PageCount != r.PageCount {
		return nil, errors.New("SQLite header geometry mismatch")
	}
	physical, err := buildPhysical(reading, entry.Size)
	if err != nil {
		return nil, err
	}
	logical, err := collectLogical(ctx, tx, now, 2000)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if afterScan != nil {
		afterScan()
	}
	end, err := view.verify()
	if err != nil {
		return nil, err
	}
	if end != hash {
		return nil, errors.New("input changed")
	}
	if err := src.check(); err != nil {
		return nil, err
	}
	final, err := src.get("record", computerevent.MaxPrivatePlaintextBytes)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(final) != pin {
		return nil, errors.New("record changed")
	}
	head.ContentSHA256 = hash
	finished := now.Add(time.Since(started))
	bounds := Bounds{
		StartedAt: now, FinishedAt: finished, ElapsedMillis: finished.Sub(now).Milliseconds(),
		ReadTransaction: "single read-only immutable transaction",
		Complete:        true, InputUnchanged: true, SidecarsAbsent: true, BatchRows: 2000,
	}
	if deadline, ok := ctx.Deadline(); ok {
		bounds.Deadline = deadline.UTC()
	}
	rep := Report{
		Schema: chunkSchema, SchemaVersion: 1, State: StateComplete,
		Snapshot: head, Bounds: bounds, Scope: Scope, ReadingNotes: ReadingNotes,
		Physical: physical, Logical: logical,
	}
	rep.ReportSHA256, err = CanonicalReportSHA256(&rep)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	if _, err := decodeChunkReport(encoded, pin, r, hash); err != nil {
		return nil, err
	}
	if err := src.check(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &syntheticReading{raw: encoded, opens: view.opens, read: src.read}, nil
}
