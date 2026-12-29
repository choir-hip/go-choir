package platform

// Failure-mode tests written FIRST for K27 N0 GAP-N0-6 (reproducible
// fixed-clock observations of existing Paper publication availability,
// queue age, backlog, and material-update timings independently of page views).
//
// Failure list pinned before implementation:
//  F1. Page-view dependence: fixed-clock edition cutoffs fail to record without
//      HTTP front page requests, or alter front_render_record / ranking behavior.
//  F2. Future leakage (versions/publications): observing at T1 after v2/v3 and
//      later stories publish at T2 > T1 leaks later versions, titles, or stories.
//  F3. Future leakage (merged publications): a story merged at T2 > T1 vanishes
//      from the T1 snapshot; a merged story without merged_at leaks instead of
//      failing closed.
//  F4. Future leakage (scores overlay): scores.json with scored_at > observed_at
//      or a story row with revision > latest_revision_at_clock leaks future
//      prominence/section into an earlier cutoff; missing/stale scores fabricate
//      values instead of degrading transparently.
//  F5. Material-update vs minor-update timings: first_publish, minor_update
//      (holding last_material_updated_at), and material_update (advancing it)
//      lose original revision identities or miscompute inter-version deltas.
//  F6. Quiet intervals erased: consecutive cutoffs with zero changes are
//      deduplicated away or look indistinguishable from missing slots.
//  F7. Missing observations fabricated as 0: stopped/hibernated/unreachable
//      Paper computer wakes the computer or writes queue_depth=0/queue_wait_ms=0;
//      or actors.due > 0 masked by >20 deferred samples fabricates 0 or uses a
//      deferred update's created_at; or historical snapshots fabricate live
//      backlog; or downtime slots vanish instead of reporting missing_slots.
//  F8. Non-reproducibility: two observations at the same slot_clock (at
//      different wall-clock recorded_at times) produce different content_sha256
//      or canonical_digest.
//  F9. Non-durable or cross-day storage: UTC-day JSONL files fail to survive
//      reopen, drop records, fail to preserve append-only first-write immutability
//      on duplicate slot writes, or leak non-allowed owners / private stories.
//  F10. Scheduler drift/backfill: fixed-clock UTC scheduler backfills missed
//      downtime backlog slots, wakes models, or makes duplicate guest calls on
//      hour boundaries.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

func setVersionPublishedAt(t *testing.T, store *Store, ownerID, pubVersionID string, at time.Time) {
	t.Helper()
	cid, err := publicationVersionCanonicalID(ownerID, pubVersionID)
	if err != nil {
		t.Fatalf("version canonical id: %v", err)
	}
	og := NewObjectGraphStore(store)
	obj, err := og.GetObject(context.Background(), cid)
	if err != nil {
		t.Fatalf("get version %s: %v", cid, err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatalf("unmarshal version meta: %v", err)
	}
	meta["published_at"] = at.UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal version meta: %v", err)
	}
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
		string(raw), at.UTC(), at.UTC(), cid); err != nil {
		t.Fatalf("update version time: %v", err)
	}
}

func setPublicationTimes(t *testing.T, store *Store, ownerID, doc string, createdAt, frontUpdatedAt time.Time) {
	t.Helper()
	ident, err := publicationIdentityFor(ownerID, doc)
	if err != nil {
		t.Fatalf("pub identity: %v", err)
	}
	og := NewObjectGraphStore(store)
	obj, err := og.GetObject(context.Background(), ident.CanonicalID)
	if err != nil {
		t.Fatalf("get pub: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatalf("unmarshal pub meta: %v", err)
	}
	meta["front_updated_at"] = frontUpdatedAt.UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal pub meta: %v", err)
	}
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
		string(raw), createdAt.UTC(), frontUpdatedAt.UTC(), ident.CanonicalID); err != nil {
		t.Fatalf("update pub time: %v", err)
	}
}

func structuredBody(t *testing.T, docID, headline, prose string) json.RawMessage {
	t.Helper()
	doc := map[string]any{
		"schema": "choir.texture_doc.v1",
		"doc": map[string]any{
			"type":  "doc",
			"attrs": map[string]any{"id": docID},
			"content": []any{
				map[string]any{"type": "heading", "attrs": map[string]any{"id": "h1", "level": 1}, "content": []any{map[string]any{"type": "text", "text": headline}}},
				map[string]any{"type": "paragraph", "attrs": map[string]any{"id": "p1"}, "content": []any{map[string]any{"type": "text", "text": prose}}},
			},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return raw
}

func newPaperObsFixture(t *testing.T) (*Service, *Store, string) {
	t.Helper()
	store, root := openTestPlatformStore(t)
	artifacts := filepath.Join(root, "artifacts")
	svc := NewService(store, artifacts, filepath.Join(root, "signing.key"))
	svc.SetAutopaperOwners([]string{"paper-owner"})
	return svc, store, artifacts
}

// F1, F2, F5, F8: Page-view-independent fixed-clock observation with zero
// future leakage, preserved original revision identities, exact material vs
// minor update timings, and byte-identical reproducibility across wall clocks.
func TestPaperObservationNoFutureLeakageAndMaterialUpdateTimings(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tV1 := t0.Add(10 * time.Minute) // 10:10Z first publish
	tV2 := t0.Add(25 * time.Minute) // 10:25Z minor update
	tC1 := t0.Add(60 * time.Minute) // 11:00Z cutoff 1
	tV3 := t0.Add(75 * time.Minute) // 11:15Z material update on story 1
	tS2 := t0.Add(80 * time.Minute) // 11:20Z new story 2
	tC2 := t0.Add(120 * time.Minute)

	prose1 := strings.Repeat("Harbor cranes resumed container loading across the north pier. ", 12)
	prose2 := prose1 + "Typos fixed."
	prose3 := prose1 + strings.Repeat("Three additional berths opened after Coast Guard inspection cleared the channel. ", 8)

	v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-harbor", 1, "Harbor reopens", "", structuredBody(t, "doc-harbor", "Harbor reopens", prose1))
	v2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-harbor", 2, "Harbor reopens", "", structuredBody(t, "doc-harbor", "Harbor reopens", prose2))
	v3 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-harbor", 3, "Harbor expands reopening to three berths", "", structuredBody(t, "doc-harbor", "Harbor expands reopening to three berths", prose3))
	s2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-rail", 1, "Rail line clears", "", structuredBody(t, "doc-rail", "Rail line clears", "Freight trains resumed running north."))

	// Also publish a non-allowed owner story and a private story; neither may appear.
	other := publishAs(t, svc, "other-owner", PublishModeAuto, "doc-other", 1, "Other owner story", "", structuredBody(t, "doc-other", "Other owner story", "Should be excluded."))
	setVersionPublishedAt(t, store, "other-owner", other.PublicationVersionID, tV1)
	setPublicationTimes(t, store, "other-owner", "doc-other", tV1, tV1)

	setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tV1)
	setVersionPublishedAt(t, store, "paper-owner", v2.PublicationVersionID, tV2)
	setVersionPublishedAt(t, store, "paper-owner", v3.PublicationVersionID, tV3)
	setPublicationTimes(t, store, "paper-owner", "doc-harbor", tV1, tV3)

	setVersionPublishedAt(t, store, "paper-owner", s2.PublicationVersionID, tS2)
	setPublicationTimes(t, store, "paper-owner", "doc-rail", tS2, tS2)

	// Observe at 10:15Z (after v1, before v2/v3/s2) — zero HTTP front requests made!
	cEarly := t0.Add(15 * time.Minute)
	recEarly, err := svc.ObservePaperEditionCutoff(ctx, cEarly, t0, "", false)
	if err != nil {
		t.Fatalf("observe 10:15Z: %v", err)
	}
	if recEarly.Edition == nil || len(recEarly.Edition.Stories) != 1 {
		t.Fatalf("10:15Z stories = %+v, want exactly 1 (no future s2 or other-owner)", recEarly.Edition)
	}
	st := recEarly.Edition.Stories[0]
	if st.PublicationID != v1.PublicationID || st.PublicationVersionID != v1.PublicationVersionID || st.LatestRevision != 1 || st.SourceRevisionID != "doc-harbor-rev-1" {
		t.Fatalf("10:15Z leaked future revision identity: %+v", st)
	}
	if st.Title != "Harbor reopens" || st.VersionCount != 1 || st.MaterialVersionCount != 1 || st.MinorVersionCount != 0 {
		t.Fatalf("10:15Z leaked future title/counts: %+v", st)
	}
	if st.FirstPublishedAt != tV1.Format(time.RFC3339Nano) || st.LastMaterialUpdatedAt != tV1.Format(time.RFC3339Nano) {
		t.Fatalf("10:15Z timings wrong: first=%s material=%s", st.FirstPublishedAt, st.LastMaterialUpdatedAt)
	}
	if recEarly.Backlog == nil || recEarly.Backlog.Status != PaperBacklogMissing || recEarly.Backlog.QueueDepth != nil || recEarly.Backlog.QueueWaitMS != nil {
		t.Fatalf("historical cutoff must preserve missing backlog, got %+v", recEarly.Backlog)
	}

	// Observe at 11:00Z (after v1 + minor v2, before material v3 and s2).
	recC1, err := svc.ObservePaperEditionCutoff(ctx, tC1, t0, "", false)
	if err != nil {
		t.Fatalf("observe 11:00Z: %v", err)
	}
	if len(recC1.Edition.Stories) != 1 {
		t.Fatalf("11:00Z stories = %d, want 1", len(recC1.Edition.Stories))
	}
	stC1 := recC1.Edition.Stories[0]
	if stC1.PublicationVersionID != v2.PublicationVersionID || stC1.LatestRevision != 2 || stC1.SourceRevisionID != "doc-harbor-rev-2" {
		t.Fatalf("11:00Z revision identity = %+v, want v2", stC1)
	}
	if !stC1.LatestIsMinorUpdate || stC1.VersionCount != 2 || stC1.MaterialVersionCount != 1 || stC1.MinorVersionCount != 1 {
		t.Fatalf("11:00Z minor update counts wrong: %+v", stC1)
	}
	if stC1.LastMaterialUpdatedAt != tV1.Format(time.RFC3339Nano) || stC1.LatestPublishedAt != tV2.Format(time.RFC3339Nano) || stC1.LastMaterialRevision != 1 {
		t.Fatalf("11:00Z minor update must hold last_material_updated_at at v1 (%s), got %+v", tV1.Format(time.RFC3339Nano), stC1)
	}
	if recC1.Edition.NewPublicationsInInterval != 1 || recC1.Edition.MaterialUpdatesInInterval != 0 || recC1.Edition.MinorUpdatesInInterval != 1 {
		t.Fatalf("11:00Z interval counts wrong: %+v", recC1.Edition)
	}
	if len(recC1.Edition.AvailabilityEvents) != 2 {
		t.Fatalf("11:00Z availability events = %d, want 2", len(recC1.Edition.AvailabilityEvents))
	}
	evMinor := recC1.Edition.AvailabilityEvents[1]
	if evMinor.Kind != PaperAvailabilityMinorUpdate || !evMinor.MinorUpdate || evMinor.SincePreviousVersionMS == nil || *evMinor.SincePreviousVersionMS != (15*time.Minute).Milliseconds() {
		t.Fatalf("11:00Z minor event = %+v", evMinor)
	}

	// Observe at 12:00Z (after v3 material update and s2 first publish).
	recC2, err := svc.ObservePaperEditionCutoff(ctx, tC2, tC1, recC1.Edition.CanonicalDigest, false)
	if err != nil {
		t.Fatalf("observe 12:00Z: %v", err)
	}
	if len(recC2.Edition.Stories) != 2 {
		t.Fatalf("12:00Z stories = %d, want 2", len(recC2.Edition.Stories))
	}
	if recC2.Edition.NewPublicationsInInterval != 1 || recC2.Edition.MaterialUpdatesInInterval != 1 || recC2.Edition.MinorUpdatesInInterval != 0 {
		t.Fatalf("12:00Z interval counts = new:%d mat:%d minor:%d, want 1/1/0",
			recC2.Edition.NewPublicationsInInterval, recC2.Edition.MaterialUpdatesInInterval, recC2.Edition.MinorUpdatesInInterval)
	}
	if recC2.Edition.QuietInterval || recC2.Edition.EditionUnchanged == nil || *recC2.Edition.EditionUnchanged {
		t.Fatalf("12:00Z should not be quiet/unchanged: quiet=%v unchanged=%v", recC2.Edition.QuietInterval, recC2.Edition.EditionUnchanged)
	}
	var evMat *PaperAvailabilityEvent
	for i := range recC2.Edition.AvailabilityEvents {
		if recC2.Edition.AvailabilityEvents[i].PublicationVersionID == v3.PublicationVersionID {
			evMat = &recC2.Edition.AvailabilityEvents[i]
		}
	}
	if evMat == nil || evMat.Kind != PaperAvailabilityMaterialUpdate || evMat.MinorUpdate {
		t.Fatalf("missing material_update event for v3: %+v", recC2.Edition.AvailabilityEvents)
	}
	if evMat.SincePreviousMaterialMS == nil || *evMat.SincePreviousMaterialMS != (65*time.Minute).Milliseconds() {
		t.Fatalf("v3 since_previous_material_ms = %v, want %d", evMat.SincePreviousMaterialMS, (65 * time.Minute).Milliseconds())
	}
	if evMat.SincePreviousVersionMS == nil || *evMat.SincePreviousVersionMS != (50*time.Minute).Milliseconds() {
		t.Fatalf("v3 since_previous_version_ms = %v, want %d", evMat.SincePreviousVersionMS, (50 * time.Minute).Milliseconds())
	}

	// F8: Reproducibility across distinct wall-clock recorded_at times.
	svc.paperObsClock = func() time.Time { return tC2.Add(2 * time.Second) }
	recA, err := svc.ObservePaperEditionCutoff(ctx, tC2, tC1, recC1.Edition.CanonicalDigest, false)
	if err != nil {
		t.Fatal(err)
	}
	svc.paperObsClock = func() time.Time { return tC2.Add(37 * time.Second) }
	recB, err := svc.ObservePaperEditionCutoff(ctx, tC2, tC1, recC1.Edition.CanonicalDigest, false)
	if err != nil {
		t.Fatal(err)
	}
	if recA.ContentSHA256 == "" || recA.ContentSHA256 != recB.ContentSHA256 {
		t.Fatalf("reproducibility failed: sha A=%q B=%q", recA.ContentSHA256, recB.ContentSHA256)
	}
	if recA.Edition.CanonicalDigest != recB.Edition.CanonicalDigest {
		t.Fatalf("canonical digest drifted: A=%q B=%q", recA.Edition.CanonicalDigest, recB.Edition.CanonicalDigest)
	}
}

// F3: Merged publications respect merged_at without future leakage and fail
// closed when merged_at is absent.
func TestPaperObservationMergedPublicationNoFutureLeakage(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tBeforeMerge := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tMerge := time.Date(2026, 12, 29, 11, 30, 0, 0, time.UTC)
	tAfterMerge := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	dup := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-dup", 1, "Duplicate angle", "", structuredBody(t, "doc-dup", "Duplicate angle", "Body text."))
	setVersionPublishedAt(t, store, "paper-owner", dup.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-dup", tPub, tPub)

	// Simulate merge at 11:30Z.
	ident, err := publicationIdentityFor("paper-owner", "doc-dup")
	if err != nil {
		t.Fatal(err)
	}
	og := NewObjectGraphStore(store)
	obj, err := og.GetObject(ctx, ident.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	_ = json.Unmarshal(obj.Metadata, &meta)
	meta["state"] = "merged"
	meta["prior_state"] = "published"
	meta["merged_at"] = tMerge.Format(time.RFC3339Nano)
	raw, _ := json.Marshal(meta)
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), ident.CanonicalID); err != nil {
		t.Fatal(err)
	}

	before, err := svc.ObservePaperEditionCutoff(ctx, tBeforeMerge, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Edition.Stories) != 1 || before.Edition.Stories[0].PublicationID != dup.PublicationID {
		t.Fatalf("at 11:00Z (before merge at 11:30Z), story should still be visible: %+v", before.Edition.Stories)
	}

	after, err := svc.ObservePaperEditionCutoff(ctx, tAfterMerge, tBeforeMerge, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Edition.Stories) != 0 {
		t.Fatalf("at 12:00Z (after merge at 11:30Z), merged story should be absent: %+v", after.Edition.Stories)
	}

	// Missing merged_at fails closed (excluded even at 11:00Z).
	delete(meta, "merged_at")
	rawNoTime, _ := json.Marshal(meta)
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawNoTime), ident.CanonicalID); err != nil {
		t.Fatal(err)
	}
	uncertain, err := svc.ObservePaperEditionCutoff(ctx, tBeforeMerge, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(uncertain.Edition.Stories) != 0 {
		t.Fatalf("merged publication without merged_at must fail closed, got %+v", uncertain.Edition.Stories)
	}
}

// F4: Scores overlay no-future-leakage (file-level scored_at > observed_at,
// per-story row.revision > latest_revision_at_clock, and stale/missing files).
func TestPaperObservationScoresOverlayNoFutureLeakage(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	tV1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tC1 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tFuture := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	p1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-a", 1, "Story A", "", structuredBody(t, "doc-a", "Story A", "Body A."))
	p2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-b", 1, "Story B", "", structuredBody(t, "doc-b", "Story B", "Body B."))
	setVersionPublishedAt(t, store, "paper-owner", p1.PublicationVersionID, tV1)
	setPublicationTimes(t, store, "paper-owner", "doc-a", tV1, tV1)
	setVersionPublishedAt(t, store, "paper-owner", p2.PublicationVersionID, tV1.Add(time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-b", tV1.Add(time.Minute), tV1.Add(time.Minute))

	scoresPath := filepath.Join(t.TempDir(), "scores.json")
	svc.SetFrontImportancePath(scoresPath)

	// 1) Missing file -> status "missing".
	recMiss, err := svc.ObservePaperEditionCutoff(ctx, tC1, tV1.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recMiss.Edition.ScoreOverlayStatus != PaperScoreOverlayMissing {
		t.Fatalf("missing scores status = %q, want %q", recMiss.Edition.ScoreOverlayStatus, PaperScoreOverlayMissing)
	}

	// 2) Future file (scored_at > observed_at) -> excluded!
	futureScores := fmt.Sprintf(`{"version":1,"scored_at":"%s","scores":{"%s":{"revision":1,"prominence":0.95,"section":"world"}}}`,
		tFuture.Format(time.RFC3339), p1.PublicationID)
	if err := os.WriteFile(scoresPath, []byte(futureScores), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(scoresPath, tFuture, tFuture)
	recFut, err := svc.ObservePaperEditionCutoff(ctx, tC1, tV1.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recFut.Edition.ScoreOverlayStatus != PaperScoreOverlayFutureExcluded {
		t.Fatalf("future scores status = %q, want %q", recFut.Edition.ScoreOverlayStatus, PaperScoreOverlayFutureExcluded)
	}
	for _, s := range recFut.Edition.Stories {
		if s.Prominence != nil || s.Section != "" {
			t.Fatalf("future scores leaked onto story %s: prom=%v sec=%q", s.PublicationID, s.Prominence, s.Section)
		}
	}

	// 3) Valid file at 10:50Z, where p1's row is for revision 2 (future!) and p2's row is for revision 1 (valid).
	tScore := time.Date(2026, 12, 29, 10, 50, 0, 0, time.UTC)
	mixedScores := fmt.Sprintf(`{"version":1,"scored_at":"%s","scores":{"%s":{"revision":2,"prominence":0.99,"section":"world"},"%s":{"revision":1,"prominence":0.77,"section":"tech_ai"}}}`,
		tScore.Format(time.RFC3339), p1.PublicationID, p2.PublicationID)
	if err := os.WriteFile(scoresPath, []byte(mixedScores), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(scoresPath, tScore, tScore)
	recMix, err := svc.ObservePaperEditionCutoff(ctx, tC1, tV1.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recMix.Edition.ScoreOverlayStatus != PaperScoreOverlayPresent {
		t.Fatalf("mixed scores status = %q, want %q", recMix.Edition.ScoreOverlayStatus, PaperScoreOverlayPresent)
	}
	byID := map[string]PaperStoryObservation{}
	for _, s := range recMix.Edition.Stories {
		byID[s.PublicationID] = s
	}
	if !byID[p1.PublicationID].ScoreFutureExcluded || byID[p1.PublicationID].Prominence != nil {
		t.Fatalf("p1 future revision score leaked: %+v", byID[p1.PublicationID])
	}
	if byID[p2.PublicationID].ScoreFutureExcluded || byID[p2.PublicationID].Prominence == nil || *byID[p2.PublicationID].Prominence != 0.77 || byID[p2.PublicationID].Section != "tech_ai" {
		t.Fatalf("p2 valid score not attached: %+v", byID[p2.PublicationID])
	}
}

// F6, F7, F9: Quiet intervals, missing backlog observations (non-waking,
// deferred-masked actor wait, exact quiet queue, exact active queue), and
// durable UTC-day JSONL ledger with explicit missing-slot reporting.
func TestPaperObservationQuietIntervalsMissingBacklogAndUTCDayLedger(t *testing.T) {
	svc, store, artifacts := newPaperObsFixture(t)
	ctx := context.Background()

	tDay1 := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)
	p1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-quiet", 1, "Steady story", "", structuredBody(t, "doc-quiet", "Steady story", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", p1.PublicationVersionID, tDay1.Add(15*time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-quiet", tDay1.Add(15*time.Minute), tDay1.Add(15*time.Minute))

	// Configure a quiet guest obligations reader for 23:00Z.
	slot1 := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   slot1,
			Actors:        &PaperGuestActorObligations{Due: 0, Deferred: 2},
			Wakes:         PaperGuestWakeObligations{Unprojected: 0},
			Runs:          map[string]int{"pending": 0, "running": 1},
			RestartKind:   "planned",
		}, nil
	})
	rec1, err := svc.ObservePaperEditionCutoff(ctx, slot1, tDay1, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if rec1.Backlog.Status != PaperBacklogObserved || rec1.Backlog.QueueDepth == nil || *rec1.Backlog.QueueDepth != 0 || rec1.Backlog.QueueWaitMS == nil || *rec1.Backlog.QueueWaitMS != 0 || !rec1.Backlog.QueueWaitExact {
		t.Fatalf("quiet queue should be exact 0/0: %+v", rec1.Backlog)
	}
	if err := svc.RecordPaperObservation(rec1); err != nil {
		t.Fatal(err)
	}

	// Next UTC day 00:00Z: QUIET INTERVAL (zero new publications/updates) +
	// actor due wait masked by 20 older deferred samples!
	slot2 := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	deferredSamples := make([]PaperGuestActorSample, 20)
	for i := range deferredSamples {
		deferredSamples[i] = PaperGuestActorSample{
			UpdateID:  fmt.Sprintf("def-%d", i),
			ToAgentID: "source:rss:a",
			Kind:      "source_poll_due",
			CreatedAt: slot2.Add(-2 * time.Hour),
			NotBefore: slot2.Add(10 * time.Minute),
		}
	}
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   slot2,
			Actors: &PaperGuestActorObligations{
				Due:           3,
				Deferred:      25,
				OldestCreated: slot2.Add(-2 * time.Hour),
				Samples:       deferredSamples,
			},
			Wakes: PaperGuestWakeObligations{Unprojected: 1, OldestUnprojected: slot2.Add(-4 * time.Second)},
			Runs:  map[string]int{"pending": 0},
		}, nil
	})
	rec2, err := svc.ObservePaperEditionCutoff(ctx, slot2, slot1, rec1.Edition.CanonicalDigest, true)
	if err != nil {
		t.Fatal(err)
	}
	if !rec2.Edition.QuietInterval || rec2.Edition.EditionUnchanged == nil || !*rec2.Edition.EditionUnchanged {
		t.Fatalf("00:00Z must preserve quiet_interval=true and edition_unchanged=true: %+v", rec2.Edition)
	}
	if rec2.Backlog.Status != PaperBacklogPartial || rec2.Backlog.MissingReason != "actor_due_wait_masked_by_deferred_samples" {
		t.Fatalf("masked actor due wait must report partial/masked, got %+v", rec2.Backlog)
	}
	if rec2.Backlog.QueueDepth == nil || *rec2.Backlog.QueueDepth != 4 {
		t.Fatalf("queue_depth = %v, want 4 (3 actor_due + 1 unprojected wake)", rec2.Backlog.QueueDepth)
	}
	if rec2.Backlog.QueueWaitMS != nil || rec2.Backlog.ActorOldestDueWaitMS != nil || rec2.Backlog.QueueWaitExact {
		t.Fatalf("masked actor due wait must NEVER fabricate 0 or deferred created_at: %+v", rec2.Backlog)
	}
	if err := svc.RecordPaperObservation(rec2); err != nil {
		t.Fatal(err)
	}

	// Skip 01:00Z (simulated downtime!) and record 02:00Z with active exact due wait.
	slot4 := time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   slot4,
			Actors: &PaperGuestActorObligations{
				Due:      1,
				Deferred: 1,
				Samples: []PaperGuestActorSample{
					{UpdateID: "u-due", ToAgentID: "texture:d1", Kind: "feed", CreatedAt: slot4.Add(-90 * time.Second), NotBefore: slot4.Add(-30 * time.Second)},
					{UpdateID: "u-def", ToAgentID: "source:rss", Kind: "source_poll_due", CreatedAt: slot4.Add(-10 * time.Minute), NotBefore: slot4.Add(5 * time.Minute)},
				},
			},
			Wakes:     PaperGuestWakeObligations{Unprojected: 0},
			Runs:      map[string]int{"pending": 1},
			OldestRun: map[string]time.Time{"pending": slot4.Add(-45 * time.Second)},
		}, nil
	})
	rec4, err := svc.ObservePaperEditionCutoff(ctx, slot4, slot4.Add(-time.Hour), rec2.Edition.CanonicalDigest, true)
	if err != nil {
		t.Fatal(err)
	}
	if rec4.Backlog.Status != PaperBacklogObserved || !rec4.Backlog.QueueWaitExact {
		t.Fatalf("02:00Z exact backlog expected observed/exact, got %+v", rec4.Backlog)
	}
	// Due actor waited 30s (max(created_at=-90s, not_before=-30s)); pending run waited 45s -> max = 45s.
	if rec4.Backlog.ActorOldestDueWaitMS == nil || *rec4.Backlog.ActorOldestDueWaitMS != 30000 {
		t.Fatalf("actor_oldest_due_wait_ms = %v, want 30000", rec4.Backlog.ActorOldestDueWaitMS)
	}
	if rec4.Backlog.QueueWaitMS == nil || *rec4.Backlog.QueueWaitMS != 45000 || rec4.Backlog.QueueDepth == nil || *rec4.Backlog.QueueDepth != 2 {
		t.Fatalf("02:00Z queue depth/wait = %v/%v, want 2/45000", rec4.Backlog.QueueDepth, rec4.Backlog.QueueWaitMS)
	}
	if err := svc.RecordPaperObservation(rec4); err != nil {
		t.Fatal(err)
	}

	// Verify two separate UTC-day files exist.
	for _, day := range []string{"2026-12-28.jsonl", "2026-12-29.jsonl"} {
		if _, err := os.Stat(filepath.Join(artifacts, PaperObservationsDirName, day)); err != nil {
			t.Fatalf("missing UTC day ledger %s: %v", day, err)
		}
	}

	// Duplicate write for slot1 is deduplicated immutably on read.
	if err := svc.RecordPaperObservation(rec1); err != nil {
		t.Fatal(err)
	}

	// Query [2026-12-28T23:00Z, 2026-12-29T03:00Z): expects 4 edition slots
	// (23:00, 00:00, 01:00, 02:00), 3 observed, 1 missing (01:00Z), 2 quiet.
	res, err := svc.ReadPaperObservations(slot1, slot4.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil {
		t.Fatalf("read observations: %v", err)
	}
	if len(res.Records) != 3 {
		t.Fatalf("records = %d, want 3 (deduplicated)", len(res.Records))
	}
	if res.Coverage.ExpectedEditionSlots != 4 || res.Coverage.ObservedEditionSlots != 3 || res.Coverage.QuietEditionSlots != 2 {
		t.Fatalf("edition coverage = %+v, want expected=4 observed=3 quiet=2", res.Coverage)
	}
	if len(res.Coverage.MissingEditionSlots) != 1 || res.Coverage.MissingEditionSlots[0] != "2026-12-29T01:00:00Z" {
		t.Fatalf("missing_edition_slots = %v, want [2026-12-29T01:00:00Z]", res.Coverage.MissingEditionSlots)
	}
}

// F7: Host obligations reader uses non-waking vmctl lookup ONLY and never
// wakes a hibernated/stopped Paper computer, preserving missing status.
func TestHostPaperObligationsReaderNeverWakesHibernatedComputer(t *testing.T) {
	var resolveCalls, guestCalls atomic.Int64
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guestCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer guest.Close()

	vmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/vmctl/lookup":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"computer_id":  "computer-1355b83bced1613eb048ee28d66688a8",
				"user_id":      "paper-owner",
				"vm_id":        "vm-paper",
				"state":        "hibernated",
				"computer_url": "",
			})
		default:
			resolveCalls.Add(1)
			http.Error(w, "wake forbidden", http.StatusInternalServerError)
		}
	}))
	defer vmSrv.Close()

	svc, _, _ := newPaperObsFixture(t)
	reader := NewHostPaperObligationsReader(vmctl.NewClient(vmSrv.URL), "computer-1355b83bced1613eb048ee28d66688a8")
	svc.SetPaperObligationsReader("computer-1355b83bced1613eb048ee28d66688a8", reader)

	slot := time.Date(2026, 12, 29, 12, 5, 0, 0, time.UTC)
	rec, err := svc.ObservePaperBacklogSample(context.Background(), slot)
	if err != nil {
		t.Fatalf("observe backlog sample: %v", err)
	}
	if resolveCalls.Load() != 0 || guestCalls.Load() != 0 {
		t.Fatalf("non-waking reader called resolve=%d guest=%d, want 0/0", resolveCalls.Load(), guestCalls.Load())
	}
	if rec.Backlog == nil || rec.Backlog.Status != PaperBacklogMissing || !strings.Contains(rec.Backlog.MissingReason, "hibernated") {
		t.Fatalf("expected missing/hibernated backlog, got %+v", rec.Backlog)
	}
	if rec.Backlog.QueueDepth != nil || rec.Backlog.QueueWaitMS != nil {
		t.Fatalf("hibernated backlog must not fabricate 0: %+v", rec.Backlog)
	}
}

// F10: Fixed-clock scheduler aligns to UTC boundaries, avoids duplicate guest
// calls on hour boundaries, and records both edition_cutoff and backlog_sample.
func TestPaperObservationSchedulerFixedClockAndNoDuplicateGuestCall(t *testing.T) {
	svc, _, _ := newPaperObsFixture(t)
	var obsCalls atomic.Int64
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		obsCalls.Add(1)
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
			Actors:        &PaperGuestActorObligations{Due: 0},
			Runs:          map[string]int{},
		}, nil
	})
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})

	// Hour boundary: should emit both backlog_sample and edition_cutoff with ONE guest call!
	hourSlot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if err := sched.RunSlot(context.Background(), hourSlot); err != nil {
		t.Fatalf("RunSlot hour: %v", err)
	}
	if obsCalls.Load() != 1 {
		t.Fatalf("hour boundary made %d guest calls, want 1", obsCalls.Load())
	}

	// Non-hour 5-min boundary: backlog_sample only.
	fiveSlot := time.Date(2026, 12, 29, 12, 5, 0, 0, time.UTC)
	if err := sched.RunSlot(context.Background(), fiveSlot); err != nil {
		t.Fatalf("RunSlot 5m: %v", err)
	}
	if obsCalls.Load() != 2 {
		t.Fatalf("after 12:05Z guest calls = %d, want 2", obsCalls.Load())
	}

	res, err := svc.ReadPaperObservations(hourSlot, hourSlot.Add(10*time.Minute), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 3 { // 12:00 backlog + 12:00 edition + 12:05 backlog
		t.Fatalf("records = %d, want 3: %+v", len(res.Records), res.Records)
	}
	if len(res.EditionCutoffs) != 1 || len(res.BacklogSamples) != 2 {
		t.Fatalf("cutoffs=%d backlog_samples=%d, want 1/2", len(res.EditionCutoffs), len(res.BacklogSamples))
	}

	// Reader failure still writes an explicit missing-backlog record instead of dropping silently.
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{}, errors.New("connection refused")
	})
	tenSlot := time.Date(2026, 12, 29, 12, 10, 0, 0, time.UTC)
	if err := sched.RunSlot(context.Background(), tenSlot); err != nil {
		t.Fatalf("RunSlot failed reader: %v", err)
	}
	res2, err := svc.ReadPaperObservations(tenSlot, tenSlot.Add(5*time.Minute), PaperObservationKindBacklogSample, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Records) != 1 || res2.Records[0].Backlog == nil || res2.Records[0].Backlog.Status != PaperBacklogMissing {
		t.Fatalf("failed guest read must persist explicit missing record, got %+v", res2.Records)
	}
}

// F7 + F9: End-to-end host obligations reader against active guest HTTP
// server, private story exclusion, stale scores.json, and corrupt/conflicting
// JSONL anomaly handling preserving first-write immutability.
func TestPaperObservationActiveHostReaderPrivacyStaleScoresAndAnomalies(t *testing.T) {
	svc, store, artifacts := newPaperObsFixture(t)
	ctx := context.Background()

	// Publish one public story and one private story.
	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	pub := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-pub", 1, "Public story", "", structuredBody(t, "doc-pub", "Public story", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", pub.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-pub", tPub, tPub)

	priv, err := svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      "doc-priv",
		SourceRevisionID: "doc-priv-rev-1",
		RevisionNumber:   1,
		Title:            "Private draft",
		Content:          "",
		BodyDoc:          structuredBody(t, "doc-priv", "Private draft", "Secret."),
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeAuto,
		AccessPolicy:     json.RawMessage(`{"visibility":"private","route":"public"}`),
	})
	if err != nil {
		t.Fatalf("publish private: %v", err)
	}
	setVersionPublishedAt(t, store, "paper-owner", priv.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-priv", tPub, tPub)

	// Stale scores file (>24h old relative to slotClock).
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	scoresPath := filepath.Join(t.TempDir(), "scores.json")
	svc.SetFrontImportancePath(scoresPath)
	staleAt := slot.Add(-25 * time.Hour)
	staleBody := fmt.Sprintf(`{"version":1,"scored_at":"%s","scores":{"%s":{"revision":1,"prominence":0.9,"section":"world"}}}`,
		staleAt.Format(time.RFC3339), pub.PublicationID)
	if err := os.WriteFile(scoresPath, []byte(staleBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// Active guest obligations HTTP server + vmctl lookup server.
	var gotUser, gotComputer string
	guestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/runtime/obligations" {
			http.NotFound(w, r)
			return
		}
		gotUser = r.Header.Get("X-Authenticated-User")
		gotComputer = r.Header.Get("X-Authenticated-Computer")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id":  "computer-1355b83bced1613eb048ee28d66688a8",
			"generated_at": slot.Format(time.RFC3339),
			"restart":      map[string]any{"kind": "planned"},
			"wakes":        map[string]any{"unprojected": 1, "oldest_unprojected_at": slot.Add(-12 * time.Second).Format(time.RFC3339)},
			"runs":         map[string]any{"pending": 0, "running": 2},
			"open_work_items": map[string]any{"count": 1, "oldest_at": slot.Add(-30 * time.Second).Format(time.RFC3339)},
			"actors": map[string]any{
				"due":      1,
				"deferred": 0,
				"samples": []map[string]any{{
					"update_id":   "u1",
					"to_agent_id": "texture:d",
					"kind":        "feed",
					"created_at":  slot.Add(-20 * time.Second).Format(time.RFC3339),
				}},
				"in_flight": []map[string]any{{
					"agent_id":    "research:r",
					"started_at":  slot.Add(-50 * time.Second).Format(time.RFC3339),
					"age_seconds": 50,
				}},
			},
		})
	}))
	defer guestSrv.Close()

	vmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/vmctl/lookup" {
			http.Error(w, "only lookup allowed", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id":  "computer-1355b83bced1613eb048ee28d66688a8",
			"user_id":      "paper-owner",
			"vm_id":        "vm-paper",
			"state":        "active",
			"computer_url": guestSrv.URL,
		})
	}))
	defer vmSrv.Close()

	svc.SetPaperObligationsReader("computer-1355b83bced1613eb048ee28d66688a8",
		NewHostPaperObligationsReader(vmctl.NewClient(vmSrv.URL), "computer-1355b83bced1613eb048ee28d66688a8"))

	rec, err := svc.ObservePaperEditionCutoff(ctx, slot, slot.Add(-time.Hour), "", true)
	if err != nil {
		t.Fatal(err)
	}
	if gotUser != "paper-owner" || gotComputer != "computer-1355b83bced1613eb048ee28d66688a8" {
		t.Fatalf("guest auth headers = %q/%q", gotUser, gotComputer)
	}
	if len(rec.Edition.Stories) != 1 || rec.Edition.Stories[0].PublicationID != pub.PublicationID {
		t.Fatalf("private story leaked or public missing: %+v", rec.Edition.Stories)
	}
	if rec.Edition.ScoreOverlayStatus != PaperScoreOverlayStale || rec.Edition.Stories[0].Prominence != nil {
		t.Fatalf("stale scores should not attach: status=%q prom=%v", rec.Edition.ScoreOverlayStatus, rec.Edition.Stories[0].Prominence)
	}
	if rec.Backlog.Status != PaperBacklogObserved || !rec.Backlog.QueueWaitExact || rec.Backlog.QueueDepth == nil || *rec.Backlog.QueueDepth != 2 || rec.Backlog.QueueWaitMS == nil || *rec.Backlog.QueueWaitMS != 20000 {
		t.Fatalf("active host reader backlog = %+v, want observed depth=2 wait=20000", rec.Backlog)
	}
	if rec.Backlog.ActorMaxInFlightAgeMS == nil || *rec.Backlog.ActorMaxInFlightAgeMS != 50000 {
		t.Fatalf("max in-flight age = %v, want 50000", rec.Backlog.ActorMaxInFlightAgeMS)
	}
	if err := svc.RecordPaperObservation(rec); err != nil {
		t.Fatal(err)
	}

	// Append a corrupt JSON line and a conflicting duplicate for the same observation_id.
	ledgerPath := filepath.Join(artifacts, PaperObservationsDirName, "2026-12-29.jsonl")
	conflict := rec
	conflict.ContentSHA256 = strings.Repeat("f", 64)
	conflictLine, _ := json.Marshal(conflict)
	f, err := os.OpenFile(ledgerPath, os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{corrupt json\n")
	_, _ = f.Write(append(conflictLine, '\n'))
	_ = f.Close()

	res, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 1 || res.Records[0].ContentSHA256 != rec.ContentSHA256 {
		t.Fatalf("first-write immutability broken: %+v", res.Records)
	}
	if len(res.Anomalies) != 2 {
		t.Fatalf("expected 2 anomalies (corrupt JSON + conflicting duplicate), got %v", res.Anomalies)
	}

	// Scheduler restart seeds previous canonical digest from durable ledger
	// so edition_unchanged stays truthful across process restarts, and Start/Wait
	// shuts down cleanly on context cancel.
	restarted := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	nextHour := slot.Add(time.Hour)
	if err := restarted.RunSlot(ctx, nextHour); err != nil {
		t.Fatalf("restarted RunSlot: %v", err)
	}
	afterRestart, err := svc.ReadPaperObservations(nextHour, nextHour.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRestart.Records) != 1 || afterRestart.Records[0].Edition == nil || afterRestart.Records[0].Edition.EditionUnchanged == nil || !*afterRestart.Records[0].Edition.EditionUnchanged {
		t.Fatalf("restarted scheduler failed to preserve edition_unchanged=true from durable ledger: %+v", afterRestart.Records)
	}
	schedCtx, cancel := context.WithCancel(ctx)
	restarted.Start(schedCtx)
	cancel()
	waitCtx, waitCancel := context.WithTimeout(ctx, 2*time.Second)
	defer waitCancel()
	if err := restarted.Wait(waitCtx); err != nil {
		t.Fatalf("scheduler Wait after cancel: %v", err)
	}
}
