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
