package storeoffline

import (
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
)

// Single connection, synthetic ciphertext source. Only the state file is
// visible. SectionReader gives each SQLite open an independent seek cursor.
type chunkView struct {
	ctx    context.Context
	record snapshot.Record
	chunks map[string][]byte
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
	b, ok := v.chunks[id]
	if !ok {
		return fs.ErrNotExist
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

type syntheticReading struct {
	physical Physical
	logical  Logical
	hash     string
	opens    int
}

// Mirrors the v2 state-file checks in snapshot.restoreOne and
// agentcore.VerifySnapshotFile. No install, fallback root, or tape replay.
func measureSynthetic(ctx context.Context, cipher *computerevent.PrivateArtifactCipher, computer string, envelope []byte, pin [32]byte, chunks map[string][]byte, now time.Time, afterScan func()) (*syntheticReading, error) {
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
	if meta.MediaType != snapshot.RecordMediaType || r.Version != snapshot.VersionPageDigest ||
		r.ComputerID != computer || r.WitnessRoot != "" || r.SchemaHash != "" ||
		!computerevent.IsSHA256(r.PageDigest) || r.Manifest.ComputerID != computer || len(r.Manifest.Files) != 1 {
		return nil, errors.New("invalid v2 state record")
	}
	if err := r.Manifest.VerifyRoot(); err != nil {
		return nil, err
	}
	entry := r.Manifest.Files[0]
	if entry.Path != snapshot.StateFileName || entry.Size != r.PlaintextSize || entry.Size <= 0 ||
		r.PageSize < 512 || r.PageSize > 65536 || r.PageSize&(r.PageSize-1) != 0 ||
		entry.Size%int64(r.PageSize) != 0 || r.PageCount != entry.Size/int64(r.PageSize) ||
		r.PagesPerChunk <= 0 || r.PagesPerChunk > 2*snapshot.ChunkSize/r.PageSize ||
		int64(len(entry.Chunks)) != 1+(r.PageCount-1)/int64(r.PagesPerChunk) {
		return nil, errors.New("invalid state file geometry")
	}
	key, err := cipher.ExportKeyForEscrow(ctx, computer)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	view := &chunkView{ctx: ctx, record: r, chunks: chunks, key: key, cut: int64(r.PagesPerChunk * r.PageSize)}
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
	head, err := readSnapshotHead(ctx, tx, r.Manifest.Root, viewSize(entry.Size))
	if err != nil {
		return nil, err
	}
	if head.ComputerID != computer || head.HeadSequence != r.StoreHeadSequence || head.CanonicalEventHead != r.StoreHead {
		return nil, errors.New("projection head mismatch")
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
	return &syntheticReading{physical, logical, hash, view.opens}, nil
}
