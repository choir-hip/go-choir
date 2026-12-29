package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// Failure-mode tests for the host-internal read-only Paper observation HTTP
// endpoints (/internal/platform/paper-observations and .../snapshot):
//  - Non-internal callers are refused (403).
//  - Non-GET methods are refused (405).
//  - Missing/malformed time bounds or kind are refused (400).
//  - Registered routes answer durable observations and reproducible point-in-time
//    snapshots without modifying publications or invoking any model.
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

	svc.paperObsClock = func() time.Time { return tSlot.Add(2 * time.Second) }
	rec, err := svc.ObservePaperEditionCutoff(context.Background(), tSlot, tPub, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPaperObservation(rec); err != nil {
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

	// 5. Valid internal GET on live snapshot returns reproducible fixed-clock record with identical content_sha256.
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
	if snap.ContentSHA256 != rec.ContentSHA256 || snap.Backlog == nil || snap.Backlog.Status != PaperBacklogMissing {
		t.Fatalf("snapshot mismatch: got sha=%q backlog=%+v want sha=%q", snap.ContentSHA256, snap.Backlog, rec.ContentSHA256)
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
