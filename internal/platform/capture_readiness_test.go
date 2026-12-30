package platform

// Failure-list tests for GAP-N0-1 (capture arrival and first-eligibility readiness):
//   R1 arrival vs availability separation (host ingested_at independent of guest fetched_at/published_at)
//   R2 first eligibility: vector_stored (worker fast, worker backfill, vector import)
//   R3 first eligibility: vector_refused (InputRefusedError input_too_large, empty_input, sanitized error_class)
//   R4 first eligibility: owner_excluded + zero raw private material + fail-closed private filtering
//   R5 immutability under redelivery, re-embedding, transient failure, tombstone/supersession
//   R6 never fabricate historic readiness; explicit missing observations; ReconcileCaptureIndex never backfills
//   R7 ReadyCapture additive fields, host-internal HTTP route authorization, and account purge cleanup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func setTestClock(store *Store, start time.Time) *time.Time {
	now := start.UTC()
	store.nowFn = func() time.Time { return now }
	store.usageStartedAt = start
	return &now
}

func TestCaptureReadinessArrivalVsAvailabilityAndImmutability(t *testing.T) { // R1 R2 R5
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// Guest claims fetched_at 3 hours earlier and published_at 6 hours earlier;
	// host-observed ingested_at MUST use host clock t0, NOT guest claims.
	guestFetched := t0.Add(-3 * time.Hour)
	guestPublished := t0.Add(-6 * time.Hour)
	ogSvc := objectgraph.NewService(objectgraph.Config{Durable: f.og})
	item := sourcegraph.CaptureItem{
		Item: sources.Item{
			ID:        "item-1",
			SourceID:  "src-test",
			Title:     "Port authority opens new freight rail spur",
			URL:       "https://example.com/rail-spur",
			Body:      "The port authority opened a new freight rail spur linking the harbor to inland yards.",
			FetchedAt: guestFetched,
			Published: guestPublished,
		},
	}
	res, err := sourcegraph.WriteCaptures(ctx, ogSvc, f.svc.captureBodies, []sourcegraph.CaptureItem{item}, sourcegraph.CaptureWriteConfig{
		OwnerID: readyOwner, ComputerID: readyComputer, Now: t0,
	})
	if err != nil || res.New != 1 {
		t.Fatalf("WriteCaptures: res=%+v err=%v", res, err)
	}
	capID := res.CaptureIDs[0]

	// R1: Before vector embedding, ingested_at is observed at t0 and ready_at is NULL (waiting).
	page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{capID},
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness before embed: %v", err)
	}
	if len(page.Records) != 1 {
		t.Fatalf("records = %d, want 1", len(page.Records))
	}
	rec := page.Records[0]
	if rec.IngestedAt == nil || !rec.IngestedAt.Equal(t0) {
		t.Fatalf("ingested_at = %v, want %v (must not use guest fetched_at %v)", rec.IngestedAt, t0, guestFetched)
	}
	if rec.IngestedStatus != ObservationStatusObserved || rec.IngestedSource != CaptureIngestSourceWrite {
		t.Fatalf("ingested status/source = (%q, %q), want (observed, capture_write)", rec.IngestedStatus, rec.IngestedSource)
	}
	if rec.ReadyAt != nil || rec.ReadyStatus != ObservationStatusWaiting || rec.AvailabilityStatus != CaptureAvailabilityWaiting {
		t.Fatalf("expected waiting before embed, got ready_at=%v ready_status=%q availability=%q", rec.ReadyAt, rec.ReadyStatus, rec.AvailabilityStatus)
	}

	// R5: Transient embedder failure must NOT set ready_at.
	*clock = t0.Add(2 * time.Minute)
	f.emb.Down.Store(true)
	if _, err := f.svc.RunVectorPass(ctx); !errors.Is(err, errEmbedderDown) {
		t.Fatalf("expected errEmbedderDown, got %v", err)
	}
	f.emb.Down.Store(false)
	page, err = f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{capID},
	})
	if err != nil || len(page.Records) != 1 || page.Records[0].ReadyAt != nil {
		t.Fatalf("transient failure fabricated readiness: %+v err=%v", page.Records, err)
	}

	// R5: Redelivering the same capture increments redelivery_count without changing ingested_at.
	*clock = t0.Add(5 * time.Minute)
	res2, err := sourcegraph.WriteCaptures(ctx, ogSvc, f.svc.captureBodies, []sourcegraph.CaptureItem{item}, sourcegraph.CaptureWriteConfig{
		OwnerID: readyOwner, ComputerID: readyComputer, Now: *clock,
	})
	if err != nil || res2.Repeated != 1 {
		t.Fatalf("redelivery WriteCaptures: res=%+v err=%v", res2, err)
	}
	page, err = f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{capID},
	})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListCaptureReadiness after redelivery: %+v err=%v", page, err)
	}
	if page.Records[0].RedeliveryCount != 1 || !page.Records[0].IngestedAt.Equal(t0) {
		t.Fatalf("redelivery count=%d ingested_at=%v, want count=1 ingested_at=%v", page.Records[0].RedeliveryCount, page.Records[0].IngestedAt, t0)
	}

	// R2: First vector embed sets ready_at at t1 (> t0), vector_stored, worker_backfill.
	t1 := t0.Add(10 * time.Minute)
	*clock = t1
	if passRes := f.pass(t); passRes.Captures != 1 {
		t.Fatalf("pass embedded %d captures, want 1", passRes.Captures)
	}
	page, err = f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{capID},
	})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListCaptureReadiness after embed: %+v err=%v", page, err)
	}
	rec = page.Records[0]
	if rec.ReadyAt == nil || !rec.ReadyAt.Equal(t1) {
		t.Fatalf("ready_at = %v, want %v", rec.ReadyAt, t1)
	}
	if rec.ReadyStatus != ObservationStatusObserved || rec.ReadyReason != CaptureReadyReasonVectorStored || rec.ReadySource != CaptureReadySourceWorkerBackfill || rec.ReadyModel != embedder.ModelHash {
		t.Fatalf("unexpected readiness fields: %+v", rec)
	}
	if rec.AvailabilityStatus != CaptureAvailabilityReady {
		t.Fatalf("availability_status = %q, want ready", rec.AvailabilityStatus)
	}

	// R5: Re-writing vec_captures later MUST NOT overwrite first ready_at.
	t2 := t0.Add(2 * time.Hour)
	*clock = t2
	if err := f.store.writeCaptureVectorsWithSource(ctx, []captureVectorRow{{
		ID: capID, Owner: readyOwner, Computer: readyComputer, TextSHA: embedder.TextSHA("updated"), Day: t2, Vec: embedder.FakeVector("rail"),
	}}, CaptureReadySourceVectorImport); err != nil {
		t.Fatalf("re-write vec_captures: %v", err)
	}
	page, err = f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{capID},
	})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("ListCaptureReadiness after re-embed: %+v err=%v", page, err)
	}
	if !page.Records[0].ReadyAt.Equal(t1) || page.Records[0].ReadySource != CaptureReadySourceWorkerBackfill {
		t.Fatalf("first readiness overwritten: got ready_at=%v source=%q, want %v worker_backfill", page.Records[0].ReadyAt, page.Records[0].ReadySource, t1)
	}

	// R7: ReadyCapture exposes host-observed ingested_at, ready_at, ready_reason.
	readyResp := f.ready(t, readyReq(10))
	if len(readyResp.Ready.Captures) != 1 {
		t.Fatalf("ready captures = %d, want 1", len(readyResp.Ready.Captures))
	}
	rc := readyResp.Ready.Captures[0]
	if rc.IngestedAt != t0.Format(time.RFC3339Nano) || rc.ReadyAt != t1.Format(time.RFC3339Nano) || rc.ReadyReason != CaptureReadyReasonVectorStored {
		t.Fatalf("ReadyCapture timestamps = (%q, %q, %q), want (%q, %q, %q)", rc.IngestedAt, rc.ReadyAt, rc.ReadyReason, t0.Format(time.RFC3339Nano), t1.Format(time.RFC3339Nano), CaptureReadyReasonVectorStored)
	}
}

func TestCaptureReadinessRefusedAndOwnerExcludedWithZeroPrivateLeak(t *testing.T) { // R3 R4
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// R3: Empty capture -> vector_refused / empty_input.
	emptyObj := f.capture(t, readyOwner, readyComputer, "empty-cap", "", "   ", t0.Add(-time.Hour), false)
	// R3: Oversized capture refused by embedder -> vector_refused / input_too_large.
	refusedObj := f.capture(t, readyOwner, readyComputer, "big-cap", "Oversized", "SECRET_OVERSIZED_TOKEN_MARKER text body", t0.Add(-time.Hour), false)
	// R4: Owner-private capture -> immediately owner_excluded at ingest, zero private material stored.
	privObj := f.capture(t, readyOwner, readyComputer, "priv-cap", "PRIVATE_DIARY_TITLE", "PRIVATE_DIARY_BODY_SENTINEL", t0.Add(-time.Hour), true)

	// Configure embedder that refuses big-cap with raw text in the error message.
	f.store.SetEmbedder(&refuseOnceEmbedder{
		inner:   f.emb,
		match:   "SECRET_OVERSIZED_TOKEN_MARKER",
		errCode: 500,
		errMsg:  "input (3000 tokens) is too large to process: SECRET_OVERSIZED_TOKEN_MARKER",
	})

	t1 := t0.Add(3 * time.Minute)
	*clock = t1
	f.pass(t)

	// Default public readiness query MUST exclude privObj!
	pubPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer,
	})
	if err != nil {
		t.Fatalf("public ListCaptureReadiness: %v", err)
	}
	byID := map[string]CaptureReadinessRecord{}
	for _, r := range pubPage.Records {
		byID[r.CaptureID] = r
	}
	if _, leaked := byID[privObj.CanonicalID]; leaked {
		t.Fatalf("owner_private capture leaked into default public readiness list")
	}
	if r, ok := byID[emptyObj.CanonicalID]; !ok || r.ReadyReason != CaptureReadyReasonVectorRefused || r.ReadyErrorClass != CaptureRefusalClassEmptyInput || r.ReadyAt == nil || !r.ReadyAt.Equal(t1) {
		t.Fatalf("empty capture readiness = %+v (found=%v)", r, ok)
	}
	if r, ok := byID[refusedObj.CanonicalID]; !ok || r.ReadyReason != CaptureReadyReasonVectorRefused || r.ReadyErrorClass != CaptureRefusalClassInputTooLarge || r.ReadyAt == nil || !r.ReadyAt.Equal(t1) {
		t.Fatalf("refused capture readiness = %+v (found=%v)", r, ok)
	}
	// Verify raw private/refusal strings NEVER appear in capture_readiness columns.
	var dump string
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COALESCE(string_agg(
		capture_id || '|' || owner_id || '|' || computer_id || '|' || ingested_source || '|' || ready_reason || '|' || ready_source || '|' || ready_model || '|' || ready_error_class, E'\n'), '')
		FROM capture_readiness`).Scan(&dump); err != nil {
		t.Fatalf("dump capture_readiness: %v", err)
	}
	for _, forbidden := range []string{"PRIVATE_DIARY_TITLE", "PRIVATE_DIARY_BODY_SENTINEL", "SECRET_OVERSIZED_TOKEN_MARKER", "owner_private:capture"} {
		if strings.Contains(dump, forbidden) {
			t.Fatalf("capture_readiness stored forbidden raw material %q", forbidden)
		}
	}

	// IncludePrivate=true (internal diagnostic only) sees owner_excluded at t0, still zero raw material.
	allPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, IncludePrivate: true,
	})
	if err != nil {
		t.Fatalf("IncludePrivate ListCaptureReadiness: %v", err)
	}
	var foundPriv *CaptureReadinessRecord
	for i := range allPage.Records {
		if allPage.Records[i].CaptureID == privObj.CanonicalID {
			foundPriv = &allPage.Records[i]
		}
	}
	if foundPriv == nil || !foundPriv.OwnerPrivate || foundPriv.ReadyReason != CaptureReadyReasonOwnerExcluded || foundPriv.AvailabilityStatus != CaptureAvailabilityExcludedPrivate || foundPriv.ReadyAt == nil || !foundPriv.ReadyAt.Equal(t0) {
		t.Fatalf("private capture readiness = %+v", foundPriv)
	}

	// R4 fail-closed: a public capture that LATER receives an owner_private label MUST be excluded from public queries.
	pubToPriv := f.capture(t, readyOwner, readyComputer, "later-priv", "Later private", "initially public text", t0, false)
	*clock = t0.Add(6 * time.Minute)
	pubToPriv.Metadata = types.StampMetadataLabels(pubToPriv.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := f.og.PutObject(ctx, pubToPriv); err != nil {
		t.Fatalf("update capture to private: %v", err)
	}
	pubPage2, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{pubToPriv.CanonicalID},
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness after privatize: %v", err)
	}
	if len(pubPage2.Records) != 0 {
		t.Fatalf("privatized capture leaked into public query: %+v", pubPage2.Records)
	}
	privPage2, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{pubToPriv.CanonicalID}, IncludePrivate: true,
	})
	if err != nil || len(privPage2.Records) != 1 || privPage2.Records[0].ReadyReason != CaptureReadyReasonOwnerExcluded || !privPage2.Records[0].ReadyAt.Equal(t0.Add(6*time.Minute)) {
		t.Fatalf("privatized waiting capture readiness = %+v err=%v", privPage2.Records, err)
	}
}

func TestCaptureReadinessNeverFabricatesHistoricReadiness(t *testing.T) { // R6
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// Simulate two historic captures already in og_objects before this seam existed:
	// 1. histEmbedded already had a vec_captures row (embedded_on = 2026-12-20) and NO capture_readiness row.
	// 2. histUnembedded had NO vec_captures row and NO capture_readiness row.
	histEmbedded := f.capture(t, readyOwner, readyComputer, "hist-emb", "Historic embedded", "historic embedded body", t0.Add(-9*24*time.Hour), false)
	histUnembedded := f.capture(t, readyOwner, readyComputer, "hist-unemb", "Historic unembedded", "historic unembedded body", t0.Add(-8*24*time.Hour), false)
	// Remove their capture_readiness rows to simulate pre-deploy state.
	if _, err := f.store.corpus().ExecContext(ctx, `DELETE FROM capture_readiness WHERE capture_id IN (?, ?)`, histEmbedded.CanonicalID, histUnembedded.CanonicalID); err != nil {
		t.Fatalf("clear readiness for historic simulation: %v", err)
	}
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatalf("ensureVectorTables: %v", err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO vec_captures (capture_id, owner_id, computer_id, text_sha, day, model, embedding, refused, embedded_on)
		VALUES (?, ?, ?, ?, '2026-12-20'::date, ?, ?::halfvec(256), '', '2026-12-20'::date)`,
		histEmbedded.CanonicalID, readyOwner, readyComputer, embedder.TextSHA("historic embedded body"), embedder.ModelHash, vecLiteral(embedder.FakeVector("historic"))); err != nil {
		t.Fatalf("seed historic vec_captures: %v", err)
	}

	// ReconcileCaptureIndex MUST NOT backfill capture_readiness.
	f.store.retrievalState.captureIndexDirty.Store(true)
	if err := f.store.ReconcileCaptureIndex(ctx); err != nil {
		t.Fatalf("ReconcileCaptureIndex: %v", err)
	}

	// Before any new embed: histEmbedded MUST report missing ingestion AND missing readiness (never fabricated from embedded_on or created_at).
	page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{histEmbedded.CanonicalID, histUnembedded.CanonicalID},
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness historic: %v", err)
	}
	byID := map[string]CaptureReadinessRecord{}
	for _, r := range page.Records {
		byID[r.CaptureID] = r
	}
	he := byID[histEmbedded.CanonicalID]
	if he.IngestedAt != nil || he.IngestedStatus != ObservationStatusMissing || he.ReadyAt != nil || he.ReadyStatus != ObservationStatusMissing || he.AvailabilityStatus != CaptureAvailabilityMissingObservation {
		t.Fatalf("historic embedded capture fabricated readiness: %+v", he)
	}
	// R6: Historic live public unembedded capture with NO capture_readiness row
	// MUST also report missing_observation (NOT waiting), distinguishing absence
	// of observation from a tracked capture awaiting embedding.
	huPre := byID[histUnembedded.CanonicalID]
	if huPre.IngestedAt != nil || huPre.IngestedStatus != ObservationStatusMissing || huPre.ReadyAt != nil || huPre.ReadyStatus != ObservationStatusMissing || huPre.AvailabilityStatus != CaptureAvailabilityMissingObservation {
		t.Fatalf("historic unembedded capture misclassified as waiting instead of missing_observation: %+v", huPre)
	}
	if page.MissingObservationCount != 2 || page.WaitingCount != 0 {
		t.Fatalf("historic page counters = (missing=%d, waiting=%d), want (2, 0)", page.MissingObservationCount, page.WaitingCount)
	}

	// Contrast: a newly tracked capture (HAS capture_readiness row, ready_at=NULL)
	// alongside histUnembedded (NO capture_readiness row) -> tracked=waiting (1),
	// historic unembedded=missing_observation (1), disjoint sum == 2.
	trackedWait := f.capture(t, readyOwner, readyComputer, "tracked-wait", "Tracked waiting", "tracked waiting body", t0, false)
	contrastPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{histUnembedded.CanonicalID, trackedWait.CanonicalID},
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness contrast: %v", err)
	}
	if contrastPage.MissingObservationCount != 1 || contrastPage.WaitingCount != 1 || contrastPage.ObservedCount != 0 || contrastPage.ExcludedPrivateCount != 0 {
		t.Fatalf("contrast page counters = (observed=%d waiting=%d missing=%d excluded=%d), want (0, 1, 1, 0)",
			contrastPage.ObservedCount, contrastPage.WaitingCount, contrastPage.MissingObservationCount, contrastPage.ExcludedPrivateCount)
	}
	for _, r := range contrastPage.Records {
		switch r.CaptureID {
		case histUnembedded.CanonicalID:
			if r.AvailabilityStatus != CaptureAvailabilityMissingObservation || r.ReadyStatus != ObservationStatusMissing {
				t.Fatalf("historic unembedded in contrast = %+v, want missing_observation/missing", r)
			}
		case trackedWait.CanonicalID:
			if r.AvailabilityStatus != CaptureAvailabilityWaiting || r.ReadyStatus != ObservationStatusWaiting || r.IngestedStatus != ObservationStatusObserved {
				t.Fatalf("tracked waiting in contrast = %+v, want waiting/waiting/observed", r)
			}
		}
	}

	// Re-writing vec_captures for histEmbedded (which ALREADY had a vec_captures row) MUST NOT fabricate ready_at!
	*clock = t0.Add(15 * time.Minute)
	if err := f.store.writeCaptureVectorsWithSource(ctx, []captureVectorRow{{
		ID: histEmbedded.CanonicalID, Owner: readyOwner, Computer: readyComputer, TextSHA: embedder.TextSHA("historic embedded body"), Day: t0, Vec: embedder.FakeVector("historic2"),
	}}, CaptureReadySourceWorkerBackfill); err != nil {
		t.Fatalf("rewrite historic vec_captures: %v", err)
	}
	pageAfterRewrite, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{histEmbedded.CanonicalID},
	})
	if err != nil || len(pageAfterRewrite.Records) != 1 {
		t.Fatalf("ListCaptureReadiness after historic rewrite: %+v err=%v", pageAfterRewrite, err)
	}
	if pageAfterRewrite.Records[0].ReadyAt != nil || pageAfterRewrite.Records[0].ReadyStatus != ObservationStatusMissing {
		t.Fatalf("re-embedding historic capture fabricated ready_at: %+v", pageAfterRewrite.Records[0])
	}

	// First-ever embed of histUnembedded MUST record ready_at=t1 while keeping ingested_at=nil (missing).
	t1 := t0.Add(20 * time.Minute)
	*clock = t1
	f.pass(t)
	pageAfterEmbed, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{histUnembedded.CanonicalID},
	})
	if err != nil || len(pageAfterEmbed.Records) != 1 {
		t.Fatalf("ListCaptureReadiness histUnembedded: %+v err=%v", pageAfterEmbed, err)
	}
	hu := pageAfterEmbed.Records[0]
	if hu.IngestedAt != nil || hu.IngestedStatus != ObservationStatusMissing {
		t.Fatalf("histUnembedded fabricated ingested_at: %+v", hu)
	}
	if hu.ReadyAt == nil || !hu.ReadyAt.Equal(t1) || hu.ReadyStatus != ObservationStatusObserved || hu.ReadyReason != CaptureReadyReasonVectorStored {
		t.Fatalf("histUnembedded ready observation wrong: %+v", hu)
	}

	// ReadyCapture for histEmbedded MUST omit ready_at and ingested_at (empty strings, never fabricated).
	readyResp := f.ready(t, readyReq(10))
	for _, rc := range readyResp.Ready.Captures {
		if rc.CaptureID == histEmbedded.CanonicalID && (rc.IngestedAt != "" || rc.ReadyAt != "") {
			t.Fatalf("ReadyCapture fabricated timestamps for historic capture: %+v", rc)
		}
	}
}

func TestCaptureReadinessVectorImportRecordsSourceAndHTTPRouteAuthAndPurge(t *testing.T) { // R2 R7
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	capObj := f.capture(t, readyOwner, readyComputer, "imp-cap", "Import title", "import body text for harbor", t0, false)
	// Build a 1-row vector import file matching the fake embedder.
	vec := embedder.FakeVector(embedder.DocumentInput("Import title", "import body text for harbor"))
	var raw [2 * embedder.Dim]byte
	for i, x := range vec {
		binary.LittleEndian.PutUint16(raw[2*i:], float32ToHalfBits(x))
	}
	line, _ := json.Marshal(vectorFileRow{
		Kind: vectorKindCapture, ID: capObj.CanonicalID, Ordinal: 0,
		TextSHA: embedder.TextSHA("import body text for harbor"), Model: embedder.ModelHash, Dim: embedder.Dim,
		V: base64.StdEncoding.EncodeToString(raw[:]),
	})
	importPath := filepath.Join(t.TempDir(), "import.ndjson")
	if err := os.WriteFile(importPath, append(line, '\n'), 0o600); err != nil {
		t.Fatalf("write import file: %v", err)
	}

	t1 := t0.Add(7 * time.Minute)
	*clock = t1
	if _, err := f.svc.ImportVectorFile(ctx, importPath); err != nil {
		t.Fatalf("ImportVectorFile: %v", err)
	}

	// Verify HTTP route authorization (R7): non-internal caller gets 403; internal caller gets 200.
	h := NewHandler(f.svc)
	srv := server.NewServer("corpusd-test", "0")
	RegisterVectorRoutes(srv, h)

	unauthReq := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?owner_id="+readyOwner+"&computer_id="+readyComputer, nil)
	unauthReq.RemoteAddr = "127.0.0.1:40000"
	unauthRec := httptest.NewRecorder()
	h.HandleCaptureReadiness(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated status = %d, want 403", unauthRec.Code)
	}

	guestReq := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?owner_id="+readyOwner+"&computer_id="+readyComputer, nil)
	guestReq.RemoteAddr = "10.200.1.2:40000"
	guestReq.Header.Set("X-Internal-Caller", "true")
	guestRec := httptest.NewRecorder()
	h.HandleCaptureReadiness(guestRec, guestReq)
	if guestRec.Code != http.StatusForbidden {
		t.Fatalf("guest status = %d, want 403", guestRec.Code)
	}

	badReq := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?since=2026-12-29T00:00:00Z", nil)
	badReq.RemoteAddr = "127.0.0.1:40000"
	badReq.Header.Set("X-Internal-Caller", "true")
	badRec := httptest.NewRecorder()
	h.HandleCaptureReadiness(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("ambiguous bare since status = %d, want 400", badRec.Code)
	}

	badReadyReq := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?ready_since=not-a-time", nil)
	badReadyReq.RemoteAddr = "127.0.0.1:40000"
	badReadyReq.Header.Set("X-Internal-Caller", "true")
	badReadyRec := httptest.NewRecorder()
	h.HandleCaptureReadiness(badReadyRec, badReadyReq)
	if badReadyRec.Code != http.StatusBadRequest {
		t.Fatalf("bad ready_since status = %d, want 400", badReadyRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?owner_id="+readyOwner+"&computer_id="+readyComputer, nil)
	okReq.RemoteAddr = "127.0.0.1:40000"
	okReq.Header.Set("X-Internal-Caller", "true")
	okRec := httptest.NewRecorder()
	h.HandleCaptureReadiness(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("authorized status = %d body=%s", okRec.Code, okRec.Body.String())
	}
	var got CaptureReadinessPage
	if err := json.NewDecoder(bytes.NewReader(okRec.Body.Bytes())).Decode(&got); err != nil {
		t.Fatalf("decode readiness page: %v", err)
	}
	if len(got.Records) != 1 || got.Records[0].ReadySource != CaptureReadySourceVectorImport || got.Records[0].ReadyAt == nil || !got.Records[0].ReadyAt.Equal(t1) {
		t.Fatalf("unexpected import readiness page: %+v", got)
	}

	// Account purge MUST remove capture_readiness rows for the purged owner.
	if _, err := f.svc.PurgeAccountData(ctx, readyOwner, []string{readyComputer}, t0.Add(-96*time.Hour), t1); err != nil {
		t.Fatalf("PurgeAccountData: %v", err)
	}
	if n := f.count(t, captureReadinessTable); n != 0 {
		t.Fatalf("capture_readiness rows after PurgeAccountData = %d, want 0", n)
	}
}

type refuseOnceEmbedder struct {
	inner   embedder.Embedder
	match   string
	errCode int
	errMsg  string
}

func (r *refuseOnceEmbedder) Health(ctx context.Context) error { return r.inner.Health(ctx) }

func (r *refuseOnceEmbedder) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	for _, in := range inputs {
		if strings.Contains(in, r.match) {
			return nil, &embedder.InputRefusedError{Code: r.errCode, Reason: r.errMsg}
		}
	}
	return r.inner.Embed(ctx, inputs)
}

func float32ToHalfBits(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127 + 15
	frac := bits & 0x7fffff
	switch {
	case exp <= 0:
		return sign
	case exp >= 31:
		return sign | 0x7c00
	default:
		return sign | uint16(exp<<10) | uint16(frac>>13)
	}
}

func TestCaptureReadinessSeparateImmutableClocksAndDisjointCounters(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// Capture B: ingested at t0-30m, ready at t0+5m.
	*clock = t0.Add(-30 * time.Minute)
	capB := f.capture(t, readyOwner, readyComputer, "clock-b", "Clock B", "clock b body text", t0.Add(-2*time.Hour), false)
	*clock = t0.Add(5 * time.Minute)
	f.pass(t)

	// Capture A: ingested at t0+2m, ready at t0+20m.
	*clock = t0.Add(2 * time.Minute)
	capA := f.capture(t, readyOwner, readyComputer, "clock-a", "Clock A", "clock a body text", t0.Add(-2*time.Hour), false)
	*clock = t0.Add(20 * time.Minute)
	f.pass(t)

	// Capture C: historic capture (no readiness row) whose mutable og_objects.updated_at is at t0+5m.
	capC := f.capture(t, readyOwner, readyComputer, "clock-c", "Clock C", "clock c body text", t0.Add(-48*time.Hour), false)
	if _, err := f.store.corpus().ExecContext(ctx, `DELETE FROM capture_readiness WHERE capture_id = ?`, capC.CanonicalID); err != nil {
		t.Fatalf("clear readiness for C: %v", err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE og_objects SET updated_at = ? WHERE canonical_id = ?`, t0.Add(5*time.Minute), capC.CanonicalID); err != nil {
		t.Fatalf("bump C updated_at: %v", err)
	}

	// Ingested window [t0, t0+10m): MUST return ONLY capA (not capB ingested at t0-30m, not historic capC with updated_at=t0+5m).
	ingPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer,
		IngestedSince: t0, IngestedUntil: t0.Add(10 * time.Minute),
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness ingested window: %v", err)
	}
	if len(ingPage.Records) != 1 || ingPage.Records[0].CaptureID != capA.CanonicalID {
		t.Fatalf("ingested window returned %+v, want only capA (%s)", ingPage.Records, capA.CanonicalID)
	}

	// Ready window [t0, t0+10m): MUST return ONLY capB (not capA ready at t0+20m, not historic capC).
	rdyPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer,
		ReadySince: t0, ReadyUntil: t0.Add(10 * time.Minute),
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness ready window: %v", err)
	}
	if len(rdyPage.Records) != 1 || rdyPage.Records[0].CaptureID != capB.CanonicalID {
		t.Fatalf("ready window returned %+v, want only capB (%s)", rdyPage.Records, capB.CanonicalID)
	}

	// Disjoint counters: embed historic capC (ingested_at=NULL, ready_at=t0+25m) and verify bucket sum == len(Records).
	*clock = t0.Add(25 * time.Minute)
	f.pass(t)
	allPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, IncludePrivate: true,
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness all: %v", err)
	}
	sum := allPage.ObservedCount + allPage.WaitingCount + allPage.MissingObservationCount + allPage.ExcludedPrivateCount
	if sum != len(allPage.Records) {
		t.Fatalf("overlapping page counters: observed=%d waiting=%d missing=%d excluded=%d sum=%d != len=%d",
			allPage.ObservedCount, allPage.WaitingCount, allPage.MissingObservationCount, allPage.ExcludedPrivateCount, sum, len(allPage.Records))
	}
	if allPage.MissingIngestedCount != 1 {
		t.Fatalf("MissingIngestedCount = %d, want 1 (historic capC embedded without ingestion time)", allPage.MissingIngestedCount)
	}
}

func TestCaptureReadinessIsolatesExistingReadAndWritePaths(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	cap1 := f.capture(t, readyOwner, readyComputer, "iso-1", "Iso 1", "isolation read body", t0, false)
	f.pass(t)

	// 1. Read path isolation: drop capture_readiness and clear ready flag -> readyCaptures MUST succeed WITHOUT running DDL!
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE capture_readiness`); err != nil {
		t.Fatalf("drop capture_readiness: %v", err)
	}
	f.store.retrievalState.captureReadinessReady.Store(false)
	readyResp := f.ready(t, readyReq(10))
	if len(readyResp.Ready.Captures) != 1 || readyResp.Ready.Captures[0].CaptureID != cap1.CanonicalID {
		t.Fatalf("readyCaptures broke when capture_readiness absent: %+v", readyResp.Ready)
	}
	if readyResp.Ready.Captures[0].IngestedAt != "" || readyResp.Ready.Captures[0].ReadyAt != "" {
		t.Fatalf("expected empty timestamps when capture_readiness absent, got %+v", readyResp.Ready.Captures[0])
	}
	var tableRecreated bool
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT to_regclass('capture_readiness') IS NOT NULL`).Scan(&tableRecreated); err != nil {
		t.Fatalf("check table: %v", err)
	}
	if tableRecreated {
		t.Fatalf("readyCaptures ran DDL on the read path and recreated capture_readiness")
	}

	// 2. Write path isolation: force captureReadinessReady=true while table is still dropped so readiness write fails ->
	// writeCaptureVectorsWithSource MUST still commit vec_captures and increment CaptureReadinessWriteErrors!
	cap2 := f.capture(t, readyOwner, readyComputer, "iso-2", "Iso 2", "isolation write body", t0, false)
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE IF EXISTS capture_readiness`); err != nil {
		t.Fatalf("drop capture_readiness: %v", err)
	}
	f.store.retrievalState.captureReadinessReady.Store(true)
	beforeErrs := f.store.CaptureReadinessWriteErrors()
	if err := f.store.writeCaptureVectorsWithSource(ctx, []captureVectorRow{{
		ID: cap2.CanonicalID, Owner: readyOwner, Computer: readyComputer, TextSHA: embedder.TextSHA("isolation write body"),
		Day: t0, Vec: embedder.FakeVector("isolation write body"),
	}}, CaptureReadySourceWorkerBackfill); err != nil {
		t.Fatalf("readiness failure rolled back vec_captures write: %v", err)
	}
	var vecCount int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE capture_id = ?`, cap2.CanonicalID).Scan(&vecCount); err != nil || vecCount != 1 {
		t.Fatalf("vec_captures row missing after readiness write error: count=%d err=%v", vecCount, err)
	}
	if afterErrs := f.store.CaptureReadinessWriteErrors(); afterErrs <= beforeErrs {
		t.Fatalf("CaptureReadinessWriteErrors did not increment: before=%d after=%d", beforeErrs, afterErrs)
	}
}

func TestCaptureReadinessAtomicIngestPreservesLaterTombstoneSupersedeAndJSONEscapedPrivacy(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// 1. Later tombstone & supersession MUST NOT erase immutable window readiness evidence.
	tombCap := f.capture(t, readyOwner, readyComputer, "later-tomb", "Later tomb", "body that will be tombstoned", t0, false)
	supCap := f.capture(t, readyOwner, readyComputer, "later-sup", "Later sup", "body that will be superseded", t0, false)
	t1 := t0.Add(5 * time.Minute)
	*clock = t1
	f.pass(t)

	t2 := t0.Add(15 * time.Minute)
	*clock = t2
	tombCap.Tombstone = true
	tombCap.UpdatedAt = t2
	if err := f.og.PutObject(ctx, tombCap); err != nil {
		t.Fatalf("tombstone capture: %v", err)
	}
	supCap.SupersededBy = "capture:newer-replacement"
	supCap.UpdatedAt = t2
	if err := f.og.PutObject(ctx, supCap); err != nil {
		t.Fatalf("supersede capture: %v", err)
	}

	winPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID:    readyOwner,
		ComputerID: readyComputer,
		ReadySince: t1,
		ReadyUntil: t1.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness window after tombstone/supersede: %v", err)
	}
	byID := map[string]CaptureReadinessRecord{}
	for _, r := range winPage.Records {
		byID[r.CaptureID] = r
	}
	tr, ok := byID[tombCap.CanonicalID]
	if !ok || tr.ReadyAt == nil || !tr.ReadyAt.Equal(t1) || tr.IngestedAt == nil || !tr.IngestedAt.Equal(t0) || tr.ObjectState != CaptureObjectStateTombstoned {
		t.Fatalf("tombstoned capture evidence missing or mutated: found=%v rec=%+v", ok, tr)
	}
	sr, ok := byID[supCap.CanonicalID]
	if !ok || sr.ReadyAt == nil || !sr.ReadyAt.Equal(t1) || sr.IngestedAt == nil || !sr.IngestedAt.Equal(t0) || sr.ObjectState != CaptureObjectStateSuperseded {
		t.Fatalf("superseded capture evidence missing or mutated: found=%v rec=%+v", ok, sr)
	}

	// 2. JSON-escaped owner_private label on a historic capture (no capture_readiness row)
	// MUST be excluded from public queries (exact Go predicate parity, even with limit=1 pagination).
	pubBefore := f.capture(t, readyOwner, readyComputer, "aaa-pub", "Pub A", "public alpha", t0, false)
	pubAfter := f.capture(t, readyOwner, readyComputer, "zzz-pub", "Pub Z", "public omega", t0, false)
	escapedID := "cap:mmm-escaped-private"
	escapedMeta := `{"title":"Escaped Secret","url":"https://example.com/esc","labels":["owner_private\u003acapture"]}`
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		VALUES (?, ?, ?, ?, 'v1', 'h1', NULL, '', 0, ?, ?, ?, FALSE, '')`,
		escapedID, string(objectgraph.WebCaptureObjectKind), readyOwner, readyComputer, escapedMeta, t0, t0); err != nil {
		t.Fatalf("insert historic escaped-private capture: %v", err)
	}
	// Paginate limit=1 across all public rows: escapedID must NEVER appear and all public rows must be returned.
	var pubIDs []string
	cursor := ""
	for i := 0; i < 10; i++ {
		p, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
			OwnerID: readyOwner, ComputerID: readyComputer, Limit: 1, After: cursor,
		})
		if err != nil {
			t.Fatalf("public page %d: %v", i, err)
		}
		for _, r := range p.Records {
			if r.CaptureID == escapedID {
				t.Fatalf("JSON-escaped owner_private historic capture leaked into public readiness list: %+v", r)
			}
			pubIDs = append(pubIDs, r.CaptureID)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	foundBefore, foundAfter := false, false
	for _, id := range pubIDs {
		if id == pubBefore.CanonicalID {
			foundBefore = true
		}
		if id == pubAfter.CanonicalID {
			foundAfter = true
		}
	}
	if !foundBefore || !foundAfter {
		t.Fatalf("pagination after skipping escaped-private row dropped public rows: got %v", pubIDs)
	}
	privCheck, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{escapedID}, IncludePrivate: true,
	})
	if err != nil || len(privCheck.Records) != 1 || !privCheck.Records[0].OwnerPrivate || privCheck.Records[0].AvailabilityStatus != CaptureAvailabilityExcludedPrivate {
		t.Fatalf("IncludePrivate did not classify JSON-escaped historic private capture: %+v err=%v", privCheck, err)
	}

	// 3. Ingest savepoint isolation: if capture_readiness is dropped while ready=true,
	// PutObject MUST still commit og_objects cleanly while counting CaptureReadinessWriteErrors.
	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE capture_readiness`); err != nil {
		t.Fatalf("drop capture_readiness: %v", err)
	}
	f.store.retrievalState.captureReadinessReady.Store(true)
	beforeErrs := f.store.CaptureReadinessWriteErrors()
	isoObj := objectgraph.Object{
		CanonicalID: "cap:iso-ingest-savepoint",
		ObjectKind:  objectgraph.WebCaptureObjectKind,
		OwnerID:     readyOwner,
		ComputerID:  readyComputer,
		VersionID:   "v1",
		ContentHash: "h-iso",
		Metadata:    json.RawMessage(`{"title":"Iso","url":"https://example.com/iso"}`),
		CreatedAt:   t2,
		UpdatedAt:   t2,
	}
	if err := f.og.PutObject(ctx, isoObj); err != nil {
		t.Fatalf("PutObject failed when capture_readiness dropped: %v", err)
	}
	if _, err := f.og.GetObject(ctx, isoObj.CanonicalID); err != nil {
		t.Fatalf("og_objects row missing after readiness savepoint rollback: %v", err)
	}
	if afterErrs := f.store.CaptureReadinessWriteErrors(); afterErrs <= beforeErrs {
		t.Fatalf("CaptureReadinessWriteErrors did not increment on ingest savepoint rollback: before=%d after=%d", beforeErrs, afterErrs)
	}
}

type blockingCaptureEmbedder struct {
	inner   embedder.Embedder
	entered chan struct{}
	release chan struct{}
	once    bool
}

func (b *blockingCaptureEmbedder) Health(ctx context.Context) error { return b.inner.Health(ctx) }
func (b *blockingCaptureEmbedder) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	if !b.once {
		b.once = true
		b.entered <- struct{}{}
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return b.inner.Embed(ctx, inputs)
}

func TestCaptureReadinessInFlightVectorBatchDoesNotResurrectPurgedCapture(t *testing.T) {
	f := newVecFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	t0 := time.Date(2026, 12, 29, 15, 30, 0, 0, time.UTC)
	setTestClock(f.store, t0)

	purgedCap := f.capture(t, "owner-purge-race", "comp-purge-race", "inflight-purge", "Purged title", "body purged while embedding", t0, false)
	keptCap := f.capture(t, "owner-keep-race", "comp-keep-race", "inflight-keep", "Kept title", "body kept while embedding", t0, false)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	f.store.SetEmbedder(&blockingCaptureEmbedder{
		inner:   f.emb,
		entered: entered,
		release: release,
	})

	passDone := make(chan error, 1)
	go func() {
		_, err := f.svc.RunVectorPass(ctx)
		passDone <- err
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("vector worker never entered embedder")
	}

	// Purge owner-purge-race completely while the mixed vector batch is IN FLIGHT.
	if _, err := f.svc.PurgeAccountData(ctx, "owner-purge-race", []string{"comp-purge-race"}, t0.Add(-96*time.Hour), t0.Add(time.Hour)); err != nil {
		t.Fatalf("PurgeAccountData during in-flight vector batch: %v", err)
	}

	// Release the in-flight embedder batch so writeCaptureVectorsWithSource executes.
	close(release)
	select {
	case err := <-passDone:
		if err != nil {
			t.Fatalf("RunVectorPass: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// Purged capture MUST NOT be resurrected in vec_captures OR capture_readiness.
	var vecCnt, readyCnt int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE capture_id = ? OR owner_id = 'owner-purge-race'`, purgedCap.CanonicalID).Scan(&vecCnt); err != nil || vecCnt != 0 {
		t.Fatalf("in-flight vector batch resurrected purged capture in vec_captures: count=%d err=%v", vecCnt, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM capture_readiness WHERE capture_id = ? OR owner_id = 'owner-purge-race'`, purgedCap.CanonicalID).Scan(&readyCnt); err != nil || readyCnt != 0 {
		t.Fatalf("in-flight vector batch resurrected purged capture in capture_readiness: count=%d err=%v", readyCnt, err)
	}
	// Co-batched non-purged capture MUST still be vectorized and marked ready!
	var keptVec, keptReady int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE capture_id = ?`, keptCap.CanonicalID).Scan(&keptVec); err != nil || keptVec != 1 {
		t.Fatalf("co-batched non-purged capture missing from vec_captures: count=%d err=%v", keptVec, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM capture_readiness WHERE capture_id = ? AND ready_at IS NOT NULL`, keptCap.CanonicalID).Scan(&keptReady); err != nil || keptReady != 1 {
		t.Fatalf("co-batched non-purged capture missing ready_at in capture_readiness: count=%d err=%v", keptReady, err)
	}
}

func TestCaptureReadinessCancelledSavepointAndFirstEligibilityVsLaterPrivatization(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 15, 45, 0, 0, time.UTC)
	clock := setTestClock(f.store, t0)

	// 1. Cancelled context during readiness savepoint write MUST roll back the
	// entire PutObject transaction (never committing an og_objects row without
	// ingested_at), and leave the connection pool healthy for subsequent writes.
	if err := f.store.ensureCaptureReadinessTable(ctx); err != nil {
		t.Fatalf("ensureCaptureReadinessTable: %v", err)
	}
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	cancelObj := objectgraph.Object{
		CanonicalID: "cap:cancelled-savepoint",
		ObjectKind:  objectgraph.WebCaptureObjectKind,
		OwnerID:     readyOwner,
		ComputerID:  readyComputer,
		VersionID:   "v1",
		ContentHash: "h-cancel",
		Metadata:    json.RawMessage(`{"title":"Cancel","url":"https://example.com/cancel"}`),
		CreatedAt:   t0,
		UpdatedAt:   t0,
	}
	if err := f.og.PutObject(cancelledCtx, cancelObj); !errors.Is(err, context.Canceled) {
		t.Fatalf("PutObject with cancelled ctx = %v, want context.Canceled", err)
	}
	if _, err := f.og.GetObject(ctx, cancelObj.CanonicalID); err == nil {
		t.Fatalf("cancelled PutObject committed og_objects row unexpectedly")
	}
	if err := f.store.writeCaptureVectorsWithSource(cancelledCtx, []captureVectorRow{{
		ID: cancelObj.CanonicalID, Owner: readyOwner, Computer: readyComputer,
		TextSHA: embedder.TextSHA("cancel"), Day: t0, Vec: embedder.FakeVector("cancel"),
	}}, CaptureReadySourceWorkerBackfill); !errors.Is(err, context.Canceled) {
		t.Fatalf("writeCaptureVectorsWithSource with cancelled ctx = %v, want context.Canceled", err)
	}

	// 2. First eligibility vs later privatization: a public capture embedded at t1
	// (ready_reason=vector_stored) and privatized later at t2 MUST keep immutable
	// first-eligibility ready_at=t1/vector_stored while being fail-closed excluded
	// from default public reads and marked excluded_private on IncludePrivate=true.
	pubObj := f.capture(t, readyOwner, readyComputer, "priv-after-ready", "Public first", "body embedded while public", t0, false)
	t1 := t0.Add(4 * time.Minute)
	*clock = t1
	f.pass(t)

	t2 := t0.Add(12 * time.Minute)
	*clock = t2
	pubObj.Metadata = types.StampMetadataLabels(pubObj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	pubObj.UpdatedAt = t2
	if err := f.og.PutObject(ctx, pubObj); err != nil {
		t.Fatalf("privatize after ready: %v", err)
	}
	pubView, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{pubObj.CanonicalID},
	})
	if err != nil || len(pubView.Records) != 0 {
		t.Fatalf("later-privatized capture leaked into default public readiness view: %+v err=%v", pubView, err)
	}
	diagView, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{pubObj.CanonicalID}, IncludePrivate: true,
	})
	if err != nil || len(diagView.Records) != 1 {
		t.Fatalf("IncludePrivate view missing later-privatized capture: %+v err=%v", diagView, err)
	}
	dr := diagView.Records[0]
	if !dr.OwnerPrivate || dr.AvailabilityStatus != CaptureAvailabilityExcludedPrivate ||
		dr.ReadyAt == nil || !dr.ReadyAt.Equal(t1) || dr.ReadyReason != CaptureReadyReasonVectorStored {
		t.Fatalf("later privatization mutated first-eligibility record: %+v", dr)
	}
}

func TestCaptureReadinessConcurrentPutObjectHistoricUncataloguedSerializesPrivacyAndTombstone(t *testing.T) { // R8
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatalf("ensureVectorTables: %v", err)
	}
	if err := f.store.ensureCaptureReadinessTable(ctx); err != nil {
		t.Fatalf("ensureCaptureReadinessTable: %v", err)
	}

	// 1. Deterministic lock-serialization proof: insert a historic uncatalogued
	// capture (NO capture_readiness row) directly into og_objects. Hold an
	// uncommitted FOR NO KEY UPDATE on og_objects stamping owner_private
	// (identical to PutObject's non-key update). Under FOR KEY SHARE,
	// writeCaptureVectorsWithSource does NOT block and commits vec_captures
	// using stale non-private metadata. Under FOR SHARE, it MUST wait for
	// txHold to commit and then skip both vec_captures and capture_readiness.
	histID := "cap:hist-uncatalogued-priv-race"
	pubMeta := `{"title":"Historic Pub","url":"https://example.com/hist-priv"}`
	privMeta := `{"title":"Historic Pub","url":"https://example.com/hist-priv","labels":["owner_private:capture"]}`
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
		VALUES (?, ?, ?, ?, 'v1', 'h-hist', NULL, '', 0, ?, ?, ?, FALSE, '')`,
		histID, string(objectgraph.WebCaptureObjectKind), readyOwner, readyComputer, pubMeta, t0, t0); err != nil {
		t.Fatalf("insert historic og_objects: %v", err)
	}

	txHold, err := f.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin txHold: %v", err)
	}
	defer func() { _ = txHold.Rollback() }()
	if _, err := txHold.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, updated_at = ? WHERE canonical_id = ?`,
		privMeta, t0.Add(time.Minute), histID); err != nil {
		t.Fatalf("txHold update metadata: %v", err)
	}

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- f.store.writeCaptureVectorsWithSource(ctx, []captureVectorRow{{
			ID: histID, Owner: readyOwner, Computer: readyComputer,
			TextSHA: embedder.TextSHA("hist"), Day: t0, Vec: embedder.FakeVector("hist"),
		}}, CaptureReadySourceWorkerBackfill)
	}()

	// Give writeCaptureVectorsWithSource time to hit the og_objects row lock:
	// it MUST still be blocked waiting on txHold (FOR SHARE conflicts with FOR NO KEY UPDATE).
	select {
	case werr := <-writeDone:
		t.Fatalf("writeCaptureVectorsWithSource bypassed uncommitted non-key UPDATE (FOR KEY SHARE instead of FOR SHARE): err=%v", werr)
	case <-time.After(150 * time.Millisecond):
	}

	if err := txHold.Commit(); err != nil {
		t.Fatalf("commit txHold: %v", err)
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("writeCaptureVectorsWithSource after txHold commit: %v", err)
	}

	// After txHold committed owner_private, writeCaptureVectorsWithSource MUST
	// have observed the updated metadata and skipped BOTH vec_captures and capture_readiness.
	var vecCnt, readyCnt int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE capture_id = ?`, histID).Scan(&vecCnt); err != nil || vecCnt != 0 {
		t.Fatalf("vec_captures written for concurrently privatized historic capture: count=%d err=%v", vecCnt, err)
	}
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM capture_readiness WHERE capture_id = ?`, histID).Scan(&readyCnt); err != nil || readyCnt != 0 {
		t.Fatalf("capture_readiness written for concurrently privatized historic capture: count=%d err=%v", readyCnt, err)
	}

	// 2. Concurrent PutObject storm against batched writeCaptureVectorsWithSource
	// on 6 historic uncatalogued captures (no readiness rows): 2 privatized,
	// 2 tombstoned, 2 superseded. Sorted FOR SHARE must serialize cleanly with
	// zero deadlocks and zero public privacy leaks.
	type caseSpec struct {
		id     string
		action string
	}
	specs := []caseSpec{
		{id: "cap:storm-01-priv", action: "priv"},
		{id: "cap:storm-02-tomb", action: "tomb"},
		{id: "cap:storm-03-sup", action: "sup"},
		{id: "cap:storm-04-priv", action: "priv"},
		{id: "cap:storm-05-tomb", action: "tomb"},
		{id: "cap:storm-06-sup", action: "sup"},
	}
	var batchRows []captureVectorRow
	for _, sp := range specs {
		if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
			VALUES (?, ?, ?, ?, 'v1', 'h-storm', NULL, '', 0, ?, ?, ?, FALSE, '')`,
			sp.id, string(objectgraph.WebCaptureObjectKind), readyOwner, readyComputer, pubMeta, t0, t0); err != nil {
			t.Fatalf("insert storm %s: %v", sp.id, err)
		}
		batchRows = append(batchRows, captureVectorRow{
			ID: sp.id, Owner: readyOwner, Computer: readyComputer,
			TextSHA: embedder.TextSHA(sp.id), Day: t0, Vec: embedder.FakeVector(sp.id),
		})
	}
	// Pass rows in reverse order so writeCaptureVectorsWithSource must sort before locking.
	for i, j := 0, len(batchRows)-1; i < j; i, j = i+1, j-1 {
		batchRows[i], batchRows[j] = batchRows[j], batchRows[i]
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(specs)+1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := f.store.writeCaptureVectorsWithSource(ctx, batchRows, CaptureReadySourceWorkerBackfill); err != nil {
			errCh <- err
		}
	}()
	for _, sp := range specs {
		sp := sp
		wg.Add(1)
		go func() {
			defer wg.Done()
			obj := objectgraph.Object{
				CanonicalID: sp.id,
				ObjectKind:  objectgraph.WebCaptureObjectKind,
				OwnerID:     readyOwner,
				ComputerID:  readyComputer,
				VersionID:   "v2",
				ContentHash: "h-storm-2",
				Metadata:    json.RawMessage(pubMeta),
				CreatedAt:   t0,
				UpdatedAt:   t0.Add(2 * time.Minute),
			}
			switch sp.action {
			case "priv":
				obj.Metadata = json.RawMessage(privMeta)
			case "tomb":
				obj.Tombstone = true
			case "sup":
				obj.SupersededBy = "cap:storm-replacement"
			}
			if err := f.og.PutObject(ctx, obj); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent historic PutObject/writeCaptureVectorsWithSource error: %v", err)
	}

	// Verify invariant for privatized historic captures: ZERO public leaks,
	// and if capture_readiness exists (vector won before PutObject), PutObject
	// MUST have serialized after and set owner_private = TRUE.
	for _, sp := range specs {
		if sp.action != "priv" {
			continue
		}
		pubView, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
			OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{sp.id},
		})
		if err != nil {
			t.Fatalf("public ListCaptureReadiness(%s): %v", sp.id, err)
		}
		if len(pubView.Records) != 0 {
			t.Fatalf("concurrently privatized historic capture %s leaked into public view: %+v", sp.id, pubView.Records)
		}
		var crExists bool
		var crPriv bool
		err = f.store.corpus().QueryRowContext(ctx, `SELECT TRUE, owner_private FROM capture_readiness WHERE capture_id = ?`, sp.id).Scan(&crExists, &crPriv)
		if err == nil && crExists && !crPriv {
			t.Fatalf("historic capture %s has capture_readiness row with owner_private=FALSE after concurrent PutObject", sp.id)
		}
	}
}

func TestCaptureReadinessWindowedDistinguishesAbsentTableFromToRegclassError(t *testing.T) { // R10
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 16, 20, 0, 0, time.UTC)

	if _, err := f.store.corpus().ExecContext(ctx, `DROP TABLE IF EXISTS capture_readiness`); err != nil {
		t.Fatalf("drop capture_readiness: %v", err)
	}
	f.store.retrievalState.captureReadinessReady.Store(false)

	// 1. Genuine absent table with healthy DB -> empty windowed page, nil error, NO DDL.
	page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		IngestedSince: t0,
		IngestedUntil: t0.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("absent table windowed query errored: %v", err)
	}
	if len(page.Records) != 0 {
		t.Fatalf("absent table windowed records = %d, want 0", len(page.Records))
	}
	var recreated bool
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT to_regclass('capture_readiness') IS NOT NULL`).Scan(&recreated); err != nil {
		t.Fatalf("check table absent: %v", err)
	}
	if recreated {
		t.Fatalf("ListCaptureReadiness ran DDL and recreated capture_readiness")
	}

	// 2. to_regclass query error (cancelled ctx) MUST fail closed (NOT return empty 200 OK).
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.store.ListCaptureReadiness(cancelledCtx, CaptureReadinessQuery{
		IngestedSince: t0,
		IngestedUntil: t0.Add(time.Hour),
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("windowed ListCaptureReadiness swallowed to_regclass error: got %v, want context.Canceled", err)
	}

	h := NewHandler(f.svc)
	req := httptest.NewRequest(http.MethodGet, CaptureReadinessPath+"?ingested_since="+t0.Format(time.RFC3339), nil).WithContext(cancelledCtx)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleCaptureReadiness(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("HTTP windowed capture-readiness on to_regclass error = %d, want 500 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestCaptureReadinessReversedMultiRowPutBatchNoDeadlockAndPreservesDuplicateOrder(t *testing.T) { // R11
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 16, 30, 0, 0, time.UTC)
	setTestClock(f.store, t0)
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatalf("ensureVectorTables: %v", err)
	}
	if err := f.store.ensureCaptureReadinessTable(ctx); err != nil {
		t.Fatalf("ensureCaptureReadinessTable: %v", err)
	}

	pubMeta := json.RawMessage(`{"title":"Batch Pub","url":"https://example.com/batch"}`)
	privMeta := json.RawMessage(`{"title":"Batch Priv","url":"https://example.com/batch","labels":["owner_private:capture"]}`)

	// 1. Duplicate CanonicalID order preservation inside PutBatch without mutating caller slice:
	// [B1(public), A1(public), B2(private)] -> B2 MUST win in og_objects and capture_readiness.
	callerObjs := []objectgraph.Object{
		{
			CanonicalID: "cap:dup-B", ObjectKind: objectgraph.WebCaptureObjectKind,
			OwnerID: readyOwner, ComputerID: readyComputer, VersionID: "v1-pub", ContentHash: "h-b1",
			Metadata: pubMeta, CreatedAt: t0, UpdatedAt: t0,
		},
		{
			CanonicalID: "cap:dup-A", ObjectKind: objectgraph.WebCaptureObjectKind,
			OwnerID: readyOwner, ComputerID: readyComputer, VersionID: "v1-a", ContentHash: "h-a1",
			Metadata: pubMeta, CreatedAt: t0, UpdatedAt: t0,
		},
		{
			CanonicalID: "cap:dup-B", ObjectKind: objectgraph.WebCaptureObjectKind,
			OwnerID: readyOwner, ComputerID: readyComputer, VersionID: "v2-priv", ContentHash: "h-b2",
			Metadata: privMeta, CreatedAt: t0, UpdatedAt: t0.Add(time.Second),
		},
	}
	if err := f.og.PutBatch(ctx, objectgraph.Batch{Objects: callerObjs}); err != nil {
		t.Fatalf("PutBatch with duplicates: %v", err)
	}
	if callerObjs[0].CanonicalID != "cap:dup-B" || callerObjs[1].CanonicalID != "cap:dup-A" || callerObjs[2].VersionID != "v2-priv" {
		t.Fatalf("PutBatch mutated caller slice order: %+v", callerObjs)
	}
	gotB, err := f.og.GetObject(ctx, "cap:dup-B")
	if err != nil || gotB.VersionID != "v2-priv" || !captureMetadataIsOwnerPrivate(gotB.Metadata) {
		t.Fatalf("duplicate PutBatch lost last-write-wins order: obj=%+v err=%v", gotB, err)
	}
	pubDupPage, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: []string{"cap:dup-A", "cap:dup-B"},
	})
	if err != nil || len(pubDupPage.Records) != 1 || pubDupPage.Records[0].CaptureID != "cap:dup-A" {
		t.Fatalf("duplicate PutBatch public view = %+v (err=%v), want only cap:dup-A", pubDupPage.Records, err)
	}

	// 2. Concurrent reversed multi-row PutBatch ([inv-7..inv-0]) racing against
	// writeCaptureVectorsWithSource ([inv-0..inv-7] FOR SHARE): MUST complete
	// across repeated rounds with ZERO deadlocks (40P01) and zero privacy leaks.
	const n = 8
	ids := make([]string, n)
	vecRows := make([]captureVectorRow, n)
	for i := 0; i < n; i++ {
		ids[i] = fmt.Sprintf("cap:inv-%02d", i)
		if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
			VALUES (?, ?, ?, ?, 'v0', 'h0', NULL, '', 0, ?, ?, ?, FALSE, '')`,
			ids[i], string(objectgraph.WebCaptureObjectKind), readyOwner, readyComputer, string(pubMeta), t0, t0); err != nil {
			t.Fatalf("seed inv %s: %v", ids[i], err)
		}
		vecRows[i] = captureVectorRow{
			ID: ids[i], Owner: readyOwner, Computer: readyComputer,
			TextSHA: embedder.TextSHA(ids[i]), Day: t0, Vec: embedder.FakeVector(ids[i]),
		}
	}

	const rounds = 20
	var wg sync.WaitGroup
	errCh := make(chan error, rounds*2)
	for round := 0; round < rounds; round++ {
		round := round
		// Build reversed PutBatch [inv-07 .. inv-00]; on last round privatize odd IDs.
		revObjs := make([]objectgraph.Object, 0, n)
		for i := n - 1; i >= 0; i-- {
			meta := pubMeta
			if round == rounds-1 && i%2 == 1 {
				meta = privMeta
			}
			revObjs = append(revObjs, objectgraph.Object{
				CanonicalID: ids[i], ObjectKind: objectgraph.WebCaptureObjectKind,
				OwnerID: readyOwner, ComputerID: readyComputer,
				VersionID:   fmt.Sprintf("v-%d", round+1),
				ContentHash: fmt.Sprintf("h-%d-%d", round+1, i),
				Metadata:    meta,
				CreatedAt:   t0,
				UpdatedAt:   t0.Add(time.Duration(round+1) * time.Second),
			})
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := f.store.writeCaptureVectorsWithSource(ctx, vecRows, CaptureReadySourceWorkerBackfill); err != nil {
				errCh <- fmt.Errorf("round %d vector write: %w", round, err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := f.og.PutBatch(ctx, objectgraph.Batch{Objects: revObjs}); err != nil {
				errCh <- fmt.Errorf("round %d reversed PutBatch: %w", round, err)
			}
		}()
		wg.Wait()
	}
	close(errCh)
	for err := range errCh {
		t.Fatalf("lock-inversion stress failed: %v", err)
	}
	// Verify all odd IDs (privatized on final round) never leak in public view.
	pubInv, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{
		OwnerID: readyOwner, ComputerID: readyComputer, CaptureIDs: ids,
	})
	if err != nil {
		t.Fatalf("ListCaptureReadiness inv: %v", err)
	}
	for _, r := range pubInv.Records {
		if strings.HasSuffix(r.CaptureID, "1") || strings.HasSuffix(r.CaptureID, "3") || strings.HasSuffix(r.CaptureID, "5") || strings.HasSuffix(r.CaptureID, "7") {
			t.Fatalf("privatized capture %s leaked into public view after reversed PutBatch stress", r.CaptureID)
		}
	}
}

// R12. A host write clock alone cannot prove visibility at an edition cutoff.
func TestCaptureReadinessVisibilityBoundary(t *testing.T) {
	f := newVecFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cutoff := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := setTestClock(f.store, cutoff.Add(-time.Minute))
	cap := f.capture(t, readyOwner, readyComputer, "visibility", "Visibility", "visibility test body", *clock, false)
	tx, err := f.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	*clock = cutoff.Add(-time.Second)
	f.store.recordCaptureVectorReadyTxSavepoint(ctx, tx, []captureVectorReadyEvent{{
		CaptureID: cap.CanonicalID, OwnerID: readyOwner, ComputerID: readyComputer, Reason: CaptureReadyReasonVectorStored, Source: CaptureReadySourceWorkerFast,
	}})
	*clock = cutoff
	read := func() int {
		t.Helper()
		page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{OwnerID: readyOwner, ComputerID: readyComputer, ReadyUntil: cutoff})
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Records)
	}
	if n := read(); n != 0 {
		t.Fatalf("before commit got %d records", n)
	}
	*clock = cutoff.Add(time.Second)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != 0 {
		t.Fatalf("pre-commit window gained %d records after commit", n)
	}
	page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{CaptureIDs: []string{cap.CanonicalID}})
	if err != nil || len(page.Records) != 1 || page.Records[0].ReadyAt != nil || page.Records[0].AvailabilityStatus != CaptureAvailabilityMissingObservation {
		t.Fatalf("unconfirmed write must withhold readiness: %+v err=%v", page, err)
	}
	events := []captureVectorReadyEvent{{CaptureID: cap.CanonicalID, OwnerID: readyOwner, ComputerID: readyComputer}}
	f.store.confirmCaptureVisibility(ctx, events)
	if n := read(); n != 0 {
		t.Fatalf("post-commit proof leaked into prior edition: %d", n)
	}
	confirmed := *clock
	*clock = clock.Add(time.Minute)
	f.store.confirmCaptureVisibility(ctx, events)
	page, err = f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{CaptureIDs: []string{cap.CanonicalID}})
	if err != nil || len(page.Records) != 1 || page.Records[0].ReadyAt == nil || !page.Records[0].ReadyAt.Equal(confirmed) {
		t.Fatalf("first confirmation lost: %+v err=%v", page, err)
	}
}

// R13. Readiness is independent of the optional text index.
func TestCaptureReadinessDeleteBeforeTextIndex(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	cap := f.capture(t, readyOwner, readyComputer, "early-delete", "Early delete", "early delete body", time.Now(), false)
	f.store.retrievalState.captureIndexReady.Store(false)
	if err := f.og.DeleteObject(ctx, cap.CanonicalID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.store.corpus().QueryRowContext(ctx, "SELECT count(*) FROM capture_readiness WHERE capture_id = ?", cap.CanonicalID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("orphan readiness rows %d, err=%v", n, err)
	}
}

func TestCaptureReadinessDeleteRollsBackTogether(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	cap := f.capture(t, readyOwner, readyComputer, "atomic-delete", "Atomic delete", "atomic delete body", time.Now(), false)
	if _, err := f.store.corpus().ExecContext(ctx, "ALTER TABLE capture_readiness RENAME TO unavailable_readiness"); err != nil {
		t.Fatal(err)
	}
	if err := f.og.DeleteObject(ctx, cap.CanonicalID); err == nil {
		t.Fatal("delete reported success after readiness cleanup failed")
	}
	var n int
	if err := f.store.corpus().QueryRowContext(ctx, "SELECT count(*) FROM og_objects WHERE canonical_id = ?", cap.CanonicalID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("lost capture on failed delete: %d err=%v", n, err)
	}
}

// R14. Targeted lookups must be indexable on both sources. A time-bounded
// lookup cannot match an unobserved object, so omit that source entirely.
func TestCaptureReadinessPageKeys(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	setTestClock(f.store, t0)
	var ids []string
	for i := 0; i < 7; i++ {
		obj := f.capture(t, readyOwner, readyComputer, fmt.Sprintf("page-%d", i), "Page", "page body", t0, false)
		ids = append(ids, obj.CanonicalID)
		if i%2 == 0 {
			if _, err := f.store.corpus().ExecContext(ctx, "DELETE FROM capture_readiness WHERE capture_id = ?", obj.CanonicalID); err != nil {
				t.Fatal(err)
			}
		}
	}
	req := CaptureReadinessQuery{OwnerID: readyOwner, ComputerID: readyComputer, Limit: 2}
	var seen []string
	for {
		page, err := f.store.ListCaptureReadiness(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Records {
			if len(seen) > 0 && seen[len(seen)-1] >= r.CaptureID {
				t.Fatal("repeated or unordered cursor")
			}
			seen = append(seen, r.CaptureID)
		}
		if page.NextCursor == "" {
			break
		}
		req.After = page.NextCursor
	}
	if len(seen) != len(ids) {
		t.Fatalf("got %d captures", len(seen))
	}
	tx, err := f.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL enable_seqscan=off"); err != nil {
		t.Fatal(err)
	}
	for _, window := range []bool{false, true} {
		if window {
			req.IngestedSince = t0
		}
		q, args := captureReadinessPageKeys(req, ids[:1], "", 3)
		rows, err := tx.QueryContext(ctx, "EXPLAIN (COSTS OFF) "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan += line + "\n"
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(plan, "Seq Scan") || !strings.Contains(plan, "Index Cond:") || strings.Contains(plan, "og_objects") == window {
			t.Fatalf("window=%t plan %s", window, plan)
		}
	}
}

func TestCaptureReadinessMove(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	obj := f.capture(t, readyOwner, readyComputer, "moved", "Moved", "body", now, false)
	obj.ComputerID = "other"
	if err := f.og.PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for _, tc := range []struct {
			comp  string
			since time.Time
			want  int
		}{
			{"other", time.Time{}, 1}, {readyComputer, time.Time{}, 0}, {"", time.Time{}, 1}, {"", now.Add(-time.Hour), 0},
		} {
			page, err := f.store.ListCaptureReadiness(ctx, CaptureReadinessQuery{OwnerID: readyOwner, ComputerID: tc.comp, IngestedSince: tc.since, Limit: 1})
			if err != nil || len(page.Records) != tc.want {
				t.Fatalf("scope %q got %d want %d err=%v", tc.comp, len(page.Records), tc.want, err)
			}
			if tc.want == 1 {
				r := page.Records[0]
				if r.ComputerID != "other" || r.IngestedStatus != ObservationStatusMissing || r.ReadyStatus != ObservationStatusMissing || page.NextCursor != "" {
					t.Fatal("inherited or duplicated observation")
				}
			}
		}
	}
	check()
	// Simulate a failed best-effort cleanup leaving old scope evidence.
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO capture_readiness(capture_id,owner_id,computer_id,last_seen_at,ingested_at,ready_at) VALUES(?,?,?,now(),now(),now())`, obj.CanonicalID, readyOwner, readyComputer); err != nil {
		t.Fatal(err)
	}
	check()
}

// R16. Exercise keyset pagination without explicit IDs on sparse and
// dense scopes. Dense windows can use an ordered primary key scan.
func TestCaptureReadinessScopedPlan(t *testing.T) {
	for _, scopes := range []int{8, 64} {
		t.Run(fmt.Sprintf("scopes-%d", scopes), func(t *testing.T) { checkReadinessPlan(t, scopes) })
	}
}
func checkReadinessPlan(t *testing.T, scopes int) {
	f := newVecFixture(t)
	ctx := context.Background()
	db := f.store.corpus()
	for _, q := range []string{
		fmt.Sprintf(`INSERT INTO og_objects(canonical_id,object_kind,owner_id,computer_id,content_hash,metadata,created_at,updated_at)
 SELECT 'probe-'||i,'choir.web_capture','probe','machine-'||(i%%%d),'x','{}',now(),now() FROM generate_series(10000,29999) i`, scopes),
		`INSERT INTO capture_readiness(capture_id,owner_id,computer_id,ingested_at,last_seen_at)
 SELECT canonical_id,owner_id,computer_id,now(),now() FROM og_objects WHERE canonical_id<'probe-20000'`,
		"VACUUM ANALYZE og_objects", "VACUUM ANALYZE capture_readiness",
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.ensureCaptureScopeIndex(ctx); err != nil {
		t.Fatal(err)
	}
	req := CaptureReadinessQuery{OwnerID: "probe", ComputerID: "machine-1"}
	for _, window := range []bool{true, false} {
		req.IngestedSince = time.Time{}
		if window {
			req.IngestedSince = time.Now().Add(-time.Hour)
		}
		q, args := captureReadinessPageKeys(req, nil, "probe-16800", 11)
		rows, err := db.QueryContext(ctx, "EXPLAIN (COSTS OFF) "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan += line + "\n"
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		ordered := strings.Contains(plan, "idx_capture_readiness_scope_id") || (scopes == 8 && strings.Contains(plan, "capture_readiness_pkey"))
		if !ordered || (window && strings.Contains(plan, "Sort")) || (!window && !strings.Contains(plan, "idx_og_capture_scope_id")) || strings.Contains(plan, "Seq Scan") {
			t.Errorf("window %v plan %s", window, plan)
		}
	}
}

func TestCaptureReadinessStaleVector(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	if err := f.store.ensureVectorTables(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	obj := f.capture(t, readyOwner, readyComputer, "stale", "Stale", "body", now, false)
	moved := obj
	moved.ComputerID = "moved"
	if err := f.og.PutObject(ctx, moved); err != nil {
		t.Fatal(err)
	}
	live, err := f.store.livePublicCaptureIDs(ctx, []objectgraph.Object{obj})
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 0 {
		t.Error("stale scope accepted before embedding")
	}
	if err := f.store.writeCaptureVectors(ctx, []captureVectorRow{{ID: obj.CanonicalID, Owner: obj.OwnerID, Computer: obj.ComputerID, TextSHA: embedder.TextSHA("body"), Day: now, Vec: embedder.FakeVector("body")}}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.store.corpus().QueryRowContext(ctx, "SELECT count(*) FROM vec_captures WHERE capture_id=?", obj.CanonicalID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("stored a vector prepared for another computer")
	}
}
