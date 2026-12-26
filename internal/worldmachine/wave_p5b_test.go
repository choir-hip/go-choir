package worldmachine

// Wave P5b-WM: Texture-frame, CaptureCompressionTrust, SourceTrust, and
// WorldModelLessons derived caches.
//
// Failure list, written before the code:
//
//	F1  StoryRelatedAndPredictions on a cached snapshot disagrees with an
//	    uncached snapshot (cited_by, overlap, predictions, ranking, tie-breaks,
//	    RangeMin/RangeMax copies, ProvenanceLabels, extraTopical, empty
//	    storyDocID).
//	F2  StoryRelatedAndPredictions leaks owner-private, sealed,
//	    capture-compression, or beat-structural events, or counts desk-authored
//	    or owner-private sources toward prominence forecasts.
//	F3  StoryRelatedAndPredictions misses a BackingSources event whose topical
//	    entity comes only from Source.Mentions, or misses a doc: tag with
//	    leading/trailing whitespace, or conflates doc:desk:texture:x with
//	    desk:texture:x.
//	F4  ProminenceCheck through cached sourceIndex double-counts a source with
//	    duplicate entity mentions or spanning multiple topical entities, or
//	    picks the wrong earliest (arrivedAt, id) witness.
//	F5  StoryRelatedAndPredictions stays stale after adding/replacing an event,
//	    changing a Backing/Source, adding a late Citation, resolving a dangling
//	    late Citation, flipping owner_private/Sealed, or adding a Settlement or
//	    CiteSupersedes.
//	C1  CaptureCompressionTrust on a cached snapshot disagrees with uncached
//	    (corpus and non-corpus trusters, owner-private filtering, collisions,
//	    ScoreTextureVsCapture, ScoreSelf, settled/superseded desk:capture
//	    forecasts).
//	C2  Mutating the CollisionCounts map returned by CaptureCompressionTrust
//	    corrupts subsequent cached calls.
//	C3  CaptureCompressionTrust stays stale after a desk:capture event, score,
//	    settlement on a desk:capture forecast, or supersession change, or after
//	    replacing a desk:capture event with a non-desk:capture event.
//	T1  SourceTrust disagrees with buildSupersededMap when snap.Supersessions
//	    holds an entry that fails supersederOf, or when an event has
//	    SupersedesEventID without a matching snap.Supersessions entry.
//	T2  SourceTrust cached superseded map stays stale after a CiteSupersedes
//	    citation or an event carrying SupersedesEventID is written or replaced.
//	L1  WorldModelLessons on a cached snapshot disagrees with uncached (own,
//	    inherited, parent cycle, forged author, authenticated and
//	    unauthenticated retraction, BackingSources witness check).
//	L2  WorldModelLessons stays stale after adding, replacing, or retracting a
//	    StrokeLesson event, or after changing entity lineage or sources/backings.
//	I1  A shallow struct copy (out := *snap) reads or poisons the base cache.
//	I2  Concurrent readers and ApplyObjects writers race on any derived cache.
//	P1  Unrelated writes needlessly invalidate warm sub-caches (non-capture
//	    settlement rebuilding captureTrust; unrelated entity rebuilding frame;
//	    non-lesson event rebuilding lessons; scoreless non-topical capture
//	    compression event rebuilding frame).

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var p5bT0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
var p5bScopeSeq atomic.Int64

func newP5bStore(t testing.TB) *Store {
	t.Helper()
	og := objectgraph.NewMemoryStore()
	owner := fmt.Sprintf("o-p5b-%d", p5bScopeSeq.Add(1))
	return NewStoreReadWrite(og, og, Scope{OwnerID: owner, ComputerID: "c"}, NewSnapshotCache())
}

func p5bAcquire(t testing.TB, wm *Store) (*Snapshot, func()) {
	t.Helper()
	snap, release, err := wm.AcquireSharedSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap, release
}

func p5bApplyEvents(t testing.TB, wm *Store, evs ...Event) {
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

func p5bApplyValue(t testing.TB, wm *Store, kind objectgraph.ObjectKind, id string, v any) {
	t.Helper()
	obj, err := wm.marshalObject(kind, id, v, nil, p5bT0)
	if err != nil {
		t.Fatal(err)
	}
	wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{obj})
}

func p5bPersistAndApply(t testing.TB, wm *Store, kind objectgraph.ObjectKind, id string, v any) {
	t.Helper()
	obj, err := wm.marshalObject(kind, id, v, nil, p5bT0)
	if err != nil {
		t.Fatal(err)
	}
	if err := wm.commitConditional(context.Background(), nil, objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
		t.Fatal(err)
	}
}

// p5bLoadFresh loads a brand-new uncached snapshot directly from the store's
// backend so derived == nil.
func p5bLoadFresh(t testing.TB, wm *Store) *Snapshot {
	t.Helper()
	snap, err := wm.loadSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.derived != nil {
		t.Fatal("expected uncached snapshot from loadSnapshot")
	}
	return snap
}

func p5bFloatPtr(v float64) *float64 { return &v }

func p5bFixtureSnapshot() *Snapshot {
	snap := &Snapshot{
		Entities: map[string]Entity{
			"desk:root":            {ID: "desk:root", Kind: EntityDesk},
			"desk:parent":          {ID: "desk:parent", Kind: EntityDesk, ParentEntityID: "desk:root"},
			"desk:child":           {ID: "desk:child", Kind: EntityDesk, ParentEntityID: "desk:parent"},
			"desk:cycle-a":         {ID: "desk:cycle-a", Kind: EntityDesk, ParentEntityID: "desk:cycle-b"},
			"desk:cycle-b":         {ID: "desk:cycle-b", Kind: EntityDesk, ParentEntityID: "desk:cycle-a"},
			"desk:texture:story-a": {ID: "desk:texture:story-a", Kind: EntityDesk, ParentEntityID: "desk:parent"},
			"desk:texture:story-b": {ID: "desk:texture:story-b", Kind: EntityDesk, ParentEntityID: "desk:parent"},
			CaptureDeskEntityID:    {ID: CaptureDeskEntityID, Kind: EntityDesk},
			"desk:scorer":          {ID: "desk:scorer", Kind: EntityDesk},
			"desk:other":           {ID: "desk:other", Kind: EntityDesk},
		},
		Sources: map[string]Source{
			// Eligible external source with duplicate mention of ent:alpha and second mention ent:beta.
			"src-ext-1": {
				ID:        "src-ext-1",
				ArrivedAt: p5bT0.Add(2 * time.Hour),
				Mentions:  []string{"ent:alpha", "ent:alpha", "ent:beta"},
				Metadata:  map[string]string{"provenance_labels": "world_untrusted,capture"},
			},
			"src-ext-2": {
				ID:        "src-ext-2",
				ArrivedAt: p5bT0.Add(3 * time.Hour),
				Mentions:  []string{"ent:alpha"},
				Metadata:  map[string]string{"provenance_labels": "world_untrusted,capture"},
			},
			// Same arrival time as src-ext-2, smaller ID -> wins tie-break.
			"src-ext-0": {
				ID:        "src-ext-0",
				ArrivedAt: p5bT0.Add(3 * time.Hour),
				Mentions:  []string{"ent:gamma"},
				Metadata:  map[string]string{"provenance_labels": "world_untrusted,capture"},
			},
			// Desk-authored source: must NOT count for prominence.
			"src-desk": {
				ID:           "src-desk",
				SourceDeskID: "desk:other",
				ArrivedAt:    p5bT0.Add(90 * time.Minute),
				Mentions:     []string{"ent:alpha", "ent:beta"},
			},
			// Owner-private source: must NOT count for prominence.
			"src-priv": {
				ID:        "src-priv",
				ArrivedAt: p5bT0.Add(95 * time.Minute),
				Mentions:  []string{"ent:alpha"},
				Metadata:  map[string]string{"owner_private": "true"},
			},
			// Source backing an outcome event with NO JoinedEntities of its own.
			"src-backed-only": {
				ID:        "src-backed-only",
				ArrivedAt: p5bT0.Add(4 * time.Hour),
				Mentions:  []string{"ent:alpha"},
				Metadata:  map[string]string{"provenance_labels": "world_untrusted"},
			},
		},
		Backings: map[string]Backing{
			"src-ext-1":       {SourceID: "src-ext-1", EventID: "ev:out-1"},
			"src-ext-2":       {SourceID: "src-ext-2", EventID: "ev:out-2"},
			"src-ext-0":       {SourceID: "src-ext-0", EventID: "ev:out-0"},
			"src-desk":        {SourceID: "src-desk", EventID: "ev:out-desk"},
			"src-priv":        {SourceID: "src-priv", EventID: "ev:out-priv"},
			"src-backed-only": {SourceID: "src-backed-only", EventID: textureRevEventPrefix + "story-backed:1"},
		},
		backingHashes: map[string]string{
			"src-ext-1": "h1", "src-ext-2": "h2", "src-ext-0": "h0",
			"src-desk": "hd", "src-priv": "hp", "src-backed-only": "hb",
		},
		Events: map[string]Event{
			// Story A revision event.
			textureRevEventPrefix + "story-a:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-a:1", AuthorEntityID: "desk:texture:story-a",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0,
					JoinedEntities: []string{"ent:alpha", "ent:beta", "doc:story-a"},
					TopicTags:      []string{" doc:story-a ", "document:write"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Story A rev 1"}},
			},
			// Story B overlaps Story A on ent:alpha & ent:beta.
			textureRevEventPrefix + "story-b:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-b:1", AuthorEntityID: "desk:texture:story-b",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Hour),
					JoinedEntities: []string{"ent:alpha", "ent:beta"},
					TopicTags:      []string{"document:write"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Story B rev 1"}},
			},
			// Story backed only via Source.Mentions (no JoinedEntities).
			textureRevEventPrefix + "story-backed:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-backed:1", AuthorEntityID: "desk:texture:story-backed",
					Stroke: StrokeOutcome, BackingKind: BackingSources, CreatedAt: p5bT0.Add(2 * time.Hour),
					TopicTags: []string{"document:write"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Backed-only story"}},
			},
			// Story C cites Story A rev 1 (late citation).
			textureRevEventPrefix + "story-c:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-c:1", AuthorEntityID: "desk:texture:story-c",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(3 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{"document:write"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Story C cites A"}},
			},
			// Owner-private citing story (must never appear in cited_by or overlap).
			textureRevEventPrefix + "story-priv:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-priv:1", AuthorEntityID: "desk:texture:story-priv",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(4 * time.Hour),
					JoinedEntities: []string{"ent:alpha", "ent:beta"},
					TopicTags:      []string{"document:write", OwnerPrivateLabelPrefix + "secret"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Private story"}},
			},
			// Sealed story (must never appear in cited_by or overlap).
			textureRevEventPrefix + "story-sealed:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-sealed:1", AuthorEntityID: "desk:texture:story-sealed",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(4 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{"document:write"},
					Sealed:         true,
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Sealed story"}},
			},
			// Event tagged with doc:desk:texture:story-a (must NOT conflate with story-a!).
			textureRevEventPrefix + "story-prefixed:1": {
				Envelope: EventEnvelope{
					ID: textureRevEventPrefix + "story-prefixed:1", AuthorEntityID: "desk:other",
					Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(2 * time.Hour),
					JoinedEntities: []string{"ent:delta"},
					TopicTags:      []string{"doc:desk:texture:story-a", "document:write"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Prefixed doc tag"}},
			},
			// Unsettled prominence forecast matching ent:alpha and ent:beta (RangeMin=2, RangeMax=3).
			"fc:prom-open": {
				Envelope: EventEnvelope{
					ID: "fc:prom-open", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha", "ent:beta"},
					TopicTags:      []string{ProminenceTopicTag},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.7, Horizon: p5bT0.Add(24 * time.Hour),
					TargetKind: ProminenceTargetKind, Summary: "Open prominence",
					RangeMin: p5bFloatPtr(2), RangeMax: p5bFloatPtr(3),
				}},
			},
			// Unsettled prominence forecast matching only ent:alpha (duplicate mention in src-ext-1!).
			"fc:prom-single": {
				Envelope: EventEnvelope{
					ID: "fc:prom-single", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{ProminenceTopicTag},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.6, Horizon: p5bT0.Add(24 * time.Hour),
					TargetKind: ProminenceTargetKind, Summary: "Single entity prominence",
					RangeMin: p5bFloatPtr(2), RangeMax: p5bFloatPtr(2),
				}},
			},
			// Settled prominence forecast.
			"fc:prom-settled": {
				Envelope: EventEnvelope{
					ID: "fc:prom-settled", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{ProminenceTopicTag},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.5, Horizon: p5bT0.Add(24 * time.Hour),
					TargetKind: ProminenceTargetKind, Summary: "Settled prominence",
				}},
			},
			// Regular (non-prominence) forecast.
			"fc:reg-open": {
				Envelope: EventEnvelope{
					ID: "fc:reg-open", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha", "ent:gamma"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.8, Horizon: p5bT0.Add(24 * time.Hour), Summary: "Regular forecast",
				}},
			},
			// Superseded forecast (via Supersessions).
			"fc:sup-old": {
				Envelope: EventEnvelope{
					ID: "fc:sup-old", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.3, Horizon: p5bT0.Add(24 * time.Hour), Summary: "Old superseded",
				}},
			},
			"fc:sup-new": {
				Envelope: EventEnvelope{
					ID: "fc:sup-new", AuthorEntityID: "desk:other", Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute), Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"}, SupersedesEventID: "fc:sup-old",
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.65, Horizon: p5bT0.Add(24 * time.Hour), Summary: "New head",
				}},
			},
			// Capture compression events (one public, one owner-private) + collisions.
			"fc:comp-1": {
				Envelope: EventEnvelope{
					ID: "fc:comp-1", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.7, Horizon: p5bT0.Add(24 * time.Hour),
					TargetKind: CaptureCompressionTargetKind, Summary: "comp 1",
				}},
			},
			"fc:comp-priv": {
				Envelope: EventEnvelope{
					ID: "fc:comp-priv", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{OwnerPrivateLabelPrefix + "p"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{
					Probability: 0.8, Horizon: p5bT0.Add(24 * time.Hour),
					TargetKind: CaptureCompressionTargetKind, Summary: "comp priv",
				}},
			},
			"ev:col-1": {
				Envelope: EventEnvelope{
					ID: "ev:col-1", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
					BackingKind: BackingClaim, CreatedAt: p5bT0,
				},
				Payload: &EventPayload{Collision: &CollisionSpec{
					TargetEventID: "fc:reg-open", CaptureSourceID: "src-ext-1", Relation: CollisionConfirms,
				}},
			},
			"ev:col-priv": {
				Envelope: EventEnvelope{
					ID: "ev:col-priv", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
					BackingKind: BackingClaim, CreatedAt: p5bT0,
					TopicTags: []string{OwnerPrivateLabelPrefix + "p"},
				},
				Payload: &EventPayload{Collision: &CollisionSpec{
					TargetEventID: "fc:reg-open", CaptureSourceID: "src-ext-1", Relation: CollisionContradicts,
				}},
			},
			// Regular settled desk:capture forecast + one superseded only via SupersedesEventID
			// + one superseded only via mismatched Supersessions entry (tests T1).
			"fc:cap-settled": {
				Envelope: EventEnvelope{
					ID: "fc:cap-settled", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, Horizon: p5bT0.Add(24 * time.Hour)}},
			},
			"fc:cap-evsup": {
				Envelope: EventEnvelope{
					ID: "fc:cap-evsup", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.9, Horizon: p5bT0.Add(24 * time.Hour)}},
			},
			"fc:cap-evsup-head": {
				Envelope: EventEnvelope{
					ID: "fc:cap-evsup-head", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute), Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"}, SupersedesEventID: "fc:cap-evsup",
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.4, Horizon: p5bT0.Add(24 * time.Hour)}},
			},
			"fc:cap-mismatched-sup": {
				Envelope: EventEnvelope{
					ID: "fc:cap-mismatched-sup", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.95, Horizon: p5bT0.Add(24 * time.Hour)}},
			},
			// Scores for capture compression.
			"sc:self": {
				Envelope: EventEnvelope{
					ID: "sc:self", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeTrust, Tense: TensePast,
					BackingKind: BackingEvents, CreatedAt: p5bT0.Add(time.Hour),
				},
				Payload: &EventPayload{Score: &ScoreSpec{
					ForecastEventID: "fc:comp-1", ScorerEntityID: CaptureDeskEntityID,
					SubjectEntityID: CaptureDeskEntityID, Direction: ScoreSelf, Value: 0.9, Weight: 1.0,
				}},
			},
			"sc:ext-pub": {
				Envelope: EventEnvelope{
					ID: "sc:ext-pub", AuthorEntityID: "desk:scorer", Stroke: StrokeTrust, Tense: TensePast,
					BackingKind: BackingEvents, CreatedAt: p5bT0.Add(time.Hour),
				},
				Payload: &EventPayload{Score: &ScoreSpec{
					ForecastEventID: "fc:comp-1", ScorerEntityID: "desk:scorer",
					SubjectEntityID: CaptureDeskEntityID, Direction: ScoreTextureVsCapture, Value: 0.6, Weight: 1.0,
				}},
			},
			"sc:ext-priv": {
				Envelope: EventEnvelope{
					ID: "sc:ext-priv", AuthorEntityID: "desk:scorer", Stroke: StrokeTrust, Tense: TensePast,
					BackingKind: BackingEvents, CreatedAt: p5bT0.Add(time.Hour),
					TopicTags: []string{OwnerPrivateLabelPrefix + "p"},
				},
				Payload: &EventPayload{Score: &ScoreSpec{
					ForecastEventID: "fc:comp-priv", ScorerEntityID: "desk:scorer",
					SubjectEntityID: CaptureDeskEntityID, Direction: ScoreTextureVsCapture, Value: 0.2, Weight: 1.0,
				}},
			},
			// Beat structural event (must be excluded from StoryRelatedAndPredictions).
			"ev:beat-struct": {
				Envelope: EventEnvelope{
					ID: "ev:beat-struct", AuthorEntityID: NewsroomFrontEntityID, Stroke: StrokeOutcome,
					BackingKind: BackingClaim, CreatedAt: p5bT0,
					JoinedEntities: []string{"ent:alpha"},
					TopicTags:      []string{NewsroomBeatLifecycleTag, "beat:ai", "lifecycle:active"},
				},
			},
			// Lessons: root, parent (to be retracted by root), child, forged, cycle.
			"les:root": {
				Envelope: EventEnvelope{
					ID: "les:root", AuthorEntityID: "desk:root", Stroke: StrokeLesson, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:root", Text: "c1", Rule: "r1",
				}},
			},
			"les:parent-old": {
				Envelope: EventEnvelope{
					ID: "les:parent-old", AuthorEntityID: "desk:parent", Stroke: StrokeLesson, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:alpha"},
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:parent", Text: "c2", Rule: "r2",
				}},
			},
			"les:retract-parent": {
				Envelope: EventEnvelope{
					ID: "les:retract-parent", AuthorEntityID: "desk:root", Stroke: StrokeLesson, Tense: TensePast,
					BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute),
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:root", RetractsLessonID: "les:parent-old",
				}},
			},
			"les:unauth-retract": {
				Envelope: EventEnvelope{
					ID: "les:unauth-retract", AuthorEntityID: "desk:other", Stroke: StrokeLesson, Tense: TensePast,
					BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute),
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:other", RetractsLessonID: "les:root",
				}},
			},
			"les:forged": {
				Envelope: EventEnvelope{
					ID: "les:forged", AuthorEntityID: "desk:other", Stroke: StrokeLesson, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0,
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:child", Text: "forged", Rule: "forged",
				}},
			},
			"les:child": {
				Envelope: EventEnvelope{
					ID: "les:child", AuthorEntityID: "desk:child", Stroke: StrokeLesson, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					JoinedEntities: []string{"ent:gamma"},
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:child", Text: "c3", Rule: "r3",
				}},
			},
			"les:cycle": {
				Envelope: EventEnvelope{
					ID: "les:cycle", AuthorEntityID: "desk:cycle-a", Stroke: StrokeLesson, Tense: TenseForecast,
					BackingKind: BackingClaim, CreatedAt: p5bT0,
				},
				Payload: &EventPayload{Lesson: &LessonSpec{
					ScopeDeskID: "desk:cycle-a", Text: "cyc", Rule: "cyc",
				}},
			},
		},
		Citations: map[string]Citation{
			citationKey(textureRevEventPrefix+"story-c:1", textureRevEventPrefix+"story-a:1"): {
				FromEventID: textureRevEventPrefix + "story-c:1",
				ToEventID:   textureRevEventPrefix + "story-a:1",
				Kind:        CiteTranscludes,
				CreatedAt:   p5bT0.Add(3 * time.Hour),
			},
			citationKey(textureRevEventPrefix+"story-priv:1", textureRevEventPrefix+"story-a:1"): {
				FromEventID: textureRevEventPrefix + "story-priv:1",
				ToEventID:   textureRevEventPrefix + "story-a:1",
				Kind:        CiteTranscludes,
				CreatedAt:   p5bT0.Add(4 * time.Hour),
			},
			citationKey(textureRevEventPrefix+"story-sealed:1", textureRevEventPrefix+"story-a:1"): {
				FromEventID: textureRevEventPrefix + "story-sealed:1",
				ToEventID:   textureRevEventPrefix + "story-a:1",
				Kind:        CitePrediction,
				CreatedAt:   p5bT0.Add(4 * time.Hour),
			},
			// Dangling citation from a not-yet-existing event.
			citationKey(textureRevEventPrefix+"story-dangling:1", textureRevEventPrefix+"story-a:1"): {
				FromEventID: textureRevEventPrefix + "story-dangling:1",
				ToEventID:   textureRevEventPrefix + "story-a:1",
				Kind:        CiteDefault,
				CreatedAt:   p5bT0.Add(5 * time.Hour),
			},
		},
		Supersessions: map[string]string{
			"fc:sup-old": "fc:sup-new",
			// Points at a non-matching author event: supersederOf returns "", but buildSupersededMap marks it superseded!
			"fc:cap-mismatched-sup": "fc:reg-open",
		},
		Settlements: map[string]HorizonSettlement{
			"fc:prom-settled":       {ForecastEventID: "fc:prom-settled", Verdict: VerdictMet},
			"fc:cap-settled":        {ForecastEventID: "fc:cap-settled", Verdict: VerdictMet},
			"fc:cap-evsup":          {ForecastEventID: "fc:cap-evsup", Verdict: VerdictLapsed},
			"fc:cap-mismatched-sup": {ForecastEventID: "fc:cap-mismatched-sup", Verdict: VerdictLapsed},
		},
	}
	return snap
}

func p5bCachedCopy(t *testing.T, base *Snapshot) *Snapshot {
	t.Helper()
	cp := base.clone()
	cp.derived = newSnapshotDerived(cp)
	return cp
}

func TestWaveP5bParityCachedVsUncached(t *testing.T) { // F1-F4, C1, T1, L1
	t.Parallel()
	uncached := p5bFixtureSnapshot()
	cached := p5bCachedCopy(t, uncached)

	storyCases := []struct {
		name  string
		docID string
		extra []string
		maxR  int
		maxP  int
	}{
		{"story-a", "story-a", nil, 10, 10},
		{"story-a-limited", "story-a", nil, 2, 2},
		{"story-a-extra", "story-a", []string{"ent:gamma", "doc:ignored"}, 10, 10},
		{"empty-doc-extra", "", []string{"ent:alpha"}, 10, 10},
		{"prefixed-doc-tag", "desk:texture:story-a", nil, 10, 10},
		{"backed-only", "story-backed", nil, 10, 10},
		{"missing-story", "story-missing", nil, 10, 10},
	}
	for _, tc := range storyCases {
		for pass := 0; pass < 2; pass++ { // cold and warm
			gotRel, gotPred := StoryRelatedAndPredictions(cached, tc.docID, tc.extra, tc.maxR, tc.maxP)
			wantRel, wantPred := StoryRelatedAndPredictions(uncached, tc.docID, tc.extra, tc.maxR, tc.maxP)
			if !reflect.DeepEqual(gotRel, wantRel) {
				t.Fatalf("%s pass %d related mismatch:\ngot:  %+v\nwant: %+v", tc.name, pass, gotRel, wantRel)
			}
			if !reflect.DeepEqual(gotPred, wantPred) {
				t.Fatalf("%s pass %d predictions mismatch:\ngot:  %+v\nwant: %+v", tc.name, pass, gotPred, wantPred)
			}
		}
	}

	// Verify privacy/dedup invariants directly.
	relA, predsA := StoryRelatedAndPredictions(cached, "story-a", nil, 10, 10)
	for _, r := range relA {
		if r.DocID == "story-priv" || r.DocID == "story-sealed" || r.EventID == "ev:beat-struct" {
			t.Fatalf("leaked restricted event into related: %+v", r)
		}
		if r.DocID == "story-prefixed" {
			t.Fatalf("conflated doc:desk:texture:story-a with story-a: %+v", r)
		}
	}
	foundBacked := false
	for _, r := range relA {
		if r.DocID == "story-backed" {
			foundBacked = true
		}
	}
	if !foundBacked {
		t.Fatalf("expected BackingSources-only story-backed in related, got %+v", relA)
	}
	for _, p := range predsA {
		if p.EventID == "fc:prom-single" && p.EffectiveMet {
			t.Fatalf("fc:prom-single should NOT be met (duplicate mention in src-ext-1 + desk/priv excluded): %+v", p)
		}
		if p.EventID == "fc:sup-old" {
			t.Fatalf("superseded forecast leaked into predictions: %+v", p)
		}
	}

	// CaptureCompressionTrust parity (corpus default, explicit corpus, non-corpus).
	for _, truster := range []string{"", CorpusEntityID, "desk:scorer", "desk:other"} {
		for pass := 0; pass < 2; pass++ {
			got := CaptureCompressionTrust(cached, truster)
			want := CaptureCompressionTrust(uncached, truster)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("CaptureCompressionTrust(%q) pass %d mismatch:\ngot:  %+v\nwant: %+v", truster, pass, got, want)
			}
		}
	}

	// SourceTrust parity (including T1 mismatched Supersessions and event-only SupersedesEventID).
	for _, pair := range [][2]string{
		{CorpusEntityID, CaptureDeskEntityID},
		{"desk:scorer", CaptureDeskEntityID},
		{CorpusEntityID, "desk:other"},
	} {
		for pass := 0; pass < 2; pass++ {
			got := SourceTrust(cached, pair[0], pair[1])
			want := SourceTrust(uncached, pair[0], pair[1])
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("SourceTrust(%q,%q) pass %d mismatch:\ngot:  %+v\nwant: %+v", pair[0], pair[1], pass, got, want)
			}
		}
	}
	// Specifically assert T1: fc:cap-evsup and fc:cap-mismatched-sup are BOTH excluded,
	// leaving only fc:cap-settled (plus external score sc:ext-pub).
	st := SourceTrust(cached, CorpusEntityID, CaptureDeskEntityID)
	if st.Samples != 2 {
		t.Fatalf("SourceTrust(corpus, desk:capture) Samples=%d want 2 (sc:ext-pub + fc:cap-settled)", st.Samples)
	}

	// WorldModelLessons parity (own, inherited, cycle, forged, retracted).
	for _, desk := range []string{"desk:root", "desk:parent", "desk:child", "desk:cycle-a", "desk:other", ""} {
		for pass := 0; pass < 2; pass++ {
			got := WorldModelLessons(cached, desk)
			want := WorldModelLessons(uncached, desk)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("WorldModelLessons(%q) pass %d mismatch:\ngot:  %+v\nwant: %+v", desk, pass, got, want)
			}
		}
	}
}

func TestWaveP5bCollisionCountsNonAliasing(t *testing.T) { // C2
	t.Parallel()
	snap := p5bCachedCopy(t, p5bFixtureSnapshot())
	first := CaptureCompressionTrust(snap, CorpusEntityID)
	origConfirms := first.CollisionCounts[CollisionConfirms]
	if origConfirms != 1 {
		t.Fatalf("want 1 confirms collision, got %+v", first.CollisionCounts)
	}
	first.CollisionCounts[CollisionConfirms] = 999
	first.CollisionCounts[CollisionContradicts] = 777

	second := CaptureCompressionTrust(snap, CorpusEntityID)
	if second.CollisionCounts[CollisionConfirms] != 1 {
		t.Fatalf("mutating returned CollisionCounts poisoned cache: %+v", second.CollisionCounts)
	}
	if second.CollisionCounts[CollisionContradicts] != 0 {
		t.Fatalf("owner-private collision leaked or mutated map aliased: %+v", second.CollisionCounts)
	}
}

func TestWaveP5bShallowCopyIsolation(t *testing.T) { // I1
	t.Parallel()
	base := p5bCachedCopy(t, p5bFixtureSnapshot())
	// Warm all caches on base.
	_, _ = StoryRelatedAndPredictions(base, "story-a", nil, 10, 10)
	_ = CaptureCompressionTrust(base, CorpusEntityID)
	_ = SourceTrust(base, CorpusEntityID, CaptureDeskEntityID)
	_ = WorldModelLessons(base, "desk:child")

	cp := *base
	if cp.derivedFor() != nil {
		t.Fatal("shallow copy passed derivedFor()")
	}
	cp.Events = copyMap(base.Events)
	cp.Events["les:copy-only"] = Event{
		Envelope: EventEnvelope{ID: "les:copy-only", AuthorEntityID: "desk:child", Stroke: StrokeLesson, CreatedAt: p5bT0},
		Payload:  &EventPayload{Lesson: &LessonSpec{ScopeDeskID: "desk:child", Text: "cp", Rule: "cp"}},
	}
	cpLessons := WorldModelLessons(&cp, "desk:child")
	baseLessons := WorldModelLessons(base, "desk:child")
	if len(cpLessons) != len(baseLessons)+1 {
		t.Fatalf("shallow copy did not see its own lesson: cp=%d base=%d", len(cpLessons), len(baseLessons))
	}
}

func TestWaveP5bMutationAndInvalidationParity(t *testing.T) { // F5, C3, T2, L2
	t.Parallel()
	wm := newP5bStore(t)
	fixture := p5bFixtureSnapshot()
	for id, e := range fixture.Entities {
		p5bPersistAndApply(t, wm, KindEntity, id, e)
	}
	for id, src := range fixture.Sources {
		p5bPersistAndApply(t, wm, KindSource, id, src)
	}
	for id, ev := range fixture.Events {
		p5bPersistAndApply(t, wm, KindEvent, id, ev)
	}
	for id, b := range fixture.Backings {
		p5bPersistAndApply(t, wm, KindBacking, id, b)
	}
	for _, c := range fixture.Citations {
		p5bPersistAndApply(t, wm, KindCitation, citationKey(c.FromEventID, c.ToEventID), c)
	}
	for target, by := range fixture.Supersessions {
		p5bPersistAndApply(t, wm, KindCitation, citationKey(by, target)+":sup", Citation{
			FromEventID: by, ToEventID: target, Kind: CiteSupersedes, CreatedAt: p5bT0,
		})
	}
	for id, st := range fixture.Settlements {
		p5bPersistAndApply(t, wm, KindSettlement, id, st)
	}

	assertAllMatch := func(step string) {
		t.Helper()
		cached, release := p5bAcquire(t, wm)
		defer release()
		fresh := p5bLoadFresh(t, wm)

		gotR, gotP := StoryRelatedAndPredictions(cached, "story-a", nil, 10, 10)
		wantR, wantP := StoryRelatedAndPredictions(fresh, "story-a", nil, 10, 10)
		if !reflect.DeepEqual(gotR, wantR) || !reflect.DeepEqual(gotP, wantP) {
			t.Fatalf("%s: StoryRelatedAndPredictions mismatch:\ngotR=%+v\nwantR=%+v\ngotP=%+v\nwantP=%+v", step, gotR, wantR, gotP, wantP)
		}
		if got, want := CaptureCompressionTrust(cached, CorpusEntityID), CaptureCompressionTrust(fresh, CorpusEntityID); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: CaptureCompressionTrust mismatch:\ngot=%+v\nwant=%+v", step, got, want)
		}
		if got, want := SourceTrust(cached, CorpusEntityID, CaptureDeskEntityID), SourceTrust(fresh, CorpusEntityID, CaptureDeskEntityID); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: SourceTrust mismatch:\ngot=%+v\nwant=%+v", step, got, want)
		}
		if got, want := WorldModelLessons(cached, "desk:child"), WorldModelLessons(fresh, "desk:child"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: WorldModelLessons mismatch:\ngot=%+v\nwant=%+v", step, got, want)
		}
	}

	assertAllMatch("initial")

	// 1. Resolve the dangling late citation by adding the missing event.
	p5bPersistAndApply(t, wm, KindEvent, textureRevEventPrefix+"story-dangling:1", Event{
		Envelope: EventEnvelope{
			ID: textureRevEventPrefix + "story-dangling:1", AuthorEntityID: "desk:texture:story-dangling",
			Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(5 * time.Hour),
			TopicTags: []string{"document:write"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Summary: "Dangling now live"}},
	})
	assertAllMatch("resolve-dangling-citation")

	// 2. Flip an existing overlapping story to owner_private.
	privB := fixture.Events[textureRevEventPrefix+"story-b:1"]
	privB.Envelope.TopicTags = append(slicesClone(privB.Envelope.TopicTags), OwnerPrivateLabelPrefix+"x")
	p5bPersistAndApply(t, wm, KindEvent, privB.Envelope.ID, privB)
	assertAllMatch("flip-story-b-private")

	// 3. Add a new source + backing attaching ent:alpha to a previously unrelated BackingSources story.
	p5bPersistAndApply(t, wm, KindEvent, textureRevEventPrefix+"story-late-src:1", Event{
		Envelope: EventEnvelope{
			ID: textureRevEventPrefix + "story-late-src:1", AuthorEntityID: "desk:texture:story-late-src",
			Stroke: StrokeOutcome, BackingKind: BackingSources, CreatedAt: p5bT0.Add(6 * time.Hour),
			TopicTags: []string{"document:write"},
		},
	})
	p5bPersistAndApply(t, wm, KindSource, "src-late", Source{
		ID: "src-late", ArrivedAt: p5bT0.Add(6 * time.Hour), Mentions: []string{"ent:alpha"},
	})
	p5bPersistAndApply(t, wm, KindBacking, "src-late", Backing{
		SourceID: "src-late", EventID: textureRevEventPrefix + "story-late-src:1",
	})
	assertAllMatch("new-source-and-backing")

	// 4. Add a new compression event, collision event, score event, and desk:capture settlement.
	p5bPersistAndApply(t, wm, KindEvent, "fc:comp-2", Event{
		Envelope: EventEnvelope{
			ID: "fc:comp-2", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Hour), Horizon: p5bT0.Add(24 * time.Hour),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.6, Horizon: p5bT0.Add(24 * time.Hour), TargetKind: CaptureCompressionTargetKind}},
	})
	p5bPersistAndApply(t, wm, KindEvent, "ev:col-2", Event{
		Envelope: EventEnvelope{
			ID: "ev:col-2", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
			BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Hour),
		},
		Payload: &EventPayload{Collision: &CollisionSpec{TargetEventID: "fc:reg-open", CaptureSourceID: "src-ext-2", Relation: CollisionContradicts}},
	})
	p5bPersistAndApply(t, wm, KindEvent, "sc:ext-2", Event{
		Envelope: EventEnvelope{
			ID: "sc:ext-2", AuthorEntityID: "desk:scorer", Stroke: StrokeTrust, Tense: TensePast,
			BackingKind: BackingEvents, CreatedAt: p5bT0.Add(2 * time.Hour),
		},
		Payload: &EventPayload{Score: &ScoreSpec{
			ForecastEventID: "fc:comp-2", ScorerEntityID: "desk:scorer",
			SubjectEntityID: CaptureDeskEntityID, Direction: ScoreTextureVsCapture, Value: 0.85, Weight: 1.0,
		}},
	})
	p5bPersistAndApply(t, wm, KindEvent, "fc:cap-new", Event{
		Envelope: EventEnvelope{
			ID: "fc:cap-new", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.9, Horizon: p5bT0.Add(24 * time.Hour)}},
	})
	p5bPersistAndApply(t, wm, KindSettlement, "fc:cap-new", HorizonSettlement{ForecastEventID: "fc:cap-new", Verdict: VerdictMet})
	assertAllMatch("capture-comp-col-score-settlement")

	// 5. Replace a desk:capture event with a non-desk:capture event.
	p5bPersistAndApply(t, wm, KindEvent, "fc:comp-2", Event{
		Envelope: EventEnvelope{
			ID: "fc:comp-2", AuthorEntityID: "desk:other", Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Hour),
		},
	})
	assertAllMatch("replace-capture-with-other")

	// 6. Add a CiteSupersedes citation superseding fc:cap-new.
	p5bPersistAndApply(t, wm, KindEvent, "fc:cap-new-2", Event{
		Envelope: EventEnvelope{
			ID: "fc:cap-new-2", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: p5bT0.Add(2 * time.Minute), Horizon: p5bT0.Add(24 * time.Hour),
			SupersedesEventID: "fc:cap-new",
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.75, Horizon: p5bT0.Add(24 * time.Hour)}},
	})
	p5bPersistAndApply(t, wm, KindCitation, citationKey("fc:cap-new-2", "fc:cap-new"), Citation{
		FromEventID: "fc:cap-new-2", ToEventID: "fc:cap-new", Kind: CiteSupersedes, CreatedAt: p5bT0.Add(2 * time.Minute),
	})
	assertAllMatch("supersede-cap-new")

	// 7. Add and then retract a StrokeLesson.
	p5bPersistAndApply(t, wm, KindEvent, "les:child-2", Event{
		Envelope: EventEnvelope{
			ID: "les:child-2", AuthorEntityID: "desk:child", Stroke: StrokeLesson, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
			JoinedEntities: []string{"ent:alpha"},
		},
		Payload: &EventPayload{Lesson: &LessonSpec{ScopeDeskID: "desk:child", Text: "new", Rule: "new"}},
	})
	assertAllMatch("add-lesson")
	p5bPersistAndApply(t, wm, KindEvent, "les:child-2-retract", Event{
		Envelope: EventEnvelope{
			ID: "les:child-2-retract", AuthorEntityID: "desk:parent", Stroke: StrokeLesson, Tense: TensePast,
			BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute),
		},
		Payload: &EventPayload{Lesson: &LessonSpec{ScopeDeskID: "desk:parent", RetractsLessonID: "les:child-2"}},
	})
	assertAllMatch("retract-lesson")

	// 8. Replace a StrokeLesson with a non-lesson event.
	p5bPersistAndApply(t, wm, KindEvent, "les:child-2-retract", Event{
		Envelope: EventEnvelope{
			ID: "les:child-2-retract", AuthorEntityID: "desk:parent", Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Minute),
		},
	})
	assertAllMatch("replace-lesson-with-outcome")
}

func TestWaveP5bInvalidationPrecision(t *testing.T) { // P1
	t.Parallel()
	wm := newP5bStore(t)
	fixture := p5bFixtureSnapshot()
	for id, e := range fixture.Entities {
		p5bPersistAndApply(t, wm, KindEntity, id, e)
	}
	for id, src := range fixture.Sources {
		p5bPersistAndApply(t, wm, KindSource, id, src)
	}
	for id, ev := range fixture.Events {
		p5bPersistAndApply(t, wm, KindEvent, id, ev)
	}
	for id, b := range fixture.Backings {
		p5bPersistAndApply(t, wm, KindBacking, id, b)
	}

	warmAll := func() *snapshotDerived {
		snap, release := p5bAcquire(t, wm)
		defer release()
		_, _ = StoryRelatedAndPredictions(snap, "story-a", nil, 10, 10)
		_ = CaptureCompressionTrust(snap, CorpusEntityID)
		_ = SourceTrust(snap, CorpusEntityID, CaptureDeskEntityID)
		_ = WorldModelLessons(snap, "desk:child")
		return snap.derivedFor()
	}

	d0 := warmAll()

	// 1. Settlement on a non-capture forecast preserves captureTrust, frame, lessons, backings, superseded.
	p5bPersistAndApply(t, wm, KindSettlement, "fc:reg-open", HorizonSettlement{ForecastEventID: "fc:reg-open", Verdict: VerdictMet})
	d1 := warmAll()
	if d1.captureTrust != d0.captureTrust {
		t.Fatal("non-capture settlement needlessly invalidated captureTrust")
	}
	if d1.frame != d0.frame || d1.lessons != d0.lessons || d1.backings != d0.backings || d1.superseded != d0.superseded {
		t.Fatal("non-capture settlement needlessly invalidated unrelated caches")
	}

	// 2. Unrelated entity write preserves frame, captureTrust, lessons, backings, superseded.
	p5bPersistAndApply(t, wm, KindEntity, "desk:unrelated-p5b", Entity{ID: "desk:unrelated-p5b", Kind: EntityDesk})
	d2 := warmAll()
	if d2.frame != d1.frame || d2.captureTrust != d1.captureTrust || d2.lessons != d1.lessons || d2.backings != d1.backings || d2.superseded != d1.superseded {
		t.Fatal("unrelated entity write needlessly invalidated caches")
	}

	// 3. Non-lesson, non-topical, non-doc capture compression event preserves frame and lessons, invalidates captureTrust.
	p5bPersistAndApply(t, wm, KindEvent, "fc:comp-quiet", Event{
		Envelope: EventEnvelope{
			ID: "fc:comp-quiet", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, Horizon: p5bT0.Add(24 * time.Hour), TargetKind: CaptureCompressionTargetKind}},
	})
	d3 := warmAll()
	if d3.captureTrust == d2.captureTrust {
		t.Fatal("capture compression event failed to invalidate captureTrust")
	}
	if d3.frame != d2.frame {
		t.Fatal("non-topical capture compression event needlessly invalidated frame")
	}
	if d3.lessons != d2.lessons || d3.backings != d2.backings || d3.superseded != d2.superseded {
		t.Fatal("capture compression event needlessly invalidated lessons/backings/superseded")
	}
}

func slicesClone(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func TestWaveP5bConcurrentRace(t *testing.T) { // I2
	t.Parallel()
	wm := newP5bStore(t)
	fixture := p5bFixtureSnapshot()
	for id, e := range fixture.Entities {
		p5bPersistAndApply(t, wm, KindEntity, id, e)
	}
	for id, src := range fixture.Sources {
		p5bPersistAndApply(t, wm, KindSource, id, src)
	}
	for id, ev := range fixture.Events {
		p5bPersistAndApply(t, wm, KindEvent, id, ev)
	}
	for id, b := range fixture.Backings {
		p5bPersistAndApply(t, wm, KindBacking, id, b)
	}

	var wg sync.WaitGroup
	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				snap, release := p5bAcquire(t, wm)
				_, _ = StoryRelatedAndPredictions(snap, "story-a", nil, 10, 10)
				ct := CaptureCompressionTrust(snap, CorpusEntityID)
				ct.CollisionCounts[CollisionConfirms] = 123 // exercise non-aliasing under concurrency
				_ = SourceTrust(snap, CorpusEntityID, CaptureDeskEntityID)
				_ = WorldModelLessons(snap, "desk:child")
				release()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			id := fmt.Sprintf("ev:race-%d", i)
			p5bApplyEvents(t, wm, Event{
				Envelope: EventEnvelope{
					ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TensePast,
					BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
					JoinedEntities: []string{"ent:alpha"},
				},
			})
			if i%5 == 0 {
				p5bApplyEvents(t, wm, Event{
					Envelope: EventEnvelope{
						ID: fmt.Sprintf("les:race-%d", i), AuthorEntityID: "desk:parent", Stroke: StrokeLesson, Tense: TenseForecast,
						BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
					},
					Payload: &EventPayload{Lesson: &LessonSpec{ScopeDeskID: "desk:parent", Text: "c", Rule: "r"}},
				})
			}
		}
	}()
	wg.Wait()
}

// p5bBenchSnapshot builds a realistic 4,000-event held Paper-shaped snapshot.
func p5bBenchSnapshot() *Snapshot {
	snap := &Snapshot{
		Entities: map[string]Entity{
			"desk:root":            {ID: "desk:root", Kind: EntityDesk},
			"desk:parent":          {ID: "desk:parent", Kind: EntityDesk, ParentEntityID: "desk:root"},
			"desk:child":           {ID: "desk:child", Kind: EntityDesk, ParentEntityID: "desk:parent"},
			CaptureDeskEntityID:    {ID: CaptureDeskEntityID, Kind: EntityDesk},
			"desk:texture:story-a": {ID: "desk:texture:story-a", Kind: EntityDesk, ParentEntityID: "desk:parent"},
		},
		Sources: map[string]Source{}, Events: map[string]Event{},
		Backings: map[string]Backing{}, backingHashes: map[string]string{},
		Citations: map[string]Citation{}, Supersessions: map[string]string{},
		Settlements: map[string]HorizonSettlement{},
	}
	ent := func(i int) string { return fmt.Sprintf("ent:%03d", i%60) }
	// 1,600 backed sources.
	for i := 0; i < 1600; i++ {
		srcID := fmt.Sprintf("src-%04d", i)
		evID := fmt.Sprintf("wm:capture_outcome:%04d", i)
		src := Source{
			ID:        srcID,
			ArrivedAt: p5bT0.Add(time.Duration(i%1500) * time.Minute),
			Mentions:  []string{ent(i), ent(i * 7)},
			Metadata:  map[string]string{"provenance_labels": "world_untrusted,capture"},
		}
		if i%20 == 0 {
			src.SourceDeskID = "desk:other"
		}
		snap.Sources[srcID] = src
		snap.Backings[srcID] = Backing{SourceID: srcID, EventID: evID}
		snap.backingHashes[srcID] = "h"
		snap.Events[evID] = Event{
			Envelope: EventEnvelope{
				ID: evID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				BackingKind: BackingSources, CreatedAt: src.ArrivedAt,
			},
		}
	}
	// 600 capture compression + collision events.
	for i := 0; i < 300; i++ {
		cid := fmt.Sprintf("fc:comp-%04d", i)
		snap.Events[cid] = Event{
			Envelope: EventEnvelope{
				ID: cid, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
				Horizon: p5bT0.Add(24 * time.Hour), JoinedEntities: []string{ent(i)},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{
				Probability: 0.7, Horizon: p5bT0.Add(24 * time.Hour),
				TargetKind: CaptureCompressionTargetKind, Summary: "comp",
			}},
		}
		colID := fmt.Sprintf("ev:col-%04d", i)
		rel := CollisionConfirms
		if i%4 == 0 {
			rel = CollisionContradicts
		}
		snap.Events[colID] = Event{
			Envelope: EventEnvelope{
				ID: colID, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
				BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				TargetEventID: cid, CaptureSourceID: fmt.Sprintf("src-%04d", i), Relation: rel,
			}},
		}
	}
	// 400 desk:capture regular forecasts (half settled, some superseded).
	for i := 0; i < 400; i++ {
		fid := fmt.Sprintf("fc:cap-%04d", i)
		ev := Event{
			Envelope: EventEnvelope{
				ID: fid, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
				Horizon: p5bT0.Add(24 * time.Hour), JoinedEntities: []string{ent(i)},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.6, Horizon: p5bT0.Add(24 * time.Hour)}},
		}
		if i > 0 && i%5 == 0 {
			prev := fmt.Sprintf("fc:cap-%04d", i-1)
			ev.Envelope.SupersedesEventID = prev
			snap.Supersessions[prev] = fid
		}
		snap.Events[fid] = ev
		if i%2 == 0 {
			v := VerdictMet
			if i%4 == 0 {
				v = VerdictLapsed
			}
			snap.Settlements[fid] = HorizonSettlement{ForecastEventID: fid, Verdict: v}
		}
	}
	// 400 prominence forecasts (half open, half settled).
	for i := 0; i < 400; i++ {
		pid := fmt.Sprintf("wm:prominence:d-%04d:r:24h", i)
		snap.Events[pid] = Event{
			Envelope: EventEnvelope{
				ID: pid, AuthorEntityID: fmt.Sprintf("desk:a%d", i%8), Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i%300) * time.Minute),
				Horizon: p5bT0.Add(24 * time.Hour), JoinedEntities: []string{ent(i), ent(i + 3)},
				TopicTags: []string{ProminenceTopicTag},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{
				Probability: 0.6, Horizon: p5bT0.Add(24 * time.Hour),
				TargetKind: ProminenceTargetKind, Summary: "prom", RangeMin: p5bFloatPtr(2),
			}},
		}
		if i%2 == 0 {
			snap.Settlements[pid] = HorizonSettlement{ForecastEventID: pid, Verdict: VerdictMet}
		}
	}
	// 400 story revision events.
	for i := 0; i < 400; i++ {
		docID := fmt.Sprintf("story-%03d", i)
		if i == 0 {
			docID = "story-a"
		}
		id := textureRevEventPrefix + docID + ":1"
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: NewsroomStoryEntityID(docID), Stroke: StrokeOutcome,
				BackingKind: BackingClaim, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
				JoinedEntities: []string{ent(i), ent(i + 1), ent(i + 2)},
				TopicTags:      []string{"document:write", "doc:" + docID},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Summary: "story"}},
		}
		if i > 0 && i%10 == 0 {
			target := textureRevEventPrefix + "story-a:1"
			snap.Citations[citationKey(id, target)] = Citation{
				FromEventID: id, ToEventID: target, Kind: CiteTranscludes, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
			}
		}
	}
	// 580 score events + 20 lessons -> 4,000 events total.
	for i := 0; i < 580; i++ {
		sid := fmt.Sprintf("sc:%04d", i)
		compID := fmt.Sprintf("fc:comp-%04d", i%300)
		dir := ScoreTextureVsCapture
		scorer := "desk:scorer"
		if i%2 == 0 {
			dir = ScoreSelf
			scorer = CaptureDeskEntityID
		}
		snap.Events[sid] = Event{
			Envelope: EventEnvelope{
				ID: sid, AuthorEntityID: scorer, Stroke: StrokeTrust, Tense: TensePast,
				BackingKind: BackingEvents, CreatedAt: p5bT0.Add(time.Duration(i) * time.Minute),
			},
			Payload: &EventPayload{Score: &ScoreSpec{
				ForecastEventID: compID, ScorerEntityID: scorer,
				SubjectEntityID: CaptureDeskEntityID, Direction: dir, Value: 0.7, Weight: 1.0,
			}},
		}
	}
	for i := 0; i < 20; i++ {
		lid := fmt.Sprintf("les:%02d", i)
		desk := "desk:parent"
		if i%3 == 0 {
			desk = "desk:child"
		}
		snap.Events[lid] = Event{
			Envelope: EventEnvelope{
				ID: lid, AuthorEntityID: desk, Stroke: StrokeLesson, Tense: TenseForecast,
				BackingKind: BackingClaim, CreatedAt: p5bT0, Horizon: p5bT0.Add(24 * time.Hour),
				JoinedEntities: []string{ent(i)},
			},
			Payload: &EventPayload{Lesson: &LessonSpec{ScopeDeskID: desk, Text: "c", Rule: "r"}},
		}
	}
	return snap
}

func BenchmarkWaveP5bStoryRelatedAndPredictions(b *testing.B) {
	snap := p5bBenchSnapshot()
	snap.derived = newSnapshotDerived(snap)
	// Warm once outside timed loop (simulates steady-state held snapshot).
	StoryRelatedAndPredictions(snap, "story-a", nil, 10, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		StoryRelatedAndPredictions(snap, "story-a", nil, 10, 10)
	}
}

func BenchmarkWaveP5bCaptureCompressionTrust(b *testing.B) {
	snap := p5bBenchSnapshot()
	snap.derived = newSnapshotDerived(snap)
	CaptureCompressionTrust(snap, CorpusEntityID)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		CaptureCompressionTrust(snap, CorpusEntityID)
	}
}

func BenchmarkWaveP5bSourceTrust(b *testing.B) {
	snap := p5bBenchSnapshot()
	snap.derived = newSnapshotDerived(snap)
	SourceTrust(snap, CorpusEntityID, CaptureDeskEntityID)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		SourceTrust(snap, CorpusEntityID, CaptureDeskEntityID)
	}
}

func BenchmarkWaveP5bWorldModelLessons(b *testing.B) {
	snap := p5bBenchSnapshot()
	snap.derived = newSnapshotDerived(snap)
	WorldModelLessons(snap, "desk:child")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		WorldModelLessons(snap, "desk:child")
	}
}
