package agentcore

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// The front desk's ground forecast covers every topic of every live beat. It
// was rewritten whole whenever one topic was new, which held the Paper's one
// writer for 17 to 35 seconds
// (docs/problems/the-front-desk-forecast-is-rewritten-whole-for-each-new-topic-2026-12-24.md).

type groundForecastFixture struct {
	t               *testing.T
	rt              *Runtime
	ctx             context.Context
	owner, computer string
	wm              *worldmachine.Store
}

func newGroundForecastFixture(t *testing.T) *groundForecastFixture {
	t.Helper()
	rt, _ := testRuntime(t)
	f := &groundForecastFixture{t: t, rt: rt, ctx: context.Background(), owner: "owner-ground-delta", computer: rt.TextureComputerID()}
	f.wm = rt.store.WorldMachine(f.owner, f.computer)
	return f
}

// groundForecastNoon keeps a test's steps within one UTC day, hence one horizon.
func groundForecastNoon() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
}

func (f *groundForecastFixture) registerBeat(slug string, at time.Time, topics ...string) {
	f.t.Helper()
	if _, err := f.rt.RegisterNewsroomBeat(f.ctx, f.owner, f.computer, worldmachine.NewsroomBeatSpec{
		Slug: slug, Label: slug, TopicEntities: topics, TopicTags: []string{"tag-" + slug},
	}, at); err != nil {
		f.t.Fatal(err)
	}
}

func (f *groundForecastFixture) snapshot() *worldmachine.Snapshot {
	f.t.Helper()
	snap, err := f.wm.Snapshot(wmKernelContext(f.ctx))
	if err != nil {
		f.t.Fatal(err)
	}
	return snap
}

// frontForecasts returns the front desk's ground forecasts as their sorted
// topic lists, keyed by event ID.
func (f *groundForecastFixture) frontForecasts() map[string]worldmachine.Event {
	f.t.Helper()
	out := map[string]worldmachine.Event{}
	for id, ev := range groundForecastsOf(f.snapshot()) {
		if ev.Envelope.AuthorEntityID == worldmachine.NewsroomFrontEntityID {
			out[id] = ev
		}
	}
	return out
}

func topicLists(forecasts map[string]worldmachine.Event) []string {
	out := make([]string, 0, len(forecasts))
	for _, ev := range forecasts {
		out = append(out, strings.Join(ev.Envelope.JoinedEntities, ","))
	}
	sort.Strings(out)
	return out
}

func TestGroundForecastNewTopicWritesOnlyItself(t *testing.T) {
	f := newGroundForecastFixture(t)
	now := groundForecastNoon()
	f.registerBeat("energy", now, "entity:ercot", "entity:caiso")
	f.registerBeat("ai", now.Add(time.Second), "entity:openai")
	// A topic the front already covers through another beat is not new.
	f.registerBeat("grid", now.Add(2*time.Second), "entity:ercot")

	got := f.frontForecasts()
	if want := []string{"entity:caiso,entity:ercot", "entity:openai"}; !slices.Equal(topicLists(got), want) {
		t.Fatalf("front forecasts = %q; want %q", topicLists(got), want)
	}
	for _, ev := range got {
		tags := ev.Envelope.TopicTags
		if len(ev.Envelope.JoinedEntities) == 1 && (!slices.Contains(tags, "tag-ai") || slices.Contains(tags, "tag-energy")) {
			t.Fatalf("the ai topic's forecast carries tags %q; want only its own beat's", tags)
		}
	}
	before := len(f.snapshot().Events)
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(time.Minute))
	if after := len(f.snapshot().Events); after != before {
		t.Fatalf("a repeat with nothing new wrote %d events", after-before)
	}
}

func TestGroundForecastClosedForecastDoesNotCover(t *testing.T) {
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	horizon := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	forecast := func(id, author string, stroke worldmachine.Stroke, targetKind string, horizon time.Time, topics ...string) worldmachine.Event {
		return worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{ID: id, AuthorEntityID: author, Stroke: stroke, Horizon: horizon, JoinedEntities: topics},
			Payload:  &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{TargetKind: targetKind, Horizon: horizon}},
		}
	}
	front, kind := worldmachine.NewsroomFrontEntityID, worldmachine.NewsroomGroundTargetKind
	snap := &worldmachine.Snapshot{
		Events: map[string]worldmachine.Event{
			"open":       forecast("open", front, worldmachine.StrokeForecast, kind, horizon, "entity:open"),
			"settled":    forecast("settled", front, worldmachine.StrokeForecast, kind, horizon, "entity:settled"),
			"superseded": forecast("superseded", front, worldmachine.StrokeForecast, kind, horizon, "entity:superseded"),
			"expired":    forecast("expired", front, worldmachine.StrokeForecast, kind, at, "entity:expired"),
			"other-kind": forecast("other-kind", front, worldmachine.StrokeForecast, "beat_value", horizon, "entity:other-kind"),
			"beat":       forecast("beat", worldmachine.NewsroomBeatEntityID("energy"), worldmachine.StrokeForecast, kind, horizon, "entity:beat"),
		},
		Settlements:   map[string]worldmachine.HorizonSettlement{"settled": {ForecastEventID: "settled"}},
		Supersessions: map[string]string{"superseded": "open"},
	}
	covered := newsroomGroundCoverage(snap, at)
	if got := covered[front]; len(got) != 1 || !got["entity:open"] {
		t.Fatalf("front coverage = %v; want only the open forecast's topic", got)
	}
	if got := covered[worldmachine.NewsroomBeatEntityID("energy")]; len(got) != 1 || !got["entity:beat"] {
		t.Fatalf("beat coverage = %v; want its own topic", got)
	}
}

func TestGroundForecastDormantBeatLeavingWritesNothing(t *testing.T) {
	f := newGroundForecastFixture(t)
	now := groundForecastNoon()
	f.registerBeat("energy", now, "entity:ercot")
	f.registerBeat("ai", now, "entity:openai")
	if _, err := worldmachine.RecordBeatLifecycle(wmKernelContext(f.ctx), f.wm, worldmachine.BeatLifecycleInput{
		BeatID: worldmachine.NewsroomBeatEntityID("ai"), State: worldmachine.BeatLifecycleDormant, WindowBucket: "w1", At: now.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	if got := worldmachine.BeatLifecycles(f.snapshot())[worldmachine.NewsroomBeatEntityID("ai")]; got != worldmachine.BeatLifecycleDormant {
		t.Fatalf("ai lifecycle = %q; the test needs it dormant", got)
	}
	before := topicLists(f.frontForecasts())
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(time.Minute))
	if after := topicLists(f.frontForecasts()); !slices.Equal(before, after) {
		t.Fatalf("a dormant beat leaving wrote a front forecast: %q -> %q", before, after)
	}
	// Once the old forecasts have expired, only the live beat's topic returns.
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(72*time.Hour))
	after := topicLists(f.frontForecasts())
	if want := []string{"entity:ercot", "entity:ercot", "entity:openai"}; !slices.Equal(after, want) {
		t.Fatalf("front forecasts after renewal = %q; want %q", after, want)
	}
}

// The next UTC day has another horizon, hence other event IDs, so only
// coverage keeps an open forecast from being written again. The first forecast
// is the older build's: every topic in one, created at the start of the day.
func TestGroundForecastOpenForecastCoversTheNextDay(t *testing.T) {
	f := newGroundForecastFixture(t)
	now := groundForecastNoon()
	wmCtx := wmKernelContext(f.ctx)
	if _, err := worldmachine.BootstrapNewsroomTree(wmCtx, f.wm, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", TopicEntities: []string{"entity:caiso", "entity:ercot"}},
		{Slug: "ai", TopicEntities: []string{"entity:openai"}},
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := worldmachine.RegisterNewsroomStory(wmCtx, f.wm, "doc-energy", "energy", "story", now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.rt.RecordNewsroomGroundForecast(f.ctx, f.owner, f.computer, worldmachine.ParentGroundForecastInput{
		ParentDeskID: worldmachine.NewsroomFrontEntityID, JoinedEntities: []string{"entity:caiso", "entity:ercot", "entity:openai"},
		Probability: 0.66, CreatedAt: now.Truncate(24 * time.Hour), Horizon: newsroomGroundPriorHorizon(now),
	}); err != nil {
		t.Fatal(err)
	}
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now)
	energy := worldmachine.NewsroomBeatEntityID("energy")
	count := func() (front, beat int) {
		for _, ev := range groundForecastsOf(f.snapshot()) {
			switch ev.Envelope.AuthorEntityID {
			case worldmachine.NewsroomFrontEntityID:
				front++
			case energy:
				beat++
			}
		}
		return front, beat
	}
	if front, beat := count(); front != 1 || beat != 1 {
		t.Fatalf("day one forecasts front=%d beat=%d; want 1 and 1 (the beat must be active)", front, beat)
	}
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(24*time.Hour))
	if front, beat := count(); front != 1 || beat != 1 {
		t.Fatalf("day two forecasts front=%d beat=%d; an open forecast was written again", front, beat)
	}
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(48*time.Hour))
	if front, beat := count(); front != 2 || beat != 2 {
		t.Fatalf("after expiry front=%d beat=%d; want each renewed once", front, beat)
	}
}

// A source that arrived earlier the same day is not a prediction come true.
func TestGroundForecastIsNotMetByAnEarlierCapture(t *testing.T) {
	f := newGroundForecastFixture(t)
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(14 * time.Hour)
	wmCtx := wmKernelContext(f.ctx)
	arrive := func(id, eventID string, at time.Time) {
		t.Helper()
		if err := f.wm.Arrive(wmCtx, worldmachine.Source{ID: id, BodyRef: "body:" + id, ArrivedAt: at, Mentions: []string{"entity:openai"}}); err != nil {
			t.Fatal(err)
		}
		if err := f.wm.OpenOutcomeEvent(wmCtx, worldmachine.Event{Envelope: worldmachine.EventEnvelope{
			ID: eventID, AuthorEntityID: worldmachine.NewsroomFrontEntityID, Stroke: worldmachine.StrokeOutcome,
			Tense: worldmachine.TensePast, BackingKind: worldmachine.BackingSources,
			InterventionMode: worldmachine.InterventionBaseline, CreatedAt: at, JoinedEntities: []string{"entity:openai"},
		}}); err != nil {
			t.Fatal(err)
		}
		if err := f.wm.Attach(wmCtx, id, eventID, "test", at); err != nil {
			t.Fatal(err)
		}
	}
	f.registerBeat("ai", now, "entity:openai")
	var fcID string
	for id, ev := range f.frontForecasts() {
		fcID = id
		if !ev.Envelope.CreatedAt.Equal(now) {
			t.Fatalf("forecast created_at = %s; want the time it was made, %s", ev.Envelope.CreatedAt, now)
		}
	}
	met := func() bool {
		t.Helper()
		chk, err := worldmachine.CheckForecast(f.snapshot(), fcID)
		if err != nil {
			t.Fatal(err)
		}
		return chk.LiveMet
	}
	arrive("src-morning", "ev-morning", now.Add(-5*time.Hour))
	if met() {
		t.Fatal("a capture from 09:00 met a forecast made at 14:00")
	}
	arrive("src-evening", "ev-evening", now.Add(time.Hour))
	if !met() {
		t.Fatal("a later capture of the topic must meet the forecast")
	}
}

// A stop between two pieces leaves the first recorded; the next pass records
// only the rest, and a third records nothing.
func TestGroundForecastPiecesAreBoundedAndResumeWithoutRepeats(t *testing.T) {
	f := newGroundForecastFixture(t)
	now := groundForecastNoon()
	var want []string
	specs := make([]worldmachine.NewsroomBeatSpec, 0, 3)
	for b, n := range []int{maxNewsroomGroundPieceTopics - 1, 3, 2*maxNewsroomGroundPieceTopics + 5} {
		spec := worldmachine.NewsroomBeatSpec{Slug: fmt.Sprintf("beat-%d", b), Label: "b"}
		for i := 0; i < n; i++ {
			spec.TopicEntities = append(spec.TopicEntities, fmt.Sprintf("entity:t-%d-%04d", b, i))
		}
		want = append(want, spec.TopicEntities...)
		specs = append(specs, spec)
	}
	if _, err := worldmachine.BootstrapNewsroomTree(wmKernelContext(f.ctx), f.wm, specs, now); err != nil {
		t.Fatal(err)
	}
	// The first piece alone, as a stop after it would leave the store.
	front, _ := newsroomGroundForecastDesks(f.snapshot())
	pieces := newsroomGroundPieces(front, nil)
	if len(pieces) < 4 {
		t.Fatalf("pieces = %d; want at least 4 for %d topics", len(pieces), len(want))
	}
	if err := f.rt.recordNewsroomGroundPrior(f.ctx, f.owner, f.computer, pieces[0], 0.66, now); err != nil {
		t.Fatal(err)
	}
	// The same piece again at a later time names the same forecast.
	if err := f.rt.recordNewsroomGroundPrior(f.ctx, f.owner, f.computer, pieces[0], 0.66, now.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if n := len(f.frontForecasts()); n != 1 {
		t.Fatalf("a repeated piece left %d forecasts; want 1", n)
	}
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(time.Second))

	var got []string
	for _, ev := range f.frontForecasts() {
		if n := len(ev.Envelope.JoinedEntities); n > maxNewsroomGroundPieceTopics {
			t.Fatalf("one forecast joins %d topics; the bound is %d", n, maxNewsroomGroundPieceTopics)
		}
		got = append(got, ev.Envelope.JoinedEntities...)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("front topics written = %d; want each of %d exactly once", len(got), len(want))
	}
	before := len(f.snapshot().Events)
	f.rt.ensureNewsroomGroundForecasts(f.ctx, f.owner, f.computer, now.Add(2*time.Second))
	if after := len(f.snapshot().Events); after != before {
		t.Fatalf("a third pass wrote %d events", after-before)
	}
}
