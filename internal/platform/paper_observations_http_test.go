package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Failure-mode tests for the host-internal read-only Paper observation HTTP
// endpoints (/internal/platform/paper-observations and .../snapshot):
//   - Non-internal callers are refused (403).
//   - Non-GET methods are refused (405).
//   - Missing/malformed time bounds or kind are refused (400).
//   - Registered routes answer durable observations and reproducible point-in-time
//     snapshots without modifying publications or invoking any model.
func TestPaperObservationHTTPRoutesAuthValidationAndReadOnly(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	h := NewHandler(svc)
	srv := server.NewServer("corpusd-test", "0")
	RegisterPaperObservationRoutes(srv, h)

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tSlot := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-http", 1, "HTTP story", "", structuredBody(t, "doc-http", "HTTP story", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-http", tPub, tPub)

	svc.paperObsClock = func() time.Time { return tSlot }
	rec, err := svc.ObservePaperEditionCutoff(context.Background(), tSlot, tPub, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPaperObservation(rec); err != nil {
		t.Fatal(err)
	}

	// Advance clock by only 5 seconds (inside the old 60s loophole) and mutate
	// live state by merging doc-http! The verified ledger record at tSlot MUST
	// win over live state, and an unrecorded slot 3s earlier MUST fail closed 409.
	svc.paperObsClock = func() time.Time { return tSlot.Add(5 * time.Second) }
	identHTTP, err := publicationIdentityFor("paper-owner", "doc-http")
	if err != nil {
		t.Fatal(err)
	}
	og := NewObjectGraphStore(store)
	httpObj, err := og.GetObject(context.Background(), identHTTP.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	var httpMeta map[string]any
	_ = json.Unmarshal(httpObj.Metadata, &httpMeta)
	httpMeta["state"] = "merged"
	rawMerged, _ := json.Marshal(httpMeta)
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawMerged), identHTTP.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// 1. Non-internal caller refused 403 on both routes.
	for _, path := range []string{
		PaperObservationsPath + "?from=2026-12-29T11:00:00Z&to=2026-12-29T12:00:00Z",
		PaperObservationSnapshotPath + "?at=2026-12-29T11:00:00Z",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "10.200.1.2:44321"
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-internal %s status=%d, want 403", path, w.Code)
		}
	}

	// 2. Non-GET refused 405.
	postReq := httptest.NewRequest(http.MethodPost, PaperObservationsPath, nil)
	hostauth.MarkInternal(postReq)
	wPost := httptest.NewRecorder()
	srv.ServeHTTP(wPost, postReq)
	if wPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d, want 405", wPost.Code)
	}

	// 3. Bad query params refused 400.
	for _, bad := range []string{
		PaperObservationsPath + "?from=not-a-time&to=2026-12-29T12:00:00Z",
		PaperObservationsPath + "?from=2026-12-29T12:00:00Z&to=2026-12-29T11:00:00Z",
		PaperObservationsPath + "?from=2026-01-01T00:00:00Z&to=2026-12-29T00:00:00Z",
		PaperObservationsPath + "?from=2026-12-29T11:00:00Z&to=2026-12-29T12:00:00Z&kind=bogus",
		PaperObservationSnapshotPath + "?at=bad",
		PaperObservationSnapshotPath + "?at=2026-12-29T12:00:00Z", // future relative to paperObsClock (11:00:02Z)
	} {
		req := httptest.NewRequest(http.MethodGet, bad, nil)
		hostauth.MarkInternal(req)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad query %s status=%d, want 400 body=%s", bad, w.Code, w.Body.String())
		}
	}

	// 4. Valid internal GET on durable observations returns recorded cutoff.
	getReq := httptest.NewRequest(http.MethodGet, PaperObservationsPath+"?from=2026-12-29T11:00:00Z&to=2026-12-29T12:00:00Z&kind=edition_cutoff", nil)
	hostauth.MarkInternal(getReq)
	wGet := httptest.NewRecorder()
	srv.ServeHTTP(wGet, getReq)
	if wGet.Code != http.StatusOK {
		t.Fatalf("GET observations status=%d body=%s", wGet.Code, wGet.Body.String())
	}
	var qres PaperObservationQueryResult
	if err := json.Unmarshal(wGet.Body.Bytes(), &qres); err != nil {
		t.Fatal(err)
	}
	if len(qres.Records) != 1 || qres.Records[0].ContentSHA256 != rec.ContentSHA256 {
		t.Fatalf("GET observations mismatch: %+v", qres)
	}

	// 5. Valid internal GET on snapshot at tSlot (now is only 5s later AND
	// doc-http was merged in live Store B!) MUST prefer the verified recorded
	// ledger cutoff over mutable live state, returning 200 with doc-http intact.
	snapReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at=2026-12-29T11:00:00Z&window_start=2026-12-29T10:00:00Z", nil)
	hostauth.MarkInternal(snapReq)
	wSnap := httptest.NewRecorder()
	srv.ServeHTTP(wSnap, snapReq)
	if wSnap.Code != http.StatusOK {
		t.Fatalf("GET snapshot status=%d body=%s", wSnap.Code, wSnap.Body.String())
	}
	var snap PaperObservationRecord
	if err := json.Unmarshal(wSnap.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.ContentSHA256 != rec.ContentSHA256 || snap.Edition == nil || len(snap.Edition.Stories) != 1 || snap.Backlog == nil || snap.Backlog.Status != PaperBacklogMissing {
		t.Fatalf("snapshot failed ledger-first isolation: got sha=%q stories=%d backlog=%+v want sha=%q", snap.ContentSHA256, len(snap.Edition.Stories), snap.Backlog, rec.ContentSHA256)
	}

	// 5b. Unrecorded slot only 2s before now (inside the old 60s loophole!)
	// MUST fail closed 409 Conflict unavailable — never reconstruct mutable live state.
	recentUnrecReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at=2026-12-29T11:00:03Z", nil)
	hostauth.MarkInternal(recentUnrecReq)
	wRecentUnrec := httptest.NewRecorder()
	srv.ServeHTTP(wRecentUnrec, recentUnrecReq)
	if wRecentUnrec.Code != http.StatusConflict {
		t.Fatalf("recent unrecorded snapshot (2s ago) status=%d want 409 body=%s", wRecentUnrec.Code, wRecentUnrec.Body.String())
	}
	var recentUnrec PaperObservationRecord
	if err := json.Unmarshal(wRecentUnrec.Body.Bytes(), &recentUnrec); err != nil {
		t.Fatal(err)
	}
	if recentUnrec.Edition == nil || recentUnrec.Edition.Status != PaperEditionUnavailable {
		t.Fatalf("recent unrecorded snapshot must be unavailable, got %+v", recentUnrec.Edition)
	}

	// 5c. Live snapshot with omitted ?at takes a live consistent snapshot at now (200 OK, exact_as_of_slot=true, merged doc-http absent).
	liveNowReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath, nil)
	hostauth.MarkInternal(liveNowReq)
	wLiveNow := httptest.NewRecorder()
	srv.ServeHTTP(wLiveNow, liveNowReq)
	if wLiveNow.Code != http.StatusOK {
		t.Fatalf("live-now snapshot status=%d body=%s", wLiveNow.Code, wLiveNow.Body.String())
	}
	var liveNow PaperObservationRecord
	if err := json.Unmarshal(wLiveNow.Body.Bytes(), &liveNow); err != nil {
		t.Fatal(err)
	}
	if liveNow.Edition == nil || liveNow.Edition.Status != PaperEditionObserved || !liveNow.Edition.ExactAsOfSlot || len(liveNow.Edition.Stories) != 0 {
		t.Fatalf("live-now snapshot after merge = %+v, want exact observed with 0 stories", liveNow.Edition)
	}

	// 5d. Caller-supplied ?at=<exact now> when NOT in the verified ledger MUST
	// NOT infer an exact historical slot from a caller-supplied clock: fail closed 409!
	callerNow := tSlot.Add(5 * time.Second)
	atNowReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at="+callerNow.Format(time.RFC3339Nano), nil)
	hostauth.MarkInternal(atNowReq)
	wAtNow := httptest.NewRecorder()
	srv.ServeHTTP(wAtNow, atNowReq)
	if wAtNow.Code != http.StatusConflict {
		t.Fatalf("caller-supplied unrecorded ?at=now status=%d want 409 body=%s", wAtNow.Code, wAtNow.Body.String())
	}

	// 5e. Fractional subsecond ledger record lookup preserves precision and does
	// not collide with whole-second slot or unrecorded fractional slot.
	fracSlot := tSlot.Add(500 * time.Millisecond)
	svc.paperObsClock = func() time.Time { return fracSlot }
	fracRec, err := svc.ObservePaperEditionCutoff(context.Background(), fracSlot, tPub, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPaperObservation(fracRec); err != nil {
		t.Fatal(err)
	}
	svc.paperObsClock = func() time.Time { return tSlot.Add(5 * time.Second) }

	fracHitReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at="+fracSlot.Format(time.RFC3339Nano), nil)
	hostauth.MarkInternal(fracHitReq)
	wFracHit := httptest.NewRecorder()
	srv.ServeHTTP(wFracHit, fracHitReq)
	if wFracHit.Code != http.StatusOK {
		t.Fatalf("fractional ledger hit status=%d body=%s", wFracHit.Code, wFracHit.Body.String())
	}
	var fracGot PaperObservationRecord
	if err := json.Unmarshal(wFracHit.Body.Bytes(), &fracGot); err != nil {
		t.Fatal(err)
	}
	if fracGot.SlotClock != fracSlot.Format(time.RFC3339Nano) || fracGot.ContentSHA256 != fracRec.ContentSHA256 {
		t.Fatalf("fractional lookup returned wrong record: got slot=%q sha=%q want slot=%q sha=%q",
			fracGot.SlotClock, fracGot.ContentSHA256, fracSlot.Format(time.RFC3339Nano), fracRec.ContentSHA256)
	}

	fracMissReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at="+tSlot.Add(250*time.Millisecond).Format(time.RFC3339Nano), nil)
	hostauth.MarkInternal(fracMissReq)
	wFracMiss := httptest.NewRecorder()
	srv.ServeHTTP(wFracMiss, fracMissReq)
	if wFracMiss.Code != http.StatusConflict {
		t.Fatalf("unrecorded fractional slot status=%d want 409 body=%s", wFracMiss.Code, wFracMiss.Body.String())
	}

	// 6. Historical snapshot (hours later) returns verified ledger record when
	// recorded, and explicit 409 unavailable when unrecorded (never reconstructs
	// unversioned history).
	svc.paperObsClock = func() time.Time { return tSlot.Add(3 * time.Hour) }
	recordedHistReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at=2026-12-29T11:00:00Z", nil)
	hostauth.MarkInternal(recordedHistReq)
	wRecHist := httptest.NewRecorder()
	srv.ServeHTTP(wRecHist, recordedHistReq)
	if wRecHist.Code != http.StatusOK {
		t.Fatalf("historical recorded snapshot status=%d body=%s", wRecHist.Code, wRecHist.Body.String())
	}
	var recHist PaperObservationRecord
	if err := json.Unmarshal(wRecHist.Body.Bytes(), &recHist); err != nil {
		t.Fatal(err)
	}
	if recHist.ContentSHA256 != rec.ContentSHA256 {
		t.Fatalf("historical recorded snapshot sha=%q want %q", recHist.ContentSHA256, rec.ContentSHA256)
	}

	unrecHistReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at=2026-12-29T12:00:00Z", nil)
	hostauth.MarkInternal(unrecHistReq)
	wUnrec := httptest.NewRecorder()
	srv.ServeHTTP(wUnrec, unrecHistReq)
	if wUnrec.Code != http.StatusConflict {
		t.Fatalf("historical unrecorded snapshot status=%d want 409 body=%s", wUnrec.Code, wUnrec.Body.String())
	}
	var unrec PaperObservationRecord
	if err := json.Unmarshal(wUnrec.Body.Bytes(), &unrec); err != nil {
		t.Fatal(err)
	}
	if unrec.Edition == nil || unrec.Edition.Status != PaperEditionUnavailable {
		t.Fatalf("historical unrecorded snapshot must return explicit edition.status=unavailable, got %+v", unrec.Edition)
	}
}

// Independent review findings on 98acbe2d62:
//  1. Live GET /snapshot without ?at must succeed (200 OK) on a real advancing
//     wall clock (and monotonically advancing clock) instead of double-reading
//     time.Now and returning 503.
//  2. A recorded unavailable ledger slot must be returned verbatim with its
//     exact ledger content_sha256 and unavailable_reason (503), not replaced
//     by a synthetic 409 historical_unversioned_history_unavailable record.
//  3. Ledger read errors must propagate as 500 instead of silently falling
//     through to 409.
func TestPaperObservationLiveSnapshotAdvancingClockAndRecordedUnavailable(t *testing.T) {
	svc, store, artifacts := newPaperObsFixture(t)
	h := NewHandler(svc)
	srv := server.NewServer("corpusd-test", "0")
	RegisterPaperObservationRoutes(srv, h)

	// Publish one live story so live-now snapshot returns non-empty observed edition.
	pub := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-real-clock", 1, "Live clock story", "", structuredBody(t, "doc-real-clock", "Live clock story", "Body."))
	pubAt := time.Now().UTC().Add(-5 * time.Minute)
	setVersionPublishedAt(t, store, "paper-owner", pub.PublicationVersionID, pubAt)
	setPublicationTimes(t, store, "paper-owner", "doc-real-clock", pubAt, pubAt)

	// 1a. Real wall clock (paperObsClock == nil): GET /snapshot without ?at MUST return 200 OK!
	svc.paperObsClock = nil
	realReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath, nil)
	hostauth.MarkInternal(realReq)
	wReal := httptest.NewRecorder()
	srv.ServeHTTP(wReal, realReq)
	if wReal.Code != http.StatusOK {
		t.Fatalf("live GET /snapshot on real wall clock status=%d want 200 body=%s", wReal.Code, wReal.Body.String())
	}
	var realSnap PaperObservationRecord
	if err := json.Unmarshal(wReal.Body.Bytes(), &realSnap); err != nil {
		t.Fatal(err)
	}
	if realSnap.Backlog == nil || realSnap.Backlog.MissingReason != "live_backlog_not_requested" {
		t.Errorf("wrong live backlog status: %+v", realSnap.Backlog)
	}
	if realSnap.Edition == nil || realSnap.Edition.Status != PaperEditionObserved || len(realSnap.Edition.Stories) != 1 {
		t.Fatalf("live real-clock snapshot = %+v, want observed with 1 story", realSnap.Edition)
	}

	// 1b. Explicitly monotonically advancing clock (+2ms per call): MUST still return 200 OK
	// with honest sample_clock == slot_clock and exact_as_of_slot == false (non-zero bracket)!
	tickBase := time.Now().UTC().Truncate(time.Second)
	var ticks int
	svc.paperObsClock = func() time.Time {
		ticks++
		return tickBase.Add(time.Duration(ticks) * 2 * time.Millisecond)
	}
	tickReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath, nil)
	hostauth.MarkInternal(tickReq)
	wTick := httptest.NewRecorder()
	srv.ServeHTTP(wTick, tickReq)
	if wTick.Code != http.StatusOK {
		t.Fatalf("live GET /snapshot on advancing clock status=%d want 200 body=%s", wTick.Code, wTick.Body.String())
	}
	var tickSnap PaperObservationRecord
	if err := json.Unmarshal(wTick.Body.Bytes(), &tickSnap); err != nil {
		t.Fatal(err)
	}
	if tickSnap.Edition == nil || tickSnap.Edition.Status != PaperEditionObserved || tickSnap.Edition.ExactAsOfSlot || tickSnap.SlotClock != tickSnap.SampleClock {
		t.Fatalf("advancing-clock snapshot = %+v, want observed, exact_as_of_slot=false, slot_clock==sample_clock", tickSnap)
	}

	// 2. Recorded unavailable slot in ledger: GET /snapshot?at=<slot> MUST return
	// the exact ledger record (same content_sha256 & unavailable_reason), NOT 409!
	unavailSlot := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return unavailSlot.Add(2 * time.Minute) }
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	if err := sched.RunSlot(context.Background(), unavailSlot); err != nil {
		t.Fatalf("RunSlot unavailable: %v", err)
	}
	qUnavail, err := svc.ReadPaperObservations(unavailSlot, unavailSlot.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil || len(qUnavail.Records) != 1 {
		t.Fatalf("read recorded unavailable err=%v len=%d", err, len(qUnavail.Records))
	}
	recordedUnavail := qUnavail.Records[0]
	if recordedUnavail.Edition == nil || recordedUnavail.Edition.Status != PaperEditionUnavailable || recordedUnavail.Edition.UnavailableReason != "slot_drift_exceeds_live_window" {
		t.Fatalf("expected recorded slot_drift_exceeds_live_window, got %+v", recordedUnavail.Edition)
	}

	svc.paperObsClock = func() time.Time { return unavailSlot.Add(3 * time.Hour) }
	unavailReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at="+unavailSlot.Format(time.RFC3339), nil)
	hostauth.MarkInternal(unavailReq)
	wUnavail := httptest.NewRecorder()
	srv.ServeHTTP(wUnavail, unavailReq)
	if wUnavail.Code != http.StatusServiceUnavailable {
		t.Fatalf("recorded unavailable slot status=%d want 503 body=%s", wUnavail.Code, wUnavail.Body.String())
	}
	var gotUnavail PaperObservationRecord
	if err := json.Unmarshal(wUnavail.Body.Bytes(), &gotUnavail); err != nil {
		t.Fatal(err)
	}
	if gotUnavail.ContentSHA256 != recordedUnavail.ContentSHA256 || gotUnavail.Edition == nil || gotUnavail.Edition.UnavailableReason != "slot_drift_exceeds_live_window" {
		t.Fatalf("recorded unavailable slot overwritten: got sha=%q reason=%q want sha=%q reason=slot_drift_exceeds_live_window",
			gotUnavail.ContentSHA256, gotUnavail.Edition.UnavailableReason, recordedUnavail.ContentSHA256)
	}

	recordedUnavail.ContentSHA256 = "altered"
	raw, err := json.Marshal(recordedUnavail)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifacts, PaperObservationsDirName, unavailSlot.UTC().Format("2006-01-02")+".jsonl"), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewRecorder()
	srv.ServeHTTP(bad, unavailReq)
	if bad.Code != 500 {
		t.Errorf("damaged slot returned %d, want ledger failure", bad.Code)
	}

	// 3. Ledger read error (day path is an unreadable directory) MUST propagate 500, NOT 409!
	errSlot := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	badLedgerPath := filepath.Join(artifacts, PaperObservationsDirName, "2026-12-28.jsonl")
	if err := os.MkdirAll(badLedgerPath, 0o700); err != nil {
		t.Fatal(err)
	}
	errReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at="+errSlot.Format(time.RFC3339), nil)
	hostauth.MarkInternal(errReq)
	wErr := httptest.NewRecorder()
	srv.ServeHTTP(wErr, errReq)
	if wErr.Code != http.StatusInternalServerError {
		t.Fatalf("ledger read error status=%d want 500 body=%s", wErr.Code, wErr.Body.String())
	}
}

// Review finding (2026-12-30): align HTTP anomaly handling across both
// /internal/platform/paper-observations and .../snapshot so a damaged ledger
// fails closed 500 on both endpoints with consistent error + anomalies payload,
// while a clean-day durable unavailable cutoff from a corrupt prior day serves
// 200 on the clean window and 503 on /snapshot?at=.
func TestPaperObservationHTTPAnomalyHandlingAligned(t *testing.T) {
	svc, store, artifacts := newPaperObsFixture(t)
	h := NewHandler(svc)
	srv := server.NewServer("corpusd-test", "0")
	RegisterPaperObservationRoutes(srv, h)

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tSlot := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-http-anom", 1, "HTTP anomaly story", "", structuredBody(t, "doc-http-anom", "HTTP anomaly story", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-http-anom", tPub, tPub)

	svc.paperObsClock = func() time.Time { return tSlot }
	rec, err := svc.ObservePaperEditionCutoff(context.Background(), tSlot, tPub, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPaperObservation(rec); err != nil {
		t.Fatal(err)
	}

	// Append a corrupt line to 2026-12-29.jsonl.
	ledgerPath := filepath.Join(artifacts, PaperObservationsDirName, "2026-12-29.jsonl")
	f, err := os.OpenFile(ledgerPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{corrupt json\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// Both /paper-observations and /paper-observations/snapshot?at= MUST fail
	// closed HTTP 500 with identical integrity error and non-empty anomalies!
	for _, tc := range []struct {
		name string
		path string
	}{
		{
			name: "window_route",
			path: PaperObservationsPath + "?from=2026-12-29T11:00:00Z&to=2026-12-29T12:00:00Z&kind=edition_cutoff",
		},
		{
			name: "snapshot_route",
			path: PaperObservationSnapshotPath + "?at=2026-12-29T11:00:00Z",
		},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		hostauth.MarkInternal(req)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s on corrupt ledger status=%d want 500 body=%s", tc.name, w.Code, w.Body.String())
		}
		var body struct {
			Error     string   `json:"error"`
			Anomalies []string `json:"anomalies"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode 500 body: %v (raw=%s)", tc.name, err, w.Body.String())
		}
		if body.Error != "paper observation ledger integrity failure" || len(body.Anomalies) == 0 {
			t.Fatalf("%s 500 body = %+v, want integrity failure with anomalies", tc.name, body)
		}
	}

	// Cross-day refusal at 2026-12-30T00:00:00Z durably records an explicit
	// unavailable cutoff on clean 2026-12-30.jsonl:
	//  - clean-day /paper-observations returns 200 with unavailable record
	//  - clean-day /snapshot?at= returns 503 with exact durable unavailable record
	//  - window spanning the damaged 2026-12-29 day returns 500
	midnight := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return midnight }
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	if err := sched.RunSlot(context.Background(), midnight); err == nil {
		t.Fatal("RunSlot across corrupt prior day must return error")
	}

	cleanWinReq := httptest.NewRequest(http.MethodGet, PaperObservationsPath+"?from=2026-12-30T00:00:00Z&to=2026-12-30T01:00:00Z&kind=edition_cutoff", nil)
	hostauth.MarkInternal(cleanWinReq)
	wCleanWin := httptest.NewRecorder()
	srv.ServeHTTP(wCleanWin, cleanWinReq)
	if wCleanWin.Code != http.StatusOK {
		t.Fatalf("clean-day window status=%d want 200 body=%s", wCleanWin.Code, wCleanWin.Body.String())
	}
	var cleanRes PaperObservationQueryResult
	if err := json.Unmarshal(wCleanWin.Body.Bytes(), &cleanRes); err != nil {
		t.Fatal(err)
	}
	if len(cleanRes.Records) != 1 || cleanRes.Records[0].Edition == nil || cleanRes.Records[0].Edition.UnavailableReason != "previous_edition_ledger_corrupt" {
		t.Fatalf("clean-day window records = %+v, want unavailable/previous_edition_ledger_corrupt", cleanRes.Records)
	}

	cleanSnapReq := httptest.NewRequest(http.MethodGet, PaperObservationSnapshotPath+"?at=2026-12-30T00:00:00Z", nil)
	hostauth.MarkInternal(cleanSnapReq)
	wCleanSnap := httptest.NewRecorder()
	srv.ServeHTTP(wCleanSnap, cleanSnapReq)
	if wCleanSnap.Code != http.StatusServiceUnavailable {
		t.Fatalf("clean-day unavailable snapshot status=%d want 503 body=%s", wCleanSnap.Code, wCleanSnap.Body.String())
	}
	var cleanSnap PaperObservationRecord
	if err := json.Unmarshal(wCleanSnap.Body.Bytes(), &cleanSnap); err != nil {
		t.Fatal(err)
	}
	if cleanSnap.ContentSHA256 != cleanRes.Records[0].ContentSHA256 || cleanSnap.Edition == nil || cleanSnap.Edition.UnavailableReason != "previous_edition_ledger_corrupt" {
		t.Fatalf("clean-day snapshot mismatch: got %+v", cleanSnap)
	}

	spanReq := httptest.NewRequest(http.MethodGet, PaperObservationsPath+"?from=2026-12-29T23:00:00Z&to=2026-12-30T01:00:00Z", nil)
	hostauth.MarkInternal(spanReq)
	wSpan := httptest.NewRecorder()
	srv.ServeHTTP(wSpan, spanReq)
	if wSpan.Code != http.StatusInternalServerError {
		t.Fatalf("window spanning corrupt prior day status=%d want 500 body=%s", wSpan.Code, wSpan.Body.String())
	}
}

func TestPaperObservationAmbiguousEvidenceQueries(t *testing.T) {
	svc, _, _ := newPaperObsFixture(t)
	h := NewHandler(svc)
	for _, tc := range []struct {
		fn      http.HandlerFunc
		queries []string
	}{
		{h.HandleEmbeddingUsage, []string{"owner_id=a&owner_id=b", "format=json&format=ndjson", "shape=a&shape=b"}},
		{h.HandleCaptureReadiness, []string{"ready_since=", "ready_since=%zz", "ingested_since=0001-01-01T00:00:00Z", "ready_since=2026-12-29T12:00:00Z&ready_until=2026-12-29T11:00:00Z", "ingested_since=2026-12-29T12:00:00Z&ingested_until=2026-12-29T12:00:00Z", "ready_until=2026-12-29T12:00:00Z&ready_until="}},
		{h.HandleInternalPaperObservations, []string{"from=", "to=", "from=%zz", "from=2026-12-29T12:00:00Z&from="}},
		{h.HandleInternalPaperObservationSnapshot, []string{"at=", "at=%zz", "at=0001-01-01T00:00:00Z", "at=2026-12-29T12:00:00Z&at=", "window_start="}},
	} {
		for _, q := range tc.queries {
			req := httptest.NewRequest(http.MethodGet, "/?"+q, nil)
			hostauth.MarkInternal(req)
			w := httptest.NewRecorder()
			tc.fn(w, req)
			if w.Code != 400 {
				t.Errorf("%s returned %d", q, w.Code)
			}
		}
	}
}
