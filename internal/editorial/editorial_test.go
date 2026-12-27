package editorial

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Failure list, written before implementation:
//   - default an absent score or forecast to 0.5;
//   - let a queued old revision inherit a forecast bound to another revision;
//   - produce different results for out-of-order arrivals, duplicate delivery,
//     incremental replay and full reconstruction at the same head/clock;
//   - read wall-clock time inside the reducer or ignore explicit expiry boundaries;
//   - commit a cursor without its story state (partial apply) or leave a stale
//     witness readable after head advance;
//   - lose a rebuilt read model or overwrite an existing one.

func f64(v float64) *float64    { return &v }
func tp(v time.Time) *time.Time { return &v }

func at(sec int) time.Time { return time.Date(2026, 12, 27, 12, 0, sec, 0, time.UTC) }

func baseEvents() []Event {
	exp := at(3600)
	return []Event{
		{OpID: "op-1", Sequence: 1, Kind: KindRevisionQueued, StoryID: "story-a", RevisionID: "rev-a1", Section: "World", Version: 1, ContentDigest: "digest-a1", Eligibility: "news"},
		{OpID: "op-2", Sequence: 2, Kind: KindRevisionPublished, StoryID: "story-a", RevisionID: "rev-a1", Section: "World", Version: 1, ContentDigest: "digest-a1", Eligibility: "news"},
		{OpID: "op-3", Sequence: 3, Kind: KindForecastRecorded, StoryID: "story-a", ForecastID: "fc-b", ForecastRevisionID: "rev-b1", Probability: f64(0), ForecastBasis: "explicit zero", Calibration: "cal-1", ExpiresAt: tp(exp)},
		{OpID: "op-4", Sequence: 4, Kind: KindRevisionQueued, StoryID: "story-a", RevisionID: "rev-b1", Section: "World", Version: 2, ContentDigest: "digest-b1", Eligibility: "news"},
		{OpID: "op-5", Sequence: 5, Kind: KindRevisionPublished, StoryID: "story-a", RevisionID: "rev-b1", Section: "World", Version: 2, ContentDigest: "digest-b1", Eligibility: "news"},
		{OpID: "op-6", Sequence: 6, Kind: KindScoreRecorded, StoryID: "story-a", RevisionID: "rev-a1", Score: f64(0), ScoreBasis: "explicit-zero-basis"},
		{OpID: "op-7", Sequence: 7, Kind: KindScoreRecorded, StoryID: "story-b", RevisionID: "rev-b2", Score: f64(0), ScoreBasis: "explicit-zero-basis"},
		{OpID: "op-8", Sequence: 8, Kind: KindRevisionPublished, StoryID: "story-b", RevisionID: "rev-b2", Section: "US", Version: 1, ContentDigest: "digest-b2", Eligibility: "news"},
		{OpID: "op-9", Sequence: 9, Kind: KindRevisionPublished, StoryID: "story-c", RevisionID: "rev-c1", Section: "Sports", Version: 1, ContentDigest: "digest-c1", Eligibility: "news"},
		{OpID: "op-10", Sequence: 10, Kind: KindScoreRecorded, StoryID: "story-c", RevisionID: "rev-c1", Score: f64(1), ScoreBasis: "high-basis"},
	}
}

func TestExplicitZeroAbsentForecastBindingTiesAndHistory(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	cur, err := p.Apply(ctx, baseEvents())
	if err != nil {
		t.Fatal(err)
	}
	if cur.HeadSequence != 10 || cur.EventCount != 10 {
		t.Fatalf("cursor = %+v", cur)
	}
	opts := WitnessOptions{Head: 10, Clock: at(10), Calibration: "cal-1", Eligibility: "news"}
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Lead: story-c has score 1; story-b active revision has explicit 0
	// (present) and precedes story-a whose active revision has absent score
	// (the score recorded on old rev-a1 is not inherited by rev-b1).
	if len(w.Stories) != 3 || !w.Stories[0].Lead || w.Stories[0].StoryID != "story-c" {
		t.Fatalf("lead ordering = %+v", w.Stories)
	}
	if w.Stories[1].StoryID != "story-b" || w.Stories[2].StoryID != "story-a" {
		t.Fatalf("explicit-zero/absent ordering = %+v", w.Stories)
	}
	var sb *WitnessStory
	for i := range w.Stories {
		if w.Stories[i].StoryID == "story-b" {
			sb = &w.Stories[i]
		}
	}
	if sb == nil || len(sb.Revisions) != 1 || !sb.Revisions[0].ScorePresent || sb.Revisions[0].Score != 0 || sb.Revisions[0].ScoreBasis != "explicit-zero-basis" {
		t.Fatalf("active explicit zero = %+v", sb)
	}
	// Explicit zero score is present with its basis, not absent.
	var a *WitnessStory
	for i := range w.Stories {
		if w.Stories[i].StoryID == "story-a" {
			a = &w.Stories[i]
		}
	}
	if a == nil {
		t.Fatal("story-a missing")
	}
	var revA1 *WitnessRevision
	for i := range a.Revisions {
		if a.Revisions[i].RevisionID == "rev-a1" {
			revA1 = &a.Revisions[i]
		}
	}
	if revA1 == nil || !revA1.ScorePresent || revA1.Score != 0 || revA1.ScoreBasis != "explicit-zero-basis" {
		t.Fatalf("explicit zero score = %+v", revA1)
	}
	// Forecast is bound to rev-b1 only; rev-a1 never inherits it, and the
	// explicit zero probability is present (not absent/0.5).
	if len(a.Forecasts) != 1 || a.Forecasts[0].ForecastID != "fc-b" || a.Forecasts[0].RevisionID != "rev-b1" ||
		!a.Forecasts[0].ProbabilityPresent || a.Forecasts[0].Probability != 0 {
		t.Fatalf("forecasts = %+v", a.Forecasts)
	}
	if !strings.Contains(a.LeadBasis, "score=absent") || !strings.Contains(a.LeadBasis, "revision=rev-b1") {
		t.Fatalf("lead basis = %q", a.LeadBasis)
	}
	// Expiry boundary: before expiry active, at expiry expired with history ref.
	before, err := p.Witness(ctx, WitnessOptions{Head: 10, Clock: at(3599), Calibration: "cal-1", Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	boundary, err := p.Witness(ctx, WitnessOptions{Head: 10, Clock: at(3600), Calibration: "cal-1", Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	if before.Digest == boundary.Digest {
		t.Fatal("expiry boundary did not change witness")
	}
	var fcBefore, fcBoundary *WitnessForecast
	for i := range before.Stories {
		if before.Stories[i].StoryID == "story-a" {
			fcBefore = &before.Stories[i].Forecasts[0]
		}
	}
	for i := range boundary.Stories {
		if boundary.Stories[i].StoryID == "story-a" {
			fcBoundary = &boundary.Stories[i].Forecasts[0]
		}
	}
	if fcBefore == nil || fcBefore.Expired || fcBoundary == nil || !fcBoundary.Expired {
		t.Fatalf("expiry before=%+v boundary=%+v", fcBefore, fcBoundary)
	}
	foundExpiredRef := false
	for _, h := range boundary.Historical {
		if strings.Contains(h.Ref, "fc-b") && strings.Contains(h.Ref, "expired") {
			foundExpiredRef = true
		}
	}
	if !foundExpiredRef {
		t.Fatalf("expired forecast historical ref missing: %+v", boundary.Historical)
	}
	// Other calibration/eligibility does not substitute the forecast/rev.
	otherCal, err := p.Witness(ctx, WitnessOptions{Head: 10, Clock: at(10), Calibration: "cal-2", Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	var otherA *WitnessStory
	for i := range otherCal.Stories {
		if otherCal.Stories[i].StoryID == "story-a" {
			otherA = &otherCal.Stories[i]
		}
	}
	if otherA == nil || len(otherA.Forecasts) != 0 {
		t.Fatalf("foreign calibration forecast substituted: %+v", otherA)
	}
	otherElig, err := p.Witness(ctx, WitnessOptions{Head: 10, Clock: at(10), Calibration: "cal-1", Eligibility: "opinion"})
	if err != nil {
		t.Fatal(err)
	}
	if len(otherElig.Stories) != 0 {
		t.Fatalf("eligibility filter returned stories: %+v", otherElig.Stories)
	}
}

func TestQueuedOldRevisionDoesNotInheritLaterForecast(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	events := []Event{
		{OpID: "q1", Sequence: 1, Kind: KindRevisionQueued, StoryID: "s", RevisionID: "old", Section: "World", Version: 1, ContentDigest: "old", Eligibility: "news"},
		{OpID: "q2", Sequence: 2, Kind: KindRevisionPublished, StoryID: "s", RevisionID: "old", Section: "World", Version: 1, ContentDigest: "old", Eligibility: "news"},
		{OpID: "q3", Sequence: 3, Kind: KindForecastRecorded, StoryID: "s", ForecastID: "later", ForecastRevisionID: "new", Probability: f64(0.9), ForecastBasis: "for new", Calibration: "c", ExpiresAt: tp(at(1000))},
		{OpID: "q4", Sequence: 4, Kind: KindRevisionQueued, StoryID: "s", RevisionID: "new", Section: "World", Version: 2, ContentDigest: "new", Eligibility: "news"},
		{OpID: "q5", Sequence: 5, Kind: KindRevisionPublished, StoryID: "s", RevisionID: "new", Section: "World", Version: 2, ContentDigest: "new", Eligibility: "news"},
	}
	if _, err := p.Apply(ctx, events); err != nil {
		t.Fatal(err)
	}
	w, err := p.Witness(ctx, WitnessOptions{Head: 5, Clock: at(10), Calibration: "c", Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Stories) != 1 || w.Stories[0].LeadRevision != "new" {
		t.Fatalf("story = %+v", w.Stories)
	}
	if len(w.Stories[0].Forecasts) != 1 || w.Stories[0].Forecasts[0].RevisionID != "new" {
		t.Fatalf("forecast binding = %+v", w.Stories[0].Forecasts)
	}
	// Verify old revision witness has no forecast even though old was
	// published before the forecast arrived.
	for _, r := range w.Stories[0].Revisions {
		if r.RevisionID == "old" && r.Status != "published" {
			t.Fatalf("old status = %+v", r)
		}
	}
	if strings.Contains(w.Stories[0].Revisions[0].RevisionID, "inherit") {
		t.Fatal("unreachable")
	}
	// A witness where only old is eligible history must not list later
	// forecast under old revision: check forecast list has no old revision.
	for _, f := range w.Stories[0].Forecasts {
		if f.RevisionID == "old" {
			t.Fatal("old revision inherited later forecast")
		}
	}
}

func TestIncrementalOutOfOrderDuplicateRollbackAndFullWitnessParity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p, err := Open(filepath.Join(dir, "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	all := baseEvents()
	// Apply a first batch out of order: seq 5, 2, 8, 1 then duplicate seq 2.
	batch1 := []Event{all[4], all[1], all[7], all[0], all[1]}
	c1, err := p.Apply(ctx, batch1)
	if err != nil {
		t.Fatal(err)
	}
	if c1.HeadSequence != 8 {
		t.Fatalf("head = %d", c1.HeadSequence)
	}
	// Conflicting duplicate is refused and rolls back everything.
	conflict := all[1]
	conflict.ContentDigest = "changed"
	if _, err := p.Apply(ctx, []Event{conflict}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("conflicting duplicate = %v", err)
	}
	if cur, _ := p.Cursor(ctx); cur != c1 {
		t.Fatalf("conflict changed cursor: %+v -> %+v", c1, cur)
	}
	// Failure mid-apply rolls back events, story rows and cursor atomically.
	failureHook = func() error { return errors.New("injected failure") }
	_, err = p.Apply(ctx, []Event{all[2], all[5]})
	failureHook = nil
	if err == nil {
		t.Fatal("injected failure succeeded")
	}
	if cur, _ := p.Cursor(ctx); cur != c1 {
		t.Fatalf("failed apply changed cursor: %+v -> %+v", c1, cur)
	}
	// The failed events must not be present: applying them now succeeds.
	c2, err := p.Apply(ctx, []Event{all[2], all[5], all[3], all[6], all[8], all[9]})
	if err != nil {
		t.Fatal(err)
	}
	if c2.HeadSequence != 10 || c2.EventCount != 10 {
		t.Fatalf("cursor after full apply = %+v", c2)
	}
	opts := WitnessOptions{Head: 10, Clock: at(10), Calibration: "cal-1", Eligibility: "news"}
	inc, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	full, err := FullWitness(all, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inc, full) || inc.Digest != full.Digest {
		a, _ := json.Marshal(inc)
		b, _ := json.Marshal(full)
		t.Fatalf("incremental != full:\ninc=%s\nfull=%s", a, b)
	}
	// Fixed-head freshness: head behind cursor is refused, ahead is refused.
	if _, err := p.Witness(ctx, WitnessOptions{Head: 5, Clock: at(10), Calibration: "cal-1", Eligibility: "news"}); !errors.Is(err, ErrStaleHead) {
		t.Fatalf("stale head = %v", err)
	}
	if _, err := p.Witness(ctx, WitnessOptions{Head: 11, Clock: at(10), Calibration: "cal-1", Eligibility: "news"}); !errors.Is(err, ErrFutureHead) {
		t.Fatalf("future head = %v", err)
	}
	// Loss/rebuild: close, remove projection, rebuild from event log.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	path := p.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"-wal", "-shm"} {
		_ = os.Remove(path + s)
	}
	rebuilt, err := Rebuild(ctx, path, all)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	rw, err := rebuilt.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if rw.Digest != inc.Digest || !reflect.DeepEqual(rw, inc) {
		t.Fatalf("rebuilt witness differs")
	}
	if _, err := Rebuild(ctx, path, all); err == nil {
		t.Fatal("rebuild overwrote existing projection")
	}
}

func TestCorrectionsSupersessionWithdrawalAndTieDeterminism(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tieStory := []Event{
		{OpID: "c1", Sequence: 1, Kind: KindRevisionPublished, StoryID: "a-story", RevisionID: "a1", Section: "World", Version: 1, ContentDigest: "a1", Eligibility: "news"},
		{OpID: "c2", Sequence: 2, Kind: KindRevisionPublished, StoryID: "b-story", RevisionID: "b1", Section: "World", Version: 1, ContentDigest: "b1", Eligibility: "news"},
		{OpID: "c3", Sequence: 3, Kind: KindScoreRecorded, StoryID: "a-story", RevisionID: "a1", Score: f64(0.5), ScoreBasis: "same"},
		{OpID: "c4", Sequence: 4, Kind: KindScoreRecorded, StoryID: "b-story", RevisionID: "b1", Score: f64(0.5), ScoreBasis: "same"},
		{OpID: "c5", Sequence: 5, Kind: KindRevisionPublished, StoryID: "a-story", RevisionID: "a2", Section: "World", Version: 2, ContentDigest: "a2", Eligibility: "news"},
		{OpID: "c6", Sequence: 6, Kind: KindRevisionCorrected, StoryID: "a-story", RevisionID: "a2", Section: "World", Version: 2, ContentDigest: "a2", CorrectsRevisionID: "a1", HistoricalRef: "revision:a1:corrected-by:a2"},
		{OpID: "c7", Sequence: 7, Kind: KindRevisionWithdrawn, StoryID: "b-story", WithdrawsRevisionID: "b1", HistoricalRef: "revision:b1:withdrawn"},
	}
	if _, err := p.Apply(ctx, tieStory); err != nil {
		t.Fatal(err)
	}
	w, err := p.Witness(ctx, WitnessOptions{Head: 7, Clock: at(10), Calibration: "", Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	// b-story is withdrawn, so a-story is the only active story and lead.
	if len(w.Stories) != 1 || w.Stories[0].StoryID != "a-story" {
		t.Fatalf("stories = %+v", w.Stories)
	}
	if w.Stories[0].LeadRevision != "a2" {
		t.Fatalf("lead revision = %q", w.Stories[0].LeadRevision)
	}
	// Correction and withdrawal render historical refs; ordered ids exact.
	refs := map[string]bool{}
	for _, h := range w.Historical {
		refs[h.Ref] = true
	}
	if !refs["revision:a1:corrected-by:a2"] || !refs["revision:b1:withdrawn"] {
		t.Fatalf("historical refs = %+v", w.Historical)
	}
	if !reflect.DeepEqual(w.Stories[0].OrderedIDs, []string{"a1", "a2"}) {
		t.Fatalf("ordered ids = %v", w.Stories[0].OrderedIDs)
	}
	// Deterministic tie order when scores/sections equal: story id a < b.
	p2, err := Open(filepath.Join(t.TempDir(), "proj2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()
	tie := tieStory[:4]
	if _, err := p2.Apply(ctx, tie); err != nil {
		t.Fatal(err)
	}
	tw, err := p2.Witness(ctx, WitnessOptions{Head: 4, Clock: at(10), Eligibility: "news"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tw.Stories) != 2 || tw.Stories[0].StoryID != "a-story" || tw.Stories[1].StoryID != "b-story" {
		t.Fatalf("tie order = %+v", tw.Stories)
	}
}
