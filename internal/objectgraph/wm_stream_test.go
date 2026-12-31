package objectgraph

import (
	"context"
	"errors"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"strings"
	"testing"
	"time"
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
