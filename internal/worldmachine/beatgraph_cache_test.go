package worldmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func routingDesk(t *testing.T) Entity {
	t.Helper()
	e, err := makeBeatEntity(NewsroomBeatSpec{Slug: "space", TopicEntities: []string{"moon"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestSubbeatCacheWrites(t *testing.T) {
	for _, warm := range []bool{false, true} {
		t.Run(fmt.Sprintf("snapshot=%t", warm), func(t *testing.T) {
			wm, og, c := newCacheTestStore(t)
			ctx := t.Context()
			if warm {
				if _, err := wm.Snapshot(ctx); err != nil {
					t.Fatal(err)
				}
			}
			loads := og.loads.Load()
			check := func(want string, reload bool) {
				t.Helper()
				if reload {
					loads++
				}
				got, err := wm.ResolveSubbeat(ctx, []string{"moon"})
				if err != nil || got != want || og.loads.Load() != loads {
					t.Fatalf("slug=%q err=%v loads=%d, want %q loads=%d", got, err, og.loads.Load(), want, loads)
				}
			}
			check("", true)
			check("", false)
			if err := wm.PutEntity(ctx, Entity{ID: "moon", Kind: EntityOther}); err != nil {
				t.Fatal(err)
			}
			if err := wm.OpenOutcomeEvent(ctx, Event{Envelope: EventEnvelope{
				ID: "unrelated", AuthorEntityID: "research", Stroke: StrokeOutcome,
				Tense: TensePast, BackingKind: BackingSources, CreatedAt: time.Now(),
			}}); err != nil {
				t.Fatal(err)
			}
			check("", false)
			desk := routingDesk(t)
			if err := wm.PutEntity(ctx, desk); err != nil {
				t.Fatal(err)
			}
			check("space", false)
			obj := func(k objectgraph.ObjectKind, v any) objectgraph.Object {
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return objectgraph.Object{OwnerID: wm.scope.OwnerID, ComputerID: wm.scope.ComputerID, ObjectKind: k, Body: b, Metadata: json.RawMessage(`{}`)}
			}
			event := func(author string, stroke Stroke) objectgraph.Object {
				return obj(KindEvent, Event{Envelope: EventEnvelope{ID: author + string(stroke), AuthorEntityID: author, Stroke: stroke}})
			}
			other := obj(KindEntity, desk)
			other.ComputerID = "other"
			c.ApplyObjects(wm.scope, []objectgraph.Object{
				other, obj(KindEntity, Entity{ID: desk.ID, Kind: EntityOther}),
				obj(KindBacking, Backing{}), obj(KindSource, Source{}),
				obj(KindCitation, Citation{}), obj(KindSettlement, HorizonSettlement{}),
				event("research", StrokeOutcome), event(NewsroomFrontEntityID, StrokeForecast),
				event(desk.ID, StrokeLesson),
			})
			check("space", false)
			for _, o := range []objectgraph.Object{
				obj(KindEntity, Entity{Kind: EntityDesk, ID: "desk:other"}),
				event(NewsroomFrontEntityID, StrokeOutcome),
				event(desk.ID, StrokeForecast), event(desk.ID, StrokeOutcome),
			} {
				c.ApplyObjects(wm.scope, []objectgraph.Object{o})
				check("space", true)
			}
			bad := obj(KindBacking, "bad")
			c.ApplyObjects(wm.scope, []objectgraph.Object{bad})
			check("space", false)
			if warm {
				if _, err := wm.Snapshot(ctx); err != nil {
					t.Fatal(err)
				}
				loads = og.loads.Load()
			}
			c.ApplyObjects(wm.scope, []objectgraph.Object{bad, event(desk.ID, StrokeForecast)})
			check("space", true)
			for _, k := range []objectgraph.ObjectKind{KindEntity, KindEvent} {
				for _, deleted := range []bool{true, false} {
					if warm {
						if _, err := wm.Snapshot(ctx); err != nil {
							t.Fatal(err)
						}
						loads = og.loads.Load()
					}
					o := obj(k, struct{}{})
					o.Tombstone = deleted
					if !deleted {
						o.Body = []byte("{")
					}
					c.ApplyObjects(wm.scope, []objectgraph.Object{o})
					check("space", true)
				}
			}
			c.Invalidate(wm.scope)
			check("space", true)
			c.Reset()
			check("space", true)
		})
	}
}

func TestSubbeatCacheHeaderWrites(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   objectgraph.ObjectKind
		meta   string
		reload bool
	}{
		{"desk", KindEntity, `{"entity_kind":"desk"}`, true},
		{"duplicate desk", KindEntity, `{"entity_kind":"desk","entity_kind":"other"}`, true},
		{"front outcome", KindEvent, `{"stroke":"outcome","author_entity_id":"desk:newsroom:front"}`, true},
		{"beat outcome", KindEvent, `{"stroke":"outcome","author_entity_id":"desk:newsroom:beat:space"}`, true},
		{"beat forecast", KindEvent, `{"stroke":"forecast","author_entity_id":"desk:newsroom:beat:space"}`, true},
		{"empty entity", KindEntity, "", true},
		{"empty event", KindEvent, "", true},
		{"bad entity", KindEntity, "{", true},
		{"bad event", KindEvent, "{", true},
		{"other entity", KindEntity, `{"entity_kind":"other"}`, false},
		{"front forecast", KindEvent, `{"stroke":"forecast","author_entity_id":"desk:newsroom:front"}`, false},
		{"backing", KindBacking, `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wm, og, c := newCacheTestStore(t)
			if _, err := wm.ResolveSubbeat(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			want := og.loads.Load()
			if tc.reload {
				want++
			}
			c.ApplyObjects(wm.scope, []objectgraph.Object{{
				OwnerID: wm.scope.OwnerID, ComputerID: wm.scope.ComputerID,
				ObjectKind: tc.kind, Metadata: json.RawMessage(tc.meta), Body: json.RawMessage(`{}`),
			}})
			if _, err := wm.ResolveSubbeat(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			if got := og.loads.Load(); got != want {
				t.Fatalf("loads=%d, want %d", got, want)
			}
		})
	}
}

type routingReader struct {
	objectgraph.Store
	calls atomic.Int32
	read  func(context.Context, int32) ([]objectgraph.Object, error)
}

func (r *routingReader) ReadObjectSnapshotFiltered(ctx context.Context, _, _ string, _ []objectgraph.ObjectKind, _ func(objectgraph.ObjectKind, json.RawMessage) bool) ([]objectgraph.Object, error) {
	return r.read(ctx, r.calls.Add(1))
}

func (r *routingReader) store() *Store {
	return NewStoreReadWrite(r, r, Scope{"owner", "computer"}, NewSnapshotCache())
}

func TestSubbeatCacheSingleflight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		r := &routingReader{read: func(ctx context.Context, _ int32) ([]objectgraph.Object, error) {
			select {
			case <-release:
				return nil, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		wm := r.store()
		results := make(chan error, 17)
		lookup := func(ctx context.Context) { _, err := wm.ResolveSubbeat(ctx, nil); results <- err }
		ctx, cancel := context.WithCancel(t.Context())
		go lookup(ctx)
		synctest.Wait()
		for range 16 {
			go lookup(t.Context())
		}
		synctest.Wait()
		cancel()
		err := <-results
		close(release)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled caller: %v", err)
		}
		for range 16 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		if r.calls.Load() != 1 {
			t.Fatalf("loads=%d", r.calls.Load())
		}
	})
}

func TestSubbeatCacheStaleLoad(t *testing.T) {
	for _, warm := range []bool{false, true} {
		for _, action := range []string{"write", "invalidate", "reset"} {
			t.Run(fmt.Sprintf("%s/warm=%t", action, warm), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					body, err := json.Marshal(routingDesk(t))
					if err != nil {
						t.Fatal(err)
					}
					desk := objectgraph.Object{OwnerID: "owner", ComputerID: "computer", ObjectKind: KindEntity, Body: body}
					r := &routingReader{read: func(ctx context.Context, n int32) ([]objectgraph.Object, error) {
						if n == 1 {
							<-ctx.Done()
							if !errors.Is(ctx.Err(), context.Canceled) {
								t.Error(ctx.Err())
							}
							return nil, nil
						}
						return []objectgraph.Object{desk}, nil
					}}
					wm := r.store()
					if warm {
						_, err := wm.cache.GetShared(t.Context(), wm.scope, func(context.Context) (*Snapshot, error) {
							return &Snapshot{Entities: map[string]Entity{}, Events: map[string]Event{}}, nil
						})
						if err != nil {
							t.Fatal(err)
						}
					}
					go func() {
						got, err := wm.ResolveSubbeat(t.Context(), []string{"moon"})
						if err != nil || got != "space" {
							t.Errorf("stale result %q %v", got, err)
						}
					}()
					synctest.Wait()
					switch action {
					case "write":
						wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{desk})
					case "invalidate":
						wm.cache.Invalidate(wm.scope)
					case "reset":
						wm.cache.Reset()
					}
					synctest.Wait()
					if r.calls.Load() != 2 {
						t.Fatalf("loads=%d", r.calls.Load())
					}
				})
			})
		}
	}

}

func TestSubbeatCacheRetries(t *testing.T) {
	fail := errors.New("scan failed")
	r := &routingReader{read: func(_ context.Context, n int32) ([]objectgraph.Object, error) {
		switch n {
		case 1:
			return nil, fail
		case 2:
			panic("reader")
		}
		return nil, nil
	}}
	wm := r.store()
	for _, want := range []error{fail, errSnapshotLoadPanicked, nil, nil} {
		if _, err := wm.ResolveSubbeat(t.Context(), nil); !errors.Is(err, want) {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	if r.calls.Load() != 3 {
		t.Fatal(r.calls.Load())
	}
}

func TestSubbeatCacheConcurrent(t *testing.T) {
	body, err := json.Marshal(routingDesk(t))
	if err != nil {
		t.Fatal(err)
	}
	desk := objectgraph.Object{OwnerID: "owner", ComputerID: "computer", ObjectKind: KindEntity, Body: body}
	r := &routingReader{read: func(context.Context, int32) ([]objectgraph.Object, error) { return []objectgraph.Object{desk}, nil }}
	wm := r.store()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for range 100 {
				switch i {
				case 0:
					wm.cache.Reset()
				case 1:
					wm.cache.Invalidate(wm.scope)
				case 2:
					wm.cache.ApplyObjects(wm.scope, []objectgraph.Object{desk})
				default:
					if got, err := wm.ResolveSubbeat(t.Context(), []string{"moon"}); err != nil || got != "space" {
						t.Errorf("got %q %v", got, err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
}

func TestSubbeatCacheScopeIsolation(t *testing.T) {
	wm, og, c := newCacheTestStore(t)
	other := NewStoreReadWrite(og, og, Scope{wm.scope.OwnerID, "other"}, c)
	if err := wm.PutEntity(t.Context(), routingDesk(t)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for handle, want := range map[*Store]string{wm: "space", other: ""} {
			got, err := handle.ResolveSubbeat(t.Context(), []string{"moon"})
			if err != nil || got != want {
				t.Fatalf("%v: got %q %v want %q", handle.scope, got, err, want)
			}
		}
		c.Invalidate(other.scope)
	}
	if og.loads.Load() != 3 {
		t.Fatalf("loads=%d want 3", og.loads.Load())
	}
}

// Compare every committed prefix with a fresh SQL read, including deletions
// without a body, replacement of an indexed row and an in-flight first read.
func TestResolveSubbeatIncremental(t *testing.T) {
	wm, og, cache := newCacheTestStore(t)
	ctx := t.Context()
	cold := NewStore(og.SQLStore, wm.scope)
	at := time.Now().UTC()
	commit := func(objs ...objectgraph.Object) {
		t.Helper()
		if err := og.PutBatchConditional(ctx, nil, objectgraph.Batch{Objects: objs}); err != nil {
			t.Fatal(err)
		}
		cache.ApplyObjects(wm.scope, objs)
	}
	desk := func(slug, topic string) objectgraph.Object {
		t.Helper()
		e, err := makeBeatEntity(NewsroomBeatSpec{Slug: slug, TopicEntities: []string{topic}}, at)
		if err != nil {
			t.Fatal(err)
		}
		o, err := wm.marshalObject(KindEntity, e.ID, e, map[string]any{"entity_kind": "desk"}, at)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	check := func() {
		t.Helper()
		for _, topic := range []string{"moon", "mars", "stars", "venus"} {
			topics := []string{topic}
			want, err := cold.ResolveSubbeat(ctx, topics)
			if err != nil {
				t.Fatal(err)
			}
			got, err := wm.ResolveSubbeat(ctx, topics)
			if err != nil || got != want || og.loads.Load() != 1 {
				t.Fatalf("%s got %q (%v), cold %q, loads %d", topic, got, err, want, og.loads.Load())
			}
		}
	}
	og.readDone, og.publish = make(chan struct{}, 1), make(chan struct{})
	result := make(chan string, 1)
	go func() {
		got, err := wm.ResolveSubbeat(ctx, []string{"moon"})
		if err != nil {
			t.Error(err)
		}
		result <- got
	}()
	<-og.readDone
	commit(desk("space", "moon"))
	close(og.publish)
	if got := <-result; got != "space" {
		t.Fatalf("missed concurrent write: %q", got)
	}
	check()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	defer func() { close(stop); wg.Wait() }()
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				got, err := wm.ResolveSubbeat(ctx, []string{"venus"})
				if err != nil || (got != "" && got != "space" && got != "space/sky") {
					t.Errorf("concurrent %q %v", got, err)
					return
				}
			}
		})
	}
	parent, child := NewsroomBeatEntityID("space"), NewsroomBeatEntityID("space/sky")
	commit(desk("space", "mars"), desk("space/sky", "stars"))
	check()
	ev := Event{Envelope: EventEnvelope{ID: "forecast", Stroke: StrokeForecast, AuthorEntityID: child, JoinedEntities: []string{child, "venus"}}}
	f, err := wm.marshalObject(KindEvent, "forecast", ev, map[string]any{"stroke": "forecast", "author_entity_id": child}, at)
	if err != nil {
		t.Fatal(err)
	}
	commit(f)
	check()
	if got, err := wm.ResolveSubbeat(ctx, []string{"venus"}); got != "space/sky" || err != nil {
		t.Fatal(got, err)
	}
	callTestBeatLifecycleEvent(t, wm, child, parent, "fold", BeatLifecycleDormant, at.Add(time.Hour))
	check()
	callTestBeatLifecycleEvent(t, wm, parent, NewsroomFrontEntityID, "fold-root", BeatLifecycleDormant, at.Add(2*time.Hour))
	check()
	callTestBeatLifecycleEvent(t, wm, parent, NewsroomFrontEntityID, "activate", BeatLifecycleActive, at.Add(3*time.Hour))
	check()
	f.Tombstone = true
	commit(f)
	check()
	other, err := wm.marshalObject(KindEntity, child, Entity{ID: child, Kind: EntityOther}, map[string]any{"entity_kind": "other"}, at)
	if err != nil {
		t.Fatal(err)
	}
	commit(other)
	check()
	o := desk("space", "mars")
	o.Tombstone = true
	if err := og.PutObject(ctx, o); err != nil {
		t.Fatal(err)
	}
	o.Body, o.Metadata = nil, nil
	cache.ApplyObjects(wm.scope, []objectgraph.Object{o})
	check()
}

func TestWarmBeatRoutingDoesNotWaitForColdRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		r := &routingReader{read: func(context.Context, int32) ([]objectgraph.Object, error) {
			<-release
			return nil, nil
		}}
		wm := r.store()
		wm.WarmBeatRouting(t.Context())
		synctest.Wait()
		if r.calls.Load() != 1 {
			t.Fatal("boot did not start warmup")
		}
		wait, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer cancel()
		if _, err := wm.ResolveSubbeat(wait, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		close(release)
		if _, err := wm.ResolveSubbeat(t.Context(), nil); err != nil || r.calls.Load() != 1 {
			t.Fatal("waiter cancelled shared warmup", err, r.calls.Load())
		}
	})
}
