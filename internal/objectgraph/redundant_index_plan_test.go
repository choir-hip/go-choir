package objectgraph

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Failure list for removing redundant idx_og_objects_kind_owner_computer,
// written before the production code change:
//  1. EnsureSchema / ObjectIndexDDL still creates idx_og_objects_kind_owner_computer
//     or drops one of the 4 required full-table indexes (updated, kind_id,
//     owner_computer_kind, kind_owner_updated).
//  2. ObjectsByKindOwnerComputerPageSQL loses its zero-sort keyset index range
//     plan (falls back to idx_og_objects_kind_id + TEMP B-TREE sort or full scan)
//     either before or after ANALYZE on a multi-owner, multi-computer, multi-kind DB.
//  3. ReadObjectSnapshot, ReadObjectSnapshotFiltered (all kinds and filtered
//     kinds), bodyPageSQL, or ListObjects(owner/computer) regress to table scans
//     or lose idx_og_objects_owner_computer_kind.
//  4. Kind+owner queries (ListObjectsByKindOwnerWhere, ownerBodySinceSQL,
//     jsonBodyFieldsFromSQL, KindUsage, ListObjects(kind, owner)) regress off
//     idx_og_objects_kind_owner_updated or add a temp sort on updated_at.
//  5. Kind-only queries (ListObjectsPage, KindMetadataPageSQL, ObjectKindExistsSQL)
//     regress off idx_og_objects_kind_id, or NewestObjectHeadersSQL regresses off
//     idx_og_objects_updated.

func seedMultiTenantPlanStore(t *testing.T) (*sql.DB, *SQLStore) {
	t.Helper()
	t.Cleanup(SetModeForTest(WriterGateObserve))
	db, st := openSplitStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	owners := []string{"owner-a", "owner-b", "owner-c"}
	computers := []string{"", "comp-1", "comp-2"}
	kinds := []ObjectKind{"choir.run", "choir.texture_revision", "choir.source_entity", "choir.worker_update"}
	var batch Batch
	idx := 0
	for _, owner := range owners {
		for _, comp := range computers {
			for _, kind := range kinds {
				for i := 0; i < 8; i++ {
					idx++
					id := fmt.Sprintf("obj:%s:%s:%s:%04d", kind, owner, comp, (idx*17)%1000)
					at := base.Add(time.Duration(idx) * time.Second)
					batch.Objects = append(batch.Objects, Object{
						CanonicalID: id,
						ObjectKind:  kind,
						OwnerID:     owner,
						ComputerID:  comp,
						VersionID:   "v1",
						ContentHash: fmt.Sprintf("h-%04d", idx),
						Body:        []byte(fmt.Sprintf(`{"id":"%s","status":"ok"}`, id)),
						Metadata:    []byte(fmt.Sprintf(`{"seq":%d}`, idx)),
						CreatedAt:   at,
						UpdatedAt:   at,
					})
				}
			}
		}
	}
	if err := st.PutBatch(ctx, batch); err != nil {
		t.Fatalf("seed multi-tenant batch: %v", err)
	}
	return db, st
}

func TestObjectIndexDDLOmitsRedundantKindOwnerComputerAndPreservesRequiredIndexes(t *testing.T) {
	db, _ := openSplitStore(t)
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'og_objects'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, redundant := range RedundantObjectIndexes() {
		if have[redundant] {
			t.Fatalf("F1: redundant index %q was created by EnsureSchema", redundant)
		}
	}
	if !strings.Contains(strings.Join(RedundantObjectIndexes(), ","), "idx_og_objects_kind_owner_computer") {
		t.Fatalf("RedundantObjectIndexes() = %v, want idx_og_objects_kind_owner_computer", RedundantObjectIndexes())
	}
	for _, required := range []string{
		"idx_og_objects_updated",
		"idx_og_objects_kind_id",
		"idx_og_objects_owner_computer_kind",
		"idx_og_objects_kind_owner_updated",
	} {
		if !have[required] {
			t.Fatalf("F1: required index %q missing from og_objects", required)
		}
	}
}

func TestAllObjectQueriesPreserveIndexedPlansWithoutKindOwnerComputerIndex(t *testing.T) {
	db, _ := seedMultiTenantPlanStore(t)
	ownerBodyQ, ownerBodyArgs, err := ownerBodySinceSQL("choir.worker_update", "owner-a", []JSONFieldMatch{{JSONPath: "$.status", Value: "ok"}}, time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), 25)
	if err != nil {
		t.Fatal(err)
	}
	headQ, headArgs := headersByKindOwnerSQL("choir.run", "owner-a", 25)
	bodyPageQ, bodyPageArgs, err := bodyPageSQL(BodyPageQuery{
		Kind: "choir.worker_update", OwnerID: "owner-a", ComputerID: "comp-1", Limit: 25,
	})
	if err != nil {
		t.Fatal(err)
	}

	type planCase struct {
		name      string
		wantIndex string
		noSort    bool
		query     string
		args      []any
	}
	cases := []planCase{
		{
			name:      "scope page (kind+owner+computer+canonical_id cursor)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    true,
			query:     ObjectsByKindOwnerComputerPageSQL,
			args:      []any{"choir.run", "owner-a", "comp-1", "", 50},
		},
		{
			name:      "scope page legacy empty computer",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    true,
			query:     ObjectsByKindOwnerComputerPageSQL,
			args:      []any{"choir.run", "owner-a", "", "", 50},
		},
		{
			name:      "snapshot all kinds (owner+computer)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    false,
			query:     snapshotHeadersSQL(0),
			args:      []any{"owner-a", "comp-1"},
		},
		{
			name:      "snapshot filtered 1 kind (owner+computer+kind)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    true,
			query:     snapshotHeadersSQL(1),
			args:      []any{"owner-a", "comp-1", "choir.run"},
		},
		{
			name:      "snapshot filtered 2 kinds (owner+computer+kind IN)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    false,
			query:     snapshotHeadersSQL(2),
			args:      []any{"owner-a", "comp-1", "choir.run", "choir.worker_update"},
		},
		{
			name:      "body page (kind+owner+computer)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    false,
			query:     bodyPageQ,
			args:      bodyPageArgs,
		},
		{
			name:      "list objects kind+owner+computer",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     objectSelectSQL + ` WHERE 1=1 AND h.object_kind = ? AND h.owner_id = ? AND h.computer_id = ? ORDER BY h.updated_at DESC LIMIT ?`,
			args:      []any{"choir.run", "owner-a", "comp-1", 25},
		},
		{
			name:      "list objects owner+computer (no kind)",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    false,
			query:     objectSelectSQL + ` WHERE 1=1 AND h.owner_id = ? AND h.computer_id = ? ORDER BY h.updated_at DESC LIMIT ?`,
			args:      []any{"owner-a", "comp-1", 25},
		},
		{
			name:      "list objects owner only",
			wantIndex: "idx_og_objects_owner_computer_kind",
			noSort:    false,
			query:     objectSelectSQL + ` WHERE 1=1 AND h.owner_id = ? ORDER BY h.updated_at DESC LIMIT ?`,
			args:      []any{"owner-a", 25},
		},
		{
			name:      "list objects kind+owner (no computer)",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     objectSelectSQL + ` WHERE 1=1 AND h.object_kind = ? AND h.owner_id = ? ORDER BY h.updated_at DESC LIMIT ?`,
			args:      []any{"choir.run", "owner-a", 25},
		},
		{
			name:      "kind owner where",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     headQ,
			args:      headArgs,
		},
		{
			name:      "owner and body since",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     ownerBodyQ,
			args:      ownerBodyArgs,
		},
		{
			name:      "json body fields by kind owner",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     `SELECT h.canonical_id, h.computer_id, ` + jsonTextSQL(bodyTextSQL, `?`) + jsonBodyFieldsFromSQL,
			args:      []any{"$.status", "$.status", "choir.worker_update", "owner-a", 25},
		},
		{
			name:      "kind usage (kind+owner)",
			wantIndex: "idx_og_objects_kind_owner_updated",
			noSort:    true,
			query:     `SELECT COUNT(*), COALESCE(SUM(LENGTH(b.body)), 0) FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = ? AND h.owner_id = ? AND h.tombstone = 0`,
			args:      []any{"choir.run", "owner-a"},
		},
		{
			name:      "list objects page (kind only)",
			wantIndex: "idx_og_objects_kind_id",
			noSort:    true,
			query:     objectsPageSQL,
			args:      []any{"choir.run", "", 25},
		},
		{
			name:      "kind metadata page",
			wantIndex: "idx_og_objects_kind_id",
			noSort:    true,
			query:     KindMetadataPageSQL,
			args:      []any{"choir.run", "", 25},
		},
		{
			name:      "newest object headers (updated_at only)",
			wantIndex: "idx_og_objects_updated",
			noSort:    true,
			query:     NewestObjectHeadersSQL,
			args:      []any{25},
		},
	}

	for _, phase := range []string{"before-analyze", "after-analyze"} {
		if phase == "after-analyze" {
			if _, err := db.Exec(`ANALYZE`); err != nil {
				t.Fatalf("ANALYZE: %v", err)
			}
		}
		for _, tc := range cases {
			t.Run(phase+"/"+tc.name, func(t *testing.T) {
				plan := explainPlan(t, db, tc.query, tc.args...)
				assertIndexedPlan(t, plan, tc.wantIndex, tc.noSort)
				if strings.Contains(plan, "idx_og_objects_kind_owner_computer") {
					t.Fatalf("plan unexpectedly referenced dropped index:\n%s", plan)
				}
			})
		}
	}
}
