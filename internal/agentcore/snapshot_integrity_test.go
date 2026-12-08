package agentcore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
)

// Ways a version 2 restore could install a store that is not sound, written
// before the check:
//
//  I1. a store already corrupt when it was captured restores: the page digest
//      proves the file is the pages the capture read, not that they were a
//      database (version 1's witness would have failed on it);
//  I2. a store over 1 GiB (its pages cross the lock-byte page at offset
//      0x40000000, which SQLite never uses) is captured with a page missing,
//      doubled or read as an error, so its page count, digest or restored
//      bytes disagree with the transaction's view. Opt-in, heavy:
//      CHOIR_SNAPSHOT_BIG_STORE=1 (about 1.2 GiB of disk and memory).

// I1: the capture of a store whose pages are damaged is refused at restore.
func TestACaptureOfACorruptStoreIsRefusedAtRestore(t *testing.T) {
	store := newStreamStore(t, 900)
	tape := newStreamTape()
	cipher := streamCipher(t)
	ref, err := snapshot.TakeSnapshot(context.Background(), streamConfig(t, store, tape, cipher))
	if err != nil {
		t.Fatal(err)
	}
	// A sound store restores.
	v2Of(t, tape, cipher, ref, nil)
	if _, _, err := installV2(t, tape, cipher); err != nil {
		t.Fatalf("test premise: the sound store must restore: %v", err)
	}
	// The same capture, had the source been damaged: the first bytes of pages
	// 20 to 60 (a b-tree type byte or an overflow chain pointer) overwritten,
	// the digest and chunks those pages, so every integrity of the
	// transport holds and only the database itself is wrong.
	dek, err := cipher.ExportKeyForEscrow(context.Background(), streamComputer)
	if err != nil {
		t.Fatal(err)
	}
	rec := ref.Record
	entry := rec.Manifest.Files[0]
	digest := snapshot.NewPageDigest(rec.PageSize, rec.PageCount)
	var chunks []string
	for i, d := range entry.Chunks {
		plain, err := filecas.OpenChunk(dek, streamComputer, d, tape.chunks[d])
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			for p := 300; p <= 340; p++ {
				for j := 0; j < 8; j++ {
					plain[p*rec.PageSize+j] = 0xFF
				}
			}
		}
		sealed, nd, err := filecas.SealChunk(dek, streamComputer, plain)
		if err != nil {
			t.Fatal(err)
		}
		tape.chunks[nd] = sealed
		chunks = append(chunks, nd)
		_, _ = digest.Write(plain)
	}
	entry.Chunks = chunks
	manifest, err := filecas.BuildManifest(streamComputer, []filecas.FileEntry{entry}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec.Manifest, rec.PageDigest = *manifest, digest.Sum()
	plaintext, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	tape.mu.Lock()
	tape.events, tape.payloads = nil, map[string][]byte{}
	tape.mu.Unlock()
	event := computerevent.Event{SchemaVersion: computerevent.SchemaVersionV1, EventID: "event-corrupt", ComputerID: streamComputer, EventKind: computerevent.EventSnapshotRecorded, PrivacyClass: "private"}
	if _, _, err := tape.AppendNewPrivatePayload(context.Background(), event, computerevent.TransitionInput{}, plaintext, snapshot.RecordMediaType, cipher); err != nil {
		t.Fatal(err)
	}
	_, dest, err := installV2(t, tape, cipher)
	if err == nil {
		t.Fatal("a capture of a corrupt store restored")
	}
	if !strings.Contains(err.Error(), "quick_check") && !strings.Contains(err.Error(), "integrity check") {
		t.Fatalf("refused for another reason than the integrity check: %v", err)
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		t.Fatal("the refused restore left a state file")
	}
}

// I2: the lock-byte page.
func TestAStoreOverOneGiBCrossesTheLockBytePageAndRestoresByteIdentical(t *testing.T) {
	if os.Getenv("CHOIR_SNAPSHOT_BIG_STORE") != "1" {
		t.Skip("heavy (about 1.2 GiB): set CHOIR_SNAPSHOT_BIG_STORE=1")
	}
	ctx := context.Background()
	store, err := choirstore.OpenFresh(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	db := store.DB()
	if _, err := db.Exec(`CREATE TABLE snapshot_load (id INTEGER PRIMARY KEY, body BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	const rows = 150000 // 8 KiB each: about 1.2 GiB
	built := time.Now()
	for lo := 1; lo <= rows; lo += 5000 {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for i := lo; i < lo+5000 && i <= rows; i++ {
			if _, err := tx.Exec(`INSERT INTO snapshot_load (id, body) VALUES (?, randomblob(8192))`, i); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	head := streamHead(rows)
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads (computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		streamComputer, rows, head, head, head, head, head, computerevent.ReducerVersionV1, 0, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	t.Logf("built the store in %s", time.Since(built).Round(time.Second))

	tape := newStreamTape()
	cipher := streamCipher(t)
	cfg := streamConfig(t, store, tape, cipher)
	cfg.MaxDuration = 30 * time.Minute
	var viewSum string
	var lockPgno, pageCount int64
	var lockLen int
	var lockZero bool
	var lockErr string
	headFn := cfg.Head
	cfg.Head = func(ctx context.Context, tx *sql.Tx) (*computerevent.Head, error) {
		h, err := headFn(ctx, tx)
		if err != nil {
			return nil, err
		}
		var pageSize int64
		if err := tx.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
			return nil, err
		}
		if err := tx.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount); err != nil {
			return nil, err
		}
		lockPgno = 0x40000000/pageSize + 1
		// TEST ONLY: the transaction's own view, hashed page by page, and what
		// sqlite_dbpage says about the lock-byte page.
		rowsq, err := tx.QueryContext(ctx, `SELECT pgno, data FROM sqlite_dbpage ORDER BY pgno`)
		if err != nil {
			return nil, err
		}
		defer rowsq.Close()
		sum := sha256.New()
		for rowsq.Next() {
			var pgno int64
			var data []byte
			if err := rowsq.Scan(&pgno, &data); err != nil {
				return nil, err
			}
			_, _ = sum.Write(data)
			if pgno == lockPgno {
				lockLen, lockZero = len(data), true
				for _, b := range data {
					if b != 0 {
						lockZero = false
						break
					}
				}
			}
		}
		if err := rowsq.Err(); err != nil {
			lockErr = err.Error()
			return nil, err
		}
		viewSum = hex.EncodeToString(sum.Sum(nil))
		return h, nil
	}
	var commits atomic.Int64
	stop := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := commitStreamRow(store.DB()); err != nil {
				return
			}
			commits.Add(1)
			time.Sleep(2 * time.Millisecond)
		}
	}()
	started := time.Now()
	ref, err := snapshot.TakeSnapshot(ctx, cfg)
	close(stop)
	<-writerDone
	if err != nil {
		t.Fatalf("capture: %v (lock-byte read error %q)", err, lockErr)
	}
	t.Logf("captured %d pages in %s with %d commits during it", ref.Record.PageCount, time.Since(started).Round(time.Second), commits.Load())
	t.Logf("lock-byte page %d of %d: sqlite_dbpage returned %d bytes, all zero: %v", lockPgno, pageCount, lockLen, lockZero)
	if pageCount <= lockPgno || ref.Record.PageCount != pageCount {
		t.Fatalf("test premise: page_count %d, record %d, lock-byte page %d", pageCount, ref.Record.PageCount, lockPgno)
	}
	if lockLen != ref.Record.PageSize {
		t.Fatalf("the lock-byte page came back with %d bytes, want %d", lockLen, ref.Record.PageSize)
	}
	if commits.Load() == 0 {
		t.Fatal("test premise: no writer commit ran during the capture")
	}

	dest := filepath.Join(t.TempDir(), "state.db")
	checked := time.Now()
	_, err = snapshot.Restore(ctx, snapshot.RestoreConfig{
		ComputerID: streamComputer, DestPath: dest, Source: tape, Chunks: tape, Cipher: cipher,
		Verify: VerifySnapshotFile,
	})
	if err != nil {
		t.Fatalf("restore (digest, head row, quick_check): %v", err)
	}
	t.Logf("restore with verification took %s", time.Since(checked).Round(time.Second))
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sum := sha256.New()
	buf := make([]byte, 4<<20)
	for {
		n, rerr := f.Read(buf)
		_, _ = sum.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != viewSum {
		t.Fatalf("restored file sha256 %s, the transaction's view %s", got, viewSum)
	}
	restored, err := dbx.OpenSQLite(dest, dbx.SQLiteOptions{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	qc := time.Now()
	var res string
	if err := restored.Read.QueryRow(`PRAGMA quick_check(1)`).Scan(&res); err != nil || res != "ok" {
		t.Fatalf("quick_check = %q, %v", res, err)
	}
	t.Logf("quick_check alone on the restored %d-byte file: %s", ref.Record.PlaintextSize, time.Since(qc).Round(time.Millisecond))
}

// The in-place rematerialize is one ten-minute request: it refuses, before any
// download and with the size and the estimate, a snapshot it cannot install in
// what the request leaves, with the safety factor; it never runs one under a
// scaled deadline. Its callers (Rematerialize, ReplayCompleteness) stage in a
// disposable workspace, so a refusal is a 409 and the live store is untouched.
func TestInPlaceRematerializeRefusesASnapshotItsRequestCannotHold(t *testing.T) {
	const gib = int64(1) << 30
	if d, err := inPlaceInstallBudget(gib); err != nil || d != inPlaceInstallAllowance {
		t.Fatalf("a 1 GiB snapshot: %s, %v", d, err)
	}
	if _, err := inPlaceInstallBudget(5 * gib / 2); err != nil { // 2.5 GiB: 128 s x 1.7 = 3m37s
		t.Fatalf("a 2.5 GiB snapshot is inside the allowance with the factor: %v", err)
	}
	// 4 GiB would have passed without the factor (205 s) and does not with it.
	_, err := inPlaceInstallBudget(4 * gib)
	if !errors.Is(err, snapshot.ErrRestoreTooLarge) {
		t.Fatalf("a 4 GiB snapshot: %v, want ErrRestoreTooLarge", err)
	}
	_, err = inPlaceInstallBudget(82 * gib)
	if !errors.Is(err, snapshot.ErrRestoreTooLarge) {
		t.Fatalf("an 82 GiB snapshot: %v, want ErrRestoreTooLarge", err)
	}
	for _, want := range []string{"88046829568-byte", "rebuild it at boot", "safety factor"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	// As the staged install reports it: a conflict the operator reads, not a
	// server error to retry.
	wrapped := fmt.Errorf("%w: install snapshot: %w", recoveryplan.ErrBaseRefused, err)
	if got := rematerializeRefusalStatus(wrapped); got != 409 || !errors.Is(wrapped, snapshot.ErrRestoreTooLarge) {
		t.Fatalf("status %d, ErrRestoreTooLarge visible %v", got, errors.Is(wrapped, snapshot.ErrRestoreTooLarge))
	}
	if inPlaceInstallAllowance != 4*time.Minute {
		t.Errorf("the allowance is %s, want the request minus the replay bound and two minutes (4m)", inPlaceInstallAllowance)
	}
}
