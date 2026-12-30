package objectgraph

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// Failure modes: boot recreates the retired index, a forced query still
// names it, or skew turns the scoped ranges into scans or blocking sorts.
func checkObjectIndexPlans(t *testing.T, db *sql.DB) {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='idx_og_objects_kind_owner_computer'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("retired index count=%d err=%v", n, err)
	}
	check := func(name, q string, args ...any) {
		t.Helper()
		plan := explainPlan(t, db, q, args...)
		if strings.Contains(plan, "SCAN h ") || strings.Contains(plan, "SCAN og_objects") || strings.Contains(plan, "TEMP B-TREE") || !strings.Contains(plan, "SEARCH ") {
			t.Errorf("%s: %s", name, plan)
		}
	}
	check("whole snapshot", scopeSnapshotSQL, "o", "c")
	check("routing", beatRoutingSQL, "o", "c", "o", "c")
	for _, computer := range []string{"c", ""} {
		check("cursor", ObjectsByKindOwnerComputerPageSQL, "choir.run", "o", computer, "", 25)
	}
	check("compact kinds", nextBodyKindSQL, "")
	check("compact page", scanBodyPageSQL, maxDecodedBody, "choir.run", "")
	check("kind page", objectsPageSQL, "choir.run", "", 25)
	check("metadata", KindMetadataPageSQL, "choir.run", "", 25)
	check("kind exists", ObjectKindExistsSQL, "choir.run")
	lo, hi := KindIDRange("choir.run")
	check("kind range", KindIDRangePageSQL, lo, hi, 25)
	check("outside range", KindOutsideRangeSQL, "choir.run", lo, hi)
	check("derived count", "SELECT COUNT(*) FROM og_objects WHERE object_kind = ?", "choir.run")
	check("derived validation", "SELECT canonical_id, owner_id, content_hash, object_kind FROM og_objects WHERE canonical_id > ? AND canonical_id < ? ORDER BY canonical_id ASC LIMIT ?", lo, hi, 25)
	check("kind usage", "SELECT COUNT(*), COALESCE(SUM(LENGTH(b.body)), 0)"+objectFromSQL+" WHERE h.object_kind = ? AND h.owner_id = ? AND h.tombstone = 0", "choir.run", "o")
	check("get", objectSelectSQL+" WHERE h.canonical_id = ?", "id")
	q, a := headersByKindOwnerSQL("choir.run", "o", 25)
	check("headers", q, a...)
	q, a = trajectoryRefsSQL("choir.run", "t")
	check("trajectory", q, a...)
	q, a, err := ownerBodySinceSQL("choir.worker_update", "o", []JSONFieldMatch{{JSONPath: "$.status", Value: "ok"}}, time.Unix(1, 0), 25)
	if err != nil {
		t.Fatal(err)
	}
	check("body since", q, a...)
	check("fields", "SELECT h.canonical_id, h.computer_id, "+jsonTextSQL(bodyTextSQL, "?")+jsonBodyFieldsFromSQL, "$.status", "$.status", "choir.worker_update", "o", 25)
	for _, computer := range []string{"", "c"} {
		q, a := listObjectsSQL(ListFilter{Kind: "choir.run", OwnerID: "o", ComputerID: computer, Limit: 25})
		check("list", q, a...)
	}
}

func TestRedundantObjectIndexPlans(t *testing.T) {
	db, _ := openSplitStore(t)
	for _, analyzed := range []bool{false, true} {
		if analyzed {
			if _, err := db.Exec(`WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<1200)
 INSERT INTO og_objects(canonical_id,object_kind,owner_id,computer_id,content_hash,metadata,created_at,updated_at)
 SELECT 'id-'||i,CASE WHEN i%40=0 THEN 'choir.run' WHEN i%11=0 THEN 'choir.wm_entity' ELSE 'choir.event' END,'o','c','h','{}','a','b' FROM seq; ANALYZE`); err != nil {
				t.Fatal(err)
			}
		}
		checkObjectIndexPlans(t, db)
		// Some optional filters have no index in updated_at or obj_id order.
		// Compare these against the pre-drop schema, including full walks such
		// as the logical witness, where every row must be read.
		plans := func() []string {
			var out []string
			add := func(q string, args []any) { out = append(out, explainPlan(t, db, q, args...)) }
			for _, kind := range []ObjectKind{"", "choir.run"} {
				for _, owner := range []string{"", "o"} {
					for _, computer := range []string{"", "c"} {
						add(listObjectsSQL(ListFilter{Kind: kind, OwnerID: owner, ComputerID: computer, Limit: 25}))
					}
				}
			}
			for _, cursor := range []int64{0, 10} {
				q, a, err := bodyPageSQL(BodyPageQuery{Kind: "choir.run", OwnerID: "o", ComputerID: "c", Limit: 25, AfterObjID: cursor})
				if err != nil {
					t.Fatal(err)
				}
				add(q, a)
			}
			add(objectsByEdgeToSQL, []any{"to", "edge", "choir.run"})
			add(countObjectsByEdgeToSQL, []any{"to", "edge", "choir.run"})
			add(snapshotFetchByIDSQL(2), []any{"a", "b"})
			add(recordsByInboxSeqSQL("inbox", 1, 10))
			add(commitmentClaimSQL("o", 25))
			add(ObjectsWitnessQuery, nil)
			add(NewestObjectHeadersSQL, []any{25})
			add(metadataListSQL("choir.run", "$.status", "ok", 25))
			add(metadataPageSQL("choir.run", "$.status", "ok", "", 25))
			return out
		}
		after := plans()
		if _, err := db.Exec(RetiredScopeIndexSQL); err != nil {
			t.Fatal(err)
		}
		if analyzed {
			if _, err := db.Exec("ANALYZE"); err != nil {
				t.Fatal(err)
			}
		}
		for i, before := range plans() {
			for _, bad := range []string{"SCAN h ", "SCAN og_objects", "TEMP B-TREE"} {
				if strings.Count(after[i], bad) > strings.Count(before, bad) {
					t.Errorf("analyzed=%v plan %d regressed:\n%s -> %s", analyzed, i, before, after[i])
				}
			}
		}
		if _, err := db.Exec("DROP INDEX " + RetiredScopeIndex); err != nil {
			t.Fatal(err)
		}
	}
}
