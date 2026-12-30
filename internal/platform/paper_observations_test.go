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

	"github.com/yusefmosiah/go-choir/internal/frontrank"
	"github.com/yusefmosiah/go-choir/internal/server"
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

	// Observe at 10:15Z (exact slot clock == sample clock, zero drift, zero HTTP front requests!).
	// Even if future-dated versions exist in Store B due to clock skew, strict <= sampleClock
	// version filtering guarantees zero future leakage.
	cEarly := t0.Add(15 * time.Minute)
	svc.paperObsClock = func() time.Time { return cEarly }
	recEarly, err := svc.ObservePaperEditionCutoff(ctx, cEarly, t0, "", false)
	if err != nil {
		t.Fatalf("observe 10:15Z: %v", err)
	}
	if recEarly.Edition == nil || recEarly.Edition.Status != PaperEditionObserved || !recEarly.Edition.ExactAsOfSlot || len(recEarly.Edition.Stories) != 1 {
		t.Fatalf("10:15Z stories = %+v, want exact observed with 1 story (no future s2 or other-owner)", recEarly.Edition)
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

	// Observe at 11:00Z (exact slot clock == sample clock, after v1 + minor v2, before material v3 and s2).
	svc.paperObsClock = func() time.Time { return tC1 }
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

	// Observe at 12:00Z (exact slot clock == sample clock, after v3 material update and s2 first publish).
	svc.paperObsClock = func() time.Time { return tC2 }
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

	// F8: Reproducibility at the same exact sample clock (two observations at
	// slot_clock == sample_clock == tC2 yield identical content_sha256 and
	// canonical_digest; recorded_at differences do not alter content_sha256).
	svc.paperObsClock = func() time.Time { return tC2 }
	recA, err := svc.ObservePaperEditionCutoff(ctx, tC2, tC1, recC1.Edition.CanonicalDigest, false)
	if err != nil {
		t.Fatal(err)
	}
	recB, err := svc.ObservePaperEditionCutoff(ctx, tC2, tC1, recC1.Edition.CanonicalDigest, false)
	if err != nil {
		t.Fatal(err)
	}
	recB.RecordedAt = tC2.Add(37 * time.Second).Format(time.RFC3339Nano)
	recomputedB, err := computePaperObservationSHA256(recB)
	if err != nil {
		t.Fatal(err)
	}
	if recA.ContentSHA256 == "" || recA.ContentSHA256 != recB.ContentSHA256 || recomputedB != recA.ContentSHA256 {
		t.Fatalf("reproducibility failed: sha A=%q B=%q recomputedB=%q", recA.ContentSHA256, recB.ContentSHA256, recomputedB)
	}
	if recA.Edition.CanonicalDigest != recB.Edition.CanonicalDigest {
		t.Fatalf("canonical digest drifted: A=%q B=%q", recA.Edition.CanonicalDigest, recB.Edition.CanonicalDigest)
	}
}

// F3: Unversioned publication state is never reconstructed retroactively:
// merged publications are excluded (fail closed) rather than guessed from
// mutable choir.publication metadata, and historical clocks beyond the live
// capture window explicitly return unavailable.
func TestPaperObservationHistoricalUnrecordedAndMergedFailClosed(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tBeforeMerge := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tMerge := time.Date(2026, 12, 29, 11, 30, 0, 0, time.UTC)
	tAfterMerge := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	dup := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-dup", 1, "Duplicate angle", "", structuredBody(t, "doc-dup", "Duplicate angle", "Body text."))
	setVersionPublishedAt(t, store, "paper-owner", dup.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-dup", tPub, tPub)

	// Historical clock beyond live window (>60s old): explicitly unavailable
	// instead of reconstructing unversioned history from live choir.publication.
	svc.paperObsClock = func() time.Time { return tAfterMerge }
	hist, err := svc.ObservePaperEditionCutoff(ctx, tBeforeMerge, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatalf("historical cutoff should return explicit unavailable record, got err: %v", err)
	}
	if hist.Edition == nil || hist.Edition.Status != PaperEditionUnavailable || hist.Edition.UnavailableReason != "historical_unversioned_history_unavailable" {
		t.Fatalf("historical cutoff = %+v, want status=unavailable/historical_unversioned_history_unavailable", hist.Edition)
	}
	if len(hist.Edition.Stories) != 0 || hist.Edition.CanonicalDigest != "" || hist.Edition.QuietInterval {
		t.Fatalf("unavailable edition must have empty stories/digest and quiet_interval=false: %+v", hist.Edition)
	}

	// Simulate merge at 11:30Z: even at live clock, merged rows stay excluded
	// (no reconstruction of unversioned state/route/owner history).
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

	svc.paperObsClock = func() time.Time { return tAfterMerge }
	after, err := svc.ObservePaperEditionCutoff(ctx, tAfterMerge, tBeforeMerge, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if after.Edition.Status != PaperEditionObserved || len(after.Edition.Stories) != 0 {
		t.Fatalf("at 12:00Z (after merge), merged story should be absent: %+v", after.Edition)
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
	svc.paperObsClock = func() time.Time { return tC1 }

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
	svc.paperObsClock = func() time.Time { return slot1 }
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
	svc.paperObsClock = func() time.Time { return slot2 }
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
	svc.paperObsClock = func() time.Time { return slot4 }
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
	svc.paperObsClock = func() time.Time { return hourSlot.Add(2 * time.Second) }
	if err := sched.RunSlot(context.Background(), hourSlot); err != nil {
		t.Fatalf("RunSlot hour: %v", err)
	}
	if obsCalls.Load() != 1 {
		t.Fatalf("hour boundary made %d guest calls, want 1", obsCalls.Load())
	}

	// Non-hour 5-min boundary: backlog_sample only.
	fiveSlot := time.Date(2026, 12, 29, 12, 5, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return fiveSlot.Add(2 * time.Second) }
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
	svc.paperObsClock = func() time.Time { return tenSlot.Add(2 * time.Second) }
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
	if err := os.Chtimes(scoresPath, staleAt, staleAt); err != nil {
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
			"computer_id":     "computer-1355b83bced1613eb048ee28d66688a8",
			"generated_at":    slot.Format(time.RFC3339),
			"restart":         map[string]any{"kind": "planned"},
			"wakes":           map[string]any{"unprojected": 1, "oldest_unprojected_at": slot.Add(-12 * time.Second).Format(time.RFC3339)},
			"runs":            map[string]any{"pending": 0, "running": 2},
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
	svc.paperObsClock = func() time.Time { return slot }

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

	// Scheduler restart seeds previous canonical digest from durable ledger
	// so edition_unchanged stays truthful across process restarts, and Start/Wait
	// shuts down cleanly on context cancel.
	restarted := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	nextHour := slot.Add(time.Hour)
	svc.paperObsClock = func() time.Time { return nextHour.Add(2 * time.Second) }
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

	// Append a corrupt JSON line and a tampered-digest duplicate for the same observation_id.
	ledgerPath := filepath.Join(artifacts, PaperObservationsDirName, "2026-12-29.jsonl")
	conflict := rec
	conflict.ContentSHA256 = strings.Repeat("f", 64)
	conflictLine, _ := json.Marshal(conflict)
	f, err := os.OpenFile(ledgerPath, os.O_WRONLY|os.O_APPEND, 0o600)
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
		t.Fatalf("expected 2 anomalies (corrupt JSON + tampered digest), got %v", res.Anomalies)
	}
}

// Helium Blocker 1: Partial guest obligation errors and omitted JSON sections
// must NEVER fabricate 0 counts, 0 ages, or aggregate QueueDepth/QueueWaitMS.
func TestPaperObservationBacklogPartialGuestErrorsNeverFabricateZero(t *testing.T) {
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// 1. Failed wakes query leaves wakes fields, QueueDepth, and QueueWaitMS nil.
	obsWakesErr := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Runs:          map[string]int{"pending": 0},
		Errors:        []string{"wakes: sqlite busy"},
	})
	if obsWakesErr.WakesUnprojected != nil || obsWakesErr.WakesRetrying != nil || obsWakesErr.WakesOldestAgeMS != nil {
		t.Fatalf("failed wakes subsection fabricated zero: %+v", obsWakesErr)
	}
	if obsWakesErr.QueueDepth != nil || obsWakesErr.QueueWaitMS != nil || obsWakesErr.QueueWaitExact || obsWakesErr.Status != PaperBacklogPartial {
		t.Fatalf("failed wakes must leave aggregate QueueDepth/QueueWaitMS nil and status=partial: %+v", obsWakesErr)
	}

	// 2. Failed runs query leaves runs fields, QueueDepth, and QueueWaitMS nil.
	obsRunsErr := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Wakes:         PaperGuestWakeObligations{Unprojected: 0},
		Errors:        []string{"runs: context deadline exceeded"},
	})
	if obsRunsErr.RunsPending != nil || obsRunsErr.RunsRunning != nil || obsRunsErr.RunsPassivated != nil || obsRunsErr.RunsOldestPendingAgeMS != nil {
		t.Fatalf("failed runs subsection fabricated zero: %+v", obsRunsErr)
	}
	if obsRunsErr.QueueDepth != nil || obsRunsErr.QueueWaitMS != nil || obsRunsErr.QueueWaitExact {
		t.Fatalf("failed runs must leave aggregate QueueDepth/QueueWaitMS nil: %+v", obsRunsErr)
	}

	// 3. Failed exhausted wakes leaves WakesExhausted nil.
	obsExhErr := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Runs:          map[string]int{"pending": 0},
		Errors:        []string{"exhausted wakes: db locked"},
	})
	if obsExhErr.WakesExhausted != nil || obsExhErr.Status != PaperBacklogPartial {
		t.Fatalf("failed exhausted wakes must leave WakesExhausted nil and status=partial: %+v", obsExhErr)
	}

	// 4. Open work items with missing oldest timestamp must mark partial (not observed).
	obsWorkMissing := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Runs:          map[string]int{"pending": 0},
		OpenWorkItems: 2,
	})
	if obsWorkMissing.OpenWorkOldestAgeMS != nil || obsWorkMissing.Status != PaperBacklogPartial {
		t.Fatalf("open work items missing oldest_at must report partial: %+v", obsWorkMissing)
	}

	// 5. In-flight item lacking both StartedAt and positive AgeSeconds must leave ActorMaxInFlightAgeMS nil.
	obsInFlightMissing := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors: &PaperGuestActorObligations{
			Due:      0,
			InFlight: []PaperGuestInFlight{{AgentID: "research:x"}},
		},
		Runs: map[string]int{"pending": 0},
	})
	if obsInFlightMissing.ActorMaxInFlightAgeMS != nil || obsInFlightMissing.Status != PaperBacklogPartial {
		t.Fatalf("in-flight item without age must leave ActorMaxInFlightAgeMS nil and partial: %+v", obsInFlightMissing)
	}

	// 6. Due sample with missing CreatedAt reports actor_due_sample_timestamp_missing (not masked_by_deferred).
	obsBadSample := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors: &PaperGuestActorObligations{
			Due:     1,
			Samples: []PaperGuestActorSample{{UpdateID: "u1", ToAgentID: "texture:a", Kind: "feed"}},
		},
		Runs: map[string]int{"pending": 0},
	})
	if obsBadSample.QueueWaitMS != nil || !strings.Contains(obsBadSample.MissingReason, "actor_due_sample_timestamp_missing") {
		t.Fatalf("due sample missing created_at reason = %+v", obsBadSample)
	}

	// 7. Wire JSON omitting wakes, runs, and open_work_items (only {"actors":{}}) must NOT fabricate 0/0 observed.
	guestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"actors":{}}`))
	}))
	defer guestSrv.Close()
	vmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id":  "computer-1355b83bced1613eb048ee28d66688a8",
			"user_id":      "paper-owner",
			"vm_id":        "vm-paper",
			"state":        "active",
			"computer_url": guestSrv.URL,
		})
	}))
	defer vmSrv.Close()

	svc, _, _ := newPaperObsFixture(t)
	svc.paperObsClock = func() time.Time { return slot.Add(2 * time.Second) }
	svc.SetPaperObligationsReader("computer-1355b83bced1613eb048ee28d66688a8",
		NewHostPaperObligationsReader(vmctl.NewClient(vmSrv.URL), "computer-1355b83bced1613eb048ee28d66688a8"))
	rec, err := svc.ObservePaperBacklogSample(context.Background(), slot)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Backlog.Status == PaperBacklogObserved || rec.Backlog.QueueDepth != nil || rec.Backlog.QueueWaitMS != nil || rec.Backlog.WakesUnprojected != nil || rec.Backlog.RunsPending != nil {
		t.Fatalf("minimal JSON {actors:{}} fabricated zero/observed: %+v", rec.Backlog)
	}
}

// Helium Blocker 2: Future clocks are refused, and scan-cap truncation returns
// explicit unavailable instead of an incomplete observed edition.
func TestPaperObservationRefusesFutureClockAndIncompleteScan(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return now }

	// Future clock refused on edition and backlog.
	if _, err := svc.ObservePaperEditionCutoff(ctx, now.Add(time.Minute), now, "", false); !errors.Is(err, ErrPaperObservationFutureClock) {
		t.Fatalf("future edition cutoff err = %v, want ErrPaperObservationFutureClock", err)
	}
	if _, err := svc.ObservePaperBacklogSample(ctx, now.Add(time.Minute)); !errors.Is(err, ErrPaperObservationFutureClock) {
		t.Fatalf("future backlog sample err = %v, want ErrPaperObservationFutureClock", err)
	}

	// Publish 4 stories and shrink scan cap to 2 -> must NOT return an incomplete observed edition.
	for i := 1; i <= 4; i++ {
		docID := fmt.Sprintf("doc-cap-%d", i)
		p := publishAs(t, svc, "paper-owner", PublishModeAuto, docID, 1, fmt.Sprintf("Story %d", i), "", structuredBody(t, docID, fmt.Sprintf("Story %d", i), "Body text."))
		at := now.Add(-time.Duration(i) * time.Minute)
		setVersionPublishedAt(t, store, "paper-owner", p.PublicationVersionID, at)
		setPublicationTimes(t, store, "paper-owner", docID, at, at)
	}
	svc.paperObsScanCap = 2
	rec, err := svc.ObservePaperEditionCutoff(ctx, now, now.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatalf("scan-cap observation should return explicit unavailable, got err: %v", err)
	}
	if rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.UnavailableReason != "edition_scan_incomplete" {
		t.Fatalf("scan-cap hit must yield unavailable/edition_scan_incomplete, got %+v", rec.Edition)
	}
	if len(rec.Edition.Stories) != 0 || rec.Edition.CanonicalDigest != "" || rec.Edition.QuietInterval {
		t.Fatalf("incomplete scan leaked partial stories/digest: %+v", rec.Edition)
	}
}

// Storage integrity: RecordPaperObservation rejects tampered ContentSHA256,
// ReadPaperObservations verifies stored digests on every line, rejects
// malformed records (e.g. backlog_sample with nil Backlog), bounds projected
// slices under limit, and enforces 0o700/0o600 permissions.
func TestPaperObservationVerifiesStoredContentDigestsAndBoundsReads(t *testing.T) {
	svc, _, artifacts := newPaperObsFixture(t)
	ctx := context.Background()

	slot1 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	slot2 := time.Date(2026, 12, 29, 12, 5, 0, 0, time.UTC)
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   slot1,
			Actors:        &PaperGuestActorObligations{Due: 0},
			Runs:          map[string]int{"pending": 0},
		}, nil
	})
	svc.paperObsClock = func() time.Time { return slot1.Add(2 * time.Second) }
	rec1, err := svc.ObservePaperBacklogSample(ctx, slot1)
	if err != nil {
		t.Fatal(err)
	}

	// Tampered ContentSHA256 refused at write boundary.
	badWrite := rec1
	badWrite.ContentSHA256 = strings.Repeat("a", 64)
	if err := svc.RecordPaperObservation(badWrite); err == nil {
		t.Fatal("RecordPaperObservation accepted mismatched ContentSHA256")
	}

	if err := svc.RecordPaperObservation(rec1); err != nil {
		t.Fatal(err)
	}

	svc.paperObsClock = func() time.Time { return slot2.Add(2 * time.Second) }
	rec2, err := svc.ObservePaperBacklogSample(ctx, slot2)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordPaperObservation(rec2); err != nil {
		t.Fatal(err)
	}

	// Verify 0700 dir / 0600 file permissions matching artifact_gc_log.go.
	dirPath := filepath.Join(artifacts, PaperObservationsDirName)
	filePath := filepath.Join(dirPath, "2026-12-29.jsonl")
	dirInfo, err := os.Stat(dirPath)
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %v (err %v), want 0700", dirInfo.Mode().Perm(), err)
	}
	fileInfo, err := os.Stat(filePath)
	if err != nil || fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %v (err %v), want 0600", fileInfo.Mode().Perm(), err)
	}

	// Append (a) tampered body with old hash on slot3 and (b) malformed backlog_sample with nil Backlog on slot4.
	slot3 := time.Date(2026, 12, 29, 12, 10, 0, 0, time.UTC)
	slot4 := time.Date(2026, 12, 29, 12, 15, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return slot3.Add(2 * time.Second) }
	rec3, err := svc.ObservePaperBacklogSample(ctx, slot3)
	if err != nil {
		t.Fatal(err)
	}
	tampered := rec3
	zero := 99
	tampered.Backlog = &PaperBacklogObservation{Status: PaperBacklogObserved, ObservedAt: slot3.Format(time.RFC3339Nano), QueueDepth: &zero}
	// Note: tampered.ContentSHA256 still holds rec3's old digest!
	tamperedLine, _ := json.Marshal(tampered)

	nilBacklog := PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindBacklogSample,
		ObservationID: paperObservationID(PaperObservationKindBacklogSample, slot4),
		SlotClock:     slot4.Format(time.RFC3339),
		RecordedAt:    slot4.Format(time.RFC3339Nano),
	}
	nilBacklog, _ = svc.finalizePaperObservation(nilBacklog)
	nilBacklogLine, _ := json.Marshal(nilBacklog)

	f, err := os.OpenFile(filePath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(append(tamperedLine, '\n'))
	_, _ = f.Write(append(nilBacklogLine, '\n'))
	_ = f.Close()

	res, err := svc.ReadPaperObservations(slot1, slot4.Add(5*time.Minute), PaperObservationKindBacklogSample, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2 || res.Coverage.ObservedBacklogSlots != 2 || res.Coverage.BacklogObservedCount != 2 {
		t.Fatalf("tampered/malformed records must be rejected and excluded from counts: records=%d cov=%+v", len(res.Records), res.Coverage)
	}
	if len(res.Coverage.MissingBacklogSlots) != 2 {
		t.Fatalf("rejected slots must remain in missing_backlog_slots: %v", res.Coverage.MissingBacklogSlots)
	}
	if len(res.Anomalies) != 2 {
		t.Fatalf("expected 2 anomalies (digest mismatch + nil backlog), got %v", res.Anomalies)
	}

	// Limit=1 bounds Records and BacklogSamples consistently and sets Truncated=true.
	limRes, err := svc.ReadPaperObservations(slot1, slot4.Add(5*time.Minute), PaperObservationKindBacklogSample, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !limRes.Truncated || len(limRes.Records) != 1 || len(limRes.BacklogSamples) != 1 {
		t.Fatalf("limit=1 must bound records and projected samples with Truncated=true: %+v", limRes)
	}
}

// DeepSeek Blocker 1: Interval availability events and quiet_interval MUST
// include off-top-60 minor updates and >60 publications before top-60 truncation.
func TestPaperObservationIntervalEventsIncludeOffTop60MinorAndOver60Publishes(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windowStart := slot.Add(-time.Hour) // 11:00Z..12:00Z

	// Publish one old story (created at 08:00Z) that gets a minor update at 11:30Z
	// (holding its front_updated_at at 08:00Z, well outside the top 60!).
	oldProse := strings.Repeat("Port operations continued through winter conditions along the jetty. ", 12)
	oldV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-old-minor", 1, "Port winter operations", "", structuredBody(t, "doc-old-minor", "Port winter operations", oldProse))
	oldV2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-old-minor", 2, "Port winter operations", "", structuredBody(t, "doc-old-minor", "Port winter operations", oldProse+"Minor edit."))
	setVersionPublishedAt(t, store, "paper-owner", oldV1.PublicationVersionID, slot.Add(-4*time.Hour))
	setVersionPublishedAt(t, store, "paper-owner", oldV2.PublicationVersionID, slot.Add(-30*time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-old-minor", slot.Add(-4*time.Hour), slot.Add(-4*time.Hour))

	// Publish 62 newer stories in [09:00Z, 10:02Z] so doc-old-minor is rank 63 (outside top 60).
	for i := 1; i <= 62; i++ {
		docID := fmt.Sprintf("doc-newer-%02d", i)
		p := publishAs(t, svc, "paper-owner", PublishModeAuto, docID, 1, fmt.Sprintf("Newer story %d", i), "", structuredBody(t, docID, fmt.Sprintf("Newer story %d", i), "Body text."))
		at := slot.Add(-3*time.Hour + time.Duration(i)*time.Minute)
		setVersionPublishedAt(t, store, "paper-owner", p.PublicationVersionID, at)
		setPublicationTimes(t, store, "paper-owner", docID, at, at)
	}

	svc.paperObsClock = func() time.Time { return slot }
	rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
	if err != nil {
		t.Fatalf("observe off-top-60 minor: %v", err)
	}
	if rec.Edition == nil || rec.Edition.Status != PaperEditionObserved {
		t.Fatalf("edition = %+v, want observed", rec.Edition)
	}
	if len(rec.Edition.Stories) != 60 {
		t.Fatalf("canonical top-60 stories = %d, want 60", len(rec.Edition.Stories))
	}
	// doc-old-minor is NOT in top 60, yet its minor update at 11:30Z MUST appear
	// in availability_events and prevent quiet_interval from falsely claiming true!
	if rec.Edition.QuietInterval {
		t.Fatalf("quiet_interval = true despite off-top-60 minor update in window: %+v", rec.Edition)
	}
	if rec.Edition.MinorUpdatesInInterval != 1 || len(rec.Edition.AvailabilityEvents) != 1 || rec.Edition.AvailabilityEvents[0].PublicationVersionID != oldV2.PublicationVersionID {
		t.Fatalf("off-top-60 minor update dropped: minor=%d events=%+v", rec.Edition.MinorUpdatesInInterval, rec.Edition.AvailabilityEvents)
	}
}

// DeepSeek Blocker 2: Missing wakes/runs oldest timestamps must NOT emit
// queue_wait_ms: 0, and actors.truncated == true MUST prevent observed/exact
// QueueDepth/QueueWaitMS even when actors.due == 0.
func TestPaperObservationBacklogNoNumericZeroOnMissingWaitOrActorTruncation(t *testing.T) {
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// 1. WakesUnprojected > 0 with missing oldest timestamp while actors.due == 0 and runs.pending == 0:
	// QueueWaitMS MUST be nil (NOT &0!).
	obsWakesNoTs := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Wakes:         PaperGuestWakeObligations{Unprojected: 2}, // OldestUnprojected zero!
		Runs:          map[string]int{"pending": 0},
	})
	if obsWakesNoTs.QueueWaitMS != nil || obsWakesNoTs.QueueWaitExact || obsWakesNoTs.Status != PaperBacklogPartial {
		t.Fatalf("missing wakes timestamp fabricated QueueWaitMS=%v (want nil): %+v", obsWakesNoTs.QueueWaitMS, obsWakesNoTs)
	}

	// 2. RunsPending > 0 with missing oldest_run_at["pending"]: QueueWaitMS MUST be nil (NOT &0!).
	obsRunsNoTs := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Wakes:         PaperGuestWakeObligations{Unprojected: 0},
		Runs:          map[string]int{"pending": 3},
	})
	if obsRunsNoTs.QueueWaitMS != nil || obsRunsNoTs.QueueWaitExact || obsRunsNoTs.Status != PaperBacklogPartial {
		t.Fatalf("missing pending run timestamp fabricated QueueWaitMS=%v (want nil): %+v", obsRunsNoTs.QueueWaitMS, obsRunsNoTs)
	}

	// 3. actors.truncated == true EVEN WHEN actors.due == 0 (e.g. 1000 older deferred rows hide due rows beyond cap):
	// MUST NOT report observed/exact or numeric QueueDepth/QueueWaitMS/ActorOldestDueWaitMS!
	obsTruncZeroDue := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors: &PaperGuestActorObligations{
			Due:       0,
			Deferred:  1000,
			Truncated: true,
		},
		Wakes: PaperGuestWakeObligations{Unprojected: 0},
		Runs:  map[string]int{"pending": 0},
	})
	if obsTruncZeroDue.Status != PaperBacklogPartial || obsTruncZeroDue.QueueWaitExact || !obsTruncZeroDue.ActorSamplesTruncated {
		t.Fatalf("actors.truncated with due=0 must be partial/inexact: %+v", obsTruncZeroDue)
	}
	if obsTruncZeroDue.QueueDepth != nil || obsTruncZeroDue.QueueWaitMS != nil || obsTruncZeroDue.ActorOldestDueWaitMS != nil {
		t.Fatalf("actors.truncated with due=0 must leave QueueDepth/QueueWaitMS/ActorOldestDueWaitMS nil: %+v", obsTruncZeroDue)
	}
}

// DeepSeek Blocker 3 & 4: Unmerge clears merge metadata so historical snapshots
// rely ONLY on recorded slots (never live state); legacy publications without
// front_updated_at match ListFrontStories + frontrank.RankScored parity.
func TestPaperObservationUnmergeIsolationAndLegacyFrontUpdatedAtParity(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	t1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 29, 10, 30, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tLater := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)

	// Publish a legacy story (v1 at 10:00, minor v2 at 11:00, front_updated_at stripped)
	// and a modern story (v1 at 10:30).
	prose := strings.Repeat("Legacy harbor report covering seasonal traffic shifts across terminals. ", 12)
	legV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-legacy", 1, "Legacy harbor", "", structuredBody(t, "doc-legacy", "Legacy harbor", prose))
	legV2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-legacy", 2, "Legacy harbor", "", structuredBody(t, "doc-legacy", "Legacy harbor", prose+"Fix typo."))
	modV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-modern", 1, "Modern rail", "", structuredBody(t, "doc-modern", "Modern rail", prose))

	setVersionPublishedAt(t, store, "paper-owner", legV1.PublicationVersionID, t1)
	setVersionPublishedAt(t, store, "paper-owner", legV2.PublicationVersionID, t3)
	setVersionPublishedAt(t, store, "paper-owner", modV1.PublicationVersionID, t2)
	setPublicationTimes(t, store, "paper-owner", "doc-modern", t2, t2)

	// Strip front_updated_at on doc-legacy and set og_objects.updated_at = t3 (legacy pre-Wave-4A shape).
	identLeg, err := publicationIdentityFor("paper-owner", "doc-legacy")
	if err != nil {
		t.Fatal(err)
	}
	og := NewObjectGraphStore(store)
	legObj, err := og.GetObject(ctx, identLeg.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	var legMeta map[string]any
	_ = json.Unmarshal(legObj.Metadata, &legMeta)
	delete(legMeta, "front_updated_at")
	rawLeg, _ := json.Marshal(legMeta)
	if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
		string(rawLeg), t1, t3, identLeg.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Compare live fixed-clock observation at t3 against real ListFrontStories!
	frontPage, err := svc.ListFrontStories(ctx, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	svc.paperObsClock = func() time.Time { return t3 }
	obs, err := svc.ObservePaperEditionCutoff(ctx, t3, t1.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(frontPage.Stories) != 2 || len(obs.Edition.Stories) != 2 {
		t.Fatalf("story counts front=%d obs=%d, want 2/2", len(frontPage.Stories), len(obs.Edition.Stories))
	}
	// On legacy publication without front_updated_at, real frontPage.Stories[0] is doc-legacy (UpdatedAt=t3),
	// and our observer MUST match that exact FrontUpdatedAt & order while preserving LastMaterialUpdatedAt=t1!
	if frontPage.Stories[0].PublicationID != legV1.PublicationID {
		t.Fatalf("real front first = %s, want legacy %s", frontPage.Stories[0].PublicationID, legV1.PublicationID)
	}
	if obs.Edition.Stories[0].PublicationID != frontPage.Stories[0].PublicationID {
		t.Fatalf("observer rank 1 = %s, diverged from real front %s", obs.Edition.Stories[0].PublicationID, frontPage.Stories[0].PublicationID)
	}
	if obs.Edition.Stories[0].FrontUpdatedAt != t3.Format(time.RFC3339Nano) {
		t.Fatalf("legacy front_updated_at = %s, want %s (parity with ListFrontStories)", obs.Edition.Stories[0].FrontUpdatedAt, t3.Format(time.RFC3339Nano))
	}
	if obs.Edition.Stories[0].LastMaterialUpdatedAt != t1.Format(time.RFC3339Nano) {
		t.Fatalf("legacy last_material_updated_at = %s, want %s", obs.Edition.Stories[0].LastMaterialUpdatedAt, t1.Format(time.RFC3339Nano))
	}

	// Now verify unmerge isolation: record cutoff at t3 when doc-modern is merged (absent),
	// then unmerge doc-modern (restoring live state="published"), and prove historical read
	// returns the recorded slot (absent) and an unrecorded historical slot returns unavailable!
	identMod, _ := publicationIdentityFor("paper-owner", "doc-modern")
	modObj, _ := og.GetObject(ctx, identMod.CanonicalID)
	var modMeta map[string]any
	_ = json.Unmarshal(modObj.Metadata, &modMeta)
	modMeta["state"] = "merged"
	rawMerged, _ := json.Marshal(modMeta)
	_, _ = store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawMerged), identMod.CanonicalID)

	recMerged, err := svc.ObservePaperEditionCutoff(ctx, t3, t1.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(recMerged.Edition.Stories) != 1 || recMerged.Edition.Stories[0].PublicationID != legV1.PublicationID {
		t.Fatalf("at merge cutoff t3 expected only legacy story, got %+v", recMerged.Edition.Stories)
	}
	if err := svc.RecordPaperObservation(recMerged); err != nil {
		t.Fatal(err)
	}

	// Unmerge restores live state="published" and wipes merge metadata.
	modMeta["state"] = "published"
	delete(modMeta, "merged_at")
	rawUnmerged, _ := json.Marshal(modMeta)
	_, _ = store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawUnmerged), identMod.CanonicalID)

	// Later at tLater: reading recorded t3 returns ONLY the recorded snapshot (doc-modern absent),
	// and attempting to observe an unrecorded historical slot returns explicit unavailable!
	svc.paperObsClock = func() time.Time { return tLater }
	readBack, err := svc.ReadPaperObservations(t3, t3.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(readBack.Records) != 1 || len(readBack.Records[0].Edition.Stories) != 1 {
		t.Fatalf("recorded slot altered after unmerge: %+v", readBack.Records)
	}
	unrecHist, err := svc.ObservePaperEditionCutoff(ctx, t3.Add(time.Hour), t3, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if unrecHist.Edition == nil || unrecHist.Edition.Status != PaperEditionUnavailable {
		t.Fatalf("unrecorded historical slot after unmerge must be unavailable, got %+v", unrecHist.Edition)
	}
}

// Storage concurrency: concurrent RecordPaperObservation and ReadPaperObservations
// must be race-free and produce zero corrupt-line anomalies.
func TestPaperObservationConcurrentAppendAndRead(t *testing.T) {
	svc, _, _ := newPaperObsFixture(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return base.Add(2 * time.Hour) }
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			GeneratedAt:   base,
			Actors:        &PaperGuestActorObligations{Due: 0},
			Runs:          map[string]int{"pending": 0},
		}, nil
	})

	done := make(chan error, 2)
	go func() {
		for i := 0; i < 20; i++ {
			slot := base.Add(time.Duration(i) * 5 * time.Minute)
			rec, err := svc.ObservePaperBacklogSample(ctx, slot)
			if err != nil {
				done <- err
				return
			}
			if err := svc.RecordPaperObservation(rec); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	go func() {
		for i := 0; i < 20; i++ {
			res, err := svc.ReadPaperObservations(base, base.Add(2*time.Hour), PaperObservationKindBacklogSample, 0)
			if err != nil {
				done <- err
				return
			}
			if len(res.Anomalies) > 0 {
				done <- fmt.Errorf("concurrent read saw anomalies: %v", res.Anomalies)
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// Structural Fix 1: Eliminate the 60s mutable-state loophole. Any unrecorded
// slot strictly before now (even 5s ago) MUST fail closed unavailable, while
// scheduled RunSlot honestly separates planned slot_clock from actual
// sample_clock (exact_as_of_slot=false when drift > 0, and unavailable when
// drift exceeds the live window).
func TestPaperObservationHonestSampleClockAndNo60sMutableLeakage(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	slot := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-drift", 1, "Harbor clock", "", structuredBody(t, "doc-drift", "Harbor clock", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-drift", tPub, tPub)

	// 1. Even 5 seconds after slot, direct ObservePaperEditionCutoff MUST fail closed
	// unavailable (mutable choir.publication state could have merged/unmerged/tombstoned).
	svc.paperObsClock = func() time.Time { return slot.Add(5 * time.Second) }
	past5s, err := svc.ObservePaperEditionCutoff(ctx, slot, slot.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatalf("5s past cutoff err: %v", err)
	}
	if past5s.Edition == nil || past5s.Edition.Status != PaperEditionUnavailable || past5s.Edition.UnavailableReason != "historical_unversioned_history_unavailable" {
		t.Fatalf("5s past cutoff must fail closed unavailable, got %+v", past5s.Edition)
	}
	if past5s.Edition.ExactAsOfSlot {
		t.Fatalf("unavailable edition must not claim exact_as_of_slot: %+v", past5s.Edition)
	}

	// 2. Scheduled RunSlot firing 3s after planned UTC boundary records BOTH
	// planned slot_clock and honest actual sample_clock (exact_as_of_slot=false,
	// backlog.observed_at=sample_clock, slot_drift_ms=3000).
	sampleAt := slot.Add(3 * time.Second)
	svc.paperObsClock = func() time.Time { return sampleAt }
	svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{
			ComputerID:    "computer-paper",
			ComputerState: "active",
			// Intentionally zero GeneratedAt to verify fallback refTime uses sampleAt, NOT slot!
			Actors: &PaperGuestActorObligations{
				Due: 1,
				Samples: []PaperGuestActorSample{
					{UpdateID: "u1", CreatedAt: slot.Add(-10 * time.Second)},
				},
			},
			Runs: map[string]int{"pending": 0},
		}, nil
	})
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	if err := sched.RunSlot(ctx, slot); err != nil {
		t.Fatalf("RunSlot drifted: %v", err)
	}
	qres, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var edRec, blRec *PaperObservationRecord
	for i := range qres.Records {
		r := &qres.Records[i]
		if r.Kind == PaperObservationKindEditionCutoff {
			edRec = r
		} else if r.Kind == PaperObservationKindBacklogSample {
			blRec = r
		}
	}
	if edRec == nil || blRec == nil {
		t.Fatalf("missing scheduled edition/backlog records: %+v", qres.Records)
	}
	if edRec.SlotClock != slot.Format(time.RFC3339) || edRec.SampleClock != sampleAt.Format(time.RFC3339Nano) || edRec.SlotDriftMS != 3000 {
		t.Fatalf("edition clock fields dishonest: slot=%s sample=%s drift=%d", edRec.SlotClock, edRec.SampleClock, edRec.SlotDriftMS)
	}
	if edRec.Edition == nil || edRec.Edition.Status != PaperEditionObserved || edRec.Edition.ExactAsOfSlot || edRec.Edition.SampleClock != sampleAt.Format(time.RFC3339Nano) || edRec.Edition.ClockNote != PaperEditionClockNoteLiveSample {
		t.Fatalf("drifted scheduled edition must honestly mark live sample clock and exact_as_of_slot=false: %+v", edRec.Edition)
	}
	// Backlog age relative to sampleAt (11:00:03 - 10:59:50 = 13000ms), NOT slot (10000ms)!
	if blRec.SampleClock != sampleAt.Format(time.RFC3339Nano) || blRec.Backlog.ObservedAt != sampleAt.Format(time.RFC3339Nano) {
		t.Fatalf("backlog sample clock dishonest: rec.SampleClock=%s backlog.ObservedAt=%s", blRec.SampleClock, blRec.Backlog.ObservedAt)
	}
	if blRec.Backlog.QueueWaitMS == nil || *blRec.Backlog.QueueWaitMS != 13000 {
		t.Fatalf("backlog wait computed against slot instead of sample_clock: got %v want 13000", blRec.Backlog.QueueWaitMS)
	}

	// 3. Scheduled RunSlot delayed >60s records unavailable edition (slot_drift_exceeds_live_window).
	lateSlot := slot.Add(time.Hour)
	svc.paperObsClock = func() time.Time { return lateSlot.Add(2 * time.Minute) }
	if err := sched.RunSlot(ctx, lateSlot); err != nil {
		t.Fatalf("RunSlot late: %v", err)
	}
	qLate, err := svc.ReadPaperObservations(lateSlot, lateSlot.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(qLate.Records) != 1 || qLate.Records[0].Edition == nil || qLate.Records[0].Edition.Status != PaperEditionUnavailable || qLate.Records[0].Edition.UnavailableReason != "slot_drift_exceeds_live_window" {
		t.Fatalf("excessive drift must emit unavailable/slot_drift_exceeds_live_window, got %+v", qLate.Records)
	}
}

// Structural Fix 2: collectPaperAvailabilityEvents must NEVER silently skip
// corrupt version metadata, missing manifests, or corrupt parent publications
// and falsely mark an interval observed + quiet_interval=true.
func TestPaperObservationIntervalEventsNeverSilentlySkipCorruptOrMissing(t *testing.T) {
	ctx := context.Background()
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windowStart := slot.Add(-time.Hour)

	// Subcase A: Corrupt JSON in choir.publication_version metadata inside interval.
	t.Run("corrupt_version_metadata", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-corrupt-ver", 1, "Good title", "", structuredBody(t, "doc-corrupt-ver", "Good title", "Body."))
		pubAt := slot.Add(-20 * time.Minute)
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, pubAt)
		setPublicationTimes(t, store, "paper-owner", "doc-corrupt-ver", pubAt, pubAt)

		vcid, err := publicationVersionCanonicalID("paper-owner", v1.PublicationVersionID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = '{corrupt-json' WHERE canonical_id = ?`, vcid); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err == nil && (rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.QuietInterval) {
			t.Fatalf("corrupt version metadata must fail closed (error or unavailable, never quiet observed), got err=%v edition=%+v", err, rec.Edition)
		}
	})

	// Subcase B: Missing manifest on an interval version of an off-top-60 or live Autopaper story.
	t.Run("missing_manifest_on_interval_version", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-no-manifest", 1, "Initial", "", structuredBody(t, "doc-no-manifest", "Initial", "Body text one."))
		v2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-no-manifest", 2, "Initial", "", structuredBody(t, "doc-no-manifest", "Initial", "Body text two."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, slot.Add(-3*time.Hour))
		setVersionPublishedAt(t, store, "paper-owner", v2.PublicationVersionID, slot.Add(-15*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-no-manifest", slot.Add(-3*time.Hour), slot.Add(-3*time.Hour))

		// Delete the has_manifest edge for v2 so interval event collection hits a missing manifest.
		v2cid, err := publicationVersionCanonicalID("paper-owner", v2.PublicationVersionID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, v2cid); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err == nil && (rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.QuietInterval) {
			t.Fatalf("missing manifest must fail closed (error or unavailable, never quiet observed), got err=%v edition=%+v", err, rec.Edition)
		}
	})

	// Subcase C: Corrupt choir.publication metadata on parent of an interval version.
	t.Run("corrupt_parent_publication_metadata", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-corrupt-pub", 1, "Pub title", "", structuredBody(t, "doc-corrupt-pub", "Pub title", "Body."))
		pubAt := slot.Add(-10 * time.Minute)
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, pubAt)
		setPublicationTimes(t, store, "paper-owner", "doc-corrupt-pub", pubAt, pubAt)

		ident, err := publicationIdentityFor("paper-owner", "doc-corrupt-pub")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = '{not-json' WHERE canonical_id = ?`, ident.CanonicalID); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatalf("corrupt parent metadata returned unexpected err: %v", err)
		}
		if rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.QuietInterval {
			t.Fatalf("corrupt parent metadata must return unavailable (never quiet observed), got %+v", rec.Edition)
		}
	})
}

// Structural Fix 3: Truncated actors MUST null ALL actor counts and ages
// INCLUDING when due > 0; sample truncation (< due+deferred) must null due
// wait; and guest obligationsScanCap (1000) on runs and open_work_items must
// withhold exactness and null capped counts/ages.
func TestPaperObservationBacklogTruncatedActorsDueGTZeroAndGuestCap1000(t *testing.T) {
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// 1. actors.truncated == true WITH due > 0 and valid due samples:
	// MUST null ActorDue, ActorDeferred, ActorOldestDueWaitMS, QueueDepth, QueueWaitMS!
	obsTruncDuePos := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors: &PaperGuestActorObligations{
			Due:       5,
			Deferred:  995,
			Truncated: true,
			Samples: []PaperGuestActorSample{
				{UpdateID: "u1", CreatedAt: slot.Add(-2 * time.Minute)},
			},
			InFlight: []PaperGuestInFlight{
				{AgentID: "texture:a", StartedAt: slot.Add(-10 * time.Second)},
			},
		},
		Wakes: PaperGuestWakeObligations{Unprojected: 0},
		Runs:  map[string]int{"pending": 0},
	})
	if obsTruncDuePos.Status != PaperBacklogPartial || !obsTruncDuePos.ActorTruncated || obsTruncDuePos.QueueWaitExact {
		t.Fatalf("truncated actors with due>0 must be partial/inexact: %+v", obsTruncDuePos)
	}
	if obsTruncDuePos.ActorDue != nil || obsTruncDuePos.ActorDeferred != nil || obsTruncDuePos.ActorOldestDueWaitMS != nil {
		t.Fatalf("truncated actors with due>0 must null ActorDue/ActorDeferred/ActorOldestDueWaitMS: %+v", obsTruncDuePos)
	}
	if obsTruncDuePos.QueueDepth != nil || obsTruncDuePos.QueueWaitMS != nil {
		t.Fatalf("truncated actors with due>0 must null QueueDepth/QueueWaitMS: %+v", obsTruncDuePos)
	}

	// 2. actors.truncated == false, due=2, deferred=25, only 20 samples returned
	// (even though sample #1 is due, sample #21 could have an earlier effective due time!):
	obsSampleCap := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors: &PaperGuestActorObligations{
			Due:       2,
			Deferred:  25,
			Truncated: false,
			Samples: []PaperGuestActorSample{
				{UpdateID: "u1", CreatedAt: slot.Add(-5 * time.Minute), NotBefore: slot.Add(-1 * time.Minute)},
			},
		},
		Wakes: PaperGuestWakeObligations{Unprojected: 0},
		Runs:  map[string]int{"pending": 0},
	})
	if obsSampleCap.Status != PaperBacklogPartial || !obsSampleCap.ActorSamplesTruncated || obsSampleCap.QueueWaitExact {
		t.Fatalf("truncated samples must be partial/inexact: %+v", obsSampleCap)
	}
	if obsSampleCap.ActorOldestDueWaitMS != nil || obsSampleCap.QueueWaitMS != nil {
		t.Fatalf("truncated samples must null ActorOldestDueWaitMS and QueueWaitMS: %+v", obsSampleCap)
	}
	if obsSampleCap.ActorDue == nil || *obsSampleCap.ActorDue != 2 || obsSampleCap.QueueDepth == nil || *obsSampleCap.QueueDepth != 2 {
		t.Fatalf("exact non-truncated counts should remain preserved when only samples are capped: %+v", obsSampleCap)
	}

	// 3. Guest runs cap (1000): 999 is exact; 1000 withholds exactness and nulls runs/depth/wait.
	obsRuns999 := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Wakes:         PaperGuestWakeObligations{Unprojected: 0},
		Runs:          map[string]int{"pending": 10, "running": 989},
		OldestRun:     map[string]time.Time{"pending": slot.Add(-30 * time.Second)},
	})
	if obsRuns999.Status != PaperBacklogObserved || obsRuns999.RunsTruncated || !obsRuns999.QueueWaitExact || obsRuns999.QueueDepth == nil || *obsRuns999.QueueDepth != 10 {
		t.Fatalf("runs=999 should remain exact observed: %+v", obsRuns999)
	}
	obsRuns1000 := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:    "computer-paper",
		ComputerState: "active",
		GeneratedAt:   slot,
		Actors:        &PaperGuestActorObligations{Due: 0},
		Wakes:         PaperGuestWakeObligations{Unprojected: 0},
		Runs:          map[string]int{"pending": 10, "running": 990},
		OldestRun:     map[string]time.Time{"pending": slot.Add(-30 * time.Second)},
	})
	if obsRuns1000.Status != PaperBacklogPartial || !obsRuns1000.RunsTruncated || obsRuns1000.QueueWaitExact {
		t.Fatalf("runs=1000 must withhold exactness: %+v", obsRuns1000)
	}
	if obsRuns1000.RunsPending != nil || obsRuns1000.RunsRunning != nil || obsRuns1000.RunsPassivated != nil || obsRuns1000.RunsOldestPendingAgeMS != nil || obsRuns1000.QueueDepth != nil || obsRuns1000.QueueWaitMS != nil {
		t.Fatalf("runs=1000 must null runs counts/ages and aggregate depth/wait: %+v", obsRuns1000)
	}

	// 4. Guest open_work_items cap (1000): 999 is exact; 1000 withholds exactness and nulls open work.
	obsWork999 := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:     "computer-paper",
		ComputerState:  "active",
		GeneratedAt:    slot,
		Actors:         &PaperGuestActorObligations{Due: 0},
		Wakes:          PaperGuestWakeObligations{Unprojected: 0},
		Runs:           map[string]int{"pending": 0},
		OpenWorkItems:  999,
		OldestWorkItem: slot.Add(-45 * time.Second),
	})
	if obsWork999.Status != PaperBacklogObserved || obsWork999.OpenWorkItemsTruncated || !obsWork999.QueueWaitExact {
		t.Fatalf("open_work_items=999 should remain exact observed: %+v", obsWork999)
	}
	obsWork1000 := derivePaperBacklogObservation(slot, "computer-paper", PaperGuestObligations{
		ComputerID:     "computer-paper",
		ComputerState:  "active",
		GeneratedAt:    slot,
		Actors:         &PaperGuestActorObligations{Due: 0},
		Wakes:          PaperGuestWakeObligations{Unprojected: 0},
		Runs:           map[string]int{"pending": 0},
		OpenWorkItems:  1000,
		OldestWorkItem: slot.Add(-45 * time.Second),
	})
	if obsWork1000.Status != PaperBacklogPartial || !obsWork1000.OpenWorkItemsTruncated || obsWork1000.QueueWaitExact {
		t.Fatalf("open_work_items=1000 must withhold exactness: %+v", obsWork1000)
	}
	if obsWork1000.OpenWorkItems != nil || obsWork1000.OpenWorkOldestAgeMS != nil {
		t.Fatalf("open_work_items=1000 must null open work count and age: %+v", obsWork1000)
	}
}

// Structural Fix 4: Prove exact selector parity against real
// ListFrontStories + frontRowOf + frontrank.RankScored (modern, minor, legacy,
// custom front_updated_at, scores overlay, private/owner/opinion/merged
// exclusions) AND exact wire/auth parity against server.AuthenticatedOwner +
// agentcore.obligationsResponse JSON + vmctl lookup.
func TestPaperObservationSelectorParityAndWireContract(t *testing.T) {
	svc, store, artifacts := newPaperObsFixture(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	prose := strings.Repeat("Detailed reporting on coastal transit capacity and regional budgets across cities. ", 12)

	// 1. Modern story with minor update (holds front_updated_at).
	mV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-mod", 1, "Modern transit", "", structuredBody(t, "doc-par-mod", "Modern transit", prose))
	mV2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-mod", 2, "Modern transit", "", structuredBody(t, "doc-par-mod", "Modern transit", prose+"Minor note."))
	setVersionPublishedAt(t, store, "paper-owner", mV1.PublicationVersionID, now.Add(-90*time.Minute))
	setVersionPublishedAt(t, store, "paper-owner", mV2.PublicationVersionID, now.Add(-10*time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-par-mod", now.Add(-90*time.Minute), now.Add(-90*time.Minute))

	// 2. Legacy story without front_updated_at (falls back to latest version published_at).
	lV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-leg", 1, "Legacy ferry", "", structuredBody(t, "doc-par-leg", "Legacy ferry", prose))
	lV2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-leg", 2, "Legacy ferry", "", structuredBody(t, "doc-par-leg", "Legacy ferry", prose+"Typo fix."))
	setVersionPublishedAt(t, store, "paper-owner", lV1.PublicationVersionID, now.Add(-120*time.Minute))
	setVersionPublishedAt(t, store, "paper-owner", lV2.PublicationVersionID, now.Add(-20*time.Minute))
	identLeg, _ := publicationIdentityFor("paper-owner", "doc-par-leg")
	og := NewObjectGraphStore(store)
	legObj, _ := og.GetObject(ctx, identLeg.CanonicalID)
	var legMeta map[string]any
	_ = json.Unmarshal(legObj.Metadata, &legMeta)
	delete(legMeta, "front_updated_at")
	rawLeg, _ := json.Marshal(legMeta)
	_, _ = store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
		string(rawLeg), now.Add(-120*time.Minute), now.Add(-20*time.Minute), identLeg.CanonicalID)

	// 3. Story with explicit meta.FrontUpdatedAt distinct from v1 published_at.
	cV1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-custom", 1, "Custom manifest title", "", structuredBody(t, "doc-par-custom", "Custom manifest title", prose))
	setVersionPublishedAt(t, store, "paper-owner", cV1.PublicationVersionID, now.Add(-80*time.Minute))
	customFrontAt := now.Add(-30 * time.Minute)
	setPublicationTimes(t, store, "paper-owner", "doc-par-custom", customFrontAt, customFrontAt)

	// 4. Exclusions that ListFrontStories drops: owner-mode, opinion-mode, private, merged, other owner.
	_ = publishAs(t, svc, "paper-owner", PublishModeOwner, "doc-par-owner", 1, "Owner note", "", structuredBody(t, "doc-par-owner", "Owner note", prose))
	if _, err := svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      "doc-par-opinion",
		SourceRevisionID: "doc-par-opinion-rev-1",
		RevisionNumber:   1,
		Title:            "Op-ed piece",
		BodyDoc:          structuredBody(t, "doc-par-opinion", "Op-ed piece", prose),
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeOpinion,
		AuthorLabel:      "columnist",
	}); err != nil {
		t.Fatalf("publish opinion piece: %v", err)
	}
	_ = publishAs(t, svc, "other-owner", PublishModeAuto, "doc-par-other", 1, "Other owner", "", structuredBody(t, "doc-par-other", "Other owner", prose))
	priv, err := svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      "doc-par-priv",
		SourceRevisionID: "doc-par-priv-rev-1",
		RevisionNumber:   1,
		Title:            "Private story",
		BodyDoc:          structuredBody(t, "doc-par-priv", "Private story", prose),
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeAuto,
		AccessPolicy:     json.RawMessage(`{"visibility":"private"}`),
	})
	if err != nil {
		t.Fatalf("publish private story: %v", err)
	}
	setVersionPublishedAt(t, store, "paper-owner", priv.PublicationVersionID, now.Add(-40*time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-par-priv", now.Add(-40*time.Minute), now.Add(-40*time.Minute))
	mergedPub := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-par-merged", 1, "Merged dup", "", structuredBody(t, "doc-par-merged", "Merged dup", prose))
	setVersionPublishedAt(t, store, "paper-owner", mergedPub.PublicationVersionID, now.Add(-50*time.Minute))
	setPublicationTimes(t, store, "paper-owner", "doc-par-merged", now.Add(-50*time.Minute), now.Add(-50*time.Minute))
	identMerged, _ := publicationIdentityFor("paper-owner", "doc-par-merged")
	mObjPub, _ := og.GetObject(ctx, identMerged.CanonicalID)
	var mPubMeta map[string]any
	_ = json.Unmarshal(mObjPub.Metadata, &mPubMeta)
	mPubMeta["state"] = "merged"
	rawMP, _ := json.Marshal(mPubMeta)
	_, _ = store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawMP), identMerged.CanonicalID)

	// Attach a live scores.json overlay (scored_at == now - 5m, valid under ListFrontStories and snapshotAt).
	scoreAt := now.Add(-5 * time.Minute)
	scoresPath := filepath.Join(artifacts, "scores-parity.json")
	scoresPayload := map[string]any{
		"version":   1,
		"scored_at": scoreAt.Format(time.RFC3339),
		"scores": map[string]any{
			mV1.PublicationID: map[string]any{"revision": 2, "prominence": 0.90, "section": "world", "scored_at": scoreAt.Format(time.RFC3339)},
			lV1.PublicationID: map[string]any{"revision": 2, "prominence": 0.40, "section": "business", "scored_at": scoreAt.Format(time.RFC3339)},
			cV1.PublicationID: map[string]any{"revision": 1, "prominence": 0.75, "promo": true, "section": "tech_ai", "scored_at": scoreAt.Format(time.RFC3339)},
		},
	}
	rawScores, _ := json.Marshal(scoresPayload)
	if err := os.WriteFile(scoresPath, rawScores, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(scoresPath, scoreAt, scoreAt); err != nil {
		t.Fatal(err)
	}
	svc.SetFrontImportancePath(scoresPath)

	// Run real ListFrontStories + frontRowOf + frontrank.RankScored (exact production selector!).
	frontPage, err := svc.ListFrontStories(ctx, frontRenderCanonicalLimit, "")
	if err != nil {
		t.Fatalf("ListFrontStories: %v", err)
	}
	realRows := make([]frontrank.Row, 0, len(frontPage.Stories))
	frontByID := map[string]FrontStory{}
	for _, st := range frontPage.Stories {
		realRows = append(realRows, frontRowOf(st))
		frontByID[st.PublicationID] = st
	}
	realScored := frontrank.RankScored(realRows)

	// Run our fixed-clock observation at exact now.
	svc.paperObsClock = func() time.Time { return now }
	obs, err := svc.ObservePaperEditionCutoff(ctx, now, now.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatalf("ObservePaperEditionCutoff: %v", err)
	}
	if obs.Edition == nil || obs.Edition.Status != PaperEditionObserved || !obs.Edition.ExactAsOfSlot {
		t.Fatalf("edition = %+v, want exact observed", obs.Edition)
	}
	if len(obs.Edition.Stories) != len(realScored) || len(realScored) != 3 {
		t.Fatalf("selector parity count mismatch: obs=%d real=%d (want 3)", len(obs.Edition.Stories), len(realScored))
	}
	for i, want := range realScored {
		got := obs.Edition.Stories[i]
		fs := frontByID[want.Row.PublicationID]
		if got.PublicationID != want.Row.PublicationID || got.Rank != i+1 || got.Demoted != want.Demoted {
			t.Fatalf("rank %d mismatch: got=%+v want=%+v", i+1, got, want)
		}
		if got.FrontUpdatedAt != fs.UpdatedAt.UTC().Format(time.RFC3339Nano) {
			t.Fatalf("rank %d FrontUpdatedAt=%s != FrontStory.UpdatedAt=%s", i+1, got.FrontUpdatedAt, fs.UpdatedAt.UTC().Format(time.RFC3339Nano))
		}
		if got.Title != fs.Title || got.RouteBare != fs.Route.Bare || got.RoutePermalink != fs.Route.Permalink || got.VersionCount != fs.VersionCount || got.LatestRevision != fs.LatestRevision || got.Section != fs.Section || got.Promo != fs.Promo {
			t.Fatalf("rank %d field parity mismatch: got=%+v front=%+v", i+1, got, fs)
		}
	}

	// Wire contract proof: NewHostPaperObligationsReader against vmctl lookup
	// + real server.AuthenticatedOwner + exact agentcore.obligationsResponse JSON.
	t.Setenv(server.EnvGuestTrustLoopback, "1")
	var vmPath string
	var vmInternal bool
	var guestAuthUser string
	guestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/runtime/obligations" || r.Method != http.MethodGet {
			t.Errorf("unexpected guest call: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		owner, aerr := server.AuthenticatedOwner(r)
		if aerr != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		guestAuthUser = owner
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id":  "computer-wire-1",
			"generated_at": now.Format(time.RFC3339),
			"restart":      map[string]any{"kind": "planned", "reason": "deploy_refresh"},
			"wakes": map[string]any{
				"unprojected":           2,
				"retrying":              1,
				"oldest_unprojected_at": now.Add(-40 * time.Second).Format(time.RFC3339),
				"exhausted":             0,
			},
			"runs":          map[string]int{"pending": 3, "running": 1, "passivated": 0},
			"oldest_run_at": map[string]string{"pending": now.Add(-25 * time.Second).Format(time.RFC3339)},
			"open_work_items": map[string]any{
				"count":     1000, // exact guest obligationsScanCap -> must withhold exactness!
				"oldest_at": now.Add(-90 * time.Second).Format(time.RFC3339),
			},
			"actors": map[string]any{
				"due":                   1,
				"deferred":              0,
				"max_defer_count":       0,
				"oldest_unprocessed_at": now.Add(-15 * time.Second).Format(time.RFC3339),
				"truncated":             false,
				"samples": []map[string]any{
					{"update_id": "u1", "to_agent_id": "texture:1", "kind": "source_update", "created_at": now.Add(-15 * time.Second).Format(time.RFC3339), "defer_count": 0, "attempts": 1},
				},
				"in_flight": []map[string]any{
					{"agent_id": "texture:1", "started_at": now.Add(-12 * time.Second).Format(time.RFC3339), "age_seconds": 12},
				},
			},
			"selfdev":        map[string]any{"open": 0, "busy": 0, "stalled": 0},
			"provider_waits": []any{},
		})
	}))
	defer guestSrv.Close()

	vmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vmPath = r.URL.Path + "?" + r.URL.RawQuery
		vmInternal = trustedInternalCaller(r)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"computer_id":  "computer-wire-1",
			"user_id":      "paper-owner",
			"vm_id":        "vm-wire-1",
			"state":        "active",
			"computer_url": guestSrv.URL,
		})
	}))
	defer vmSrv.Close()

	reader := NewHostPaperObligationsReader(vmctl.NewClient(vmSrv.URL), "computer-wire-1")
	gotWire, err := reader(ctx)
	if err != nil {
		t.Fatalf("wire reader err: %v", err)
	}
	if !strings.HasPrefix(vmPath, "/internal/vmctl/lookup?") || !strings.Contains(vmPath, "computer_id=computer-wire-1") || !vmInternal {
		t.Fatalf("unexpected vmctl lookup wire call: path=%q internal=%v", vmPath, vmInternal)
	}
	if guestAuthUser != "paper-owner" {
		t.Fatalf("guest AuthenticatedOwner = %q, want paper-owner", guestAuthUser)
	}
	bl := derivePaperBacklogObservation(now, "computer-wire-1", gotWire)
	if bl.Status != PaperBacklogPartial || !bl.OpenWorkItemsTruncated || bl.OpenWorkItems != nil || bl.QueueWaitExact {
		t.Fatalf("wire cap-1000 open_work_items must withhold exactness: %+v", bl)
	}
	if bl.QueueDepth == nil || *bl.QueueDepth != 6 || bl.QueueWaitMS == nil || *bl.QueueWaitMS != 40000 {
		t.Fatalf("wire wakes+runs+actors depth/wait wrong: depth=%v wait=%v (%+v)", bl.QueueDepth, bl.QueueWaitMS, bl)
	}
}

// Structural Fix (post-98acbe2d62): Snapshot-first acquisition and honest
// post-delay edition clock separate from backlog clock. Covers:
//  1. Delayed guest HTTP crossing 60s drift threshold must withhold edition
//     (slot_drift_exceeds_live_window), never evade drift check.
//  2. Mutable publication changes (merge + publish) while guest is blocked
//     must NOT be stamped with pre-delay slot clock or exact_as_of_slot=true;
//     edition carries its own post-delay snapshot acquisition clock distinct
//     from backlog clock.
//  3. PostgreSQL REPEATABLE READ READ ONLY snapshot is pinned by an actual
//     table query before reading snapAfter, isolating post-pin mutations.
func TestPaperObservationRunSlotDelayedGuestDriftAndBlockedMutations(t *testing.T) {
	ctx := context.Background()

	t.Run("delayed_guest_crosses_drift_threshold", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-delay-drift", 1, "Pre-slot story", "", structuredBody(t, "doc-delay-drift", "Pre-slot story", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, slot.Add(-30*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-delay-drift", slot.Add(-30*time.Minute), slot.Add(-30*time.Minute))

		cur := slot
		svc.paperObsClock = func() time.Time { return cur }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			// Guest HTTP stalls for 65s, crossing the 60s live drift window!
			cur = slot.Add(65 * time.Second)
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, slot); err != nil {
			t.Fatalf("RunSlot delayed guest: %v", err)
		}
		qres, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var blRec, edRec *PaperObservationRecord
		for i := range qres.Records {
			switch qres.Records[i].Kind {
			case PaperObservationKindBacklogSample:
				blRec = &qres.Records[i]
			case PaperObservationKindEditionCutoff:
				edRec = &qres.Records[i]
			}
		}
		if blRec == nil || edRec == nil {
			t.Fatalf("missing records: %+v", qres.Records)
		}
		wantDelayed := slot.Add(65 * time.Second).Format(time.RFC3339Nano)
		if blRec.SampleClock != wantDelayed || blRec.Backlog.ObservedAt != wantDelayed || blRec.SlotDriftMS != 65000 {
			t.Fatalf("backlog must reflect post-delay clock %s, got sample=%s obs=%s drift=%d", wantDelayed, blRec.SampleClock, blRec.Backlog.ObservedAt, blRec.SlotDriftMS)
		}
		if edRec.Backlog != nil {
			t.Error("missed edition includes delayed backlog")
		}
		if edRec.Edition == nil || edRec.Edition.Status != PaperEditionUnavailable || edRec.Edition.UnavailableReason != "slot_drift_exceeds_live_window" {
			t.Fatalf("delayed guest crossing 60s MUST withhold edition, got %+v", edRec.Edition)
		}
		if edRec.Edition.ExactAsOfSlot || edRec.SampleClock != wantDelayed || edRec.SlotDriftMS != 65000 {
			t.Fatalf("withheld edition must carry honest post-delay clock/drift: sample=%s drift=%d exact=%v", edRec.SampleClock, edRec.SlotDriftMS, edRec.Edition.ExactAsOfSlot)
		}
	})

	t.Run("mutations_while_guest_blocked_and_distinct_edition_clock", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		vA := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-blocked-a", 1, "Story A", "", structuredBody(t, "doc-blocked-a", "Story A", "Body A."))
		setVersionPublishedAt(t, store, "paper-owner", vA.PublicationVersionID, slot.Add(-30*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-blocked-a", slot.Add(-30*time.Minute), slot.Add(-30*time.Minute))

		cur := slot
		guestDone := false
		svc.paperObsClock = func() time.Time { return cur }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			// While guest HTTP is blocked for 4s: Story A is merged and Story B publishes at slot+3s!
			og := NewObjectGraphStore(store)
			identA, _ := publicationIdentityFor("paper-owner", "doc-blocked-a")
			objA, _ := og.GetObject(ctx, identA.CanonicalID)
			var metaA map[string]any
			_ = json.Unmarshal(objA.Metadata, &metaA)
			metaA["state"] = "merged"
			rawA, _ := json.Marshal(metaA)
			_, _ = store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawA), identA.CanonicalID)

			vB := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-blocked-b", 1, "Story B", "", structuredBody(t, "doc-blocked-b", "Story B", "Body B."))
			tB := slot.Add(3 * time.Second)
			setVersionPublishedAt(t, store, "paper-owner", vB.PublicationVersionID, tB)
			setPublicationTimes(t, store, "paper-owner", "doc-blocked-b", tB, tB)

			cur = slot.Add(4 * time.Second)
			guestDone = true
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		// Simulate 150ms elapsed between backlog completion (fsync + prev lookup + DB pool wait)
		// and actual edition snapshot acquisition.
		svc.paperObsBeforeSnapshotPin = func() {
			if guestDone {
				cur = slot.Add(4*time.Second + 150*time.Millisecond)
			}
		}
		// Prove MVCC snapshot isolation: after the REPEATABLE READ snapshot is pinned,
		// publish Story C on another connection — it MUST NOT leak into this edition!
		svc.paperObsAfterSnapshotPin = func() {
			vC := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-post-pin-c", 1, "Story C post-pin", "", structuredBody(t, "doc-post-pin-c", "Story C post-pin", "Body C."))
			tC := slot.Add(2 * time.Second) // timestamp even <= editionSampleClock, committed AFTER snapshot pin!
			setVersionPublishedAt(t, store, "paper-owner", vC.PublicationVersionID, tC)
			setPublicationTimes(t, store, "paper-owner", "doc-post-pin-c", tC, tC)
		}

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, slot); err != nil {
			t.Fatalf("RunSlot blocked mutations: %v", err)
		}
		qres, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var blRec, edRec *PaperObservationRecord
		for i := range qres.Records {
			switch qres.Records[i].Kind {
			case PaperObservationKindBacklogSample:
				blRec = &qres.Records[i]
			case PaperObservationKindEditionCutoff:
				edRec = &qres.Records[i]
			}
		}
		if blRec == nil || edRec == nil || edRec.Edition == nil {
			t.Fatalf("missing records: %+v", qres.Records)
		}
		wantBacklogClock := slot.Add(4 * time.Second).Format(time.RFC3339Nano)
		wantEditionClock := slot.Add(4*time.Second + 150*time.Millisecond).Format(time.RFC3339Nano)
		if blRec.SampleClock != wantBacklogClock || blRec.SlotDriftMS != 4000 {
			t.Fatalf("backlog clock = %s (drift %d), want %s (4000)", blRec.SampleClock, blRec.SlotDriftMS, wantBacklogClock)
		}
		if edRec.SampleClock != wantEditionClock || edRec.Edition.SampleClock != wantEditionClock || edRec.SlotDriftMS != 4150 {
			t.Fatalf("edition clock must be distinct post-pin acquisition clock %s (drift 4150), got rec=%s ed=%s drift=%d",
				wantEditionClock, edRec.SampleClock, edRec.Edition.SampleClock, edRec.SlotDriftMS)
		}
		if edRec.Backlog == nil || edRec.Backlog.ObservedAt != wantBacklogClock {
			t.Fatalf("embedded backlog must keep its own observed_at=%s, got %+v", wantBacklogClock, edRec.Backlog)
		}
		if edRec.Edition.Status != PaperEditionObserved || edRec.Edition.ExactAsOfSlot || edRec.Edition.ClockNote != PaperEditionClockNoteLiveSample {
			t.Fatalf("post-delay edition must not claim exact_as_of_slot=true: %+v", edRec.Edition)
		}
		// Consistent 12:00:04.150Z snapshot: Story B present (and in events), merged Story A absent, post-pin Story C absent!
		if len(edRec.Edition.Stories) != 1 || edRec.Edition.Stories[0].SourceDocID != "doc-blocked-b" {
			t.Fatalf("expected only doc-blocked-b in consistent snapshot (no merged A, no post-pin C), got %+v", edRec.Edition.Stories)
		}
		foundBEvent := false
		for _, ev := range edRec.Edition.AvailabilityEvents {
			if ev.SourceDocID == "doc-post-pin-c" {
				t.Fatalf("post-pin Story C leaked into availability_events: %+v", edRec.Edition.AvailabilityEvents)
			}
			if ev.SourceDocID == "doc-blocked-b" {
				foundBEvent = true
			}
		}
		if !foundBEvent {
			t.Fatalf("doc-blocked-b missing from availability_events in (windowStart, editionSampleClock]: %+v", edRec.Edition.AvailabilityEvents)
		}
	})
}

// Structural Fix (post-98acbe2d62): Subsecond interval handoff across
// scheduler restart, fractional SlotClock/WindowStart ledger serialization &
// chronological sorting (not ASCII '.' < 'Z'), and non-zero acquisition bracket
// refusing exact_as_of_slot=true.
func TestPaperObservationSubsecondIntervalHandoffAndFractionalLedger(t *testing.T) {
	ctx := context.Background()

	t.Run("subsecond_interval_handoff_across_restart", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		slot1 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
		slot2 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		sample1 := slot1.Add(400 * time.Millisecond) // 11:00:00.4Z
		sample2 := slot2.Add(200 * time.Millisecond) // 12:00:00.2Z

		// E1 published at 11:00:00.250Z (inside slot1's (10:00:00Z, 11:00:00.400Z]).
		e1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-sub-1", 1, "Subsecond E1", "", structuredBody(t, "doc-sub-1", "Subsecond E1", "Body 1."))
		tE1 := slot1.Add(250 * time.Millisecond)
		setVersionPublishedAt(t, store, "paper-owner", e1.PublicationVersionID, tE1)
		setPublicationTimes(t, store, "paper-owner", "doc-sub-1", tE1, tE1)

		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		svc.paperObsClock = func() time.Time { return sample1 }
		sched1 := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched1.RunSlot(ctx, slot1); err != nil {
			t.Fatalf("RunSlot slot1: %v", err)
		}

		// E2 published at 11:00:00.650Z (same whole second as sample1, AFTER 11:00:00.400Z!).
		e2 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-sub-2", 1, "Subsecond E2", "", structuredBody(t, "doc-sub-2", "Subsecond E2", "Body 2."))
		tE2 := slot1.Add(650 * time.Millisecond)
		setVersionPublishedAt(t, store, "paper-owner", e2.PublicationVersionID, tE2)
		setPublicationTimes(t, store, "paper-owner", "doc-sub-2", tE2, tE2)

		// Restart scheduler so prevSample MUST be reloaded from the JSONL ledger!
		svc.paperObsClock = func() time.Time { return sample2 }
		sched2 := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched2.RunSlot(ctx, slot2); err != nil {
			t.Fatalf("RunSlot slot2: %v", err)
		}

		qres, err := svc.ReadPaperObservations(slot1, slot2.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(qres.Records) != 2 {
			t.Fatalf("expected 2 edition cutoffs, got %d", len(qres.Records))
		}
		ed1, ed2 := qres.Records[0], qres.Records[1]
		if ed1.Edition.SampleClock != sample1.Format(time.RFC3339Nano) {
			t.Fatalf("ed1 sample_clock = %q, want %q", ed1.Edition.SampleClock, sample1.Format(time.RFC3339Nano))
		}
		if len(ed1.Edition.AvailabilityEvents) != 1 || ed1.Edition.AvailabilityEvents[0].PublicationVersionID != e1.PublicationVersionID {
			t.Fatalf("ed1 events = %+v, want only E1", ed1.Edition.AvailabilityEvents)
		}
		// Critical: WindowStart of ed2 MUST preserve fractional seconds (11:00:00.4Z, NOT 11:00:00Z)!
		if ed2.WindowStart != sample1.Format(time.RFC3339Nano) {
			t.Fatalf("ed2 WindowStart truncated fractional precision: got %q, want %q", ed2.WindowStart, sample1.Format(time.RFC3339Nano))
		}
		if len(ed2.Edition.AvailabilityEvents) != 1 || ed2.Edition.AvailabilityEvents[0].PublicationVersionID != e2.PublicationVersionID {
			t.Fatalf("ed2 events = %+v, want only E2 (E1 must not be duplicated and E2 must not be dropped)", ed2.Edition.AvailabilityEvents)
		}
	})

	t.Run("fractional_slot_chronological_sort_and_nonzero_bracket_refusal", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		half := base.Add(500 * time.Millisecond)

		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-frac-sort", 1, "Frac story", "", structuredBody(t, "doc-frac-sort", "Frac story", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, base.Add(-10*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-frac-sort", base.Add(-10*time.Minute), base.Add(-10*time.Minute))

		// Record 12:00:00.5Z BEFORE 12:00:00Z, then verify ReadPaperObservations sorts chronologically!
		svc.paperObsClock = func() time.Time { return half }
		recHalf, err := svc.ObservePaperEditionCutoff(ctx, half, half.Add(-time.Hour), "", false)
		if err != nil {
			t.Fatal(err)
		}
		if recHalf.SlotClock != half.Format(time.RFC3339Nano) {
			t.Fatalf("fractional SlotClock truncated: got %q want %q", recHalf.SlotClock, half.Format(time.RFC3339Nano))
		}
		if err := svc.RecordPaperObservation(recHalf); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return base }
		recWhole, err := svc.ObservePaperEditionCutoff(ctx, base, base.Add(-time.Hour), "", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordPaperObservation(recWhole); err != nil {
			t.Fatal(err)
		}

		// Read back across [base, base+1s): chronological order MUST be base (12:00:00Z) then half (12:00:00.5Z)!
		svc.paperObsClock = func() time.Time { return base.Add(time.Second) }
		res, err := svc.ReadPaperObservations(base, base.Add(time.Second), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Records) != 2 {
			t.Fatalf("expected 2 distinct records (whole + .5s), got %d: %+v", len(res.Records), res.Records)
		}
		if res.Records[0].SlotClock != base.Format(time.RFC3339Nano) || res.Records[1].SlotClock != half.Format(time.RFC3339Nano) {
			t.Fatalf("chronological sort broken (ASCII '.'<'Z' bug): got [%s, %s]", res.Records[0].SlotClock, res.Records[1].SlotClock)
		}

		// Non-zero acquisition bracket: clock advances 1ms during snapshot pin -> ObservePaperEditionCutoff MUST fail closed!
		calls := 0
		svc.paperObsClock = func() time.Time {
			calls++
			if calls == 1 {
				return base // snapBefore == slot
			}
			return base.Add(time.Millisecond) // snapAfter == slot + 1ms!
		}
		bracketed, err := svc.ObservePaperEditionCutoff(ctx, base, base.Add(-time.Hour), "", false)
		if err != nil {
			t.Fatalf("bracketed cutoff err: %v", err)
		}
		if bracketed.Edition == nil || bracketed.Edition.Status != PaperEditionUnavailable || bracketed.Edition.ExactAsOfSlot {
			t.Fatalf("non-zero acquisition bracket (snapAfter > slot) must fail closed unavailable: %+v", bracketed.Edition)
		}
	})
}

// Independent review findings on 98acbe2d62:
//  1. Immutable interval versions whose parent publication was later merged
//     must NOT silently disappear or turn the interval quiet.
//  2. Immutable interval versions whose parent publication was later tombstoned
//     or put into an unestablished non-published/non-merged state must fail
//     closed as edition.status="unavailable" (never quiet observed).
//  3. updated_at skewed >1s before window_start or after sample_clock must NOT
//     hide a version whose metadata.published_at is inside (window_start, sample_clock].
//  4. Legacy FrontUpdatedAt fallback must match publication_front.go:672-677
//     exactly (falling back to pub.UpdatedAt when both front_updated_at and
//     version published_at are missing/invalid, even when version created_at differs).
func TestPaperObservationIntervalEligibilitySkewAndFrontFallbackParity(t *testing.T) {
	ctx := context.Background()
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windowStart := slot.Add(-time.Hour)

	t.Run("merged_interval_version_preserved_not_quiet", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-int-merged", 1, "Duplicate published then merged", "", structuredBody(t, "doc-int-merged", "Duplicate published then merged", "Body."))
		pubAt := slot.Add(-40 * time.Minute)
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, pubAt)
		setPublicationTimes(t, store, "paper-owner", "doc-int-merged", pubAt, pubAt)

		// Merge parent publication within the same hour.
		ident, _ := publicationIdentityFor("paper-owner", "doc-int-merged")
		og := NewObjectGraphStore(store)
		obj, _ := og.GetObject(ctx, ident.CanonicalID)
		var meta map[string]any
		_ = json.Unmarshal(obj.Metadata, &meta)
		meta["state"] = "merged"
		raw, _ := json.Marshal(meta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), ident.CanonicalID); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Edition == nil || rec.Edition.Status != PaperEditionObserved {
			t.Fatalf("edition = %+v, want observed", rec.Edition)
		}
		// Off the canonical front page at slot (parity with ListFrontStories),
		// yet MUST remain in availability_events so the hour is NOT falsely quiet!
		if len(rec.Edition.Stories) != 0 {
			t.Fatalf("merged story must not appear in live front stories: %+v", rec.Edition.Stories)
		}
		if rec.Edition.QuietInterval || len(rec.Edition.AvailabilityEvents) != 1 || rec.Edition.AvailabilityEvents[0].PublicationVersionID != v1.PublicationVersionID || rec.Edition.AvailabilityEvents[0].PublicationState != "merged" {
			t.Fatalf("merged interval version silently vanished or lacked state: quiet=%v events=%+v", rec.Edition.QuietInterval, rec.Edition.AvailabilityEvents)
		}
	})

	t.Run("tombstoned_and_unestablished_parent_fail_closed_unavailable", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			mutateSQL func(t *testing.T, store *Store, pubCID string)
			wantSub   string
		}{
			{
				name: "parent_tombstoned",
				mutateSQL: func(t *testing.T, store *Store, pubCID string) {
					if _, err := store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, pubCID); err != nil {
						t.Fatal(err)
					}
				},
				wantSub: "tombstoned",
			},
			{
				name: "parent_state_yanked",
				mutateSQL: func(t *testing.T, store *Store, pubCID string) {
					og := NewObjectGraphStore(store)
					obj, _ := og.GetObject(ctx, pubCID)
					var meta map[string]any
					_ = json.Unmarshal(obj.Metadata, &meta)
					meta["state"] = "yanked"
					raw, _ := json.Marshal(meta)
					if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), pubCID); err != nil {
						t.Fatal(err)
					}
				},
				wantSub: "unestablished",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc, store, _ := newPaperObsFixture(t)
				v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-elig-"+tc.name, 1, "Elig story", "", structuredBody(t, "doc-elig-"+tc.name, "Elig story", "Body."))
				pubAt := slot.Add(-20 * time.Minute)
				setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, pubAt)
				setPublicationTimes(t, store, "paper-owner", "doc-elig-"+tc.name, pubAt, pubAt)

				ident, _ := publicationIdentityFor("paper-owner", "doc-elig-"+tc.name)
				tc.mutateSQL(t, store, ident.CanonicalID)

				svc.paperObsClock = func() time.Time { return slot }
				rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
				if err != nil {
					t.Fatal(err)
				}
				if rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.QuietInterval || !strings.Contains(rec.Edition.UnavailableReason, tc.wantSub) {
					t.Fatalf("%s must fail closed unavailable containing %q (never quiet observed), got %+v", tc.name, tc.wantSub, rec.Edition)
				}
			})
		}
	})

	t.Run("updated_at_skew_beyond_1s_still_covered", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		vEarlySkew := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-skew-early", 1, "Early skew", "", structuredBody(t, "doc-skew-early", "Early skew", "Body."))
		vLateSkew := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-skew-late", 1, "Late skew", "", structuredBody(t, "doc-skew-late", "Late skew", "Body."))

		t1 := slot.Add(-50 * time.Minute) // published_at inside (11:00Z, 12:00Z]
		t2 := slot.Add(-15 * time.Minute) // published_at inside (11:00Z, 12:00Z]
		setVersionPublishedAt(t, store, "paper-owner", vEarlySkew.PublicationVersionID, t1)
		setVersionPublishedAt(t, store, "paper-owner", vLateSkew.PublicationVersionID, t2)
		setPublicationTimes(t, store, "paper-owner", "doc-skew-early", t1, t1)
		setPublicationTimes(t, store, "paper-owner", "doc-skew-late", t2, t2)

		// Skew og_objects.updated_at far outside (windowStart-1s, slot+1s]:
		// 20 minutes BEFORE windowStart and 45 minutes AFTER slot!
		cidEarly, _ := publicationVersionCanonicalID("paper-owner", vEarlySkew.PublicationVersionID)
		cidLate, _ := publicationVersionCanonicalID("paper-owner", vLateSkew.PublicationVersionID)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET updated_at = ? WHERE canonical_id = ?`, windowStart.Add(-20*time.Minute), cidEarly); err != nil {
			t.Fatal(err)
		}
		if _, err := store.corpus().Exec(`UPDATE og_objects SET updated_at = ? WHERE canonical_id = ?`, slot.Add(45*time.Minute), cidLate); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Edition == nil || rec.Edition.Status != PaperEditionObserved || rec.Edition.QuietInterval {
			t.Fatalf("skewed events must be observed and non-quiet: %+v", rec.Edition)
		}
		if len(rec.Edition.AvailabilityEvents) != 2 {
			t.Fatalf("updated_at skew dropped events: got %d (%+v), want 2", len(rec.Edition.AvailabilityEvents), rec.Edition.AvailabilityEvents)
		}
	})

	t.Run("front_updated_at_fallback_to_pub_updated_at_not_version_created_at", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		now := time.Now().UTC().Truncate(time.Second)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-fallback-pub", 1, "Fallback parity", "", structuredBody(t, "doc-fallback-pub", "Fallback parity", "Body."))

		verCreatedAt := now.Add(-2 * time.Hour)
		pubUpdatedAt := now.Add(-15 * time.Minute)

		// Strip BOTH meta.front_updated_at on choir.publication AND meta.published_at on choir.publication_version,
		// with version created_at (now-2h) distinctly different from pub.UpdatedAt (now-15m)!
		verCID, _ := publicationVersionCanonicalID("paper-owner", v1.PublicationVersionID)
		og := NewObjectGraphStore(store)
		vObj, _ := og.GetObject(ctx, verCID)
		var vMeta map[string]any
		_ = json.Unmarshal(vObj.Metadata, &vMeta)
		delete(vMeta, "published_at")
		rawVM, _ := json.Marshal(vMeta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
			string(rawVM), verCreatedAt, verCreatedAt, verCID); err != nil {
			t.Fatal(err)
		}

		ident, _ := publicationIdentityFor("paper-owner", "doc-fallback-pub")
		pObj, _ := og.GetObject(ctx, ident.CanonicalID)
		var pMeta map[string]any
		_ = json.Unmarshal(pObj.Metadata, &pMeta)
		delete(pMeta, "front_updated_at")
		rawPM, _ := json.Marshal(pMeta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
			string(rawPM), verCreatedAt, pubUpdatedAt, ident.CanonicalID); err != nil {
			t.Fatal(err)
		}

		frontPage, err := svc.ListFrontStories(ctx, 60, "")
		if err != nil {
			t.Fatal(err)
		}
		svc.paperObsClock = func() time.Time { return now }
		obs, err := svc.ObservePaperEditionCutoff(ctx, now, now.Add(-time.Hour), "", false)
		if err != nil {
			t.Fatal(err)
		}
		if len(frontPage.Stories) != 1 || len(obs.Edition.Stories) != 1 {
			t.Fatalf("counts front=%d obs=%d, want 1/1", len(frontPage.Stories), len(obs.Edition.Stories))
		}
		wantFrontAt := pubUpdatedAt.Format(time.RFC3339Nano)
		if frontPage.Stories[0].UpdatedAt.UTC().Format(time.RFC3339Nano) != wantFrontAt {
			t.Fatalf("real ListFrontStories fallback = %s, want pub.UpdatedAt %s", frontPage.Stories[0].UpdatedAt.UTC().Format(time.RFC3339Nano), wantFrontAt)
		}
		if obs.Edition.Stories[0].FrontUpdatedAt != wantFrontAt {
			t.Fatalf("observer FrontUpdatedAt = %s, want pub.UpdatedAt %s (NOT version created_at %s)",
				obs.Edition.Stories[0].FrontUpdatedAt, wantFrontAt, verCreatedAt.Format(time.RFC3339Nano))
		}
	})
}

func TestPaperObservationArchiveIsolation(t *testing.T) {
	ctx := context.Background()
	svc, store, _ := newPaperObsFixture(t)
	end := time.Date(2026, 12, 29, 12, 0, 0, 123, time.UTC)
	start := end.Add(-time.Hour)
	read := func(limit int, want int, reason string) {
		t.Helper()
		tx, _, _, err := svc.acquirePaperObsSnapshotTx(ctx, svc.ogStore())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.tx.Rollback()
		got, why, err := svc.collectPaperAvailabilityEventsTx(ctx, tx, end, start, []string{"paper-owner"}, limit)
		if err != nil || len(got) != want || why != reason {
			t.Errorf("want %d %q, got %d %q err=%v", want, reason, len(got), why, err)
		}
	}
	db := store.corpus()
	if _, err := db.Exec(`INSERT INTO og_objects(canonical_id,object_kind,owner_id,content_hash,metadata,created_at,updated_at)
 SELECT 'archive-'||i,'choir.publication_version','paper-owner','x','{bad',?,? FROM generate_series(1,50001) i`, start.Add(-time.Hour), end); err != nil {
		t.Fatal(err)
	}
	// Build over populated history, outside MigrateRetrieval.
	store.kickPaperEventIndex(ctx)
	store.kickPaperEventIndex(ctx)
	deadline := time.Now().Add(45 * time.Second)
	for store.retrievalState.paperIndexBuilding.Load() {
		if time.Now().After(deadline) {
			t.Fatal("event index build timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	read(paperObsDefaultEventsScanCap, 0, "")
	plan := explainPlan(t, db, `SELECT canonical_id FROM og_objects WHERE object_kind='choir.publication_version'
		AND paper_publication_epoch_v3(metadata,created_at)>?::bigint
		AND paper_publication_epoch_v3(metadata,created_at)<=?::bigint AND owner_id=? LIMIT 50001`, start.Unix(), end.Unix(), "paper-owner")
	assertPlanIndex(t, "interval events", plan, "idx_paper_event_clock_v3")
	read(1, 0, "")
	var cid string
	for i, at := range []time.Time{start, end.Add(time.Nanosecond), end, start.Add(time.Nanosecond)} {
		doc := fmt.Sprintf("archive-window-%d", i)
		title := fmt.Sprintf("Archive story %d", i)
		p := publishAs(t, svc, "paper-owner", PublishModeAuto, doc, 1, title, "", structuredBody(t, doc, title, "Body."))
		setVersionPublishedAt(t, store, "paper-owner", p.PublicationVersionID, at)
		setPublicationTimes(t, store, "paper-owner", doc, at, at)
		var err error
		cid, err = publicationVersionCanonicalID("paper-owner", p.PublicationVersionID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`UPDATE og_objects SET created_at=?,updated_at=? WHERE canonical_id=?`, start.Add(-time.Hour), end.Add(time.Hour), cid); err != nil {
			t.Fatal(err)
		}
	}
	read(2, 2, "")
	read(1, 0, "edition_events_scan_incomplete")
	if _, err := db.Exec(`UPDATE og_objects SET tombstone=TRUE WHERE canonical_id=?`, cid); err != nil {
		t.Fatal(err)
	}
	read(2, 0, "edition_events_version_tombstoned")
}

func TestPaperObservationIndexIndependent(t *testing.T) {
	_, store, _ := newPaperObsFixture(t)
	if _, err := store.corpus().Exec("DROP INDEX IF EXISTS idx_paper_event_clock_v3"); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateRetrieval(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.corpusIndexExists(context.Background(), "og_objects", "idx_paper_event_clock_v3"); err != nil || ok {
		t.Fatalf("migration built event index: %v %v", ok, err)
	}
}

func TestPaperObservationClockParity(t *testing.T) {
	_, store, _ := newPaperObsFixture(t)
	created := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, raw := range []string{
		`{"note":"\ud83d\ude00","published_at":"2026-12-29T09:00:00Z"}`,
		`{"published_at":"2026-12-29T09:00:00Z","\uD83D\uDE00":"title"}`,
		`{"note":"\u0000","published_at":"2026-12-29T09:00:00Z"}`,
		`{"note":"\ud800","published_at":"2026-12-29T09:00:00Z"}`,
		`{"\uDC00":"other","published_at":"2026-12-29T09:00:00Z"}`,
		`{"Published_At":"2026-12-29T09:00:00Z"}`,
		`{"published_at":"\u00a0\u000b2026-12-29T09:00:00.000000001Z\u0085"}`,
		`{"published_at":"2025-01-01T00:00:00Z","PUBLISHED_AT":"2026-12-29T09:00:00,1234567899+05:30"}`,
		`{"published_at":"2026-12-29T09:00:00-20:30"}`,
		`{"published_at":"2026-12-29T09:00:00+24:00"}`,
		`{"published_at":"2026-12-29T24:00:00Z"}`,
		`{"published_at":"2026-12-29T23:59:60Z"}`,
		`{"published_at":"0000-02-29T00:00:00Z"}`,
		`{"published_at":"9999-12-31T23:59:59.999999999Z"}`,
		`{"published_at":"2026-12-29T09:00:00Z","published_at":null}`,
	} {
		var m versionMetadata
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		at, err := parsePaperTimestamp(m.PublishedAt)
		if err != nil {
			at = created
		}
		var same bool
		if err := store.corpus().QueryRow(`SELECT paper_publication_epoch_v3(?,?)=(?::bigint + ?::bigint * 0.000000001)`, raw, created, at.Unix(), at.Nanosecond()).Scan(&same); err != nil || !same {
			t.Errorf("clock %s want %s err=%v", raw, at, err)
		}
	}
}

func TestPaperObservationRestartRejectsBrokenHistory(t *testing.T) {
	svc, _, root := newPaperObsFixture(t)
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return slot }
	dir := filepath.Join(root, PaperObservationsDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-12-29.jsonl"), []byte("{torn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	if err := sched.RunSlot(context.Background(), slot); err == nil {
		t.Fatal("edition recorded across a corrupt predecessor ledger")
	}
}

// Review findings (2026-12-30):
//  1. An unterminated malformed line in a daily ledger must NOT glue/poison
//     subsequent appends.
//  2. Corrupt or unreadable predecessor ledger in RunSlot preserves fail-closed
//     error refusal AND durably records an explicit unavailable edition_cutoff
//     (same-day and across UTC midnight).
func TestPaperObservationCorruptPredecessorRecordsUnavailableAndIsolatesAppends(t *testing.T) {
	ctx := context.Background()

	t.Run("unterminated_malformed_line_does_not_poison_append", func(t *testing.T) {
		svc, _, artifacts := newPaperObsFixture(t)
		slot1 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		slot2 := time.Date(2026, 12, 29, 12, 5, 0, 0, time.UTC)
		svc.paperObsClock = func() time.Time { return slot2 }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   slot1,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})

		dir := filepath.Join(artifacts, PaperObservationsDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Intentionally omit trailing newline to simulate a crashed/torn write.
		if err := os.WriteFile(filepath.Join(dir, "2026-12-29.jsonl"), []byte("{torn"), 0o600); err != nil {
			t.Fatal(err)
		}

		rec1, err := svc.ObservePaperBacklogSample(ctx, slot1)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordPaperObservation(rec1); err != nil {
			t.Fatal(err)
		}
		rec2, err := svc.ObservePaperBacklogSample(ctx, slot2)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordPaperObservation(rec2); err != nil {
			t.Fatal(err)
		}

		res, err := svc.ReadPaperObservations(slot1, slot2.Add(5*time.Minute), PaperObservationKindBacklogSample, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Anomalies) != 1 {
			t.Fatalf("expected 1 anomaly for torn prefix line, got %v", res.Anomalies)
		}
		if len(res.Records) != 2 {
			t.Fatalf("subsequent appends were poisoned by unterminated line: got %d records (%+v), want 2", len(res.Records), res.Records)
		}
		if res.Records[0].ContentSHA256 != rec1.ContentSHA256 || res.Records[1].ContentSHA256 != rec2.ContentSHA256 {
			t.Fatalf("recovered record digests mismatch: got [%s, %s], want [%s, %s]",
				res.Records[0].ContentSHA256, res.Records[1].ContentSHA256, rec1.ContentSHA256, rec2.ContentSHA256)
		}
	})

	t.Run("corrupt_predecessor_same_day_refuses_and_records_unavailable", func(t *testing.T) {
		svc, _, artifacts := newPaperObsFixture(t)
		slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		svc.paperObsClock = func() time.Time { return slot }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   slot,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		dir := filepath.Join(artifacts, PaperObservationsDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Torn line without trailing newline: both backlog and explicit unavailable cutoff must survive.
		if err := os.WriteFile(filepath.Join(dir, "2026-12-29.jsonl"), []byte("{torn"), 0o600); err != nil {
			t.Fatal(err)
		}

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, slot); err == nil {
			t.Fatal("RunSlot must fail closed with error on corrupt predecessor ledger")
		}

		res, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Anomalies) != 1 {
			t.Fatalf("expected 1 anomaly for corrupt predecessor, got %v", res.Anomalies)
		}
		if len(res.Records) != 1 || res.Records[0].Edition == nil {
			t.Fatalf("expected durable unavailable edition_cutoff record, got %+v", res.Records)
		}
		ed := res.Records[0].Edition
		if ed.Status != PaperEditionUnavailable || ed.UnavailableReason != "previous_edition_ledger_corrupt" {
			t.Fatalf("edition = %+v, want status=unavailable reason=previous_edition_ledger_corrupt", ed)
		}
		if res.Records[0].Backlog != nil {
			t.Fatalf("unavailable edition_cutoff must not embed backlog, got %+v", res.Records[0].Backlog)
		}
		if res.Coverage.UnavailableEditionSlots != 1 || res.Coverage.ObservedEditionSlots != 0 {
			t.Fatalf("coverage = %+v, want unavailable=1 observed=0", res.Coverage)
		}
	})

	t.Run("corrupt_predecessor_across_utc_midnight_records_unavailable_on_clean_day", func(t *testing.T) {
		svc, _, artifacts := newPaperObsFixture(t)
		midnight := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
		svc.paperObsClock = func() time.Time { return midnight }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   midnight,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		dir := filepath.Join(artifacts, PaperObservationsDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "2026-12-29.jsonl"), []byte("{torn\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, midnight); err == nil {
			t.Fatal("RunSlot at 00:00Z must refuse corrupt previous-day ledger")
		}

		cleanDay, err := svc.ReadPaperObservations(midnight, midnight.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(cleanDay.Anomalies) != 0 {
			t.Fatalf("clean day 2026-12-30 should have 0 anomalies, got %v", cleanDay.Anomalies)
		}
		if len(cleanDay.Records) != 1 || cleanDay.Records[0].Edition == nil || cleanDay.Records[0].Edition.Status != PaperEditionUnavailable || cleanDay.Records[0].Edition.UnavailableReason != "previous_edition_ledger_corrupt" {
			t.Fatalf("clean day must record unavailable/previous_edition_ledger_corrupt, got %+v", cleanDay.Records)
		}

		// Subsequent hour strictly inside clean 2026-12-30 resumes observing normally.
		nextHour := midnight.Add(time.Hour)
		svc.paperObsClock = func() time.Time { return nextHour }
		if err := sched.RunSlot(ctx, nextHour); err != nil {
			t.Fatalf("clean next hour failed: %v", err)
		}
		afterClean, err := svc.ReadPaperObservations(nextHour, nextHour.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(afterClean.Records) != 1 || afterClean.Records[0].Edition == nil || afterClean.Records[0].Edition.Status != PaperEditionObserved {
			t.Fatalf("clean next hour should observe normally, got %+v", afterClean.Records)
		}
	})

	t.Run("unreadable_predecessor_across_utc_midnight_records_unavailable", func(t *testing.T) {
		svc, _, artifacts := newPaperObsFixture(t)
		midnight := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
		svc.paperObsClock = func() time.Time { return midnight }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   midnight,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		// Make previous day path a directory so ReadPaperObservations returns a read error.
		if err := os.MkdirAll(filepath.Join(artifacts, PaperObservationsDirName, "2026-12-29.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, midnight); err == nil {
			t.Fatal("RunSlot at 00:00Z must refuse unreadable previous-day ledger")
		}
		cleanDay, err := svc.ReadPaperObservations(midnight, midnight.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(cleanDay.Records) != 1 || cleanDay.Records[0].Edition == nil || cleanDay.Records[0].Edition.Status != PaperEditionUnavailable || cleanDay.Records[0].Edition.UnavailableReason != "previous_edition_ledger_unreadable" {
			t.Fatalf("expected durable unavailable/previous_edition_ledger_unreadable, got %+v", cleanDay.Records)
		}
	})
}

// Review finding (2026-12-30): overlay file ModTime strictly after observedAt
// must be excluded as future_excluded even when JSON scored_at <= observedAt,
// while legitimate historical fixtures (ModTime <= observedAt) remain valid.
func TestPaperObservationOverlayModTimeFutureExcludedAndHistoricalPreserved(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	ctx := context.Background()

	tPub := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tSlot := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	tScore := time.Date(2026, 12, 29, 10, 50, 0, 0, time.UTC)
	tLaterWrite := time.Date(2026, 12, 29, 11, 5, 0, 0, time.UTC)

	p1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-mtime", 1, "Overlay mtime story", "", structuredBody(t, "doc-mtime", "Overlay mtime story", "Body."))
	setVersionPublishedAt(t, store, "paper-owner", p1.PublicationVersionID, tPub)
	setPublicationTimes(t, store, "paper-owner", "doc-mtime", tPub, tPub)

	scoresPath := filepath.Join(t.TempDir(), "scores.json")
	svc.SetFrontImportancePath(scoresPath)
	svc.paperObsClock = func() time.Time { return tSlot }

	body := fmt.Sprintf(`{"version":1,"scored_at":"%s","scores":{"%s":{"revision":1,"prominence":0.88,"section":"world"}}}`,
		tScore.Format(time.RFC3339), p1.PublicationID)
	if err := os.WriteFile(scoresPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. File written AFTER tSlot (ModTime = 11:05Z) while JSON scored_at = 10:50Z:
	// MUST be excluded as future_excluded so a later rewrite cannot influence an earlier snapshot.
	if err := os.Chtimes(scoresPath, tLaterWrite, tLaterWrite); err != nil {
		t.Fatal(err)
	}
	recLater, err := svc.ObservePaperEditionCutoff(ctx, tSlot, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recLater.Edition == nil || recLater.Edition.ScoreOverlayStatus != PaperScoreOverlayFutureExcluded {
		t.Fatalf("later-mtime overlay status = %q, want %q", recLater.Edition.ScoreOverlayStatus, PaperScoreOverlayFutureExcluded)
	}
	if len(recLater.Edition.Stories) != 1 || recLater.Edition.Stories[0].Prominence != nil || recLater.Edition.Stories[0].Section != "" {
		t.Fatalf("later-mtime overlay leaked scores onto story: %+v", recLater.Edition.Stories)
	}

	// 2. Legitimate historical fixture (both ModTime and scored_at <= tSlot, within 24h):
	// MUST attach cleanly.
	if err := os.Chtimes(scoresPath, tScore, tScore); err != nil {
		t.Fatal(err)
	}
	recHist, err := svc.ObservePaperEditionCutoff(ctx, tSlot, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recHist.Edition == nil || recHist.Edition.ScoreOverlayStatus != PaperScoreOverlayPresent {
		t.Fatalf("historical overlay status = %q, want %q", recHist.Edition.ScoreOverlayStatus, PaperScoreOverlayPresent)
	}
	if len(recHist.Edition.Stories) != 1 || recHist.Edition.Stories[0].Prominence == nil || *recHist.Edition.Stories[0].Prominence != 0.88 || recHist.Edition.Stories[0].Section != "world" {
		t.Fatalf("historical overlay did not attach: %+v", recHist.Edition.Stories)
	}

	// 3. Future JSON scored_at with backdated ModTime <= tSlot: MUST still be future_excluded.
	futBody := fmt.Sprintf(`{"version":1,"scored_at":"%s","scores":{"%s":{"revision":1,"prominence":0.99,"section":"world"}}}`,
		tLaterWrite.Format(time.RFC3339), p1.PublicationID)
	if err := os.WriteFile(scoresPath, []byte(futBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(scoresPath, tScore, tScore); err != nil {
		t.Fatal(err)
	}
	recFutJSON, err := svc.ObservePaperEditionCutoff(ctx, tSlot, tPub.Add(-time.Hour), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if recFutJSON.Edition == nil || recFutJSON.Edition.ScoreOverlayStatus != PaperScoreOverlayFutureExcluded {
		t.Fatalf("future scored_at with backdated mtime status = %q, want %q", recFutJSON.Edition.ScoreOverlayStatus, PaperScoreOverlayFutureExcluded)
	}
}

// Review finding (2026-12-30): observePublicationSnapshotTx must NOT silently
// fall back to created_at when a version carries a non-empty invalid
// published_at (even outside the current interval window), while preserving
// the legitimate fallback to created_at when published_at is absent.
func TestPaperObservationInvalidPublishedAtInSnapshotFailsClosed(t *testing.T) {
	ctx := context.Background()
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windowStart := slot.Add(-time.Hour)

	t.Run("non_empty_corrupt_published_at_outside_interval_fails_closed", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		tOld := slot.Add(-3 * time.Hour) // 09:00Z, outside (11:00Z, 12:00Z]
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-bad-pubat", 1, "Bad published_at", "", structuredBody(t, "doc-bad-pubat", "Bad published_at", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tOld)
		setPublicationTimes(t, store, "paper-owner", "doc-bad-pubat", tOld, tOld)

		verCID, err := publicationVersionCanonicalID("paper-owner", v1.PublicationVersionID)
		if err != nil {
			t.Fatal(err)
		}
		og := NewObjectGraphStore(store)
		vObj, err := og.GetObject(ctx, verCID)
		if err != nil {
			t.Fatal(err)
		}
		var vMeta map[string]any
		if err := json.Unmarshal(vObj.Metadata, &vMeta); err != nil {
			t.Fatal(err)
		}
		vMeta["published_at"] = "not-a-valid-timestamp"
		rawVM, _ := json.Marshal(vMeta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
			string(rawVM), tOld, tOld, verCID); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatalf("expected explicit unavailable record on corrupt published_at, got err: %v", err)
		}
		if rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.UnavailableReason != "edition_corrupt_version_timestamp" || rec.Edition.QuietInterval || len(rec.Edition.Stories) != 0 {
			t.Fatalf("corrupt non-empty published_at must fail closed unavailable/edition_corrupt_version_timestamp, got %+v", rec.Edition)
		}
	})

	t.Run("absent_published_at_preserves_created_at_fallback", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		tOld := slot.Add(-3 * time.Hour)
		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-empty-pubat", 1, "Empty published_at", "", structuredBody(t, "doc-empty-pubat", "Empty published_at", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tOld)
		setPublicationTimes(t, store, "paper-owner", "doc-empty-pubat", tOld, tOld)

		verCID, err := publicationVersionCanonicalID("paper-owner", v1.PublicationVersionID)
		if err != nil {
			t.Fatal(err)
		}
		og := NewObjectGraphStore(store)
		vObj, err := og.GetObject(ctx, verCID)
		if err != nil {
			t.Fatal(err)
		}
		var vMeta map[string]any
		if err := json.Unmarshal(vObj.Metadata, &vMeta); err != nil {
			t.Fatal(err)
		}
		delete(vMeta, "published_at")
		rawVM, _ := json.Marshal(vMeta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ?, created_at = ?, updated_at = ? WHERE canonical_id = ?`,
			string(rawVM), tOld, tOld, verCID); err != nil {
			t.Fatal(err)
		}

		svc.paperObsClock = func() time.Time { return slot }
		rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Edition == nil || rec.Edition.Status != PaperEditionObserved || len(rec.Edition.Stories) != 1 {
			t.Fatalf("absent published_at should remain observed with 1 story, got %+v", rec.Edition)
		}
		if rec.Edition.Stories[0].LatestPublishedAt != tOld.Format(time.RFC3339Nano) {
			t.Fatalf("absent published_at fallback = %s, want created_at %s", rec.Edition.Stories[0].LatestPublishedAt, tOld.Format(time.RFC3339Nano))
		}
	})
}

func TestPaperObservationScopeAndDrift(t *testing.T) {
	svc, _, _ := newPaperObsFixture(t)
	scope := func(owners ...string) string {
		svc.SetAutopaperOwners(owners)
		raw, err := json.Marshal(svc.paperObsScope())
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	a := scope("one-private-owner", "two-private-owner")
	if strings.Contains(a, "private-owner") || strings.Contains(a, "owner_ids") {
		t.Error("raw owner list in observation scope")
	}
	if a != scope("two-private-owner", "one-private-owner") || a == scope("one-private-owner", "three-private-owner") {
		t.Error("scope must bind membership independent of order")
	}
	rec, err := svc.ObservePaperBacklogSample(context.Background(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	rec.SlotDriftMS++
	if err := svc.RecordPaperObservation(rec); err == nil {
		t.Error("accepted changed drift")
	}
}

// DeepSeek review (2026-12-30): distinguish genuine empty/non-eligible Store B
// state from Store B damage across publishedVersions, observePublicationSnapshotTx,
// and frontManifest, persisting typed unavailable records consistently instead of
// silently omitting damaged stories or throwing unrecorded raw errors.
func TestPaperObservationEditionDamageVsGenuineEmpty(t *testing.T) {
	ctx := context.Background()
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windowStart := slot.Add(-time.Hour)
	tOld := slot.Add(-3 * time.Hour) // 09:00Z, outside (11:00Z, 12:00Z] interval

	t.Run("genuine_empty_and_non_eligible_remain_observed", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		svc.paperObsClock = func() time.Time { return slot }

		// 1. Completely empty Store B -> observed with 0 stories and quiet_interval=true.
		emptyRec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatalf("empty store err: %v", err)
		}
		if emptyRec.Edition == nil || emptyRec.Edition.Status != PaperEditionObserved || len(emptyRec.Edition.Stories) != 0 || !emptyRec.Edition.QuietInterval {
			t.Fatalf("empty store = %+v, want observed/0 stories/quiet=true", emptyRec.Edition)
		}

		// 2. Non-Autopaper (owner, opinion, other owner), private, merged, and future-only stories -> still observed with 0 stories.
		_ = publishAs(t, svc, "paper-owner", PublishModeOwner, "doc-empty-owner", 1, "Owner note", "", structuredBody(t, "doc-empty-owner", "Owner note", "Body."))
		if _, err := svc.PublishTexture(ctx, PublishTextureRequest{
			OwnerID: "paper-owner", SourceDocID: "doc-empty-op", SourceRevisionID: "doc-empty-op-rev-1",
			RevisionNumber: 1, Title: "Opinion", BodyDoc: structuredBody(t, "doc-empty-op", "Opinion", "Body."),
			RequestedBy: "paper-owner", PublishMode: PublishModeOpinion, AuthorLabel: "ed",
		}); err != nil {
			t.Fatal(err)
		}
		_ = publishAs(t, svc, "other-owner", PublishModeAuto, "doc-empty-other", 1, "Other owner", "", structuredBody(t, "doc-empty-other", "Other owner", "Body."))
		priv, err := svc.PublishTexture(ctx, PublishTextureRequest{
			OwnerID: "paper-owner", SourceDocID: "doc-empty-priv", SourceRevisionID: "doc-empty-priv-rev-1",
			RevisionNumber: 1, Title: "Private", BodyDoc: structuredBody(t, "doc-empty-priv", "Private", "Body."),
			RequestedBy: "paper-owner", PublishMode: PublishModeAuto, AccessPolicy: json.RawMessage(`{"visibility":"private"}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		setVersionPublishedAt(t, store, "paper-owner", priv.PublicationVersionID, tOld)
		setPublicationTimes(t, store, "paper-owner", "doc-empty-priv", tOld, tOld)

		fut := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-empty-fut", 1, "Future", "", structuredBody(t, "doc-empty-fut", "Future", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", fut.PublicationVersionID, slot.Add(10*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-empty-fut", slot.Add(10*time.Minute), slot.Add(10*time.Minute))

		merged := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-empty-merged", 1, "Merged", "", structuredBody(t, "doc-empty-merged", "Merged", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", merged.PublicationVersionID, tOld)
		setPublicationTimes(t, store, "paper-owner", "doc-empty-merged", tOld, tOld)
		identM, _ := publicationIdentityFor("paper-owner", "doc-empty-merged")
		og := NewObjectGraphStore(store)
		mObj, _ := og.GetObject(ctx, identM.CanonicalID)
		var mMeta map[string]any
		_ = json.Unmarshal(mObj.Metadata, &mMeta)
		mMeta["state"] = "merged"
		rawM, _ := json.Marshal(mMeta)
		if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(rawM), identM.CanonicalID); err != nil {
			t.Fatal(err)
		}

		nonEligRec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
		if err != nil {
			t.Fatalf("non-eligible store err: %v", err)
		}
		if nonEligRec.Edition == nil || nonEligRec.Edition.Status != PaperEditionObserved || len(nonEligRec.Edition.Stories) != 0 || !nonEligRec.Edition.QuietInterval {
			t.Fatalf("non-eligible store = %+v, want observed/0 stories/quiet=true", nonEligRec.Edition)
		}
	})

	damageCases := []struct {
		name       string
		wantReason string
		corrupt    func(t *testing.T, svc *Service, store *Store, pubCID, verCID string)
	}{

		{name: "unknown_parent_state", wantReason: "edition_parent_state_unestablished", corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, _ string) {
			if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = (metadata::jsonb || '{"state":"unknown"}'::jsonb)::text WHERE canonical_id = ?`, pubCID); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "invalid_policy", wantReason: "edition_corrupt_manifest_policy", corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
			if _, err := store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id IN (SELECT to_id FROM og_edges WHERE from_id = ? AND kind = 'has_manifest')`, []byte(`{"access_policy":{"visibility":42}}`), verCID); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing_external_manifest", wantReason: "edition_missing_manifest", corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
			if _, err := store.corpus().Exec(`UPDATE og_objects SET body_ref = 'missing/manifest' WHERE canonical_id IN (SELECT to_id FROM og_edges WHERE from_id = ? AND kind = 'has_manifest')`, verCID); err != nil {
				t.Fatal(err)
			}
		}},
		{
			name:       "corrupt_has_version_edge_metadata",
			wantReason: "edition_corrupt_version_edge",
			corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, _ string) {
				if _, err := store.corpus().Exec(`UPDATE og_edges SET metadata = '{corrupt' WHERE from_id = ? AND kind = 'has_version'`, pubCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "duplicate_has_version_revision_edge",
			wantReason: "edition_duplicate_version_edge",
			corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, verCID string) {
				if _, err := store.corpus().Exec(`INSERT INTO og_edges(edge_id, from_id, to_id, kind, metadata, created_at, tombstone) VALUES ('edge-dup-rev', ?, ?, 'has_version', '{"revision":1}', ?, FALSE)`,
					pubCID, verCID+"-dup", tOld); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "corrupt_publication_metadata",
			wantReason: "edition_corrupt_publication_metadata",
			corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, _ string) {
				if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = '{not-json' WHERE canonical_id = ?`, pubCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "published_story_missing_route_path",
			wantReason: "edition_corrupt_publication_metadata",
			corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, _ string) {
				og := NewObjectGraphStore(store)
				obj, err := og.GetObject(ctx, pubCID)
				if err != nil {
					t.Fatal(err)
				}
				var m map[string]any
				_ = json.Unmarshal(obj.Metadata, &m)
				m["route_path"] = ""
				raw, _ := json.Marshal(m)
				if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), pubCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "published_story_zero_versions",
			wantReason: "edition_broken_version_chain",
			corrupt: func(t *testing.T, _ *Service, store *Store, pubCID, _ string) {
				if _, err := store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_version'`, pubCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "missing_version_object",
			wantReason: "edition_missing_version",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`DELETE FROM og_objects WHERE canonical_id = ?`, verCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "tombstoned_version_object",
			wantReason: "edition_version_tombstoned",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, verCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "corrupt_version_metadata",
			wantReason: "edition_corrupt_version_metadata",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`UPDATE og_objects SET metadata = '{corrupt-ver' WHERE canonical_id = ?`, verCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "missing_manifest_edge",
			wantReason: "edition_missing_manifest",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, verCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "corrupt_manifest_body",
			wantReason: "edition_corrupt_manifest",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				var manCID string
				if err := store.corpus().QueryRow(`SELECT to_id FROM og_edges WHERE from_id = ? AND kind = 'has_manifest' LIMIT 1`, verCID).Scan(&manCID); err != nil {
					t.Fatal(err)
				}
				if _, err := store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, []byte("{bad-manifest"), manCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:       "tombstoned_manifest_object",
			wantReason: "edition_tombstoned_manifest",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				var manCID string
				if err := store.corpus().QueryRow(`SELECT to_id FROM og_edges WHERE from_id = ? AND kind = 'has_manifest' LIMIT 1`, verCID).Scan(&manCID); err != nil {
					t.Fatal(err)
				}
				if _, err := store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, manCID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "tombstoned_manifest_link", wantReason: "edition_tombstoned_manifest_edge",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`INSERT INTO og_edges(edge_id, from_id, to_id, kind, metadata, created_at, tombstone) VALUES ('edge-old-man', ?, 'obj:choir.artifact_manifest:old','has_manifest','{}',?,TRUE)`, verCID, tOld); err != nil {
					t.Fatal(err)
				}
			},
		}, {
			name:       "duplicate_manifest_edge",
			wantReason: "edition_duplicate_manifest_edge",
			corrupt: func(t *testing.T, _ *Service, store *Store, _, verCID string) {
				if _, err := store.corpus().Exec(`INSERT INTO og_edges(edge_id, from_id, to_id, kind, metadata, created_at, tombstone) VALUES ('edge-dup-man', ?, 'obj:choir.artifact_manifest:dup', 'has_manifest', '{}', ?, FALSE)`,
					verCID, tOld); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range damageCases {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, _ := newPaperObsFixture(t)
			docID := "doc-dmg-" + tc.name
			v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, docID, 1, "Damage test story", "", structuredBody(t, docID, "Damage test story", "Body text."))
			setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, tOld)
			setPublicationTimes(t, store, "paper-owner", docID, tOld, tOld)

			ident, err := publicationIdentityFor("paper-owner", docID)
			if err != nil {
				t.Fatal(err)
			}
			verCID, err := publicationVersionCanonicalID("paper-owner", v1.PublicationVersionID)
			if err != nil {
				t.Fatal(err)
			}
			tc.corrupt(t, svc, store, ident.CanonicalID, verCID)

			svc.paperObsClock = func() time.Time { return slot }
			rec, err := svc.ObservePaperEditionCutoff(ctx, slot, windowStart, "", false)
			if err != nil {
				t.Fatalf("%s returned raw err (%v); want typed unavailable record %q", tc.name, err, tc.wantReason)
			}
			if rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.UnavailableReason != tc.wantReason || rec.Edition.QuietInterval || len(rec.Edition.Stories) != 0 {
				t.Fatalf("%s edition = %+v, want status=unavailable reason=%q quiet=false stories=[]", tc.name, rec.Edition, tc.wantReason)
			}

			// Verify scheduler RunSlot durably persists the typed unavailable cutoff (with nil backlog).
			sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
			if err := sched.RunSlot(ctx, slot); err != nil {
				t.Fatalf("%s RunSlot err: %v", tc.name, err)
			}
			qres, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(qres.Records) != 1 || qres.Records[0].Edition == nil || qres.Records[0].Edition.Status != PaperEditionUnavailable || qres.Records[0].Edition.UnavailableReason != tc.wantReason || qres.Records[0].Backlog != nil {
				t.Fatalf("%s persisted cutoff = %+v, want unavailable %q with nil backlog", tc.name, qres.Records, tc.wantReason)
			}
		})
	}
}

// DeepSeek review (2026-12-30):
//  1. Edition build failure in RunSlot must persist a typed unavailable cutoff
//     and clear cached predecessor state while still returning the error.
//  2. Backlog write failure on an edition boundary must NOT abort the edition
//     cutoff attempt.
func TestPaperObservationSchedulerBuildFailureAndBacklogSeparation(t *testing.T) {
	ctx := context.Background()

	t.Run("edition_build_failure_persists_unavailable_and_clears_predecessor", func(t *testing.T) {
		svc, store, _ := newPaperObsFixture(t)
		slot1 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
		slot2 := slot1.Add(time.Hour)
		slot3 := slot2.Add(time.Hour)

		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-sched-err", 1, "Sched story", "", structuredBody(t, "doc-sched-err", "Sched story", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, slot1.Add(-30*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-sched-err", slot1.Add(-30*time.Minute), slot1.Add(-30*time.Minute))

		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})

		// Hour 1 (11:00Z): healthy observed cutoff populates cached predecessor state.
		svc.paperObsClock = func() time.Time { return slot1 }
		if err := sched.RunSlot(ctx, slot1); err != nil {
			t.Fatalf("slot1 RunSlot: %v", err)
		}

		// Hour 2 (12:00Z): cancel slotCtx right after snapshot pin to force a real DB query failure.
		slot2Ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		svc.paperObsClock = func() time.Time { return slot2 }
		svc.paperObsAfterSnapshotPin = func() { cancel() }
		if err := sched.RunSlot(slot2Ctx, slot2); err == nil {
			t.Fatal("slot2 RunSlot must return error on edition build failure")
		}
		svc.paperObsAfterSnapshotPin = nil

		// Durable unavailable cutoff MUST exist for 12:00Z with edition_observation_failed.
		q2, err := svc.ReadPaperObservations(slot2, slot3, PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(q2.Records) != 1 || q2.Records[0].Edition == nil || q2.Records[0].Edition.Status != PaperEditionUnavailable || q2.Records[0].Edition.UnavailableReason != "edition_observation_failed" || q2.Records[0].Backlog != nil {
			t.Fatalf("slot2 persisted cutoff = %+v, want unavailable/edition_observation_failed with nil backlog", q2.Records)
		}

		// Hour 3 (13:00Z): cached predecessor from 11:00Z MUST have been cleared by slot2 failure.
		svc.paperObsClock = func() time.Time { return slot3 }
		if err := sched.RunSlot(ctx, slot3); err != nil {
			t.Fatalf("slot3 RunSlot: %v", err)
		}
		q3, err := svc.ReadPaperObservations(slot3, slot3.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(q3.Records) != 1 || q3.Records[0].Edition == nil || q3.Records[0].Edition.Status != PaperEditionObserved {
			t.Fatalf("slot3 cutoff = %+v, want observed", q3.Records)
		}
		if q3.Records[0].Edition.EditionUnchanged != nil {
			t.Fatalf("slot3 must not reuse stale 11:00Z digest across 12:00Z failure: edition_unchanged=%v", *q3.Records[0].Edition.EditionUnchanged)
		}
		if q3.Records[0].WindowStart != slot2.Format(time.RFC3339Nano) {
			t.Fatalf("slot3 window_start = %q, want %q", q3.Records[0].WindowStart, slot2.Format(time.RFC3339Nano))
		}
	})

	t.Run("backlog_write_failure_does_not_block_edition_cutoff", func(t *testing.T) {
		svc, store, artifacts := newPaperObsFixture(t)
		slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

		v1 := publishAs(t, svc, "paper-owner", PublishModeAuto, "doc-bl-sep", 1, "Backlog sep story", "", structuredBody(t, "doc-bl-sep", "Backlog sep story", "Body."))
		setVersionPublishedAt(t, store, "paper-owner", v1.PublicationVersionID, slot.Add(-30*time.Minute))
		setPublicationTimes(t, store, "paper-owner", "doc-bl-sep", slot.Add(-30*time.Minute), slot.Add(-30*time.Minute))

		dir := filepath.Join(artifacts, PaperObservationsDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Make ledger dir read-only so the backlog append fails; restore write permission
		// when the edition snapshot attempt starts to prove RunSlot still runs it.
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(dir, 0o700) }()

		svc.paperObsClock = func() time.Time { return slot }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   slot,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		svc.paperObsBeforeSnapshotPin = func() {
			_ = os.Chmod(dir, 0o700)
		}

		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, slot); err == nil {
			t.Fatal("RunSlot must still return error when backlog recording failed")
		}

		res, err := svc.ReadPaperObservations(slot, slot.Add(time.Hour), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var hasEdition, hasBacklog bool
		for _, r := range res.Records {
			if r.Kind == PaperObservationKindEditionCutoff && r.Edition != nil && r.Edition.Status == PaperEditionObserved {
				hasEdition = true
			}
			if r.Kind == PaperObservationKindBacklogSample {
				hasBacklog = true
			}
		}
		if !hasEdition {
			t.Fatalf("backlog write failure blocked hourly edition cutoff: records=%+v", res.Records)
		}
		if hasBacklog {
			t.Fatalf("expected backlog write to have failed, but found backlog record: %+v", res.Records)
		}
	})
}

// DeepSeek review (2026-12-30):
//  1. Clarify missing vs unavailable coverage counters (no double-counting of
//     recorded unavailable edition slots inside missing_edition_slots).
//  2. Verify UTC day placement by slot_clock (even when sample_clock crosses
//     UTC midnight) and flag records placed in the wrong UTC day file as anomalies.
func TestPaperObservationCoveragePartitionAndUTCDayPlacement(t *testing.T) {
	ctx := context.Background()

	t.Run("unavailable_edition_not_double_counted_in_missing", func(t *testing.T) {
		svc, _, _ := newPaperObsFixture(t)
		slot1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
		slot2 := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
		slot3 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

		// 10:00Z observed
		svc.paperObsClock = func() time.Time { return slot1 }
		rec1, err := svc.ObservePaperEditionCutoff(ctx, slot1, slot1.Add(-time.Hour), "", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordPaperObservation(rec1); err != nil {
			t.Fatal(err)
		}

		// 11:00Z recorded unavailable (drifted)
		svc.paperObsClock = func() time.Time { return slot2.Add(2 * time.Minute) }
		sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		if err := sched.RunSlot(ctx, slot2); err != nil {
			t.Fatal(err)
		}

		// 12:00Z unrecorded (downtime)
		res, err := svc.ReadPaperObservations(slot1, slot3.Add(time.Hour), PaperObservationKindEditionCutoff, 0)
		if err != nil {
			t.Fatal(err)
		}
		if res.Coverage.ExpectedEditionSlots != 3 || res.Coverage.ObservedEditionSlots != 1 || res.Coverage.UnavailableEditionSlots != 1 || res.Coverage.MissingEditionSlotCount != 1 {
			t.Fatalf("coverage counts = %+v, want expected=3 observed=1 unavailable=1 missing_count=1", res.Coverage)
		}
		if len(res.Coverage.UnavailableEditionClocks) != 1 || res.Coverage.UnavailableEditionClocks[0] != slot2.Format(time.RFC3339) {
			t.Fatalf("unavailable_edition_clocks = %v, want [%s]", res.Coverage.UnavailableEditionClocks, slot2.Format(time.RFC3339))
		}
		if len(res.Coverage.MissingEditionSlots) != 1 || res.Coverage.MissingEditionSlots[0] != slot3.Format(time.RFC3339) {
			t.Fatalf("missing_edition_slots = %v, want only unrecorded [%s] (not unavailable %s)",
				res.Coverage.MissingEditionSlots, slot3.Format(time.RFC3339), slot2.Format(time.RFC3339))
		}
	})

	t.Run("utc_day_placement_and_misplaced_record_anomaly", func(t *testing.T) {
		svc, _, artifacts := newPaperObsFixture(t)
		slotBeforeMidnight := time.Date(2026, 12, 29, 23, 55, 0, 0, time.UTC)
		sampleAfterMidnight := time.Date(2026, 12, 30, 0, 0, 5, 0, time.UTC)

		// Sample crosses UTC midnight, but slot_clock is 2026-12-29 -> MUST land in 2026-12-29.jsonl.
		svc.paperObsClock = func() time.Time { return sampleAfterMidnight }
		svc.SetPaperObligationsReader("computer-paper", func(context.Context) (PaperGuestObligations, error) {
			return PaperGuestObligations{
				ComputerID:    "computer-paper",
				ComputerState: "active",
				GeneratedAt:   sampleAfterMidnight,
				Actors:        &PaperGuestActorObligations{Due: 0},
				Runs:          map[string]int{"pending": 0},
			}, nil
		})
		rec, err := svc.ObservePaperBacklogSample(ctx, slotBeforeMidnight)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordPaperObservation(rec); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(artifacts, PaperObservationsDirName)
		if _, err := os.Stat(filepath.Join(dir, "2026-12-29.jsonl")); err != nil {
			t.Fatalf("expected record in 2026-12-29.jsonl: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "2026-12-30.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("slot_clock on 2026-12-29 must not create 2026-12-30.jsonl, stat err=%v", err)
		}

		// Place a valid-digest record for 2026-12-28T23:00:00Z into 2026-12-29.jsonl (wrong UTC day!).
		wrongDaySlot := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
		svc.paperObsClock = func() time.Time { return wrongDaySlot }
		wrongDayRec, err := svc.ObservePaperBacklogSample(ctx, wrongDaySlot)
		if err != nil {
			t.Fatal(err)
		}
		line, err := json.Marshal(wrongDayRec)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(filepath.Join(dir, "2026-12-29.jsonl"), os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()

		// Both a single-day query on 2026-12-29 and a multi-day query spanning 2026-12-28..2026-12-30
		// MUST flag the misplaced record as an anomaly and refuse to accept it!
		qSingle, err := svc.ReadPaperObservations(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(qSingle.Anomalies) == 0 {
			t.Fatalf("single-day read missed misplaced UTC-day record: anomalies=%v records=%d", qSingle.Anomalies, len(qSingle.Records))
		}
		qSpan, err := svc.ReadPaperObservations(time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(qSpan.Anomalies) == 0 {
			t.Fatalf("multi-day read missed misplaced UTC-day record: anomalies=%v", qSpan.Anomalies)
		}
		for _, r := range qSpan.Records {
			if r.SlotClock == wrongDayRec.SlotClock {
				t.Fatalf("misplaced UTC-day record was silently accepted: %+v", r)
			}
		}
	})
}

func TestPaperObservationPolicyBoundary(t *testing.T) {
	ctx := context.Background()
	svc, store, _ := newPaperObsFixture(t)
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return slot }
	doc := "doc-policy-contract"
	v := publishAs(t, svc, "paper-owner", PublishModeAuto, doc, 1, "Policy", "", structuredBody(t, doc, "Policy", "Body."))
	at := slot.Add(-15 * time.Minute)
	setVersionPublishedAt(t, store, "paper-owner", v.PublicationVersionID, at)
	setPublicationTimes(t, store, "paper-owner", doc, at, at)
	ver, err := publicationVersionCanonicalID("paper-owner", v.PublicationVersionID)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(policy, ref string) (PaperObservationRecord, error) {
		t.Helper()
		if _, err := store.corpus().Exec(`UPDATE og_objects SET body = ?, body_ref = ? WHERE canonical_id IN (SELECT to_id FROM og_edges WHERE from_id = ? AND kind = 'has_manifest')`, []byte(`{"access_policy":`+policy+`}`), ref, ver); err != nil {
			t.Fatal(err)
		}
		return svc.ObservePaperEditionCutoff(ctx, slot, slot.Add(-time.Hour), "", false)
	}
	for _, raw := range []string{`{}`, `{"route":"public"}`, `{"visibility":""}`, `{"route":"private"}`} {
		rec, err := observe(raw, "")
		if err != nil || rec.Edition == nil || rec.Edition.Status != PaperEditionObserved || !rec.Edition.QuietInterval || len(rec.Edition.Stories) != 0 {
			t.Errorf("valid exclusion %s failed, err=%v", raw, err)
		}
	}
	for _, raw := range []string{`{"visibility":"public"}`, `{"visibility":"public","route":""}`} {
		rec, err := observe(raw, "")
		if err != nil || rec.Edition == nil || rec.Edition.Status != PaperEditionObserved || len(rec.Edition.Stories) != 1 {
			t.Errorf("valid public %s failed, err=%v", raw, err)
		}
	}
	for _, raw := range []string{`{"visibility":"private"},"access_policy":{"visibility":"public"}`, `{"visibility":"private","visibility":"public"}`, `{"visibility":"public","Visibility":"private"}`, `{"route":"public","route":"private"}`, `{"visibility":null,"visibility":"public"}`, `{"route":42,"route":"public"}`, `null`, `{"visibility":null}`, `{"visibility":"public","route":null}`, `{"visibility":42}`} {
		rec, err := observe(raw, "")
		if err != nil || rec.Edition == nil || rec.Edition.Status != PaperEditionUnavailable || rec.Edition.UnavailableReason != "edition_corrupt_manifest_policy" {
			t.Errorf("invalid policy %s escaped refusal, err=%v", raw, err)
		}
	}
	if _, err := observe("{}", "../invalid-ref"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("invalid reference should remain a storage error, got %v", err)
	}
}

func TestPaperObservationTombstonedPriorEdge(t *testing.T) {
	svc, store, _ := newPaperObsFixture(t)
	slot := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc.paperObsClock = func() time.Time { return slot }
	doc := "doc-torn-history"
	for i := 1; i <= 2; i++ {
		v := publishAs(t, svc, "paper-owner", PublishModeAuto, doc, i, "History", "", structuredBody(t, doc, "History", fmt.Sprintf("Body %d", i)))
		setVersionPublishedAt(t, store, "paper-owner", v.PublicationVersionID, slot.Add(time.Duration(i-5)*time.Hour))
		if i == 1 {
			cid, err := publicationVersionCanonicalID("paper-owner", v.PublicationVersionID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.corpus().Exec(`UPDATE og_edges SET tombstone=TRUE WHERE kind='has_version' AND to_id=?`, cid); err != nil {
				t.Fatal(err)
			}
		}
	}
	setPublicationTimes(t, store, "paper-owner", doc, slot.Add(-4*time.Hour), slot.Add(-3*time.Hour))
	rec, err := svc.ObservePaperEditionCutoff(context.Background(), slot, slot.Add(-time.Hour), "", false)
	if err != nil || rec.Edition == nil || rec.Edition.UnavailableReason != "edition_broken_version_chain" {
		t.Fatalf("truncated chain did not refuse: %v %+v", err, rec.Edition)
	}
}
