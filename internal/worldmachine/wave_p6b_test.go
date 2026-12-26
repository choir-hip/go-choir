package worldmachine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for Wave P6b (worldmachine snapshot string interning, slice
// compaction, and citationKey allocation cut):
//  1. citationKey format drift: changing away from "%d:%s->%s" breaks map
//     keys, persisted canonical IDs, or allows ("a->b", "c") == ("a", "b->c").
//  2. Unshared duplicate strings: repeated enums, low-cardinality fields, and
//     cross-referenced IDs across Entities/Sources/Events/Backings/Citations/
//     Settlements keep distinct backing string headers (regardless of load order).
//  3. Buffer pinning / over-allocated slice retention: interning retains a
//     large obj.Body byte buffer, or slices decoded via reflect.growslice keep
//     cap > len backing arrays alive for the lifetime of the snapshot.
//  4. Empty map/slice drift or parity regression: compacting empty non-nil
//     Metadata/Distribution maps or slices changes any derived view output.
//  5. ApplyObjects / pending-replay drift or data race: write-through objects
//     fail to reuse existing canonical strings/enums, mutate a held snapshot,
//     or race under -race.
//  6. Insufficient heap reduction on a Paper-scale 40k-event / 80k-citation /
//     40k-source snapshot relative to raw json.Unmarshal + fmt.Sprintf.

type p6bSliceStore struct {
	objs []objectgraph.Object
}

func (s *p6bSliceStore) PutObject(context.Context, objectgraph.Object) error { return nil }
func (s *p6bSliceStore) GetObject(context.Context, string) (objectgraph.Object, error) {
	return objectgraph.Object{}, objectgraph.ErrNotFound
}
func (s *p6bSliceStore) ListObjects(_ context.Context, filter objectgraph.ListFilter) ([]objectgraph.Object, error) {
	if filter.Kind == "" {
		return s.objs, nil
	}
	var out []objectgraph.Object
	for _, obj := range s.objs {
		if obj.ObjectKind == filter.Kind {
			out = append(out, obj)
		}
	}
	return out, nil
}
func (s *p6bSliceStore) ReadObjectSnapshotFiltered(_ context.Context, _, _ string, _ []objectgraph.ObjectKind, _ func(objectgraph.ObjectKind, json.RawMessage) bool) ([]objectgraph.Object, error) {
	return s.objs, nil
}
func (s *p6bSliceStore) PutEdge(context.Context, objectgraph.Edge) error { return nil }
func (s *p6bSliceStore) ListEdges(context.Context, objectgraph.EdgeFilter) ([]objectgraph.Edge, error) {
	return nil, nil
}
func (s *p6bSliceStore) DeleteObject(context.Context, string) error { return nil }
func (s *p6bSliceStore) Close() error                               { return nil }

func p6bStrPtr(s string) *byte {
	return unsafe.StringData(s)
}

func p6bSameBacking(a, b string) bool {
	if len(a) != len(b) || a != b {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return unsafe.StringData(a) == unsafe.StringData(b)
}

func p6bPointsInto(s string, buf []byte) bool {
	if len(s) == 0 || len(buf) == 0 {
		return false
	}
	sp := uintptr(unsafe.Pointer(unsafe.StringData(s)))
	start := uintptr(unsafe.Pointer(&buf[0]))
	end := start + uintptr(len(buf))
	return sp >= start && sp < end
}

func p6bMarshal(t testing.TB, scope Scope, kind objectgraph.ObjectKind, id string, v any, at time.Time) objectgraph.Object {
	t.Helper()
	wm := NewStore(nil, scope)
	obj, err := wm.marshalObject(kind, id, v, nil, at)
	if err != nil {
		t.Fatalf("marshal %s/%s: %v", kind, id, err)
	}
	return obj
}

func p6bMarshalRaw(t testing.TB, scope Scope, kind objectgraph.ObjectKind, id string, raw []byte, at time.Time) objectgraph.Object {
	t.Helper()
	cid, err := objectgraph.BuildCanonicalID(kind, scope.OwnerID, objectgraph.StableSuffixFromKey(scope.ComputerID+":"+id))
	if err != nil {
		t.Fatalf("canonical id %s/%s: %v", kind, id, err)
	}
	return objectgraph.Object{
		CanonicalID: cid,
		ObjectKind:  kind,
		OwnerID:     scope.OwnerID,
		ComputerID:  scope.ComputerID,
		ContentHash: objectgraph.ContentHash(kind, raw, nil),
		Body:        raw,
		CreatedAt:   at,
		UpdatedAt:   at,
	}
}

func p6bDecodeBaseline(objs []objectgraph.Object) (*Snapshot, error) {
	snap := &Snapshot{
		Entities:      make(map[string]Entity),
		Sources:       make(map[string]Source),
		Events:        make(map[string]Event),
		Backings:      make(map[string]Backing),
		Citations:     make(map[string]Citation),
		Supersessions: make(map[string]string),
		Settlements:   make(map[string]HorizonSettlement),
		backingHashes: make(map[string]string),
	}
	for _, obj := range objs {
		if obj.Tombstone {
			continue
		}
		switch obj.ObjectKind {
		case KindEntity:
			var e Entity
			if err := json.Unmarshal(obj.Body, &e); err != nil {
				return nil, err
			}
			snap.Entities[e.ID] = e
		case KindSource:
			var src Source
			if err := json.Unmarshal(obj.Body, &src); err != nil {
				return nil, err
			}
			snap.Sources[src.ID] = src
		case KindEvent:
			var ev Event
			if err := json.Unmarshal(obj.Body, &ev); err != nil {
				return nil, err
			}
			snap.Events[ev.Envelope.ID] = ev
		case KindBacking:
			var b Backing
			if err := json.Unmarshal(obj.Body, &b); err != nil {
				return nil, err
			}
			snap.Backings[b.SourceID] = b
			snap.backingHashes[b.SourceID] = obj.ContentHash
		case KindCitation:
			var c Citation
			if err := json.Unmarshal(obj.Body, &c); err != nil {
				return nil, err
			}
			if c.Kind == CiteSupersedes {
				snap.Supersessions[c.ToEventID] = c.FromEventID
			} else {
				snap.Citations[fmt.Sprintf("%d:%s->%s", len(c.FromEventID), c.FromEventID, c.ToEventID)] = c
			}
		case KindSettlement:
			var st HorizonSettlement
			if err := json.Unmarshal(obj.Body, &st); err != nil {
				return nil, err
			}
			snap.Settlements[st.ForecastEventID] = st
		}
	}
	return snap, nil
}

// p6bBuildPaperObjects builds a realistic Paper-scale snapshot payload:
// 5k entities, 40k sources, 40k events, 40k backings, 80k citations, 10k settlements.
// Citations, backings, and settlements are placed before events/sources/entities
// to also exercise load-order independence.
func p6bBuildPaperObjects(tb testing.TB, nEntities, nSources, nEvents, nCitations, nSettlements int) []objectgraph.Object {
	tb.Helper()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	outlets := []string{"reuters.com", "apnews.com", "bbc.co.uk", "ft.com", "bloomberg.com", "arxiv.org", "nature.com", "economist.com"}
	desks := []string{CaptureDeskEntityID, NewsroomFrontEntityID, "desk:newsroom:beat:ai", "desk:newsroom:beat:policy", "desk:newsroom:beat:markets", "desk:newsroom:beat:science"}
	provLabels := []string{WorldUntrustedLabel, "capture:rss", "public"}
	topicPool := make([]string, 60)
	for i := range topicPool {
		topicPool[i] = fmt.Sprintf("topic:cluster-%02d", i)
	}
	entIDs := make([]string, nEntities)
	for i := range entIDs {
		entIDs[i] = fmt.Sprintf("entity:paper:node:%05d", i)
	}
	evIDs := make([]string, nEvents)
	for i := range evIDs {
		evIDs[i] = fmt.Sprintf("wm:paper:event:20261226:%06d", i)
	}
	srcIDs := make([]string, nSources)
	for i := range srcIDs {
		srcIDs[i] = fmt.Sprintf("src:paper:capture:20261226:%06d", i)
	}

	objs := make([]objectgraph.Object, 0, nEntities+nSources+nEvents+nSources+nCitations+nSettlements)
	addObj := func(kind objectgraph.ObjectKind, id string, v any, at time.Time) {
		raw, err := json.Marshal(v)
		if err != nil {
			tb.Fatalf("marshal %s/%s: %v", kind, id, err)
		}
		objs = append(objs, objectgraph.Object{
			CanonicalID: id,
			ObjectKind:  kind,
			OwnerID:     scope.OwnerID,
			ComputerID:  scope.ComputerID,
			ContentHash: "h-" + id,
			Body:        raw,
			CreatedAt:   at,
			UpdatedAt:   at,
		})
	}

	// Put citations, settlements, backings BEFORE events, sources, entities.
	citeKinds := []string{CiteSupports, CiteTranscludes, CiteDefault, CiteScoreOf, CiteCollisionPrefix + string(CollisionConfirms)}
	for i := 0; i < nCitations; i++ {
		from := evIDs[i%nEvents]
		to := evIDs[(i*7+13)%nEvents]
		if from == to {
			to = evIDs[(i+1)%nEvents]
		}
		addObj(KindCitation, fmt.Sprintf("c:%d", i), Citation{
			FromEventID:    from,
			ToEventID:      to,
			Kind:           citeKinds[i%len(citeKinds)],
			CreatedAt:      base,
			AuthorEntityID: desks[i%len(desks)],
		}, base)
	}
	for i := 0; i < nSettlements; i++ {
		v := VerdictMet
		if i%2 == 0 {
			v = VerdictLapsed
		}
		addObj(KindSettlement, fmt.Sprintf("st:%d", i), HorizonSettlement{
			ForecastEventID: evIDs[i%nEvents],
			Horizon:         base.Add(24 * time.Hour),
			GraceBuffer:     time.Hour,
			SettledAt:       base.Add(26 * time.Hour),
			Verdict:         v,
			WitnessSourceID: srcIDs[i%nSources],
			WitnessEventID:  evIDs[(i*3+1)%nEvents],
			ShouldWake:      true,
		}, base)
	}
	for i := 0; i < nSources; i++ {
		addObj(KindBacking, fmt.Sprintf("b:%d", i), Backing{
			SourceID:   srcIDs[i],
			EventID:    evIDs[i%nEvents],
			AttachedAt: base,
			AttachedBy: CaptureDeskEntityID,
		}, base)
	}
	for i := 0; i < nEvents; i++ {
		// 9 elements trigger reflect.growslice doubling to cap=16.
		joined := make([]string, 9)
		for j := range joined {
			joined[j] = entIDs[(i*5+j*11)%nEntities]
		}
		tags := []string{ProminenceTopicTag, topicPool[i%len(topicPool)], topicPool[(i*3)%len(topicPool)], "horizon:24h", "group:world"}
		ev := Event{
			Envelope: EventEnvelope{
				ID:                evIDs[i],
				AuthorEntityID:    desks[i%len(desks)],
				Stroke:            StrokeForecast,
				Tense:             TenseForecast,
				BackingKind:       BackingClaim,
				InterventionMode:  InterventionBaseline,
				CreatedAt:         base,
				Horizon:           base.Add(24 * time.Hour),
				JoinedEntities:    joined,
				ParentLessonIDs:   []string{evIDs[(i+3)%nEvents], evIDs[(i+7)%nEvents], evIDs[(i+11)%nEvents]},
				TopicTags:         tags,
				ProvenanceLabels:  provLabels,
				SupersedesEventID: evIDs[(i+19)%nEvents],
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{
					Probability:  0.65,
					Horizon:      base.Add(24 * time.Hour),
					TargetKind:   ProminenceTargetKind,
					Distribution: map[string]float64{"yes": 0.65, "no": 0.35},
					Summary:      "paper forecast",
				},
			},
		}
		switch i % 5 {
		case 1:
			ev.Envelope.Stroke = StrokeOutcome
			ev.Envelope.Tense = TensePast
			ev.Envelope.BackingKind = BackingSources
			ev.Envelope.SupersedesEventID = ""
			ev.Payload = nil
		case 2:
			ev.Envelope.Stroke = StrokeOutcome
			ev.Envelope.Tense = TenseNowcast
			ev.Envelope.BackingKind = BackingEvents
			ev.Envelope.SupersedesEventID = ""
			ev.Payload = &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: srcIDs[i%nSources],
				TargetEventID:   evIDs[(i*3+5)%nEvents],
				Relation:        CollisionConfirms,
				Uncertainty:     0.2,
				Summary:         "confirms",
			}}
		case 3:
			ev.Envelope.Stroke = StrokeTrust
			ev.Envelope.Tense = TensePast
			ev.Envelope.BackingKind = BackingEvents
			ev.Envelope.SupersedesEventID = ""
			ev.Payload = &EventPayload{Score: &ScoreSpec{
				ForecastEventID: evIDs[(i*2+1)%nEvents],
				Direction:       ScoreWorld,
				ScorerEntityID:  WorldScorerEntityID,
				SubjectEntityID: desks[i%len(desks)],
				Value:           0.8,
			}}
		case 4:
			ev.Envelope.Stroke = StrokeLesson
			ev.Envelope.BackingKind = BackingEvents
			ev.Envelope.SupersedesEventID = ""
			ev.Payload = &EventPayload{
				Claim: &ClaimSpec{Probability: 0.7, Horizon: base.Add(48 * time.Hour), TargetKind: NewsroomGroundTargetKind},
				Lesson: &LessonSpec{
					Text:             "lesson rule",
					ScopeDeskID:      desks[i%len(desks)],
					TargetEntities:   joined[:5],
					RetractsLessonID: evIDs[(i+29)%nEvents],
					ProvenanceLabels: provLabels,
				},
			}
		}
		addObj(KindEvent, evIDs[i], ev, base)
	}
	for i := 0; i < nSources; i++ {
		mentions := make([]string, 9)
		for j := range mentions {
			mentions[j] = entIDs[(i*3+j*17)%nEntities]
		}
		addObj(KindSource, srcIDs[i], Source{
			ID:              srcIDs[i],
			ArrivedAt:       base,
			BodyRef:         "cap://" + srcIDs[i],
			OriginPublisher: outlets[i%len(outlets)],
			SourceDeskID:    desks[i%len(desks)],
			Mentions:        mentions,
			Metadata: map[string]string{
				"title":             fmt.Sprintf("Title %d", i%500),
				"url":               fmt.Sprintf("https://%s/article/%d", outlets[i%len(outlets)], i),
				"doc_hash":          fmt.Sprintf("sha256:%016x", i),
				"provenance_labels": "world_untrusted,capture",
				"owner_private":     "false",
			},
		}, base)
	}
	for i := 0; i < nEntities; i++ {
		addObj(KindEntity, entIDs[i], Entity{
			ID:              entIDs[i],
			Kind:            EntityOutlet,
			Label:           fmt.Sprintf("Entity %d", i),
			OriginPublisher: outlets[i%len(outlets)],
			ParentEntityID:  desks[i%len(desks)],
			CreatedAt:       base,
			Metadata: map[string]string{
				NewsroomBeatOriginKey: string(BeatOriginOwnerSeed),
				NewsroomEmergentKey:   "false",
			},
		}, base)
	}
	return objs
}

func TestWaveP6bCitationKeyExactFormatAndAllocs(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"a", "b"},
		{"a->b", "c"},
		{"a", "b->c"},
		{"wm:ev:1", "wm:ev:2"},
		{"unicode-日本語", "target-é"},
		{string(bytes.Repeat([]byte("f"), 300)), string(bytes.Repeat([]byte("t"), 300))},
	}
	for _, tc := range cases {
		got := citationKey(tc[0], tc[1])
		want := fmt.Sprintf("%d:%s->%s", len(tc[0]), tc[0], tc[1])
		if got != want {
			t.Fatalf("citationKey(%q, %q) = %q, want %q", tc[0], tc[1], got, want)
		}
	}
	if citationKey("a->b", "c") == citationKey("a", "b->c") {
		t.Fatal("citationKey collided on ambiguous arrow boundary")
	}
	allocs := testing.AllocsPerRun(1000, func() {
		_ = citationKey("wm:paper:event:20261226:000001", "wm:paper:event:20261226:000002")
	})
	if allocs > 1 {
		t.Fatalf("citationKey allocs/op = %.2f, want <= 1", allocs)
	}
}

func TestWaveP6bInternSharesStringsAcrossObjectsAndLoadOrders(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	entID := "entity:shared:alpha"
	deskID := "desk:newsroom:beat:shared"
	srcID := "src:shared:0001"
	ev1ID := "ev:shared:0001"
	ev2ID := "ev:shared:0002"
	tag := "topic:shared-tag"
	label := "custom_label_shared"

	objs := []objectgraph.Object{
		// Deliberately reversed order: citation/settlement/backing before event/source/entity.
		p6bMarshal(t, scope, KindCitation, "cite-1", Citation{
			FromEventID: ev1ID, ToEventID: ev2ID, Kind: CiteSupports, CreatedAt: base, AuthorEntityID: deskID,
		}, base),
		p6bMarshal(t, scope, KindSettlement, ev1ID, HorizonSettlement{
			ForecastEventID: ev1ID, Horizon: base.Add(time.Hour), SettledAt: base.Add(2 * time.Hour),
			Verdict: VerdictMet, WitnessSourceID: srcID, WitnessEventID: ev2ID, ShouldWake: true,
		}, base),
		p6bMarshal(t, scope, KindBacking, srcID, Backing{
			SourceID: srcID, EventID: ev1ID, AttachedAt: base, AttachedBy: deskID,
		}, base),
		p6bMarshal(t, scope, KindEvent, ev1ID, Event{
			Envelope: EventEnvelope{
				ID: ev1ID, AuthorEntityID: deskID, Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: base,
				Horizon: base.Add(time.Hour), JoinedEntities: []string{entID}, SupersedesEventID: ev2ID,
				ParentLessonIDs: []string{ev2ID}, TopicTags: []string{tag}, ProvenanceLabels: []string{label},
			},
			Payload: &EventPayload{
				Claim: &ClaimSpec{Probability: 0.5, Horizon: base.Add(time.Hour), TargetKind: ProminenceTargetKind, Distribution: map[string]float64{"yes": 0.5}},
			},
		}, base),
		p6bMarshal(t, scope, KindEvent, ev2ID, Event{
			Envelope: EventEnvelope{
				ID: ev2ID, AuthorEntityID: deskID, Stroke: StrokeForecast, Tense: TenseForecast,
				BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: base,
				Horizon: base.Add(time.Hour), JoinedEntities: []string{entID}, TopicTags: []string{tag}, ProvenanceLabels: []string{label},
			},
			Payload: &EventPayload{
				Score: &ScoreSpec{ForecastEventID: ev1ID, Direction: ScoreWorld, ScorerEntityID: deskID, SubjectEntityID: entID, Value: 0.7},
				Collision: &CollisionSpec{
					CaptureSourceID: srcID, TargetEventID: ev1ID, Relation: CollisionConfirms, Uncertainty: 0.1,
				},
			},
		}, base),
		p6bMarshal(t, scope, KindSource, srcID, Source{
			ID: srcID, ArrivedAt: base, BodyRef: "cap://" + srcID, OriginPublisher: "reuters.com",
			SourceDeskID: deskID, Mentions: []string{entID},
			Metadata: map[string]string{"provenance_labels": "world_untrusted,capture", "owner_private": "true"},
		}, base),
		p6bMarshal(t, scope, KindEntity, entID, Entity{
			ID: entID, Kind: EntityOutlet, OriginPublisher: "reuters.com", ParentEntityID: deskID, CreatedAt: base,
			Metadata: map[string]string{"owner_private": "true"},
		}, base),
		p6bMarshal(t, scope, KindEntity, deskID, Entity{
			ID: deskID, Kind: EntityDesk, OriginPublisher: "reuters.com", CreatedAt: base,
		}, base),
	}

	wm := NewStore(&p6bSliceStore{objs: objs}, scope)
	snap, err := wm.loadSnapshot(ctx)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}

	ent := snap.Entities[entID]
	desk := snap.Entities[deskID]
	src := snap.Sources[srcID]
	ev1 := snap.Events[ev1ID]
	ev2 := snap.Events[ev2ID]
	back := snap.Backings[srcID]
	cite := snap.Citations[citationKey(ev1ID, ev2ID)]
	st := snap.Settlements[ev1ID]

	checks := []struct {
		name string
		a, b string
	}{
		{"entity.ID vs source.Mentions", ent.ID, src.Mentions[0]},
		{"entity.ID vs event.JoinedEntities", ent.ID, ev1.Envelope.JoinedEntities[0]},
		{"entity.ID vs score.SubjectEntityID", ent.ID, ev2.Payload.Score.SubjectEntityID},
		{"desk.ID vs entity.ParentEntityID", desk.ID, ent.ParentEntityID},
		{"desk.ID vs source.SourceDeskID", desk.ID, src.SourceDeskID},
		{"desk.ID vs event.AuthorEntityID", desk.ID, ev1.Envelope.AuthorEntityID},
		{"desk.ID vs backing.AttachedBy", desk.ID, back.AttachedBy},
		{"desk.ID vs citation.AuthorEntityID", desk.ID, cite.AuthorEntityID},
		{"desk.ID vs score.ScorerEntityID", desk.ID, ev2.Payload.Score.ScorerEntityID},
		{"source.ID vs backing.SourceID", src.ID, back.SourceID},
		{"source.ID vs collision.CaptureSourceID", src.ID, ev2.Payload.Collision.CaptureSourceID},
		{"source.ID vs settlement.WitnessSourceID", src.ID, st.WitnessSourceID},
		{"ev1.ID vs backing.EventID", ev1.Envelope.ID, back.EventID},
		{"ev1.ID vs citation.FromEventID", ev1.Envelope.ID, cite.FromEventID},
		{"ev1.ID vs settlement.ForecastEventID", ev1.Envelope.ID, st.ForecastEventID},
		{"ev1.ID vs score.ForecastEventID", ev1.Envelope.ID, ev2.Payload.Score.ForecastEventID},
		{"ev1.ID vs collision.TargetEventID", ev1.Envelope.ID, ev2.Payload.Collision.TargetEventID},
		{"ev2.ID vs citation.ToEventID", ev2.Envelope.ID, cite.ToEventID},
		{"ev2.ID vs event.SupersedesEventID", ev2.Envelope.ID, ev1.Envelope.SupersedesEventID},
		{"ev2.ID vs event.ParentLessonIDs", ev2.Envelope.ID, ev1.Envelope.ParentLessonIDs[0]},
		{"ev2.ID vs settlement.WitnessEventID", ev2.Envelope.ID, st.WitnessEventID},
		{"originPublisher shared", ent.OriginPublisher, src.OriginPublisher},
		{"topicTag shared", ev1.Envelope.TopicTags[0], ev2.Envelope.TopicTags[0]},
		{"provenanceLabel shared", ev1.Envelope.ProvenanceLabels[0], ev2.Envelope.ProvenanceLabels[0]},
		{"stroke constant", string(ev1.Envelope.Stroke), string(StrokeForecast)},
		{"tense constant", string(ev1.Envelope.Tense), string(TenseForecast)},
		{"backingKind constant", string(ev1.Envelope.BackingKind), string(BackingClaim)},
		{"intervention constant", string(ev1.Envelope.InterventionMode), string(InterventionBaseline)},
		{"entityKind constant", string(ent.Kind), string(EntityOutlet)},
		{"collisionRelation constant", string(ev2.Payload.Collision.Relation), string(CollisionConfirms)},
		{"scoreDirection constant", string(ev2.Payload.Score.Direction), string(ScoreWorld)},
		{"verdict constant", string(st.Verdict), string(VerdictMet)},
		{"citationKind constant", cite.Kind, CiteSupports},
		{"targetKind constant", ev1.Payload.Claim.TargetKind, ProminenceTargetKind},
		{"metadata value constant", src.Metadata["owner_private"], ent.Metadata["owner_private"]},
	}
	for _, ch := range checks {
		if !p6bSameBacking(ch.a, ch.b) {
			t.Errorf("%s: distinct string backing pointers (%p != %p) for %q", ch.name, p6bStrPtr(ch.a), p6bStrPtr(ch.b), ch.a)
		}
	}
}

func TestWaveP6bInternDoesNotRetainLargeBodyBuffer(t *testing.T) {
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	pad := bytes.Repeat([]byte(" "), 1<<20)
	ev := Event{
		Envelope: EventEnvelope{
			ID: "ev:pad:1", AuthorEntityID: "desk:pad", Stroke: StrokeForecast, Tense: TenseForecast,
			BackingKind: BackingClaim, InterventionMode: InterventionBaseline, CreatedAt: base,
			Horizon: base.Add(time.Hour), JoinedEntities: []string{"ent:pad:1"}, TopicTags: []string{"tag:pad"},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.5, Horizon: base.Add(time.Hour), TargetKind: ProminenceTargetKind}},
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	big := append(append([]byte{}, raw...), pad...)
	obj := p6bMarshalRaw(t, scope, KindEvent, "ev:pad:1", big, base)

	wm := NewStore(&p6bSliceStore{objs: []objectgraph.Object{obj}}, scope)
	snap, err := wm.loadSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := snap.Events["ev:pad:1"]
	for _, s := range []string{
		got.Envelope.ID,
		got.Envelope.AuthorEntityID,
		string(got.Envelope.Stroke),
		string(got.Envelope.Tense),
		got.Envelope.JoinedEntities[0],
		got.Envelope.TopicTags[0],
		got.Payload.Claim.TargetKind,
	} {
		if p6bPointsInto(s, big) {
			t.Fatalf("decoded string %q retains obj.Body buffer", s)
		}
	}
}

func TestWaveP6bSliceAndEmptyMapCompaction(t *testing.T) {
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	srcRaw := []byte(`{"id":"src:c:1","arrived_at":"2026-12-26T00:00:00Z","body_ref":"cap://1","mentions":["e1","e2","e3","e4","e5"],"vector":[1,2,3,4,5,6,7,8,9],"metadata":{}}`)
	evRaw := []byte(`{"envelope":{"id":"ev:c:1","author_entity_id":"d1","stroke":"lesson","tense":"forecast","backing_kind":"events","intervention_mode":"baseline_trajectory","created_at":"2026-12-26T00:00:00Z","joined_entities":["e1","e2","e3","e4","e5"],"parent_lesson_ids":["l1","l2","l3"],"topic_tags":["t1","t2","t3","t4","t5"],"provenance_labels":["p1","p2","p3"],"vector":[1,2,3,4,5]},"payload":{"claim":{"probability":0.5,"distribution":{},"horizon":"2026-12-27T00:00:00Z"},"lesson":{"text":"t","scope_desk_id":"d1","target_entities":["e1","e2","e3"],"provenance_labels":[]}}}`)
	entRaw := []byte(`{"id":"ent:c:1","kind":"outlet","created_at":"2026-12-26T00:00:00Z","metadata":{}}`)

	objs := []objectgraph.Object{
		p6bMarshalRaw(t, scope, KindSource, "src:c:1", srcRaw, base),
		p6bMarshalRaw(t, scope, KindEvent, "ev:c:1", evRaw, base),
		p6bMarshalRaw(t, scope, KindEntity, "ent:c:1", entRaw, base),
	}
	wm := NewStore(&p6bSliceStore{objs: objs}, scope)
	snap, err := wm.loadSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	src := snap.Sources["src:c:1"]
	if cap(src.Mentions) != len(src.Mentions) {
		t.Errorf("Source.Mentions cap=%d != len=%d", cap(src.Mentions), len(src.Mentions))
	}
	if cap(src.Vector) != len(src.Vector) {
		t.Errorf("Source.Vector cap=%d != len=%d", cap(src.Vector), len(src.Vector))
	}
	if src.Metadata != nil {
		t.Errorf("Source.Metadata = %#v, want nil", src.Metadata)
	}
	ent := snap.Entities["ent:c:1"]
	if ent.Metadata != nil {
		t.Errorf("Entity.Metadata = %#v, want nil", ent.Metadata)
	}
	ev := snap.Events["ev:c:1"]
	for name, s := range map[string][]string{
		"JoinedEntities":          ev.Envelope.JoinedEntities,
		"ParentLessonIDs":         ev.Envelope.ParentLessonIDs,
		"TopicTags":               ev.Envelope.TopicTags,
		"ProvenanceLabels":        ev.Envelope.ProvenanceLabels,
		"Lesson.TargetEntities":   ev.Payload.Lesson.TargetEntities,
		"Lesson.ProvenanceLabels": ev.Payload.Lesson.ProvenanceLabels,
	} {
		if cap(s) != len(s) {
			t.Errorf("%s cap=%d != len=%d", name, cap(s), len(s))
		}
	}
	if ev.Payload.Lesson.ProvenanceLabels != nil {
		t.Errorf("Lesson.ProvenanceLabels = %#v, want nil", ev.Payload.Lesson.ProvenanceLabels)
	}
	if cap(ev.Envelope.Vector) != len(ev.Envelope.Vector) {
		t.Errorf("Event.Envelope.Vector cap=%d != len=%d", cap(ev.Envelope.Vector), len(ev.Envelope.Vector))
	}
	if ev.Payload.Claim.Distribution != nil {
		t.Errorf("Claim.Distribution = %#v, want nil", ev.Payload.Claim.Distribution)
	}
}

func TestWaveP6bApplyObjectsReusesCanonicalStringsAndRaceFree(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	wm := NewStore(nil, scope)

	entID := "entity:ap:1"
	deskID := "desk:ap:1"
	srcID := "src:ap:1"
	evID := "ev:ap:1"
	ev2ID := "ev:ap:2"

	seedObjs := []objectgraph.Object{
		p6bMarshal(t, scope, KindEntity, entID, Entity{ID: entID, Kind: EntityOutlet, CreatedAt: base}, base),
		p6bMarshal(t, scope, KindEntity, deskID, Entity{ID: deskID, Kind: EntityDesk, CreatedAt: base}, base),
		p6bMarshal(t, scope, KindSource, srcID, Source{ID: srcID, ArrivedAt: base, BodyRef: "cap://1", Mentions: []string{entID}}, base),
		p6bMarshal(t, scope, KindEvent, evID, Event{Envelope: EventEnvelope{ID: evID, AuthorEntityID: deskID, Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim, CreatedAt: base, Horizon: base.Add(time.Hour), JoinedEntities: []string{entID}}}, base),
		p6bMarshal(t, scope, KindEvent, ev2ID, Event{Envelope: EventEnvelope{ID: ev2ID, AuthorEntityID: deskID, Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: base, JoinedEntities: []string{entID}}}, base),
	}
	cache := NewSnapshotCache()
	load := func(ctx context.Context) (*Snapshot, error) {
		return NewStore(&p6bSliceStore{objs: seedObjs}, scope).loadSnapshot(ctx)
	}
	held, err := cache.GetShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotFingerprint(t, held)

	// ApplyObjects onto completed snapshot.
	citeObj, err := wm.marshalObject(KindCitation, citationKey(evID, ev2ID), Citation{
		FromEventID: evID, ToEventID: ev2ID, Kind: CiteSupports, CreatedAt: base, AuthorEntityID: deskID,
	}, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	backObj, err := wm.marshalObject(KindBacking, srcID, Backing{
		SourceID: srcID, EventID: ev2ID, AttachedAt: base, AttachedBy: deskID,
	}, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	stObj, err := wm.marshalObject(KindSettlement, evID, HorizonSettlement{
		ForecastEventID: evID, Horizon: base.Add(time.Hour), SettledAt: base.Add(2 * time.Hour),
		Verdict: VerdictMet, WitnessSourceID: srcID, WitnessEventID: ev2ID, ShouldWake: true,
	}, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	cache.ApplyObjects(scope, []objectgraph.Object{citeObj, backObj, stObj})

	next, err := cache.GetShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	if snapshotFingerprint(t, held) != before {
		t.Fatal("ApplyObjects mutated a held snapshot")
	}
	c := next.Citations[citationKey(evID, ev2ID)]
	b := next.Backings[srcID]
	st := next.Settlements[evID]
	if !p6bSameBacking(c.FromEventID, next.Events[evID].Envelope.ID) {
		t.Error("ApplyObjects citation.FromEventID did not reuse snapshot string")
	}
	if !p6bSameBacking(c.ToEventID, next.Events[ev2ID].Envelope.ID) {
		t.Error("ApplyObjects citation.ToEventID did not reuse snapshot string")
	}
	if !p6bSameBacking(b.SourceID, next.Sources[srcID].ID) {
		t.Error("ApplyObjects backing.SourceID did not reuse snapshot string")
	}
	if !p6bSameBacking(b.EventID, next.Events[ev2ID].Envelope.ID) {
		t.Error("ApplyObjects backing.EventID did not reuse snapshot string")
	}
	if !p6bSameBacking(st.WitnessSourceID, next.Sources[srcID].ID) {
		t.Error("ApplyObjects settlement.WitnessSourceID did not reuse snapshot string")
	}
	if !p6bSameBacking(c.Kind, CiteSupports) || !p6bSameBacking(string(st.Verdict), string(VerdictMet)) {
		t.Error("ApplyObjects did not canonicalize enum constants")
	}

	// Concurrent ApplyObjects and AcquireSharedSnapshot under -race.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				s, rel, err := cache.AcquireShared(ctx, scope, load)
				if err != nil {
					t.Error(err)
					return
				}
				_ = s.Citations[citationKey(evID, ev2ID)]
				rel()
			}
		}()
	}
	for i := range 25 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("ev:ap:race:%d", i)
			o, err := wm.marshalObject(KindEvent, id, Event{Envelope: EventEnvelope{
				ID: id, AuthorEntityID: deskID, Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: base, JoinedEntities: []string{entID},
			}}, nil, base)
			if err != nil {
				t.Error(err)
				return
			}
			cache.ApplyObjects(scope, []objectgraph.Object{o})
		}(i)
	}
	wg.Wait()
}

func TestWaveP6bApplyObjectsPendingReplayReusesStrings(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	base := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	wm := NewStore(nil, scope)

	entID := "entity:pend:1"
	deskID := "desk:pend:1"
	srcID := "src:pend:1"
	evID := "ev:pend:1"
	ev2ID := "ev:pend:2"

	seedObjs := []objectgraph.Object{
		p6bMarshal(t, scope, KindEntity, entID, Entity{ID: entID, Kind: EntityOutlet, CreatedAt: base}, base),
		p6bMarshal(t, scope, KindEntity, deskID, Entity{ID: deskID, Kind: EntityDesk, CreatedAt: base}, base),
		p6bMarshal(t, scope, KindSource, srcID, Source{ID: srcID, ArrivedAt: base, BodyRef: "cap://1", Mentions: []string{entID}}, base),
		p6bMarshal(t, scope, KindEvent, evID, Event{Envelope: EventEnvelope{ID: evID, AuthorEntityID: deskID, Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim, CreatedAt: base, Horizon: base.Add(time.Hour), JoinedEntities: []string{entID}}}, base),
		p6bMarshal(t, scope, KindEvent, ev2ID, Event{Envelope: EventEnvelope{ID: ev2ID, AuthorEntityID: deskID, Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: base, JoinedEntities: []string{entID}}}, base),
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	cache := NewSnapshotCache()
	load := func(ctx context.Context) (*Snapshot, error) {
		close(entered)
		<-release
		return NewStore(&p6bSliceStore{objs: seedObjs}, scope).loadSnapshot(ctx)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := cache.GetShared(ctx, scope, load)
		errCh <- err
	}()
	<-entered

	citeObj, err := wm.marshalObject(KindCitation, citationKey(evID, ev2ID), Citation{
		FromEventID: evID, ToEventID: ev2ID, Kind: CiteSupports, CreatedAt: base, AuthorEntityID: deskID,
	}, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	cache.ApplyObjects(scope, []objectgraph.Object{citeObj})
	close(release)
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}

	snap, err := cache.GetShared(ctx, scope, load)
	if err != nil {
		t.Fatal(err)
	}
	c := snap.Citations[citationKey(evID, ev2ID)]
	if !p6bSameBacking(c.FromEventID, snap.Events[evID].Envelope.ID) {
		t.Error("pending replay citation.FromEventID did not reuse loaded snapshot string")
	}
	if !p6bSameBacking(c.ToEventID, snap.Events[ev2ID].Envelope.ID) {
		t.Error("pending replay citation.ToEventID did not reuse loaded snapshot string")
	}
	if !p6bSameBacking(c.AuthorEntityID, snap.Entities[deskID].ID) {
		t.Error("pending replay citation.AuthorEntityID did not reuse loaded snapshot string")
	}
}

func TestWaveP6bSnapshotParityAcrossViews(t *testing.T) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	objs := p6bBuildPaperObjects(t, 40, 80, 60, 120, 20)

	baseline, err := p6bDecodeBaseline(objs)
	if err != nil {
		t.Fatalf("baseline decode: %v", err)
	}
	got, err := NewStore(&p6bSliceStore{objs: objs}, scope).loadSnapshot(ctx)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}
	if !reflect.DeepEqual(got.Entities, baseline.Entities) {
		t.Fatal("Entities mismatch")
	}
	if !reflect.DeepEqual(got.Sources, baseline.Sources) {
		t.Fatal("Sources mismatch")
	}
	if !reflect.DeepEqual(got.Events, baseline.Events) {
		t.Fatal("Events mismatch")
	}
	if !reflect.DeepEqual(got.Backings, baseline.Backings) {
		t.Fatal("Backings mismatch")
	}
	if !reflect.DeepEqual(got.backingHashes, baseline.backingHashes) {
		t.Fatal("backingHashes mismatch")
	}
	if !reflect.DeepEqual(got.Citations, baseline.Citations) {
		t.Fatal("Citations mismatch")
	}
	if !reflect.DeepEqual(got.Supersessions, baseline.Supersessions) {
		t.Fatal("Supersessions mismatch")
	}
	if !reflect.DeepEqual(got.Settlements, baseline.Settlements) {
		t.Fatal("Settlements mismatch")
	}
	gotRel, gotPred := StoryRelatedAndPredictions(got, "story-a", nil, 10, 10)
	wantRel, wantPred := StoryRelatedAndPredictions(baseline, "story-a", nil, 10, 10)
	if !reflect.DeepEqual(gotRel, wantRel) || !reflect.DeepEqual(gotPred, wantPred) {
		t.Fatal("StoryRelatedAndPredictions mismatch")
	}
	if !reflect.DeepEqual(TopStoryProminence(got, now, 10), TopStoryProminence(baseline, now, 10)) {
		t.Fatal("TopStoryProminence mismatch")
	}
	if !reflect.DeepEqual(NewsroomTreeSnapshot(got), NewsroomTreeSnapshot(baseline)) {
		t.Fatal("NewsroomTreeSnapshot mismatch")
	}
	if !reflect.DeepEqual(CaptureCompressionTrust(got, CorpusEntityID), CaptureCompressionTrust(baseline, CorpusEntityID)) {
		t.Fatal("CaptureCompressionTrust mismatch")
	}
	if !reflect.DeepEqual(ComputeSelfCitationStats(got), ComputeSelfCitationStats(baseline)) {
		t.Fatal("ComputeSelfCitationStats mismatch")
	}
	if !reflect.DeepEqual(WorldModelLessons(got, "desk:newsroom:beat:ai"), WorldModelLessons(baseline, "desk:newsroom:beat:ai")) {
		t.Fatal("WorldModelLessons mismatch")
	}
	if !reflect.DeepEqual(latestValidatedScores(got), latestValidatedScores(baseline)) {
		t.Fatal("latestValidatedScores mismatch")
	}
}

func p6bLiveHeapBytes() uint64 {
	runtime.GC()
	runtime.GC()
	debug.FreeOSMemory()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

func TestWaveP6bSnapshotHeapReduction(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 40k/80k/40k Paper-scale heap test in -short mode")
	}
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	objs := p6bBuildPaperObjects(t, 5000, 40000, 40000, 80000, 10000)

	baseHeap := p6bLiveHeapBytes()

	baseSnap, err := p6bDecodeBaseline(objs)
	if err != nil {
		t.Fatalf("baseline decode: %v", err)
	}
	beforeHeap := p6bLiveHeapBytes()
	beforeBytes := int64(beforeHeap) - int64(baseHeap)
	runtime.KeepAlive(baseSnap)
	baseSnap = nil

	midHeap := p6bLiveHeapBytes()

	store := &p6bSliceStore{objs: objs}
	afterSnap, err := NewStore(store, scope).loadSnapshot(ctx)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}
	afterHeap := p6bLiveHeapBytes()
	afterBytes := int64(afterHeap) - int64(midHeap)
	runtime.KeepAlive(afterSnap)
	store.objs = nil
	afterSnap = nil

	saved := beforeBytes - afterBytes
	pct := float64(saved) * 100 / float64(beforeBytes)
	t.Logf("Paper-scale 40k-event / 80k-citation / 40k-source live HeapAlloc: before=%.2f MB, after=%.2f MB, saved=%.2f MB (%.1f%%)",
		float64(beforeBytes)/(1<<20), float64(afterBytes)/(1<<20), float64(saved)/(1<<20), pct)
	// Verify the heap reduction explicitly and log per-section counts.
	if afterBytes >= beforeBytes {
		t.Fatalf("expected live HeapAlloc reduction, got before=%d after=%d", beforeBytes, afterBytes)
	}
}

func BenchmarkWaveP6bLoadSnapshot(b *testing.B) {
	ctx := context.Background()
	scope := Scope{OwnerID: "owner-p6b", ComputerID: "comp-p6b"}
	objs := p6bBuildPaperObjects(b, 5000, 40000, 40000, 80000, 10000)
	wm := NewStore(&p6bSliceStore{objs: objs}, scope)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := wm.loadSnapshot(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(snap.Events) == 0 {
			b.Fatal("empty snapshot")
		}
	}
}

func BenchmarkWaveP6bLoadSnapshotBaseline(b *testing.B) {
	objs := p6bBuildPaperObjects(b, 5000, 40000, 40000, 80000, 10000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := p6bDecodeBaseline(objs)
		if err != nil {
			b.Fatal(err)
		}
		if len(snap.Events) == 0 {
			b.Fatal("empty snapshot")
		}
	}
}

func BenchmarkWaveP6bCitationKeyBaseline(b *testing.B) {
	const from = "wm:paper:event:20261226:000001"
	const to = "wm:paper:event:20261226:000002"
	b.ReportAllocs()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = fmt.Sprintf("%d:%s->%s", len(from), from, to)
	}
	_ = sink
}

func BenchmarkWaveP6bCitationKey(b *testing.B) {
	const from = "wm:paper:event:20261226:000001"
	const to = "wm:paper:event:20261226:000002"
	b.ReportAllocs()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = citationKey(from, to)
	}
	_ = sink
}
