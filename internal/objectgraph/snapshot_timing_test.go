package objectgraph

// Failure list for ReadObjectSnapshotFiltered failure-only aggregate timings
// (written before the code; claim
// 20261230T0205Z-k23-snapshot-filtered-failure-timings):
//   - ST1 (Normal-path silence): Successful ReadObjectSnapshotFiltered emits
//     any log line or alters returned objects/ordering.
//   - ST2 (Slot queue attribution): Timing out while waiting on snapshotSem
//     fails to report phase=slot, err_kind=deadline_exceeded, slot_wait > 0,
//     and zero downstream counts.
//   - ST3 (Read-pool BeginTx attribution): Timing out in BeginTx on an
//     exhausted read pool fails to report phase=begin_tx,
//     err_kind=deadline_exceeded, begin_tx > 0, and zero header/body counts.
//   - ST4 (Header query failure attribution): Failing tx.QueryContext fails
//     to report phase=header_query without logging raw SQL.
//   - ST5 (Header iteration & counts attribution): Canceling during header
//     iteration fails to report phase=header_iter, err_kind=canceled, and exact
//     headers_scanned, headers_kept, headers_tombstone counts.
//   - ST6 (Body fetch failure & partial batch progress): Failing in Phase 2
//     (ErrMissingBody after a prior 256-row batch or mid-fetch cancel) fails to
//     report phase=body_fetch, accurate body_batches/bodies_fetched/body_bytes,
//     or leaks the missing canonical_id in the log line.
//   - ST7 (Sensitive-input & SQL exclusion): Formatted failure log line leaks
//     owner_id, computer_id, canonical_id, metadata, body, unregistered kind
//     names, or SQL clauses (SELECT/FROM/WHERE/ORDER BY).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func captureSnapshotFailures(s *SQLStore) (*sync.Mutex, *[]SnapshotFilteredFailureTiming) {
	var mu sync.Mutex
	var got []SnapshotFilteredFailureTiming
	fn := func(t SnapshotFilteredFailureTiming) {
		mu.Lock()
		got = append(got, t)
		mu.Unlock()
	}
	s.snapshotFailureSink.Store(&fn)
	return &mu, &got
}

func assertNoSensitiveOrSQL(t *testing.T, line string, forbidden ...string) {
	t.Helper()
	for _, secret := range forbidden {
		if secret != "" && strings.Contains(line, secret) {
			t.Fatalf("failure log line leaked sensitive token %q:\n%s", secret, line)
		}
	}
	upper := strings.ToUpper(line)
	for _, kw := range []string{"SELECT ", "FROM OG_OBJECTS", "FROM OG_BODIES", "WHERE ", "ORDER BY", "PRAGMA "} {
		if strings.Contains(upper, kw) {
			t.Fatalf("failure log line leaked SQL keyword %q:\n%s", kw, line)
		}
	}
}

func TestReadObjectSnapshotFilteredFailureTimings(t *testing.T) {
	const (
		secretOwner = "owner-secret-999"
		secretComp  = "comp-secret-888"
		secretMeta  = "meta-secret-666"
		secretBody  = "body-secret-555"
	)

	// ST1: Successful reads emit ZERO failure timings/logs.
	t.Run("ST1_NormalPathEmitsNothing", func(t *testing.T) {
		writeDB, readDB := openTestDBs(t)
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(context.Background()); err != nil {
			t.Fatal(err)
		}
		reader := NewSQLStore(readDB)
		reader.ShareDerivedKeys(writer)
		mu, got := captureSnapshotFailures(reader)

		ctx := context.Background()
		obj := keyedObj{
			id: "obj:choir.run:ok-1", kind: "choir.run", owner: secretOwner, computer: secretComp,
			meta: map[string]any{"tag": secretMeta}, body: fmt.Sprintf(`{"v":%q}`, secretBody), at: time.Now().UTC(),
		}.object(t)
		if err := writer.PutObject(WithWriter(ctx, WriterKernel), obj); err != nil {
			t.Fatal(err)
		}
		objs, err := reader.ReadObjectSnapshotFiltered(ctx, secretOwner, secretComp, []ObjectKind{"choir.run"}, nil)
		if err != nil || len(objs) != 1 {
			t.Fatalf("ReadObjectSnapshotFiltered = (%d, %v), want (1, nil)", len(objs), err)
		}
		mu.Lock()
		n := len(*got)
		mu.Unlock()
		if n != 0 {
			t.Fatalf("ST1: successful read emitted %d failure events, want 0", n)
		}
	})

	// ST2: Waiting on snapshotSem attributes phase=slot + slot_wait.
	t.Run("ST2_SlotWaitTimeout", func(t *testing.T) {
		writeDB, readDB := openTestDBs(t)
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(context.Background()); err != nil {
			t.Fatal(err)
		}
		reader := NewSQLStore(readDB)
		reader.ShareDerivedKeys(writer)
		mu, got := captureSnapshotFailures(reader)

		ctx := context.Background()
		obj := keyedObj{
			id: "obj:choir.run:slot-1", kind: "choir.run", owner: secretOwner, computer: secretComp,
			meta: map[string]any{"tag": secretMeta}, body: fmt.Sprintf(`{"v":%q}`, secretBody), at: time.Now().UTC(),
		}.object(t)
		if err := writer.PutObject(WithWriter(ctx, WriterKernel), obj); err != nil {
			t.Fatal(err)
		}

		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		firstDone := make(chan error, 1)
		go func() {
			_, err := reader.ReadObjectSnapshotFiltered(ctx, secretOwner, secretComp, []ObjectKind{"choir.run"}, func(ObjectKind, json.RawMessage) bool {
				once.Do(func() { close(entered) })
				<-release
				return true
			})
			firstDone <- err
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("first snapshot did not enter keep")
		}

		waitCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
		defer cancel()
		_, err := reader.ReadObjectSnapshotFiltered(waitCtx, secretOwner, secretComp, []ObjectKind{"choir.run"}, nil)
		close(release)
		if err1 := <-firstDone; err1 != nil {
			t.Fatalf("first snapshot failed: %v", err1)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ST2: expected DeadlineExceeded, got %v", err)
		}

		mu.Lock()
		events := append([]SnapshotFilteredFailureTiming(nil), (*got)...)
		mu.Unlock()
		if len(events) != 1 {
			t.Fatalf("ST2: expected 1 failure event, got %d", len(events))
		}
		ev := events[0]
		if ev.Phase != "slot" || ev.ErrKind != "deadline_exceeded" || ev.SlotWait <= 0 || ev.BeginTx != 0 || ev.HeadersScanned != 0 {
			t.Fatalf("ST2: wrong timing attribution: %+v", ev)
		}
		assertNoSensitiveOrSQL(t, ev.LogLine(), secretOwner, secretComp, secretMeta, secretBody, "slot-1")
	})

	// ST3: Exhausted read pool attributes phase=begin_tx + begin_tx > 0.
	t.Run("ST3_BeginTxReadPoolTimeout", func(t *testing.T) {
		writeDB, readDB := openTestDBs(t)
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(context.Background()); err != nil {
			t.Fatal(err)
		}
		readDB.SetMaxOpenConns(1)
		held, err := readDB.Conn(context.Background())
		if err != nil {
			t.Fatalf("pin read conn: %v", err)
		}
		defer held.Close()

		reader := NewSQLStore(readDB)
		reader.ShareDerivedKeys(writer)
		mu, got := captureSnapshotFailures(reader)

		waitCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err = reader.ReadObjectSnapshotFiltered(waitCtx, secretOwner, secretComp, []ObjectKind{"choir.run"}, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ST3: expected DeadlineExceeded, got %v", err)
		}

		mu.Lock()
		events := append([]SnapshotFilteredFailureTiming(nil), (*got)...)
		mu.Unlock()
		if len(events) != 1 {
			t.Fatalf("ST3: expected 1 failure event, got %d", len(events))
		}
		ev := events[0]
		if ev.Phase != "begin_tx" || ev.ErrKind != "deadline_exceeded" || ev.BeginTx <= 0 || ev.HeaderQuery != 0 || ev.HeadersScanned != 0 {
			t.Fatalf("ST3: wrong timing attribution: %+v", ev)
		}
		assertNoSensitiveOrSQL(t, ev.LogLine(), secretOwner, secretComp, secretMeta, secretBody)
	})

	// ST4: QueryContext SQL error attributes phase=header_query without leaking SQL.
	t.Run("ST4_HeaderQueryFailure", func(t *testing.T) {
		db := openTestDB(t)
		// Deliberately skip EnsureSchema so og_objects does not exist.
		reader := NewSQLStore(db)
		mu, got := captureSnapshotFailures(reader)

		_, err := reader.ReadObjectSnapshotFiltered(context.Background(), secretOwner, secretComp, []ObjectKind{"choir.run"}, nil)
		if err == nil {
			t.Fatal("ST4: expected error on missing og_objects")
		}
		mu.Lock()
		events := append([]SnapshotFilteredFailureTiming(nil), (*got)...)
		mu.Unlock()
		if len(events) != 1 {
			t.Fatalf("ST4: expected 1 failure event, got %d", len(events))
		}
		ev := events[0]
		if ev.Phase != "header_query" || ev.ErrKind != "sql_error" || ev.HeadersScanned != 0 {
			t.Fatalf("ST4: wrong timing attribution: %+v", ev)
		}
		assertNoSensitiveOrSQL(t, ev.LogLine(), secretOwner, secretComp, "no such table")
	})

	// ST5 & ST6 & ST7: Header counts (scanned/kept/tombstone), body fetch partial
	// progress (batches/fetched/bytes), ErrMissingBody + cancel redaction.
	t.Run("ST5_ST6_ST7_HeaderCountsBodyProgressAndRedaction", func(t *testing.T) {
		writeDB, readDB := openTestDBs(t)
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(context.Background()); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		now := time.Now().UTC()
		const (
			liveRows      = 270 // > snapshotFetchBatch (256), so batch 1 completes and batch 2 hits missing body!
			tombstoneRows = 5
		)
		var missingID string
		var missingObjID int64
		bodyPayload := fmt.Sprintf(`{"secret":%q,"pad":%q}`, secretBody, strings.Repeat("x", 100))
		for i := 0; i < liveRows+tombstoneRows; i++ {
			id := fmt.Sprintf("obj:choir.run:%s:row-%04d", secretOwner, i)
			tomb := i >= liveRows
			obj := Object{
				CanonicalID: id,
				ObjectKind:  "choir.run",
				OwnerID:     secretOwner,
				ComputerID:  secretComp,
				VersionID:   "v1",
				ContentHash: fmt.Sprintf("h-%04d", i),
				Body:        []byte(bodyPayload),
				Metadata:    []byte(fmt.Sprintf(`{"secret":%q,"idx":%d}`, secretMeta, i)),
				CreatedAt:   now,
				UpdatedAt:   now,
				Tombstone:   tomb,
			}
			if err := writer.PutObject(WithWriter(ctx, WriterKernel), obj); err != nil {
				t.Fatalf("put %d: %v", i, err)
			}
			if i == liveRows-1 {
				missingID = id
			}
		}

		// Delete the body row of the last live object (in batch 2 of attachBodies)
		// to trigger ErrMissingBody AFTER batch 1 (256 bodies) completes!
		if err := writeDB.QueryRow(`SELECT obj_id FROM og_objects WHERE canonical_id = ?`, missingID).Scan(&missingObjID); err != nil {
			t.Fatalf("lookup obj_id: %v", err)
		}
		if _, err := writeDB.Exec(`DELETE FROM og_bodies WHERE obj_id = ?`, missingObjID); err != nil {
			t.Fatalf("delete body row: %v", err)
		}

		reader := NewSQLStore(readDB)
		reader.ShareDerivedKeys(writer)
		mu, got := captureSnapshotFailures(reader)

		// Case A: Phase 2 ErrMissingBody after batch 1 (256 bodies) succeeds.
		_, err := reader.ReadObjectSnapshotFiltered(ctx, secretOwner, secretComp, []ObjectKind{"choir.run"}, func(_ ObjectKind, meta json.RawMessage) bool {
			return true
		})
		if !errors.Is(err, ErrMissingBody) {
			t.Fatalf("ST6: expected ErrMissingBody, got %v", err)
		}

		// Case B: Mid-header-iteration cancellation after scanning live + tombstones.
		cctx, ccancel := context.WithCancel(ctx)
		seen := 0
		_, errCancel := reader.ReadObjectSnapshotFiltered(cctx, secretOwner, secretComp, []ObjectKind{"choir.run"}, func(_ ObjectKind, _ json.RawMessage) bool {
			seen++
			if seen == 50 {
				ccancel()
			}
			return seen%2 == 0
		})
		if !errors.Is(errCancel, context.Canceled) {
			t.Fatalf("ST5: expected context.Canceled, got %v", errCancel)
		}

		mu.Lock()
		events := append([]SnapshotFilteredFailureTiming(nil), (*got)...)
		mu.Unlock()
		if len(events) != 2 {
			t.Fatalf("expected 2 failure events, got %d", len(events))
		}

		// Verify Case A (body_fetch partial progress + redaction of missingID!).
		evBody := events[0]
		if evBody.Phase != "body_fetch" || evBody.ErrKind != "missing_body" {
			t.Fatalf("ST6: expected phase=body_fetch err_kind=missing_body, got %+v", evBody)
		}
		if evBody.HeadersScanned != liveRows+tombstoneRows || evBody.HeadersKept != liveRows+tombstoneRows || evBody.HeadersTombstone != tombstoneRows {
			t.Fatalf("ST6: wrong header counts: %+v", evBody)
		}
		if evBody.BodyBatches < 2 || evBody.BodiesFetched < snapshotFetchBatch || evBody.BodyBytes < int64(snapshotFetchBatch*len(bodyPayload)) {
			t.Fatalf("ST6: expected >=2 body batches and >=256 fetched bodies before missing body, got %+v", evBody)
		}
		if !evBody.Filtered || evBody.KindsCount != 1 || evBody.Kinds != "choir.run" {
			t.Fatalf("ST6: wrong kind/filter metadata: %+v", evBody)
		}
		assertNoSensitiveOrSQL(t, evBody.LogLine(), secretOwner, secretComp, secretMeta, secretBody, missingID, "row-")

		// Verify Case B (header_iter or body_fetch cancel with accurate counts).
		evCancel := events[1]
		if evCancel.ErrKind != "canceled" || (evCancel.Phase != "header_iter" && evCancel.Phase != "body_fetch") {
			t.Fatalf("ST5: expected canceled in header_iter/body_fetch, got %+v", evCancel)
		}
		if evCancel.HeadersScanned < 50 || evCancel.HeadersKept < 25 {
			t.Fatalf("ST5: expected >=50 headers scanned and >=25 kept, got %+v", evCancel)
		}
		assertNoSensitiveOrSQL(t, evCancel.LogLine(), secretOwner, secretComp, secretMeta, secretBody, missingID, "row-")
	})

	// ST7b: safeRegisteredKindSummary never echoes unregistered kind strings.
	t.Run("ST7_UnregisteredKindRedacted", func(t *testing.T) {
		got := safeRegisteredKindSummary([]ObjectKind{"choir.run", "secret-unregistered-kind-444", "choir.wm_event"})
		if strings.Contains(got, "secret-unregistered-kind-444") {
			t.Fatalf("unregistered kind leaked: %q", got)
		}
		if got != "choir.run,choir.wm_event,unregistered" {
			t.Fatalf("safeRegisteredKindSummary = %q, want %q", got, "choir.run,choir.wm_event,unregistered")
		}
		if all := safeRegisteredKindSummary(nil); all != "all" {
			t.Fatalf("safeRegisteredKindSummary(nil) = %q, want all", all)
		}
	})
}

// A cancellation inside the gap must not be billed to the read pool or SQL.
func TestSnapshotGapTiming(t *testing.T) {
	reader := NewSQLStore(openTestDB(t))
	_, events := captureSnapshotFailures(reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader.SetBeforeSnapshot(func(context.Context) { cancel() })
	_, err := reader.ReadObjectSnapshotFiltered(ctx, "owner", "computer", nil, nil)
	if !errors.Is(err, context.Canceled) || len(*events) != 1 {
		t.Fatalf("err=%v events=%v", err, *events)
	}
	ev := (*events)[0]
	if ev.Phase != "snapshot_gap" || ev.BeginTx != 0 || ev.HeadersScanned != 0 || !strings.Contains(ev.LogLine(), "snapshot_gap=") {
		t.Fatalf("incorrect phase %+v", ev)
	}
}
