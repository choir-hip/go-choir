package worldmachine

// Failure list for World Machine projected cold load (worldmachine.Store.loadSnapshot
// using ScopedBackend.LoadScopeProjected; claim 20261230T0522Z-k23-wm-projected-cold-load):
//   - WMP1 (Canonical logical-key collision parity): Colliding logical keys across
//     distinct CanonicalIDs with scrambled obj_id order in Supersessions
//     (c.ToEventID), Settlements (ForecastEventID), Backings/backingHashes
//     (SourceID), Entities, Sources, Events, and Citations diverge from generic
//     LoadScope + decode.
//   - WMP2 (Canonical malformed-row first error order): Two malformed JSON rows
//     inserted in reverse CanonicalID order report the wrong CanonicalID error.
//   - WMP3 (Tombstone & body edge-case parity): Tombstoned valid/malformed/
//     colliding rows or missing og_bodies rows (live and tombstoned), SQL NULL,
//     or X'' bodies diverge from generic LoadScope + decode.
//   - WMP4 (Non-SQLStore fallback parity): Backing worldmachine.Store with
//     MemoryStore (not implementing ProjectedSnapshotStore) fails or diverges.
//   - WMP5 (SnapshotCache contracts over projected cold load):
//     (a) Singleflight coalesces concurrent cold callers into 1 projected load;
//     (b) Pending writes committed during an in-flight projected load replay in
//         commit order, and >maxPendingWrites invalidates and reloads;
//     (c) Invalidate and Reset mid-load drop the in-flight projected load and
//         serve fresh post-reset state;
//     (d) COW isolation holds across AcquireSharedSnapshot, Snapshot (clone),
//         and AcquirePromotionSnapshot;
//     (e) Cold projected load matches write-through ApplyObjects across all 8 maps.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func loadSnapshotViaGenericLoadScopeOracle(ctx context.Context, backend *objectgraph.ScopedBackend, scope Scope) (*Snapshot, error) {
	objs, err := backend.LoadScope(ctx, scope.OwnerID, scope.ComputerID, allWorldMachineKinds)
	if err != nil {
		return nil, fmt.Errorf("load worldmachine scope: %w", err)
	}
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
		apply, _, err := decodeSnapshotObject(obj)
		if err != nil {
			return nil, err
		}
		apply(snap)
	}
	return snap, nil
}

func assertWMSnapshotEqual(t *testing.T, label string, got, want *Snapshot) {
	t.Helper()
	if !reflect.DeepEqual(got.Entities, want.Entities) {
		t.Fatalf("%s: Entities mismatch", label)
	}
	if !reflect.DeepEqual(got.Sources, want.Sources) {
		t.Fatalf("%s: Sources mismatch", label)
	}
	if !reflect.DeepEqual(got.Events, want.Events) {
		t.Fatalf("%s: Events mismatch", label)
	}
	if !reflect.DeepEqual(got.Backings, want.Backings) {
		t.Fatalf("%s: Backings mismatch", label)
	}
	if !reflect.DeepEqual(got.Citations, want.Citations) {
		t.Fatalf("%s: Citations mismatch", label)
	}
	if !reflect.DeepEqual(got.Supersessions, want.Supersessions) {
		t.Fatalf("%s: Supersessions mismatch: got=%v want=%v", label, got.Supersessions, want.Supersessions)
	}
	if !reflect.DeepEqual(got.Settlements, want.Settlements) {
		t.Fatalf("%s: Settlements mismatch", label)
	}
	if !reflect.DeepEqual(got.backingHashes, want.backingHashes) {
		t.Fatalf("%s: backingHashes mismatch: got=%v want=%v", label, got.backingHashes, want.backingHashes)
	}
}

func makeRawWMObj(t *testing.T, scope Scope, kind objectgraph.ObjectKind, suffix string, val any, at time.Time, tomb bool) objectgraph.Object {
	t.Helper()
	cid, err := objectgraph.BuildCanonicalID(kind, scope.OwnerID, suffix)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(val)
	if err != nil {
		t.Fatal(err)
	}
	return objectgraph.Object{
		CanonicalID: cid, ObjectKind: kind, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID,
		VersionID: "v1", ContentHash: objectgraph.ContentHash(kind, body, json.RawMessage(`{}`)),
		Body: body, Metadata: json.RawMessage(`{}`), CreatedAt: at, UpdatedAt: at, Tombstone: tomb,
	}
}

type projectedSQLSpy struct {
	*objectgraph.SQLStore
	calls int
}

func (s *projectedSQLSpy) ReadObjectSnapshotProjected(ctx context.Context, owner, computer string, kinds []objectgraph.ObjectKind) ([]objectgraph.ProjectedScopeObject, error) {
	s.calls++
	return s.SQLStore.ReadObjectSnapshotProjected(ctx, owner, computer, kinds)
}

func TestWMProjectedLoadCollisionsErrorsTombstonesAndFallback(t *testing.T) {
	ctx := context.Background()
	writeCtx := objectgraph.WithWriter(ctx, objectgraph.WriterKernel)
	readCtx := objectgraph.WithReader(ctx, objectgraph.WriterKernel)
	baseTime := time.Date(2026, 12, 30, 5, 26, 0, 0, time.UTC)

	t.Run("WMP1_WMP3_CollisionsAndTombstones", func(t *testing.T) {
		dbs := dbxtest.SQLite(t)
		ogW := objectgraph.NewSQLStore(dbs.Write)
		if err := ogW.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		ogR := objectgraph.NewSQLStore(dbs.Read)
		ogR.ShareDerivedKeys(ogW)
		scope := Scope{OwnerID: "owner-wmp1", ComputerID: "comp-wmp1"}
		spy := &projectedSQLSpy{SQLStore: ogR}
		wm := NewStoreReadWrite(spy, ogW, scope, nil)

		// Insert HIGHER CanonicalID ("zzz") FIRST (lower obj_id), LOWER ("aaa") SECOND.
		batch1 := []objectgraph.Object{
			makeRawWMObj(t, scope, KindCitation, "zzz-sup", Citation{FromEventID: "ev-win-sup", ToEventID: "fc-col", Kind: CiteSupersedes, CreatedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindSettlement, "zzz-set", HorizonSettlement{ForecastEventID: "fc-col", Verdict: VerdictMet, WitnessSourceID: "src-win", SettledAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindBacking, "zzz-bck", Backing{SourceID: "src-col", EventID: "ev-win", AttachedAt: baseTime, AttachedBy: "win"}, baseTime, false),
			makeRawWMObj(t, scope, KindEntity, "zzz-ent", Entity{ID: "ent-col", Kind: EntityOrg, Label: "win-ent", CreatedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindSource, "zzz-src", Source{ID: "src-col", BodyRef: "ref-win", ArrivedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindEvent, "zzz-ev", Event{Envelope: EventEnvelope{ID: "ev-col", AuthorEntityID: "ent-win", Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: baseTime}}, baseTime, false),
			makeRawWMObj(t, scope, KindCitation, "zzz-cit", Citation{FromEventID: "ev-a", ToEventID: "ev-b", Kind: CiteSupports, AuthorEntityID: "auth-win", CreatedAt: baseTime}, baseTime, false),
		}
		malformedTombCID, _ := objectgraph.BuildCanonicalID(KindEvent, scope.OwnerID, "000-tomb-malformed")
		batch2 := []objectgraph.Object{
			makeRawWMObj(t, scope, KindCitation, "aaa-sup", Citation{FromEventID: "ev-lose-sup", ToEventID: "fc-col", Kind: CiteSupersedes, CreatedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindSettlement, "aaa-set", HorizonSettlement{ForecastEventID: "fc-col", Verdict: VerdictLapsed, WitnessSourceID: "src-lose", SettledAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindBacking, "aaa-bck", Backing{SourceID: "src-col", EventID: "ev-lose", AttachedAt: baseTime, AttachedBy: "lose"}, baseTime, false),
			makeRawWMObj(t, scope, KindEntity, "aaa-ent", Entity{ID: "ent-col", Kind: EntityOrg, Label: "lose-ent", CreatedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindSource, "aaa-src", Source{ID: "src-col", BodyRef: "ref-lose", ArrivedAt: baseTime}, baseTime, false),
			makeRawWMObj(t, scope, KindEvent, "aaa-ev", Event{Envelope: EventEnvelope{ID: "ev-col", AuthorEntityID: "ent-lose", Stroke: StrokeOutcome, Tense: TensePast, BackingKind: BackingSources, CreatedAt: baseTime}}, baseTime, false),
			makeRawWMObj(t, scope, KindCitation, "aaa-cit", Citation{FromEventID: "ev-a", ToEventID: "ev-b", Kind: CiteContext, AuthorEntityID: "auth-lose", CreatedAt: baseTime}, baseTime, false),
			// Tombstones: colliding at higher CanonicalID, standalone, and malformed JSON.
			makeRawWMObj(t, scope, KindEntity, "zzzz-tomb-col", Entity{ID: "ent-col", Kind: EntityOrg, Label: "tomb-lose", CreatedAt: baseTime}, baseTime, true),
			makeRawWMObj(t, scope, KindSource, "mmm-tomb", Source{ID: "src-tomb", BodyRef: "ref-tomb", ArrivedAt: baseTime}, baseTime, true),
			{
				CanonicalID: malformedTombCID, ObjectKind: KindEvent, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID,
				VersionID: "v1", ContentHash: "h-tomb-bad", Body: []byte("{bad-tomb"), Metadata: json.RawMessage(`{}`),
				CreatedAt: baseTime, UpdatedAt: baseTime, Tombstone: true,
			},
		}
		if err := ogW.PutBatch(writeCtx, objectgraph.Batch{Objects: batch1}); err != nil {
			t.Fatal(err)
		}
		if err := ogW.PutBatch(writeCtx, objectgraph.Batch{Objects: batch2}); err != nil {
			t.Fatal(err)
		}

		want, err := loadSnapshotViaGenericLoadScopeOracle(readCtx, objectgraph.NewScopedBackendReadWrite(ogR, ogW), scope)
		if err != nil {
			t.Fatalf("oracle: %v", err)
		}
		got, err := wm.loadSnapshot(readCtx)
		if err != nil {
			t.Fatalf("loadSnapshot: %v", err)
		}
		assertWMSnapshotEqual(t, "WMP1/WMP3", got, want)
		if spy.calls != 1 {
			t.Fatalf("got %d projected SQL loads, want one", spy.calls)
		}
		if got.Supersessions["fc-col"] != "ev-win-sup" || got.Settlements["fc-col"].Verdict != VerdictMet || got.Backings["src-col"].EventID != "ev-win" {
			t.Fatalf("WMP1: canonical collision winners wrong: %+v", got)
		}
	})

	t.Run("WMP2_MalformedRowCanonicalErrorOrder", func(t *testing.T) {
		dbs := dbxtest.SQLite(t)
		ogW := objectgraph.NewSQLStore(dbs.Write)
		if err := ogW.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		ogR := objectgraph.NewSQLStore(dbs.Read)
		scope := Scope{OwnerID: "owner-wmp2", ComputerID: "comp-wmp2"}
		wm := NewStoreReadWrite(ogR, ogW, scope, nil)

		cidLate, _ := objectgraph.BuildCanonicalID(KindSource, scope.OwnerID, "zzz-bad")
		cidEarly, _ := objectgraph.BuildCanonicalID(KindEntity, scope.OwnerID, "aaa-bad")
		for _, o := range []objectgraph.Object{
			{CanonicalID: cidLate, ObjectKind: KindSource, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, VersionID: "v1", ContentHash: "h1", Body: []byte("{bad"), Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime},
			{CanonicalID: cidEarly, ObjectKind: KindEntity, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, VersionID: "v1", ContentHash: "h2", Body: []byte("{bad"), Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime},
		} {
			if err := ogW.PutObject(writeCtx, o); err != nil {
				t.Fatal(err)
			}
		}
		_, wantErr := loadSnapshotViaGenericLoadScopeOracle(readCtx, objectgraph.NewScopedBackendReadWrite(ogR, ogW), scope)
		_, gotErr := wm.loadSnapshot(readCtx)
		if wantErr == nil || gotErr == nil || wantErr.Error() != gotErr.Error() || !strings.Contains(gotErr.Error(), cidEarly) {
			t.Fatalf("WMP2: want=%v got=%v (expect %s)", wantErr, gotErr, cidEarly)
		}
	})

	t.Run("WMP3_MissingNullEmptyBodyParity", func(t *testing.T) {
		for _, mode := range []string{"missing_live", "missing_tomb", "sql_null", "empty_blob"} {
			t.Run(mode, func(t *testing.T) {
				dbs := dbxtest.SQLite(t)
				ogW := objectgraph.NewSQLStore(dbs.Write)
				if err := ogW.EnsureSchema(ctx); err != nil {
					t.Fatal(err)
				}
				ogR := objectgraph.NewSQLStore(dbs.Read)
				scope := Scope{OwnerID: "owner-wmp3", ComputerID: "comp-wmp3"}
				wm := NewStoreReadWrite(ogR, ogW, scope, nil)
				obj := makeRawWMObj(t, scope, KindEntity, "victim", Entity{ID: "e1", Kind: EntityOrg, CreatedAt: baseTime}, baseTime, mode == "missing_tomb")
				if err := ogW.PutObject(writeCtx, obj); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "missing_live", "missing_tomb":
					if _, err := dbs.Write.ExecContext(ctx, `DELETE FROM og_bodies WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, obj.CanonicalID); err != nil {
						t.Fatal(err)
					}
				case "sql_null":
					if _, err := dbs.Write.ExecContext(ctx, `UPDATE og_bodies SET body = NULL WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, obj.CanonicalID); err != nil {
						t.Fatal(err)
					}
				case "empty_blob":
					if _, err := dbs.Write.ExecContext(ctx, `UPDATE og_bodies SET body = X'' WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, obj.CanonicalID); err != nil {
						t.Fatal(err)
					}
				}
				_, wantErr := loadSnapshotViaGenericLoadScopeOracle(readCtx, objectgraph.NewScopedBackendReadWrite(ogR, ogW), scope)
				_, gotErr := wm.loadSnapshot(readCtx)
				if wantErr == nil || gotErr == nil || wantErr.Error() != gotErr.Error() {
					t.Fatalf("WMP3 (%s): want=%v got=%v", mode, wantErr, gotErr)
				}
				if (mode == "missing_live" || mode == "missing_tomb") && (!errors.Is(gotErr, objectgraph.ErrMissingBody) || !strings.Contains(gotErr.Error(), "load worldmachine scope:")) {
					t.Fatalf("WMP3 (%s): want wrapped ErrMissingBody, got %v", mode, gotErr)
				}
			})
		}
	})

	t.Run("WMP4_MemoryStoreFallbackParity", func(t *testing.T) {
		mem := objectgraph.NewMemoryStore()
		scope := Scope{OwnerID: "owner-wmp4", ComputerID: "comp-wmp4"}
		wm := NewStore(mem, scope)
		if err := wm.PutEntity(writeCtx, Entity{ID: "ent:1", Kind: EntityDesk, Label: "d1", CreatedAt: baseTime}); err != nil {
			t.Fatal(err)
		}
		if err := wm.Arrive(writeCtx, Source{ID: "src:1", BodyRef: "ref:1", ArrivedAt: baseTime, Mentions: []string{"ent:1"}}); err != nil {
			t.Fatal(err)
		}
		want, err := loadSnapshotViaGenericLoadScopeOracle(readCtx, objectgraph.NewScopedBackend(mem), scope)
		if err != nil {
			t.Fatal(err)
		}
		got, err := wm.loadSnapshot(readCtx)
		if err != nil {
			t.Fatal(err)
		}
		assertWMSnapshotEqual(t, "WMP4 MemoryStore fallback", got, want)
	})
}

func TestWMProjectedSnapshotCacheContracts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 5, 27, 0, 0, time.UTC)

	// WMP5a+b+d+e: Singleflight + pending writes replay + COW isolation + cold vs write-through parity.
	t.Run("SingleflightPendingWritesIsolationAndParity", func(t *testing.T) {
		wm, counted, cache := newCacheTestStore(t)
		if err := wm.PutEntity(ctx, Entity{ID: "ent:seed", Kind: EntityDesk, Label: "seed", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		counted.readDone = make(chan struct{}, 1)
		counted.publish = make(chan struct{})
		counted.loads.Store(0)

		const waiters = 4
		var wg sync.WaitGroup
		snaps := make([]*Snapshot, waiters)
		rels := make([]func(), waiters)
		errs := make([]error, waiters)
		for i := 0; i < waiters; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				snaps[idx], rels[idx], errs[idx] = wm.AcquireSharedSnapshot(ctx)
			}(i)
		}

		// Wait until the single projected SQL read finished, then commit a
		// concurrent write BEFORE the load publishes so it enters e.pending.
		<-counted.readDone
		if err := wm.PutEntity(ctx, Entity{ID: "ent:pending", Kind: EntityOrg, Label: "pending", CreatedAt: now.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
		close(counted.publish)
		wg.Wait()

		if counted.loads.Load() != 1 {
			t.Fatalf("WMP5a: projected singleflight loads=%d, want 1", counted.loads.Load())
		}
		for i := 0; i < waiters; i++ {
			if errs[i] != nil {
				t.Fatalf("waiter %d err: %v", i, errs[i])
			}
			if _, ok := snaps[i].Entities["ent:pending"]; !ok {
				t.Fatalf("WMP5b: waiter %d missed replayed pending entity", i)
			}
		}

		// WMP5d: Write while shared snapshot is held -> COW isolates held snapshot.
		if err := wm.PutEntity(ctx, Entity{ID: "ent:after-hold", Kind: EntityOrg, Label: "after", CreatedAt: now.Add(2 * time.Second)}); err != nil {
			t.Fatal(err)
		}
		if _, leaked := snaps[0].Entities["ent:after-hold"]; leaked {
			t.Fatalf("WMP5d: write leaked into held AcquireSharedSnapshot")
		}
		for i := 0; i < waiters; i++ {
			rels[i]()
		}

		// AcquirePromotionSnapshot isolates Entities mutation from cached snapshot.
		promo, relPromo, err := wm.AcquirePromotionSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		promo.Entities["ent:mutated-local"] = Entity{ID: "ent:mutated-local"}
		relPromo()

		warm, relWarm, err := wm.AcquireSharedSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer relWarm()
		if _, leaked := warm.Entities["ent:mutated-local"]; leaked {
			t.Fatalf("WMP5d: promotion mutation leaked into cache")
		}

		// WMP5e: Fresh cold projected load matches warm write-through snapshot.
		counted.readDone = nil
		counted.publish = nil
		cache.Invalidate(wm.scope)
		cold, relCold, err := wm.AcquireSharedSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer relCold()
		assertWMSnapshotEqual(t, "WMP5e cold vs warm", cold, warm)
	})

	// WMP5c: Reset mid-load drops in-flight projected load and serves fresh state.
	t.Run("ResetMidProjectedLoad", func(t *testing.T) {
		wm, counted, cache := newCacheTestStore(t)
		if err := wm.PutEntity(ctx, Entity{ID: "ent:v1", Kind: EntityDesk, Label: "v1", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		counted.entered = make(chan struct{}, 2)
		counted.release = make(chan struct{})
		counted.loads.Store(0)

		done := make(chan *Snapshot, 1)
		errCh := make(chan error, 1)
		go func() {
			s, err := wm.Snapshot(ctx)
			if err != nil {
				errCh <- err
				return
			}
			done <- s
		}()

		<-counted.entered
		if err := wm.PutEntity(ctx, Entity{ID: "ent:v2", Kind: EntityDesk, Label: "v2", CreatedAt: now.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
		cache.Reset()
		close(counted.release)

		select {
		case err := <-errCh:
			t.Fatalf("Snapshot after Reset failed: %v", err)
		case snap := <-done:
			if _, ok := snap.Entities["ent:v2"]; !ok {
				t.Fatalf("WMP5c: post-Reset snapshot missed ent:v2")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("WMP5c: timed out waiting for post-Reset reload")
		}
		if counted.loads.Load() < 2 {
			t.Fatalf("WMP5c: expected >=2 projected loads across Reset, got %d", counted.loads.Load())
		}
	})
}
