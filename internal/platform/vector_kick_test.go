package platform

// A capture write hands the vector worker the ids of the captures it wrote
// (station E1 of docs/design/entity-layer-2026-11-20.md). Failure modes
// guarded:
//
//   1. a capture written while the worker is idle waits the idle interval
//      (five minutes in production) for its vector, so the event flush, which
//      fires 60 s after the first queued capture, asks about captures that
//      have none;
//   2. the wake runs the full pass, whose count queries over every projected
//      capture (10 to 18 s at 228,000) would then run back to back;
//   3. a wake cuts a back-off short, or a stream of writes makes embedder
//      calls while the embedder is refusing;
//   4. a just-written capture waits behind an older backlog while the worker
//      is idle (the step reads no backlog; during a pass that is working the
//      next pass covers it);
//   5. a capture the ids wake skipped (set full, restart) is lost: the full
//      pass must still find it;
//   6. an owner-private or already-embedded capture is embedded by the wake;
//   7. a capture written while a full pass runs waits for the pass's end (on
//      the paper's store, passes back to back for ten minutes, 2026-12-25);
//   8. a capture served from inside the pass is embedded again by its walk;
//   9. a steady stream of served captures makes full passes run back to back.

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

// startIdleWorker starts the worker with an idle interval of an hour and
// waits for its first pass (nothing to embed) to finish, so what happens next
// is the idle wait and only a wake ends it.
func startIdleWorker(t *testing.T, f *vecFixture, backoff time.Duration) {
	t.Helper()
	oStart, oIdle, oCheck, oBack, oMax := vectorStartDelay, vectorIdleInterval, vectorInboxCheckEvery, vectorBackoffStart, vectorBackoffMax
	vectorStartDelay, vectorIdleInterval, vectorInboxCheckEvery = 0, time.Hour, time.Hour
	vectorBackoffStart, vectorBackoffMax = backoff, backoff
	ctx, cancel := context.WithCancel(context.Background())
	f.svc.StartVectorWorker(ctx)
	// The worker read its timings; put them back now (see StartVectorWorker).
	vectorStartDelay, vectorIdleInterval, vectorInboxCheckEvery, vectorBackoffStart, vectorBackoffMax = oStart, oIdle, oCheck, oBack, oMax
	t.Cleanup(cancel)
	deadline := time.Now().Add(10 * time.Second)
	for !f.store.VectorsReady() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // the first pass is over; the worker is in its idle wait
}

func waitCount(t *testing.T, f *vecFixture, table string, want int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for f.count(t, table) < want {
		if time.Now().After(deadline) {
			t.Fatalf("%s has %d rows after %s, want %d", table, f.count(t, table), within, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCaptureWriteEmbedsTheCaptureWithoutWaitingTheIdleIntervalOrRunningTheFullPass(t *testing.T) {
	f := newVecFixture(t)
	logs := fullTextLog(t)
	startIdleWorker(t, f, 20*time.Millisecond)
	before := vectorWholeTableQueries.Load()
	mark := len(logs.String())
	f.capture(t, "o1", "c1", "k1", "Harbor reopens", "the harbor reopened today", time.Now().UTC(), false)
	waitCount(t, f, "vec_captures", 1, 10*time.Second)
	time.Sleep(200 * time.Millisecond)
	if n := vectorWholeTableQueries.Load() - before; n != 0 {
		t.Fatalf("a wake issued %d count or gap queries over the whole projection, want 0", n)
	}
	if strings.Contains(logs.String()[mark:], "op=embed_gap") {
		t.Fatalf("a full pass ran after the write:\n%s", logs.String()[mark:])
	}
}

func TestManyCaptureWritesWhileTheWorkerRunsAreEmbeddedByIdsWithNoFullPass(t *testing.T) {
	f := newVecFixture(t)
	startIdleWorker(t, f, 20*time.Millisecond)
	before := vectorWholeTableQueries.Load()
	for i := 0; i < 12; i++ {
		f.capture(t, "o1", "c1", fmt.Sprintf("burst-%d", i), "Burst", fmt.Sprintf("burst text number%d", i), time.Now().UTC(), false)
	}
	waitCount(t, f, "vec_captures", 12, 20*time.Second)
	time.Sleep(200 * time.Millisecond)
	if n := vectorWholeTableQueries.Load() - before; n != 0 {
		t.Fatalf("%d whole-projection queries for 12 writes, want 0", n)
	}
	if got := f.emb.Inputs.Load(); got != 12 {
		t.Fatalf("%d inputs embedded for 12 captures", got)
	}
}

func TestTheIdsWakeEmbedsOnlyEligibleCapturesThatLackAVector(t *testing.T) {
	f := newVecFixture(t)
	startIdleWorker(t, f, 20*time.Millisecond)
	f.capture(t, "o1", "c1", "pub", "Public", "public text", time.Now().UTC(), false)
	waitCount(t, f, "vec_captures", 1, 10*time.Second)
	inputs := f.emb.Inputs.Load()
	// the same capture written again, and an owner-private one
	f.capture(t, "o1", "c1", "pub", "Public", "public text", time.Now().UTC(), false)
	f.capture(t, "o1", "c1", "priv", "Private", "private text", time.Now().UTC(), true)
	time.Sleep(500 * time.Millisecond)
	if got := f.emb.Inputs.Load(); got != inputs {
		t.Fatalf("the wake embedded %d more inputs, want none (one has its vector, one is private)", got-inputs)
	}
	if f.count(t, "vec_captures") != 1 {
		t.Fatalf("%d vector rows, want 1", f.count(t, "vec_captures"))
	}
}

func TestJustWrittenCapturesAreEmbeddedBeforeAnOlderBacklog(t *testing.T) {
	f := newVecFixture(t)
	f.captures(t, "o1", "c1", "old", 40, time.Now().UTC().Add(-100*time.Hour), func(i int) string { return fmt.Sprintf("old text number%d", i) }, time.Minute)
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The backlog was named when written; here it stands for captures the
	// worker has not reached (a restart forgot their ids), so the set is
	// emptied and only the new capture is named.
	f.store.takePendingCaptures()
	obj := f.capture(t, "o1", "c1", "new", "New", "new text", time.Now().UTC(), false)
	n, err := f.svc.runCaptureIDStep(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("step embedded %d, err %v", n, err)
	}
	if f.count(t, "vec_captures") != 1 {
		t.Fatalf("%d vectors; only the new capture should have one", f.count(t, "vec_captures"))
	}
	var id string
	_ = f.store.corpus().QueryRow(`SELECT capture_id FROM vec_captures`).Scan(&id)
	if id != obj.CanonicalID {
		t.Fatalf("embedded %s, want the new capture %s", id, obj.CanonicalID)
	}
}

func TestWhenTheIdSetIsFullNothingIsLostTheFullPassFindsIt(t *testing.T) {
	f := newVecFixture(t)
	old := vectorPendingMax
	vectorPendingMax = 3
	defer func() { vectorPendingMax = old }()
	for i := 0; i < 10; i++ {
		f.capture(t, "o1", "c1", fmt.Sprintf("many-%d", i), "Many", fmt.Sprintf("many text number%d", i), time.Now().UTC(), false)
	}
	if n := f.store.pendingCaptureCount(); n > 3 {
		t.Fatalf("%d ids held, the set holds at most 3", n)
	}
	held := f.store.takePendingCaptures()
	for i := 7; i < 10; i++ {
		want := mustCaptureID(t, "o1", fmt.Sprintf("many-%d", i))
		found := false
		for _, id := range held {
			found = found || id == want
		}
		if !found {
			t.Fatalf("the newest capture many-%d was dropped; held %v", i, held)
		}
	}
	f.pass(t)
	if f.count(t, "vec_captures") != 10 {
		t.Fatalf("%d vectors after the full pass, want 10", f.count(t, "vec_captures"))
	}
}

// attemptEmbedder records the time of every call to the embedder, successful
// or not.
type attemptEmbedder struct {
	inner embedder.Embedder
	mu    sync.Mutex
	at    []time.Time
}

func (a *attemptEmbedder) note() { a.mu.Lock(); a.at = append(a.at, time.Now()); a.mu.Unlock() }
func (a *attemptEmbedder) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.at)
}
func (a *attemptEmbedder) Health(ctx context.Context) error { a.note(); return a.inner.Health(ctx) }
func (a *attemptEmbedder) Embed(ctx context.Context, in []string) ([][]float32, error) {
	a.note()
	return a.inner.Embed(ctx, in)
}

func TestWritesDuringABackOffMakeNoEmbedderCallAndAreEmbeddedWhenItEnds(t *testing.T) {
	f := newVecFixture(t)
	logs := fullTextLog(t)
	att := &attemptEmbedder{inner: f.emb}
	f.store.SetEmbedder(att)
	startIdleWorker(t, f, 3*time.Second)
	f.emb.Down.Store(true)
	f.capture(t, "o1", "c1", "first", "First", "first text", time.Now().UTC(), false)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "embedder down, backing off") {
		if time.Now().After(deadline) {
			t.Fatalf("no back-off:\n%s", logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	calls := att.count()
	for i := 0; i < 6; i++ {
		f.capture(t, "o1", "c1", fmt.Sprintf("during-%d", i), "During", fmt.Sprintf("during text number%d", i), time.Now().UTC(), false)
		time.Sleep(40 * time.Millisecond)
	}
	if time.Since(start) < 500*time.Millisecond {
		time.Sleep(500*time.Millisecond - time.Since(start))
	}
	// the back-off is 3 s; at about 500 ms after it began the embedder has
	// not been asked.
	if got := att.count(); got != calls {
		t.Fatalf("%d embedder calls during the back-off, want none", got-calls)
	}
	f.emb.Down.Store(false)
	waitCount(t, f, "vec_captures", 7, 20*time.Second)
}

func TestIdStepsWriteOneSummaryLineAndNoLinePerStep(t *testing.T) {
	f := newVecFixture(t)
	logs := fullTextLog(t)
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The interval is this store's own: a worker an earlier test started may
	// still be stopping, and it reads its own.
	setEvery := func(d time.Duration) {
		l := &f.store.vec.stepLog
		l.mu.Lock()
		defer l.mu.Unlock()
		l.every = d
	}
	setEvery(time.Hour)
	f.store.takePendingCaptures()
	for i := 0; i < 3; i++ {
		f.capture(t, "o1", "c1", fmt.Sprintf("s-%d", i), "S", fmt.Sprintf("step text number%d", i), time.Now().UTC(), false)
		if n, err := f.svc.runCaptureIDStep(context.Background()); err != nil || n != 1 {
			t.Fatalf("step %d: %d, %v", i, n, err)
		}
	}
	if strings.Contains(logs.String(), "corpusd vectors ids") {
		t.Fatalf("a line per step:\n%s", logs.String())
	}
	setEvery(time.Nanosecond)
	f.capture(t, "o1", "c1", "s-last", "S", "last text", time.Now().UTC(), false)
	if _, err := f.svc.runCaptureIDStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "corpusd vectors ids steps=4 named=4 embedded=4") {
		t.Fatalf("no summary line:\n%s", logs.String())
	}
}

// writingEmbedder runs write once, during the first call of the named kind,
// and records the inputs in the order they were asked.
type writingEmbedder struct {
	inner    embedder.Embedder
	inHealth bool
	write    func()
	once     sync.Once
	asked    []string
}

func (w *writingEmbedder) Health(ctx context.Context) error {
	if w.inHealth {
		w.once.Do(w.write)
	}
	return w.inner.Health(ctx)
}
func (w *writingEmbedder) Embed(ctx context.Context, in []string) ([][]float32, error) {
	w.asked = append(w.asked, in...)
	if !w.inHealth {
		w.once.Do(w.write)
	}
	return w.inner.Embed(ctx, in)
}

func (w *writingEmbedder) places(text string) (at []int) {
	for i, in := range w.asked {
		if strings.Contains(in, text) {
			at = append(at, i)
		}
	}
	return at
}

func TestACaptureWrittenDuringAPassGoesBeforeThePassesNextStory(t *testing.T) { // 7
	for _, c := range []struct {
		name     string
		inHealth bool
		place    int
	}{{"while the first story is embedded", false, 4}, {"before the stories are listed", true, 0}} {
		f := newVecFixture(t)
		for i := 0; i < 3; i++ {
			f.story(t, fmt.Sprintf("doc-%d", i), 1, fmt.Sprintf("Story %d", i), storyText(fmt.Sprintf("tag%d", i)), time.Time{})
		}
		w := &writingEmbedder{inner: f.emb, inHealth: c.inHealth, write: func() {
			f.capture(t, "o1", "c1", "fresh", "Fresh", "fresh capture text", time.Now().UTC(), false)
		}}
		f.store.SetEmbedder(w)
		res := f.pass(t)
		if res.StoryVersions != 3 || res.Captures != 1 || res.Served != 1 || f.count(t, "vec_captures") != 1 || f.count(t, "vec_story_passages") != 12 {
			t.Fatalf("%s: %+v, %d captures, %d passages", c.name, res, f.count(t, "vec_captures"), f.count(t, "vec_story_passages"))
		}
		if at := w.places("fresh capture text"); len(at) != 1 || at[0] != c.place {
			t.Fatalf("%s: the capture was asked at %v, want once at %d", c.name, at, c.place)
		}
	}
}

func TestACaptureServedDuringTheBacklogWalkIsEmbeddedOnce(t *testing.T) { // 8
	f := newVecFixture(t)
	f.captures(t, "o1", "c1", "old", 6, time.Now().UTC().Add(-100*time.Hour), func(i int) string { return fmt.Sprintf("old text number%d", i) }, time.Minute)
	w := &writingEmbedder{inner: f.emb, write: func() {
		// Named again while the first batch is embedded: rows of the page read.
		for i := 0; i < 6; i++ {
			f.store.NoteCapturesWritten(mustCaptureID(t, "o1", fmt.Sprintf("old-%d", i)))
		}
	}}
	f.store.SetEmbedder(w)
	res := f.pass(t)
	if f.count(t, "vec_captures") != 6 || len(w.asked) != 6 || res.Captures != 6 {
		t.Fatalf("%d vectors, %d inputs asked, %+v; want 6 captures asked once each", f.count(t, "vec_captures"), len(w.asked), res)
	}
}

func TestAPassThatOnlyServedNamedCapturesIsNotFollowedAtOnce(t *testing.T) { // 9
	f := newVecFixture(t)
	f.capture(t, "o1", "c1", "k", "Page", "text", time.Now().UTC(), false)
	res, err := f.svc.RunVectorPass(context.Background())
	if err != nil || res.Captures != 1 || res.Served != 1 || res.Worked() {
		t.Fatalf("%+v %v", res, err)
	}
}

// A capture written while the pass serves another is served before the captures
// are counted: it is in no gap, no page is read for it, and nothing remains.
func TestACaptureServedDuringAPassIsNotCountedInTheGap(t *testing.T) { // 10
	f := newVecFixture(t)
	for i := 0; i < 2; i++ {
		f.story(t, fmt.Sprintf("doc-%d", i), 1, fmt.Sprintf("Story %d", i), storyText(fmt.Sprintf("tag%d", i)), time.Time{})
	}
	f.capture(t, "o1", "c1", "first", "First", "first capture text", time.Now().UTC(), false)
	f.store.SetEmbedder(&writingEmbedder{inner: f.emb, write: func() {
		f.capture(t, "o1", "c1", "second", "Second", "second capture text", time.Now().UTC(), false)
	}})
	pages := 0
	captureGapBatchHook = func() { pages++ }
	defer func() { captureGapBatchHook = nil }()
	res, err := f.svc.RunVectorPass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Served != 2 || res.CaptureGap != 0 || pages != 0 || f.store.VectorRemaining() != 0 {
		t.Fatalf("%+v, %d gap pages, %d remaining; want 2 served and no gap", res, pages, f.store.VectorRemaining())
	}
}

// What serve embedded out of a page already read counts as held, and leaves
// the remaining count.
func TestTheGapLineIsExactWhenPartOfThePageWasServed(t *testing.T) { // 11
	f := newVecFixture(t)
	f.captures(t, "o1", "c1", "old", 6, time.Now().UTC().Add(-100*time.Hour), func(i int) string { return fmt.Sprintf("old text number%d", i) }, time.Minute)
	f.store.takePendingCaptures()
	f.store.SetEmbedder(&writingEmbedder{inner: f.emb, write: func() {
		for i := 0; i < 6; i++ {
			f.store.NoteCapturesWritten(mustCaptureID(t, "o1", fmt.Sprintf("old-%d", i)))
		}
	}})
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	f.pass(t)
	var last string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "op=embed_gap shape=captures") {
			last = l
		}
	}
	if !strings.Contains(last, " have=6 want=6 remaining=0 ") {
		t.Fatalf("last gap line %q, want have=6 want=6 remaining=0", last)
	}
}

func TestANamedCaptureThatCannotBeEmbeddedIsCountedSkipped(t *testing.T) { // 12
	f := newVecFixture(t)
	f.capture(t, "o1", "c1", "secret", "Secret", "private text", time.Now().UTC(), true)
	f.store.NoteCapturesWritten(mustCaptureID(t, "o1", "secret"))
	if res, err := f.svc.RunVectorPass(context.Background()); err != nil || res.Skipped != 1 || res.Captures != 0 || res.Worked() {
		t.Fatalf("%+v (%v), want one skipped", res, err)
	}
}

func TestACaptureSkippedByServeIsNotRetriedInTheSamePass(t *testing.T) { // 13
	f := newVecFixture(t)
	base := time.Now().UTC().Add(-2 * time.Hour)
	good := f.capture(t, "o1", "c1", "good", "Good", "good capture text", base, false).CanonicalID
	if err := f.store.ensureVectorTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Only bad is named; good must be picked up by the gap walk while bad is
	// tried once by serve() and skipped for the rest of this pass.
	f.store.takePendingCaptures()
	bad := f.capture(t, "o1", "c1", "bad", "BADONE", "bad capture text", base.Add(time.Minute), false).CanonicalID
	r := &refusing{inner: f.emb, net: func(in string) bool { return strings.Contains(in, "BADONE") }}
	w := &writingEmbedder{inner: r, write: func() {}}
	f.store.SetEmbedder(w)
	logs := fullTextLog(t)
	res, err := f.svc.RunVectorPass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Captures != 1 || res.Skipped != 1 || f.count(t, "vec_captures") != 1 {
		t.Fatalf("pass 0: %+v vec_captures=%d, want 1 embedded and 1 skipped", res, f.count(t, "vec_captures"))
	}
	// embedInputs tries the batch once and then each item once inside the single
	// serve() call (2 total); a retry in the gap walk would ask 4 times.
	if badCalls := len(w.places("BADONE")); badCalls != 2 {
		t.Fatalf("BADONE asked %d times in one pass, want 2 (1 batch + 1 singleton in serve(); good=%s bad=%s)", badCalls, good, bad)
	}
	line := "capture=" + bad + " could not be embedded now"
	if got := strings.Count(logs.String(), line); got != 1 {
		t.Fatalf("skip log count %d, want 1:\n%s", got, logs.String())
	}
	var last string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "op=embed_gap shape=captures") {
			last = l
		}
	}
	if !strings.Contains(last, " have=1 want=1 remaining=0 ") {
		t.Fatalf("last gap line %q, want have=1 want=1 remaining=0", last)
	}
	// Repaired on the next pass: the capture is tried again and embedded.
	f.store.SetEmbedder(f.emb)
	res2, err := f.svc.RunVectorPass(context.Background())
	if err != nil || res2.Captures != 1 || res2.Skipped != 0 || f.count(t, "vec_captures") != 2 {
		t.Fatalf("pass 1 after recovery: %+v vec_captures=%d err=%v", res2, f.count(t, "vec_captures"), err)
	}
}
