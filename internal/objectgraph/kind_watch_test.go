package objectgraph

// Ways the watch and the early-stopping walk can fail:
//  1. A write path of the SQLStore is not noted: PutObject, PutBatch,
//     PutBatchConditional (also refused), an intercepted write, DeleteObject.
//  2. A note of another kind reaches the watch, or an unparseable deleted id
//     is lost.
//  3. Unread notes grow without bound.
//  4. The walk loads or accepts past the first accepted object, reorders, or
//     ignores keep, limit or errors.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"
)

func watchObject(kind ObjectKind, id string, age int) Object {
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(age) * time.Second)
	return Object{CanonicalID: "obj:" + string(kind) + ":bw:" + id, ObjectKind: kind, OwnerID: "o", VersionID: id,
		ContentHash: "h" + id, Body: []byte(`{"id":"` + id + `"}`), Metadata: json.RawMessage(`{}`), CreatedAt: at, UpdatedAt: at}
}

func TestKindWatchNotesEverySQLStoreWrite(t *testing.T) {
	defer SetModeForTest(WriterGateOff)()
	ctx := context.Background()
	_, s := openDerivedStore(t)
	w := s.Watch("choir.conversation_head")
	if s.Watch("choir.conversation_head") != w {
		t.Fatal("Watch is not stable")
	}
	taken := func() []string {
		ids, all := w.Take()
		if all {
			t.Fatal("unexpected all")
		}
		sort.Strings(ids)
		return ids
	}
	a, b, other := watchObject("choir.conversation_head", "1", 1), watchObject("choir.conversation_head", "2", 2), watchObject("choir.inbox_head", "3", 3)
	if err := s.PutObject(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.PutBatch(ctx, Batch{Objects: []Object{b, other}}); err != nil {
		t.Fatal(err)
	}
	if got := taken(); !reflect.DeepEqual(got, []string{a.CanonicalID, b.CanonicalID}) {
		t.Fatalf("puts noted %v", got)
	}
	if err := s.PutBatchConditional(ctx, []ObjectCondition{{CanonicalID: a.CanonicalID}}, Batch{Objects: []Object{a}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict = %v", err)
	}
	if got := taken(); !reflect.DeepEqual(got, []string{a.CanonicalID}) {
		t.Fatalf("a refused write must still be noted (over-approximate): %v", got)
	}
	if err := s.DeleteObject(ctx, a.CanonicalID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteObject(ctx, other.CanonicalID); err != nil {
		t.Fatal(err)
	}
	if got := taken(); !reflect.DeepEqual(got, []string{a.CanonicalID}) {
		t.Fatalf("deletes noted %v", got)
	}
	if err := s.DeleteObject(ctx, "not-a-canonical-id"); err != nil {
		t.Fatal(err)
	}
	if got := taken(); !reflect.DeepEqual(got, []string{"not-a-canonical-id"}) {
		t.Fatalf("unparseable delete noted %v", got)
	}
	var intercepted int
	s.SetMutationInterceptor(func(context.Context, []Object, []Edge) error { intercepted++; return nil })
	if err := s.PutObject(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.PutBatch(ctx, Batch{Objects: []Object{b}}); err != nil {
		t.Fatal(err)
	}
	if got := taken(); intercepted != 2 || len(got) != 2 {
		t.Fatalf("intercepted writes noted %v", got)
	}
}

func TestKindWatchIsBounded(t *testing.T) {
	w := &KindWatch{}
	for i := 0; i <= kindWatchPending; i++ {
		w.Note(fmt.Sprint(i))
	}
	if ids, all := w.Take(); !all || len(ids) != 0 {
		t.Fatalf("all=%v ids=%d", all, len(ids))
	}
	w.Note("x")
	if ids, all := w.Take(); all || len(ids) != 1 {
		t.Fatalf("after: all=%v ids=%d", all, len(ids))
	}
}

func TestFindObjectByKindOwnerWhereStopsAtTheFirstAccepted(t *testing.T) {
	defer SetModeForTest(WriterGateOff)()
	ctx := context.Background()
	_, s := openDerivedStore(t)
	for i := 1; i <= 6; i++ {
		if err := s.PutObject(ctx, watchObject("choir.conversation_head", fmt.Sprint(i), i)); err != nil {
			t.Fatal(err)
		}
	}
	var seen, offered []string
	obj, ok, err := s.FindObjectByKindOwnerWhere(ctx, "choir.conversation_head", "o", -1,
		func(h HeaderRow) (bool, error) {
			seen = append(seen, h.VersionID)
			return h.VersionID != "6", nil
		},
		func(o Object) (bool, error) {
			offered = append(offered, o.VersionID+" "+string(o.Body))
			return o.VersionID == "4", nil
		})
	if err != nil || !ok || obj.VersionID != "4" {
		t.Fatalf("got %v %v %v", obj.VersionID, ok, err)
	}
	if !reflect.DeepEqual(seen, []string{"6", "5", "4"}) || !reflect.DeepEqual(offered, []string{`5 {"id":"5"}`, `4 {"id":"4"}`}) {
		t.Fatalf("seen %v offered %v", seen, offered)
	}
	accept := func(o Object) (bool, error) { return o.VersionID == "1", nil }
	if _, ok, err := s.FindObjectByKindOwnerWhere(ctx, "choir.conversation_head", "o", 3, nil, accept); ok || err != nil {
		t.Fatalf("limit: %v %v", ok, err)
	}
	boom := errors.New("boom")
	if _, _, err := s.FindObjectByKindOwnerWhere(ctx, "choir.conversation_head", "o", -1, func(HeaderRow) (bool, error) { return false, boom }, accept); !errors.Is(err, boom) {
		t.Fatalf("keep error: %v", err)
	}
	if _, _, err := s.FindObjectByKindOwnerWhere(ctx, "choir.conversation_head", "o", -1, nil, func(Object) (bool, error) { return false, boom }); !errors.Is(err, boom) {
		t.Fatalf("accept error: %v", err)
	}
	if _, _, err := s.FindObjectByKindOwnerWhere(ctx, "choir.conversation_head", " ", -1, nil, accept); err == nil {
		t.Fatal("empty owner")
	}
}
