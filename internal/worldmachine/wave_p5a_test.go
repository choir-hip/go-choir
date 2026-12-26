package worldmachine

// Wave P5a: horizon-sweep and beat-graph allocation cuts.
//
// Failure list, written before the code:
//
//	L1 the cached lifecycle index disagrees with the full newsroom index
//	   (seed, active, dormant, subtree aggregates, forged authors, ties,
//	   non-canonical ids, parent cycles).
//	L2 a lifecycle, promotion, story or beat forecast write leaves it stale.
//	L3 a capture, score, settlement, collision or unrelated entity write
//	   rebuilds it for nothing.
//	L4 a shallow copy (clone, beat value window, promotion view) reads the
//	   base cache.
//	B1 one dormant or invalid input aborts its siblings.
//	B2 an existing forecast id is rewritten, or answers an error.
//	B3 a repeated id within a batch is written twice.
//	B4 the batch writes something other than the one-at-a-time calls would
//	   (tags, lessons, bootstrapped beats).
//	B5 the batch commits more than once, so a held snapshot is copied per
//	   forecast.
//	B6 a concurrent conflicting write fails the non-conflicting siblings.
//	S1 a score that arrived before its forecast is not counted when the
//	   forecast arrives.
//	S2 a new forecast no score points at rebuilds the scores.
//	S3 a replaced forecast (author change) keeps the old scores.
//	S4 a cold score cache, filled late from an older snapshot, loses a new
//	   forecast.
//	S5 concurrent readers and writers race.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var p5aT0 = time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)

var p5aScopeSeq atomic.Int64

func newP5aStore(t *testing.T) *Store {
	t.Helper()
	wm, _ := newP5aStoreOn(t)
	return wm
}

func newP5aStoreOn(t *testing.T) (*Store, objectgraph.Store) {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	owner := fmt.Sprintf("o-p5a-%d", p5aScopeSeq.Add(1))
	return NewStoreReadWrite(og, og, Scope{OwnerID: owner, ComputerID: "c"}, NewSnapshotCache()), og
}

func emptyP5aSnapshot() *Snapshot {
	return &Snapshot{
		Entities: map[string]Entity{}, Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, backingHashes: map[string]string{}, Citations: map[string]Citation{},
		Supersessions: map[string]string{}, Settlements: map[string]HorizonSettlement{},
	}
}

// referenceBeatLifecycle is BeatLifecycle as it was before P5a.
func referenceBeatLifecycle(snap *Snapshot, beatID string) BeatLifecycleState {
	canon := canonicalNewsroomDeskID(beatID)
	if !IsNewsroomBeat(canon) {
		return ""
	}
	if _, ok := snap.Entities[canon]; !ok {
		return ""
	}
	return buildNewsroomIndex(snap).beatLifecycleFor(canon)
}

func p5aRandomSnapshot(r *rand.Rand) *Snapshot {
	snap := emptyP5aSnapshot()
	slugs := []string{"ai", "ai/agents", "ai/agents/choir", "energy", "energy/grid-storage", "space", "bio"}
	var beatIDs []string
	for _, slug := range slugs {
		if r.Intn(6) == 0 {
			continue
		}
		id := NewsroomBeatPrefix + slug
		parent := NewsroomBeatParentEntityID(id)
		switch r.Intn(8) {
		case 0:
			parent = "" // derive from slug
		case 1:
			parent = NewsroomBeatPrefix + slugs[r.Intn(len(slugs))] // cycles, self
		}
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, ParentEntityID: parent, CreatedAt: p5aT0}
		beatIDs = append(beatIDs, id)
	}
	nonCanon := NewsroomBeatPrefix + "Energy/Grid_Storage"
	if r.Intn(2) == 0 {
		snap.Entities[nonCanon] = Entity{ID: nonCanon, Kind: EntityDesk, ParentEntityID: NewsroomBeatPrefix + "energy"}
	}
	for i := 0; i < r.Intn(5); i++ {
		id := fmt.Sprintf("%sdoc-%d", NewsroomStoryPrefix, i)
		parent := NewsroomOffbeatsEntityID
		if len(beatIDs) > 0 && r.Intn(4) > 0 {
			parent = beatIDs[r.Intn(len(beatIDs))]
		}
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, ParentEntityID: parent}
	}
	authors := append([]string{NewsroomFrontEntityID, "desk:texture:doc-0", "desk:other", nonCanon}, beatIDs...)
	states := []BeatLifecycleState{BeatLifecycleSeed, BeatLifecycleActive, BeatLifecycleDormant}
	n := r.Intn(14)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("ev:%02d", i)
		ev := Event{Envelope: EventEnvelope{ID: id, AuthorEntityID: authors[r.Intn(len(authors))], CreatedAt: p5aT0.Add(time.Duration(r.Intn(3)) * time.Hour)}}
		slug := slugs[r.Intn(len(slugs))]
		switch r.Intn(3) {
		case 0:
			ev.Envelope.Stroke = StrokeOutcome
			ev.Envelope.TopicTags = []string{NewsroomBeatLifecycleTag, "beat:" + slug, "lifecycle:" + string(states[r.Intn(3)])}
		case 1:
			ev.Envelope.Stroke = StrokeOutcome
			ev.Envelope.TopicTags = []string{NewsroomBeatPromotionTag, "beat:" + slug}
		default:
			ev.Envelope.Stroke = StrokeForecast
			if r.Intn(4) == 0 {
				ev.Envelope.TopicTags = []string{NewsroomBeatValueTag}
			}
		}
		if r.Intn(10) == 0 {
			ev.Envelope.TopicTags = append(ev.Envelope.TopicTags, OwnerPrivateLabelPrefix+"x")
		}
		snap.Events[id] = ev
	}
	return snap
}

func TestWaveP5aBeatLifecycleIndexParity(t *testing.T) { // L1
	t.Parallel()
	seen := map[BeatLifecycleState]int{}
	for seed := 0; seed < 600; seed++ {
		snap := p5aRandomSnapshot(rand.New(rand.NewSource(int64(seed))))
		probe := []string{NewsroomFrontEntityID, "desk:other", "", NewsroomBeatPrefix + "nope", NewsroomBeatPrefix + "AI/Agents"}
		for id := range snap.Entities {
			probe = append(probe, id)
		}
		for _, id := range probe {
			want := referenceBeatLifecycle(snap, id)
			if got := BeatLifecycle(snap, id); got != want {
				t.Fatalf("seed %d id %q: BeatLifecycle=%q want %q", seed, id, got, want)
			}
			seen[want]++
		}
		all := BeatLifecycles(snap)
		for id := range snap.Entities {
			if IsNewsroomBeat(id) {
				if got, want := all[id], referenceBeatLifecycle(snap, id); got != want {
					t.Fatalf("seed %d id %q: BeatLifecycles=%q want %q", seed, id, got, want)
				}
			}
		}
		full := buildNewsroomIndex(snap)
		light := computeBeatLifecycleIndex(snap)
		for id, rec := range full.beatLifecycleLatest {
			if light.latest[id] != rec {
				t.Fatalf("seed %d latest[%s]=%+v want %+v", seed, id, light.latest[id], rec)
			}
		}
		if len(light.latest) != len(full.beatLifecycleLatest) {
			t.Fatalf("seed %d latest size %d want %d", seed, len(light.latest), len(full.beatLifecycleLatest))
		}
	}
	for _, st := range []BeatLifecycleState{BeatLifecycleSeed, BeatLifecycleActive, BeatLifecycleDormant, ""} {
		if seen[st] == 0 {
			t.Fatalf("random fixtures never produced state %q", st)
		}
	}
}

// p5aApply writes events straight into the cached snapshot.
func p5aApply(t *testing.T, wm *Store, evs ...Event) {
	t.Helper()
	objs := make([]objectgraph.Object, 0, len(evs))
	for _, ev := range evs {
		_, obj, _, err := wm.prepareEvent(ev)
		if err != nil {
			t.Fatal(err)
		}
		objs = append(objs, obj)
	}
	wm.cache.ApplyObjects(wm.scope, objs)
}

func p5aApplyValue(t *testing.T, wm *Store, kind objectgraph.ObjectKind, id string, v any) {
	t.Helper()
	obj, err := wm.marshalObject(kind, id, v, nil, p5aT0)
	if err != nil {
		t.Fatal(err)
	}
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{obj})
}

func p5aAcquire(t *testing.T, wm *Store) (*Snapshot, func()) {
	t.Helper()
	snap, release, err := wm.AcquireSharedSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap, release
}

func p5aForecast(id, author string) Event {
	return Event{
		Envelope: EventEnvelope{ID: id, AuthorEntityID: author, Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingEvents, CreatedAt: p5aT0, Horizon: p5aT0.Add(time.Hour), JoinedEntities: []string{"entity:a"}},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, Horizon: p5aT0.Add(time.Hour)}},
	}
}

func p5aScore(id, scorer, target string) Event {
	return Event{
		Envelope: EventEnvelope{ID: id, AuthorEntityID: scorer, Stroke: StrokeTrust, Tense: TensePast,
			BackingKind: BackingEvents, CreatedAt: p5aT0},
		Payload: &EventPayload{Score: &ScoreSpec{ForecastEventID: target, ScorerEntityID: scorer,
			SubjectEntityID: "desk:subject", Direction: ScoreSelf, Value: 0.5}},
	}
}

func TestWaveP5aLifecycleInvalidation(t *testing.T) { // L2, L3
	t.Parallel()
	ctx := context.Background()
	wm := newP5aStore(t)
	beat := NewsroomBeatPrefix + "energy"
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "energy"}}, p5aT0); err != nil {
		t.Fatal(err)
	}
	state := func() (BeatLifecycleState, *cachedBeatLifecycle) {
		snap, release := p5aAcquire(t, wm)
		defer release()
		st := BeatLifecycle(snap, beat)
		return st, snap.derivedFor().beatLifecycle
	}
	st, c0 := state()
	if st != BeatLifecycleSeed {
		t.Fatalf("state=%q", st)
	}

	// Writes that must not rebuild it.
	p5aApplyValue(t, wm, KindSource, "src:1", Source{ID: "src:1", ArrivedAt: p5aT0})
	p5aApplyValue(t, wm, KindEntity, "entity:a", Entity{ID: "entity:a", Kind: EntityDesk})
	p5aApplyValue(t, wm, KindSettlement, "fc:x", HorizonSettlement{ForecastEventID: "fc:x"})
	p5aApply(t, wm, p5aScore("score:1", "desk:x", "fc:x"))
	p5aApply(t, wm, p5aForecast("fc:front", NewsroomFrontEntityID))
	p5aApply(t, wm, Event{
		Envelope: EventEnvelope{ID: "col:1", AuthorEntityID: "desk:capture", Stroke: StrokeOutcome, Tense: TensePast,
			BackingKind: BackingEvents, CreatedAt: p5aT0},
		Payload: &EventPayload{Collision: &CollisionSpec{CaptureSourceID: "src:1", TargetEventID: "fc:front", Relation: CollisionAdds}},
	})
	if _, c := state(); c != c0 {
		t.Fatal("unrelated writes rebuilt the lifecycle index")
	}

	// Story entity.
	story := NewsroomStoryPrefix + "doc-1"
	p5aApplyValue(t, wm, KindEntity, story, Entity{ID: story, Kind: EntityDesk, ParentEntityID: beat})
	st, c1 := state()
	if st != BeatLifecycleActive || c1 == c0 {
		t.Fatalf("story write: state=%q rebuilt=%v", st, c1 != c0)
	}
	// Lifecycle event.
	p5aApply(t, wm, Event{
		Envelope: EventEnvelope{ID: "life:1", AuthorEntityID: NewsroomFrontEntityID, Stroke: StrokeOutcome, Tense: TensePast,
			BackingKind: BackingClaim, CreatedAt: p5aT0,
			TopicTags: []string{NewsroomBeatLifecycleTag, "beat:energy", "lifecycle:dormant"}},
	})
	st, c2 := state()
	if st != BeatLifecycleDormant || c2 == c1 {
		t.Fatalf("lifecycle write: state=%q rebuilt=%v", st, c2 != c1)
	}
	// Beat forecast and beat entity.
	p5aApply(t, wm, p5aForecast("fc:beat", beat))
	_, c3 := state()
	if c3 == c2 {
		t.Fatal("beat forecast kept the lifecycle index")
	}
	sub := NewsroomBeatPrefix + "energy/grid"
	p5aApplyValue(t, wm, KindEntity, sub, Entity{ID: sub, Kind: EntityDesk, ParentEntityID: beat})
	if _, c4 := state(); c4 == c3 {
		t.Fatal("beat entity write kept the lifecycle index")
	}
}

func TestWaveP5aShallowCopiesDoNotShareLifecycleCache(t *testing.T) { // L4
	t.Parallel()
	ctx := context.Background()
	wm := newP5aStore(t)
	beat := NewsroomBeatPrefix + "energy"
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "energy"}}, p5aT0); err != nil {
		t.Fatal(err)
	}
	base, release := p5aAcquire(t, wm)
	defer release()
	if BeatLifecycle(base, beat) != BeatLifecycleSeed {
		t.Fatal("want seed")
	}
	clone := base.clone()
	window, _ := beatValueWindowSnapshot(base, p5aForecast("fc:w", beat), p5aT0)
	view, rel2, err := wm.AcquirePromotionSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rel2()
	for name, s := range map[string]*Snapshot{"clone": clone, "window": window, "promotion": view} {
		if s.derivedFor() != nil {
			t.Fatalf("%s shares the base cache", name)
		}
	}
	story := NewsroomStoryPrefix + "doc-1"
	view.Entities[story] = Entity{ID: story, Kind: EntityDesk, ParentEntityID: beat}
	if got := BeatLifecycle(view, beat); got != BeatLifecycleActive {
		t.Fatalf("view state=%q want active", got)
	}
	if got := BeatLifecycle(base, beat); got != BeatLifecycleSeed {
		t.Fatalf("base state=%q want seed", got)
	}
}

func p5aGround(parent string, ents ...string) ParentGroundForecastInput {
	return ParentGroundForecastInput{ParentDeskID: parent, JoinedEntities: ents, Probability: 0.7,
		CreatedAt: p5aT0, Horizon: p5aT0.Add(24 * time.Hour), Summary: "s", TopicTags: []string{"tag"}}
}

func p5aSetupDormant(t *testing.T, wm *Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "energy"}, {Slug: "space"}}, p5aT0); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: NewsroomBeatPrefix + "space", State: BeatLifecycleDormant, WindowBucket: "w1", At: p5aT0}); err != nil {
		t.Fatal(err)
	}
	if err := wm.Learn(ctx, Event{
		Envelope: EventEnvelope{ID: "lesson:1", AuthorEntityID: NewsroomFrontEntityID, Stroke: StrokeLesson, Tense: TenseForecast,
			BackingKind: BackingEvents, CreatedAt: p5aT0, Horizon: p5aT0.Add(time.Hour), JoinedEntities: []string{"entity:a"}},
		Payload: &EventPayload{
			Claim:  &ClaimSpec{Probability: 0.5, Horizon: p5aT0.Add(time.Hour)},
			Lesson: &LessonSpec{ScopeDeskID: NewsroomFrontEntityID, Text: "x"},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}
}

func p5aNamed(id, ent, supersedes string) ParentGroundForecastInput {
	in := p5aGround(NewsroomFrontEntityID, ent)
	in.ForecastID, in.SupersedesID = id, supersedes
	return in
}

func TestWaveP5aBatchParityWithSequentialCalls(t *testing.T) { // B1, B3, B4
	t.Parallel()
	ctx := context.Background()
	inputs := []ParentGroundForecastInput{
		p5aGround(NewsroomFrontEntityID, "entity:a"),
		p5aGround(NewsroomBeatPrefix+"energy", "entity:b"),
		p5aGround(NewsroomBeatPrefix+"space", "entity:c"),     // dormant
		p5aGround("desk:nobody", "entity:d"),                  // invalid parent
		p5aGround(NewsroomBeatPrefix+"energy", "entity:b"),    // duplicate id
		p5aGround(NewsroomBeatPrefix+"bio/genes", "entity:e"), // bootstraps two beats
		p5aGround(NewsroomFrontEntityID),                      // no entities
		p5aGround(NewsroomBeatPrefix+"energy", "entity:f"),
		p5aNamed("fc:base", "entity:g", ""),
		p5aNamed("fc:next", "entity:g", "fc:base"),   // supersedes an earlier input
		p5aNamed("fc:bad", "entity:h", "fc:missing"), // refused supersession
		p5aNamed("fc:bad", "entity:h", ""),           // same id, valid on its own
	}
	seq, batch := newP5aStore(t), newP5aStore(t)
	p5aSetupDormant(t, seq)
	p5aSetupDormant(t, batch)
	var want []Event
	var wantErr []error
	for _, in := range inputs {
		ev, err := RecordParentGroundForecast(ctx, seq, in)
		want, wantErr = append(want, ev), append(wantErr, err)
	}
	got, err := RecordParentGroundForecasts(ctx, batch, inputs)
	var perInput ParentGroundForecastErrors
	if !errors.As(err, &perInput) || len(perInput) != len(inputs) || len(got) != len(inputs) {
		t.Fatalf("err=%v got=%d", err, len(got))
	}
	for i := range inputs {
		if (wantErr[i] == nil) != (perInput[i] == nil) || (wantErr[i] != nil && wantErr[i].Error() != perInput[i].Error()) {
			t.Fatalf("input %d err=%v want %v", i, perInput[i], wantErr[i])
		}
		g, _ := json.Marshal(got[i])
		w, _ := json.Marshal(want[i])
		if string(g) != string(w) {
			t.Fatalf("input %d\n got %s\nwant %s", i, g, w)
		}
	}
	if len(got[0].Envelope.ParentLessonIDs) == 0 {
		t.Fatal("front forecast carries no lesson; fixture is broken")
	}
	ss, rel := p5aAcquire(t, seq)
	defer rel()
	bs, rel2 := p5aAcquire(t, batch)
	defer rel2()
	for name, pair := range map[string][2]any{"events": {ss.Events, bs.Events}, "entities": {ss.Entities, bs.Entities}} {
		a, _ := json.Marshal(pair[0])
		b, _ := json.Marshal(pair[1])
		if string(a) != string(b) {
			t.Fatalf("%s differ\nseq   %s\nbatch %s", name, a, b)
		}
	}
}

func TestWaveP5aBatchCommitsOnceAndReturnsExisting(t *testing.T) { // B2, B5
	ctx := context.Background()
	wm := newP5aStore(t)
	p5aSetupDormant(t, wm)
	first, err := RecordParentGroundForecast(ctx, wm, p5aGround(NewsroomFrontEntityID, "entity:a"))
	if err != nil {
		t.Fatal(err)
	}
	changed := p5aGround(NewsroomFrontEntityID, "entity:a")
	changed.Probability = 0.9
	inputs := []ParentGroundForecastInput{changed}
	for i := 0; i < 10; i++ {
		inputs = append(inputs, p5aGround(NewsroomBeatPrefix+"energy", fmt.Sprintf("entity:n%d", i)))
	}
	var commits, objects int
	prev := SetCommitObserverForTests(func(scope Scope, _, objs, _ int) {
		if scope == wm.scope {
			commits++
			objects += objs
		}
	})
	defer SetCommitObserverForTests(prev)
	held, release := p5aAcquire(t, wm)
	defer release()
	before := len(held.Events)
	got, err := RecordParentGroundForecasts(ctx, wm, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if commits != 1 || objects != 10 {
		t.Fatalf("commits=%d objects=%d want 1 and 10", commits, objects)
	}
	if len(held.Events) != before {
		t.Fatal("held snapshot changed")
	}
	if got[0].Envelope.ID != first.Envelope.ID || got[0].Payload.Claim.Probability != 0.7 {
		t.Fatalf("existing forecast not returned: %+v", got[0].Payload.Claim)
	}
}

func TestWaveP5aBatchConflictKeepsSiblings(t *testing.T) { // B6
	ctx := context.Background()
	wm, og := newP5aStoreOn(t)
	p5aSetupDormant(t, wm)
	other := NewStoreReadWrite(og, og, wm.scope, wm.cache)
	inputs := []ParentGroundForecastInput{
		p5aGround(NewsroomFrontEntityID, "entity:a"),
		p5aGround(NewsroomFrontEntityID, "entity:b"),
		p5aGround(NewsroomFrontEntityID, "entity:c"),
	}
	racing := inputs[1]
	racing.Probability = 0.9
	var once sync.Once
	var raced atomic.Bool
	prev := SetCommitObserverForTests(func(scope Scope, _, _, _ int) {
		if scope != wm.scope || raced.Load() {
			return
		}
		once.Do(func() {
			raced.Store(true)
			if _, err := RecordParentGroundForecast(ctx, other, racing); err != nil {
				t.Error(err)
			}
		})
	})
	defer SetCommitObserverForTests(prev)
	got, err := RecordParentGroundForecasts(ctx, wm, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if !raced.Load() {
		t.Fatal("the racing write never happened")
	}
	for i, ev := range got {
		stored, ok, err := wm.GetEvent(ctx, ev.Envelope.ID)
		if err != nil || !ok {
			t.Fatalf("input %d not stored: %v", i, err)
		}
		want := 0.7
		if i == 1 {
			want = 0.9
		}
		if stored.Payload.Claim.Probability != want || ev.Payload.Claim.Probability != want {
			t.Fatalf("input %d p=%v/%v want %v", i, stored.Payload.Claim.Probability, ev.Payload.Claim.Probability, want)
		}
	}
}

func p5aScoreState(t *testing.T, wm *Store) (ids []string, cache *cachedValidatedScores) {
	t.Helper()
	snap, release := p5aAcquire(t, wm)
	defer release()
	for _, ev := range latestValidatedScores(snap) {
		ids = append(ids, ev.Envelope.ID)
	}
	return ids, snap.derivedFor().scores
}

func TestWaveP5aOrphanScoreInvalidation(t *testing.T) { // S1, S2, S3
	t.Parallel()
	wm := newP5aStore(t)
	p5aScoreState(t, wm) // load
	p5aApply(t, wm, p5aScore("score:orphan", "desk:a", "fc:late"))
	ids, c0 := p5aScoreState(t, wm)
	if len(ids) != 0 {
		t.Fatalf("orphan counted: %v", ids)
	}
	if _, ok := c0.orphanTargets["fc:late"]; !ok {
		t.Fatalf("orphan target not recorded: %v", c0.orphanTargets)
	}
	p5aApply(t, wm, p5aForecast("fc:unrelated", "desk:a"))
	if _, c := p5aScoreState(t, wm); c != c0 {
		t.Fatal("unreferenced forecast rebuilt the scores")
	}
	p5aApply(t, wm, p5aForecast("fc:late", "desk:a"))
	ids, c1 := p5aScoreState(t, wm)
	if c1 == c0 || fmt.Sprint(ids) != "[score:orphan]" {
		t.Fatalf("late forecast: rebuilt=%v ids=%v", c1 != c0, ids)
	}
	// A self score only counts while the target keeps its author.
	p5aApply(t, wm, p5aForecast("fc:late", "desk:b"))
	ids, c2 := p5aScoreState(t, wm)
	if c2 == c1 || len(ids) != 0 {
		t.Fatalf("replaced forecast: rebuilt=%v ids=%v", c2 != c1, ids)
	}
	// Replacing a non-claim event with a forecast must also rebuild.
	outcome := p5aForecast("fc:morph", "desk:a")
	outcome.Envelope.Stroke, outcome.Envelope.Tense = StrokeOutcome, TensePast
	p5aApply(t, wm, outcome, p5aScore("score:morph", "desk:a", "fc:morph"))
	p5aScoreState(t, wm)
	p5aApply(t, wm, p5aForecast("fc:morph", "desk:a"))
	if ids, _ := p5aScoreState(t, wm); fmt.Sprint(ids) != "[score:morph]" {
		t.Fatalf("morphed event: ids=%v", ids)
	}
}

func TestWaveP5aColdScoreCacheFilledLate(t *testing.T) { // S4
	t.Parallel()
	wm := newP5aStore(t)
	p5aScoreState(t, wm)
	p5aApply(t, wm, p5aScore("score:1", "desk:a", "fc:late"))
	old, release := p5aAcquire(t, wm) // held, scores still cold
	defer release()
	p5aApply(t, wm, p5aForecast("fc:late", "desk:a"))
	if got := latestValidatedScores(old); len(got) != 0 {
		t.Fatalf("held snapshot sees the later forecast: %d", len(got))
	}
	if ids, _ := p5aScoreState(t, wm); len(ids) != 1 {
		t.Fatalf("new snapshot lost the score: %v", ids)
	}
}

func TestWaveP5aConcurrentReadersAndWriters(t *testing.T) { // S5, L5
	t.Parallel()
	ctx := context.Background()
	wm := newP5aStore(t)
	beat := NewsroomBeatPrefix + "energy"
	if _, err := BootstrapNewsroomTree(ctx, wm, []NewsroomBeatSpec{{Slug: "energy"}}, p5aT0); err != nil {
		t.Fatal(err)
	}
	p5aScoreState(t, wm)
	var wg sync.WaitGroup
	done := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				snap, release, err := wm.AcquireSharedSnapshot(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				got := latestValidatedScores(snap)
				if want := computeLatestValidatedScores(snap); len(got) != len(want) {
					t.Errorf("cached scores %d want %d", len(got), len(want))
				}
				if g, w := BeatLifecycle(snap, beat), referenceBeatLifecycle(snap, beat); g != w {
					t.Errorf("cached lifecycle %q want %q", g, w)
				}
				release()
			}
		}()
	}
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("fc:%d", i)
		if i%2 == 0 {
			p5aApply(t, wm, p5aScore("score:"+id, "desk:a", id))
		}
		p5aApply(t, wm, p5aForecast(id, "desk:a"))
		if i%10 == 0 {
			p5aApply(t, wm, p5aForecast("beatfc:"+id, beat))
		}
	}
	close(done)
	wg.Wait()
	if ids, _ := p5aScoreState(t, wm); len(ids) != 30 {
		t.Fatalf("scores=%d want 30", len(ids))
	}
}
