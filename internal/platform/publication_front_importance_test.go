package platform

// Ways attaching front importance scores can fail:
//
//  1. A present, valid scores file attaches nothing, or attaches a score to
//     the wrong story.
//  2. A missing, corrupt, wrong-version or stale file changes the front
//     list (adds fields, errors, or reorders) instead of leaving it as it
//     was without scores.
//  3. A story revised after it was scored loses its score before the
//     scorer rescores it.
//  4. A rewritten file is not reread (the mtime cache serves old scores).
//  5. A section outside the four is attached, or a row with no section
//     (scored before sections existed) gains one.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func frontPageJSON(t *testing.T, svc *Service) (*FrontPage, string) {
	t.Helper()
	page, err := svc.ListFrontStories(context.Background(), 0, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return page, string(raw)
}

func writeScores(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write scores: %v", err)
	}
}

func TestFrontImportanceAttachesScoresAndFallsBack(t *testing.T) {
	f := newFrontFixture(t)
	_, baseline := frontPageJSON(t, f.svc)
	page, _ := frontPageJSON(t, f.svc)
	ids := map[string]string{}
	for _, s := range page.Stories {
		ids[s.Title] = s.PublicationID
	}

	path := filepath.Join(t.TempDir(), "scores.json")
	f.svc.SetFrontImportancePath(path)

	// Missing file: unchanged output.
	if _, got := frontPageJSON(t, f.svc); got != baseline {
		t.Fatalf("missing file changed the front list:\n got %s\nwant %s", got, baseline)
	}

	// Present file: harbor scored at an older revision (failure mode 3),
	// bridge scored promo, canal unscored. Subjective 1-10 importance is retired
	// and never attached, while Prominence, Promo, and Section attach cleanly.
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scored_at":"2026-10-14T00:00:00Z","scores":{
		%q:{"revision":1,"prominence":0.8,"importance":8,"promo":false,"section":"world","scored_at":"2026-10-14T00:00:00Z"},
		%q:{"revision":1,"prominence":0.2,"importance":2,"promo":true,"section":"sports","scored_at":"2026-10-14T00:00:00Z"},
		"pub-not-on-front":{"revision":1,"prominence":0.9}}}`, ids["Harbor reopens"], ids["Bridge closes"]))
	page, _ = frontPageJSON(t, f.svc)
	got := map[string]FrontStory{}
	for _, s := range page.Stories {
		got[s.Title] = s
	}
	if got["Harbor reopens"].Prominence == nil || *got["Harbor reopens"].Prominence != 0.8 || got["Harbor reopens"].Importance != 0 || got["Harbor reopens"].Promo {
		t.Fatalf("harbor = %+v, want prominence 0.8, importance 0 (retired), not promo", got["Harbor reopens"])
	}
	if got["Bridge closes"].Prominence == nil || *got["Bridge closes"].Prominence != 0.2 || got["Bridge closes"].Importance != 0 || !got["Bridge closes"].Promo {
		t.Fatalf("bridge = %+v, want prominence 0.2, importance 0 (retired), promo", got["Bridge closes"])
	}
	if got["Harbor reopens"].Section != "world" || got["Bridge closes"].Section != "" || got["Canal dredged"].Section != "" {
		t.Fatalf("sections = %q/%q/%q, want world, none (not a section), none (unscored)",
			got["Harbor reopens"].Section, got["Bridge closes"].Section, got["Canal dredged"].Section)
	}
	if got["Canal dredged"].Prominence != nil || got["Canal dredged"].Importance != 0 || got["Canal dredged"].Promo {
		t.Fatalf("canal = %+v, want no score", got["Canal dredged"])
	}
	if fmt.Sprint(storyIDs(page)) != "[Harbor reopens Canal dredged Bridge closes]" {
		t.Fatalf("scores reordered the server list: %v", storyIDs(page))
	}

	// Rewritten file is reread (failure mode 4).
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":3,"prominence":0.5,"promo":false}}}`, ids["Harbor reopens"]))
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
	page, _ = frontPageJSON(t, f.svc)
	for _, s := range page.Stories {
		if s.Title == "Harbor reopens" && (s.Prominence == nil || *s.Prominence != 0.5 || s.Section != "") {
			t.Fatalf("rewritten file not reread: harbor = %+v", s)
		}
		if s.Title == "Bridge closes" && (s.Prominence != nil || s.Promo) {
			t.Fatalf("rewritten file kept old bridge score: %+v", s)
		}
	}

	// Corrupt, wrong version, out-of-range prominence: unchanged output.
	for name, body := range map[string]string{
		"corrupt":      `{"version":1,"scores":{`,
		"version":      fmt.Sprintf(`{"version":2,"scores":{%q:{"revision":3,"prominence":0.5}}}`, ids["Harbor reopens"]),
		"out-of-range": fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":3,"prominence":1.5}}}`, ids["Harbor reopens"]),
	} {
		writeScores(t, path, body)
		later := time.Now().Add(time.Duration(len(name)) * time.Second)
		_ = os.Chtimes(path, later, later)
		if _, got := frontPageJSON(t, f.svc); got != baseline {
			t.Fatalf("%s file changed the front list:\n got %s\nwant %s", name, got, baseline)
		}
	}

	// Stale file (older than a day): unchanged output.
	writeScores(t, path, fmt.Sprintf(`{"version":1,"scores":{%q:{"revision":3,"prominence":0.5}}}`, ids["Harbor reopens"]))
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(path, old, old)
	if _, got := frontPageJSON(t, f.svc); got != baseline {
		t.Fatalf("stale file changed the front list:\n got %s\nwant %s", got, baseline)
	}

	// Removed file: unchanged output.
	_ = os.Remove(path)
	if _, got := frontPageJSON(t, f.svc); got != baseline {
		t.Fatalf("removed file changed the front list")
	}
}

func TestFrontImportanceSnapshotAtChecksModTimeAndScoredAt(t *testing.T) {
	observedAt := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
	before := observedAt.Add(-10 * time.Minute)
	after := observedAt.Add(5 * time.Minute)
	stale := observedAt.Add(-25 * time.Hour)

	path := filepath.Join(t.TempDir(), "scores.json")
	var cache frontImportanceCache
	cache.path = path

	writeAt := func(scoredAt string, modTime time.Time) {
		t.Helper()
		var body string
		if scoredAt != "" {
			body = fmt.Sprintf(`{"version":1,"scored_at":%q,"scores":{"pub-1":{"revision":1,"prominence":0.7,"section":"world"}}}`, scoredAt)
		} else {
			body = `{"version":1,"scores":{"pub-1":{"revision":1,"prominence":0.7,"section":"world"}}}`
		}
		writeScores(t, path, body)
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}

	// 1. Later file ModTime with earlier scored_at -> future_excluded.
	writeAt(before.Format(time.RFC3339), after)
	snap := cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayFutureExcluded || len(snap.scores) != 0 {
		t.Fatalf("later ModTime with earlier scored_at = %+v, want future_excluded", snap)
	}

	// 2. Backdated ModTime with later scored_at -> future_excluded.
	writeAt(after.Format(time.RFC3339), before)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayFutureExcluded || len(snap.scores) != 0 {
		t.Fatalf("earlier ModTime with later scored_at = %+v, want future_excluded", snap)
	}

	// 3. No scored_at and later ModTime -> future_excluded.
	writeAt("", after)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayFutureExcluded || len(snap.scores) != 0 {
		t.Fatalf("no scored_at with later ModTime = %+v, want future_excluded", snap)
	}

	// 4. Legitimate historical fixture (both ModTime and scored_at <= observedAt, within 24h) -> present.
	writeAt(before.Format(time.RFC3339), before)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayPresent || len(snap.scores) != 1 {
		t.Fatalf("legitimate historical overlay = %+v, want present with 1 score", snap)
	}

	// 5. Legitimate historical fixture without scored_at (ModTime <= observedAt, within 24h) -> present.
	writeAt("", before)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayPresent || len(snap.scores) != 1 {
		t.Fatalf("historical overlay without scored_at = %+v, want present with 1 score", snap)
	}

	// 6. Stale scored_at with matching historical ModTime -> stale.
	writeAt(stale.Format(time.RFC3339), stale)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayStale || len(snap.scores) != 0 {
		t.Fatalf("stale historical overlay = %+v, want stale", snap)
	}

	// 7. Stale ModTime (>24h old) even if scored_at is recent -> stale (parity with loadWithList).
	writeAt(before.Format(time.RFC3339), stale)
	snap = cache.snapshotAt(observedAt)
	if snap.status != PaperScoreOverlayStale || len(snap.scores) != 0 {
		t.Fatalf("stale ModTime overlay = %+v, want stale", snap)
	}
}
