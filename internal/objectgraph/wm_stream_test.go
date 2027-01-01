package objectgraph

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
)

func TestStreamWorldMachine(t *testing.T) {
	db, s := openSplitStore(t)
	b := NewScopedBackend(s)
	const k ObjectKind = "choir.wm_event"
	ctx := context.Background()
	body := strings.Repeat("a long event ", 1024)
	for _, id := range []string{"z", "a", "foreign", "other", "gone", "wrong"} {
		o := splitObj(id, k, "o", body, "{}", time.Now())
		switch id {
		case "foreign":
			o.OwnerID = "else"
		case "other":
			o.ComputerID = "else"
		case "gone":
			o.Tombstone = true
		case "wrong":
			o.ObjectKind = "choir.wm_entity"
		}
		writeObj(t, db, o)
	}
	var got string
	visit := func(o Object) error {
		if o.ContentHash != "h-"+o.CanonicalID || o.ObjectKind != k || string(o.Body) != body {
			t.Fatal("wrong object", o.CanonicalID)
		}
		got += o.CanonicalID
		return nil
	}
	read := func(c context.Context, v func(Object) error) error {
		return b.VisitScopeBodies(c, "o", "c", []ObjectKind{k, k}, v)
	}
	if err := read(ctx, visit); err != nil || got != "az" {
		t.Fatal(got, err)
	}
	for _, tc := range []struct {
		o, c string
		ks   []ObjectKind
	}{{"", "c", []ObjectKind{k}}, {"o", "", []ObjectKind{k}}, {"o", "c", nil}} {
		if err := b.VisitScopeBodies(ctx, tc.o, tc.c, tc.ks, visit); err == nil {
			t.Fatal("accepted empty scope")
		}
	}
	stop := errors.New("decode failed")
	if err := read(ctx, func(Object) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := read(canceled, visit); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM og_bodies WHERE obj_id=?", objIDOf(t, db, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := read(ctx, visit); !errors.Is(err, ErrMissingBody) {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM og_bodies WHERE obj_id=?", objIDOf(t, db, "a")); err != nil {
		t.Fatal(err)
	}
	if err := read(ctx, visit); !errors.Is(err, ErrMissingBody) {
		t.Fatal(err)
	}
	if got != "aza" {
		t.Fatal(got)
	}
}

func TestStreamWorldMachineSnapshotAndPlan(t *testing.T) {
	w, r := openTestDBs(t)
	ctx := context.Background()
	if err := NewSQLStore(w).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(r)
	b := NewScopedBackend(reader)
	ks := []ObjectKind{"choir.wm_event", "choir.wm_source"}
	for i, k := range ks {
		writeObj(t, w, splitObj(string(rune('a'+i)), k, "o", "before", "{}", time.Now()))
	}
	plan := dbxplan.Plan(t, r, scopeBodiesSQL, "o", "c", string(ks[0]))
	if !strings.Contains(plan, "idx_og_objects_owner_computer_kind") || strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN ") {
		t.Fatal(plan)
	}
	readerMode(t, WriterGateEnforce)
	if err := b.VisitScopeBodies(WithReader(ctx, WriterResearch), "o", "c", []ObjectKind{ks[0], "choir.texture_document"}, func(Object) error { t.Fatal("read before checking all kinds"); return nil }); !errors.Is(err, ErrWrongReader) {
		t.Fatal(err)
	}
	var got string
	err := b.VisitScopeBodies(ctx, "o", "c", ks, func(o Object) error {
		if o.CanonicalID == "a" {
			// A separate writer advances the second kind while the read is live.
			if _, err := w.Exec("UPDATE og_bodies SET body=? WHERE obj_id=?", []byte("after"), objIDOf(t, w, "b")); err != nil {
				return err
			}
		}
		got += string(o.Body)
		return nil
	})
	if err != nil || got != "beforebefore" {
		t.Fatal(got, err)
	}
	got = ""
	err = b.VisitScopeBodies(ctx, "o", "c", ks[1:], func(o Object) error { got += string(o.Body); return nil })
	if err != nil || got != "after" {
		t.Fatal(got, err)
	}
	release, err := reader.acquireSnapshotSlot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	bounded, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if err := b.VisitScopeBodies(bounded, "o", "c", ks, func(Object) error { t.Fatal("slot bypassed"); return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestGuardedStream(t *testing.T) {
	w, r := openTestDBs(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := NewSQLStore(w).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	k := ObjectKind("choir.wm_event")
	writeObj(t, w, splitObj("a", k, "o", "before", "{}", time.Now()))
	reader := NewSQLStore(r)
	b := NewScopedBackend(reader)
	var pressure atomic.Bool
	reader.SetStreamGuard(func() func() error {
		return func() error {
			if pressure.Load() {
				return ErrStreamWAL
			}
			return nil
		}
	})
	reader.stream.poll = time.Millisecond
	reader.stream.stall = 50 * time.Millisecond
	run := func(c context.Context, v func(Object) error) error {
		return b.VisitScopeBodies(c, "o", "c", []ObjectKind{k}, v)
	}
	for _, mode := range []string{"pressure", "stall", "timeout", "success"} {
		t.Run(mode, func(t *testing.T) {
			c := ctx
			var want error
			switch mode {
			case "pressure":
				want = ErrStreamWAL
			case "stall":
				want = ErrStreamStalled
			case "timeout":
				var stop context.CancelFunc
				c, stop = context.WithTimeout(ctx, 20*time.Millisecond)
				defer stop()
				want = context.DeadlineExceeded
			}
			err := run(c, func(o Object) error {
				if mode == "success" {
					short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
					defer stop()
					_, e := reader.ReadObjectSnapshotFiltered(short, "o", "c", []ObjectKind{k}, nil)
					if !errors.Is(e, context.DeadlineExceeded) {
						t.Fatalf("filtered snapshot overlapped stream: %v", e)
					}
					return nil
				}
				if mode == "pressure" {
					pressure.Store(true)
				}
				time.Sleep(90 * time.Millisecond)
				return nil
			})
			pressure.Store(false)
			if !errors.Is(err, want) {
				t.Fatalf("got %v want %v", err, want)
			}
		})
	}
}

type malformedProvenanceStore struct{ Store }

func (s malformedProvenanceStore) ListObjects(ctx context.Context, f ListFilter) ([]Object, error) {
	rows, err := s.Store.ListObjects(ctx, f)
	return append(rows, Object{Metadata: []byte("{")}), err
}

func TestWMProvenanceIndex(t *testing.T) {
	ctx := WithWriter(t.Context(), WriterKernel)

	for _, tc := range []struct {
		kind                     ObjectKind
		key, meta, family, value string
	}{
		{"choir.wm_event", "", `{"wm_id":"wm:texture_rev:a"}`, KeyWMTextureRevision, "1"},
		{"choir.wm_backing", "a", `{"event_id":"a"}`, KeyWMBackingEvent, "a"},
		{"choir.wm_citation", "a", `{"from_event_id":"a"}`, KeyWMCitationFrom, "a"},
	} {
		db, s := openSplitStore(t)
		b := NewScopedBackend(s)
		for _, id := range []string{"ok", "other", "gone", "unrelated"} {
			obj := splitObj(id+string(tc.kind), tc.kind, "o", "{}", tc.meta, time.Now())
			switch id {
			case "other":
				obj.ComputerID = "else"
			case "gone":
				obj.Tombstone = true
			case "unrelated":
				obj.Metadata = []byte(`{"wm_id":"other","event_id":"other","from_event_id":"other"}`)
			}
			writeObj(t, db, obj)
		}
		// Generated columns reject malformed inserts. Exercise the guard directly.
		var match int
		if err := db.QueryRow("SELECT coalesce((" + derivedFamilyByName(tc.family).membershipSQL() + "),0) FROM (SELECT 0 tombstone,'{' metadata)").Scan(&match); err != nil || match != 0 {
			t.Fatal(match, err)
		}
		check := func() {
			t.Helper()
			got, err := b.LoadWMProvenance(ctx, "o", "c", tc.kind, tc.key)
			if err != nil || len(got) != 1 || got[0].CanonicalID != "ok"+string(tc.kind) {
				t.Fatalf("%s: %v %v", tc.kind, got, err)
			}
		}
		check() // no mark, historical objects written before maintenance
		b = NewScopedBackend(malformedProvenanceStore{s})
		check()
		head := "paper|1|a"
		bindTestHead(s, &head)
		if err := s.ValidateDerivedKeys(ctx, DerivedKeyValidation{}); err != nil {
			t.Fatal(err)
		}
		s = NewSQLStore(db)
		if err := s.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		bindTestHead(s, &head)
		s.TrustDerivedKeyMarks(ctx)
		b = NewScopedBackend(s)
		plan := dbxplan.Plan(t, db, wmProvenanceIDsSQL, tc.family, tc.value, "o", "c")
		if !strings.Contains(plan, "SEARCH og_key_index USING INDEX") || strings.Contains(plan, "SCAN ") {
			t.Fatal(plan)
		}
		before := s.derived.sideReads.Load()
		check()
		if s.derived.sideReads.Load() != before+1 {
			t.Fatal("did not use validated keys")
		}
		extra := splitObj("extra", tc.kind, "o", "{}", tc.meta, time.Now())
		if err := s.PutObject(ctx, extra); err != nil {
			t.Fatal(err)
		}
		if got, err := b.LoadWMProvenance(ctx, "o", "c", tc.kind, tc.key); err != nil || len(got) != 2 {
			t.Fatal(got, err)
		}
		extra.Tombstone = true
		if err := s.PutObject(ctx, extra); err != nil {
			t.Fatal(err)
		}
		check()
		if _, err := db.Exec("UPDATE og_key_index SET content_hash='stale' WHERE key_name=? AND canonical_id<>''", tc.family); err != nil {
			t.Fatal(err)
		}
		check()
		if s.derived.readable(tc.family) || s.derived.Mismatches(tc.family) != 1 {
			t.Fatal("stale family still trusted")
		}
	}
}
