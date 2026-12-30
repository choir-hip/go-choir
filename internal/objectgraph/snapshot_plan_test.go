package objectgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
)

func TestSnapshotHeaderPlansAndParity(t *testing.T) {
	db, s := openSplitStore(t)
	kinds := []ObjectKind{"choir.wm_source", "choir.wm_citation", "choir.wm_entity", "choir.wm_event", "choir.wm_settlement", "choir.wm_backing"}
	ctx := context.Background()
	for _, analyzed := range []bool{false, true} {
		if analyzed {
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 1200; i++ {
				k := kinds[i%6]
				if i > 100 {
					k = kinds[0]
				}
				if i%47 == 0 {
					k = "choir.run"
				}
				o := splitObj(fmt.Sprintf("id-%05d", i), k, "o", fmt.Sprintf("body-%d", i), fmt.Sprintf(`{"keep":%t}`, i%3 != 0), time.Now().UTC())
				writeObj(t, tx, o)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("ANALYZE"); err != nil {
				t.Fatal(err)
			}
		}
		all, err := s.ReadObjectSnapshot(ctx, "o", "c")
		if err != nil {
			t.Fatal(err)
		}
		for _, ks := range [][]ObjectKind{nil, kinds[:1], kinds, append(slices.Clone(kinds), kinds[0])} {
			for _, k := range append([]ObjectKind{""}, ks...) {
				args := []any{"o", "c"}
				if k != "" {
					args = []any{k, "o", "c"}
				} else if len(ks) > 0 {
					continue
				}
				plan := dbxplan.HeaderOnly(t, db, "", snapshotHeadersSQL(len(ks)), args...)
				if strings.Contains(plan, "USE TEMP B-TREE") || strings.Contains(plan, "SCAN og_objects") {
					t.Fatalf("analyzed=%v kinds=%d: %s", analyzed, len(ks), plan)
				}
			}
			keep := func(_ ObjectKind, m json.RawMessage) bool { return strings.Contains(string(m), "true") }
			for _, filter := range []func(ObjectKind, json.RawMessage) bool{nil, keep} {
				var want []Object
				for _, o := range all {
					if (len(ks) == 0 || slices.Contains(ks, o.ObjectKind)) && (filter == nil || filter(o.ObjectKind, o.Metadata)) {
						want = append(want, o)
					}
				}
				got, err := s.ReadObjectSnapshotFiltered(ctx, "o", "c", ks, filter)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("kinds=%d got %d want %d: %v", len(ks), len(got), len(want), err)
				}
			}
		}
	}
}

func TestSnapshotBodyBatchPlansAndZstd(t *testing.T) {
	db, s := openSplitStore(t)
	const n = 2050
	raw := strings.Repeat("abc", 512)
	ids := make([]any, snapshotBodyBatch)
	for i := range ids {
		ids[i] = 2*i + 1
	}
	plans := func(analyzed bool) {
		t.Helper()
		sparsePlan := dbxplan.Plan(t, db, bodiesByIDSQL(len(ids)), ids...)
		t.Logf("analyzed=%v sparse: %s", analyzed, sparsePlan)
		if !strings.Contains(sparsePlan, "SEARCH og_bodies USING INTEGER PRIMARY KEY (rowid=?)") || strings.Contains(sparsePlan, "rowid>?") || strings.Contains(sparsePlan, "SCAN og_bodies") || strings.Contains(sparsePlan, "TEMP B-TREE") {
			t.Fatalf("sparse plan walked a range or scanned: %s", sparsePlan)
		}
		densePlan := dbxplan.Plan(t, db, snapshotBodyRangeSQL, 1, snapshotBodyBatch)
		t.Logf("analyzed=%v dense: %s", analyzed, densePlan)
		if !strings.Contains(densePlan, "SEARCH og_bodies USING INTEGER PRIMARY KEY") || strings.Contains(densePlan, "SCAN ") || strings.Contains(densePlan, "TEMP B-TREE") {
			t.Fatalf("dense plan did not use INTEGER PRIMARY KEY search: %s", densePlan)
		}
	}
	plans(false)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := n; i > 0; i-- {
		id := fmt.Sprintf("id-%04d", i)
		writeObj(t, tx, splitObj(id, "choir.wm_event", "o", id+raw, fmt.Sprintf(`{"even":%t}`, i%2 == 0), time.Unix(123, 0).UTC()))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ANALYZE"); err != nil {
		t.Fatal(err)
	}
	plans(true)
	var stored []byte
	if err := db.QueryRow("SELECT body FROM og_bodies LIMIT 1").Scan(&stored); err != nil || !IsZstdBody(stored) {
		t.Fatalf("expected compressed fixture: %v", err)
	}
	for _, step := range []int{1, 2} {
		var keep func(ObjectKind, json.RawMessage) bool
		if step == 2 {
			keep = func(_ ObjectKind, m json.RawMessage) bool { return strings.Contains(string(m), "true") }
		}
		got, err := s.ReadObjectSnapshotFiltered(t.Context(), "o", "c", []ObjectKind{"choir.wm_event"}, keep)
		if err != nil || len(got) != n/step {
			t.Fatalf("step=%d rows=%d err=%v", step, len(got), err)
		}
		for i, o := range got {
			id := fmt.Sprintf("id-%04d", (i+1)*step)
			if o.CanonicalID != id || string(o.Body) != id+raw {
				t.Fatalf("step=%d bad row %d", step, i)
			}
		}
	}
}
