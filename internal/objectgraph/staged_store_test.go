package objectgraph

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStagedFirstRead(t *testing.T) {
	for _, mode := range []string{"point", "missing", "delete", "list", "snapshot", "tombstone", "unchanged"} {
		t.Run(mode, func(t *testing.T) {
			ctx := WithWriter(context.Background(), WriterKernel)
			base := NewSQLStore(openTestDB(t))
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(base.EnsureSchema(ctx))
			now := time.Now().UTC()
			row := Object{CanonicalID: "obj:choir.trajectory:owner:first", ObjectKind: "choir.trajectory", OwnerID: "owner", ComputerID: "computer", VersionID: "v1", ContentHash: "sha256:v1", Body: []byte("{}"), Metadata: []byte("{}"), CreatedAt: now, UpdatedAt: now}
			if mode != "missing" {
				check(base.PutObject(ctx, row))
			}
			stage := NewStagedStore(base, base)
			switch mode {
			case "list", "snapshot":
				var rows []Object
				var err error
				if mode == "list" {
					rows, err = stage.ListObjects(ctx, ListFilter{Kind: row.ObjectKind})
				} else {
					rows, err = stage.ReadObjectSnapshotFiltered(ctx, row.OwnerID, row.ComputerID, []ObjectKind{row.ObjectKind}, nil)
				}
				check(err)
				if len(rows) != 1 || rows[0].VersionID != "v1" {
					t.Fatal("missing first observation")
				}
			default:
				_, err := stage.GetObject(ctx, row.CanonicalID)
				if mode == "missing" {
					if !errors.Is(err, ErrNotFound) {
						t.Fatal(err)
					}
				} else {
					check(err)
				}
			}
			winner := row
			winner.VersionID = "v2"
			winner.ContentHash = "sha256:v2"
			winner.Body = []byte(`{"n":2}`)
			if mode == "tombstone" {
				winner = row
				winner.Tombstone = true
			}
			if mode != "unchanged" {
				check(base.PutObject(ctx, winner))
			}
			companion := row
			companion.CanonicalID += ":companion"
			check(stage.PutObject(ctx, companion))
			if mode == "delete" {
				check(stage.DeleteObject(ctx, row.CanonicalID))
			} else {
				check(stage.PutObject(ctx, row))
			}
			err := stage.Commit(ctx, base)
			if mode == "unchanged" {
				check(err)
				_, err = base.GetObject(ensureReader(ctx), companion.CanonicalID)
				check(err)
				return
			}
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("stale commit = %v, want conflict", err)
			}
			got, err := base.GetObject(ensureReader(ctx), row.CanonicalID)
			check(err)
			if got.VersionID != winner.VersionID || got.Tombstone != winner.Tombstone {
				t.Fatal("winner overwritten")
			}
			if _, err := base.GetObject(ensureReader(ctx), companion.CanonicalID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("companion leaked: %v", err)
			}
		})
	}
}

func TestStagedEdge(t *testing.T) {
	for _, mode := range []string{"existing", "create", "update", "list", "delete", "batch", "clean", "intercept"} {
		t.Run(mode, func(t *testing.T) {
			ctx := WithWriter(context.Background(), WriterKernel)
			base := NewSQLStore(openTestDB(t))
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(base.EnsureSchema(ctx))
			edge := Edge{EdgeID: "e", FromID: "from", ToID: "to", Kind: "run_agent", Metadata: []byte("{}"), CreatedAt: time.Now().UTC()}
			if mode != "create" {
				check(base.PutEdge(ctx, edge))
			}
			stage := NewStagedStore(base, base)
			winner := edge
			winner.Metadata = []byte(`{"new":true}`)
			if mode == "list" {
				rows, err := stage.ListEdges(ctx, EdgeFilter{FromID: "from"})
				check(err)
				if len(rows) != 1 {
					t.Fatal("missing edge")
				}
				rows[0].Metadata[0] = '!'
				check(base.PutEdge(ctx, winner))
			}
			proposed := edge
			proposed.ToID = "changed"
			switch mode {
			case "create", "existing":
				check(stage.InsertEdgeIfAbsent(ctx, proposed))
			case "batch":
				check(stage.PutBatch(ctx, Batch{Edges: []Edge{proposed}}))
			default:
				check(stage.PutEdge(ctx, proposed))
			}
			companion := edge
			companion.EdgeID = "side"
			check(stage.PutEdge(ctx, companion))
			switch mode {
			case "existing", "clean", "list":
			case "intercept":
				base.SetMutationInterceptor(func(context.Context, []Object, []Edge) error { t.Fatal("unconditional projection"); return nil })
				if err := stage.Commit(ctx, base); err == nil {
					t.Fatal("missing refusal")
				}
				return
			default:
				if mode == "delete" {
					winner = edge
					winner.Tombstone = true
				}
				check(base.PutEdge(ctx, winner))
			}
			err := stage.Commit(ctx, base)
			success := mode == "existing" || mode == "clean"
			if success {
				check(err)
			} else if !errors.Is(err, ErrConflict) {
				t.Fatalf("stale edge commit %v", err)
			}
			rows, err := base.ListEdges(ctx, EdgeFilter{FromID: "from"})
			check(err)
			if success {
				if len(rows) != 2 {
					t.Fatal("companion missing")
				}
			} else if len(rows) != 1 {
				t.Fatal("companion leaked")
			}
			for _, got := range rows {
				if got.EdgeID == "e" {
					if mode == "existing" {
						winner = edge
					} else if mode == "clean" {
						winner = proposed
					}
					if got.ToID != winner.ToID || got.Tombstone != winner.Tombstone || string(got.Metadata) != string(winner.Metadata) {
						t.Fatalf("wrong edge %+v", got)
					}
				}
			}
		})
	}
}

// Refuse changed explicit versions and purged no-op insert dependencies.
// No companion write may escape the conflict.
func TestStagedDecision(t *testing.T) {
	for _, mode := range []string{"explicit", "object", "edge", "overlay"} {
		t.Run(mode, func(t *testing.T) {
			ctx := WithWriter(context.Background(), WriterKernel)
			base := NewSQLStore(openTestDB(t))
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(base.EnsureSchema(ctx))
			now := time.Now().UTC()
			row := Object{CanonicalID: "obj:choir.trajectory:owner:first", ObjectKind: "choir.trajectory", OwnerID: "owner", ComputerID: "computer", ContentHash: "sha256:v1", Body: []byte("{}"), Metadata: []byte("{}"), CreatedAt: now, UpdatedAt: now}
			check(base.PutObject(ctx, row))
			stage := NewStagedStore(base, base)
			side := row
			side.CanonicalID = "obj:choir.trajectory:owner:side"
			check(stage.PutObject(ctx, side))
			switch mode {
			case "object":
				inserted, err := stage.InsertObjectIfAbsent(ctx, row)
				check(err)
				if inserted {
					t.Fatal("unexpected insert")
				}
				_, err = base.db.ExecContext(ctx, "DELETE FROM og_objects WHERE canonical_id = ?", row.CanonicalID)
				check(err)
			case "edge":
				edge := Edge{EdgeID: "e", FromID: "from", ToID: "to", Kind: "run_agent", Metadata: []byte("{}"), CreatedAt: now}
				check(base.PutEdge(ctx, edge))
				check(stage.InsertEdgeIfAbsent(ctx, edge))
				_, err := base.db.ExecContext(ctx, "DELETE FROM og_edges WHERE edge_id = ?", edge.EdgeID)
				check(err)
			default:
				_, err := stage.GetObject(ctx, row.CanonicalID)
				check(err)
				row.VersionID = "v2"
				if mode == "overlay" {
					check(stage.PutObject(ctx, row))
				} else {
					check(base.PutObject(ctx, row))
				}
				err = stage.PutBatchConditional(ctx, []ObjectCondition{{CanonicalID: row.CanonicalID, Exists: true, ExpectedVersionID: "v2"}}, Batch{})
				if mode == "explicit" && errors.Is(err, ErrConflict) {
					return
				}
				check(err)
				if mode == "overlay" {
					check(stage.Commit(ctx, base))
					return
				}
				row.VersionID = "v3"
				check(base.PutObject(ctx, row))
			}
			if err := stage.Commit(ctx, base); !errors.Is(err, ErrConflict) {
				t.Fatalf("commit = %v, want conflict", err)
			}
			if _, err := base.GetObject(ensureReader(ctx), side.CanonicalID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("companion leaked: %v", err)
			}
		})
	}
}

// The first conflict must be stable even if the insert order is reversed.
func TestStagedSkippedEdgeConflictOrder(t *testing.T) {
	ctx := WithWriter(context.Background(), WriterKernel)
	base := NewSQLStore(openTestDB(t))
	if err := base.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	stage := NewStagedStore(base, base)
	for _, id := range []string{"z", "y", "x", "w", "v", "u", "t", "s", "a"} {
		e := Edge{EdgeID: id, FromID: "from", ToID: "to", Kind: "run_agent", Metadata: []byte("{}"), CreatedAt: time.Now().UTC()}
		if err := base.PutEdge(ctx, e); err != nil {
			t.Fatal(err)
		}
		if err := stage.InsertEdgeIfAbsent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := base.db.ExecContext(ctx, "DELETE FROM og_edges"); err != nil {
		t.Fatal(err)
	}
	err := stage.Commit(ctx, base)
	if !errors.Is(err, ErrConflict) || err.Error() != ErrConflict.Error()+": edge a changed" {
		t.Fatalf("first conflict = %v, want edge a", err)
	}
}

func TestStagedRejectedBatchLeavesNoPredicates(t *testing.T) {
	ctx := WithWriter(context.Background(), WriterKernel)
	base := NewSQLStore(openTestDB(t))
	if err := base.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStagedStore(base, base)
	edge := Edge{EdgeID: "e", FromID: "from", ToID: "to", Kind: "run_agent", Metadata: []byte("{}"), CreatedAt: time.Now().UTC()}
	err := s.PutBatchConditional(ctx, []ObjectCondition{{CanonicalID: "a"}, {CanonicalID: "b", Exists: true}}, Batch{Edges: []Edge{edge}})
	if !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if len(s.conditions)+len(s.conditionOrder)+len(s.edgeBase)+len(s.observed) != 0 {
		t.Fatal("rejected batch leaked observations")
	}
}

func TestStagedProjectionRefusesEdgeChecks(t *testing.T) {
	ctx := WithWriter(context.Background(), WriterKernel)
	base := NewSQLStore(openTestDB(t))
	if err := base.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStagedStore(base, base)
	if err := s.PutEdge(ctx, Edge{EdgeID: "e", FromID: "from", ToID: "to", Kind: "run_agent", Metadata: []byte("{}"), CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	base.SetMutationInterceptor(func(context.Context, []Object, []Edge) error { t.Fatal("forwarded unchecked edge"); return nil })
	if err := s.Commit(ctx, base); err == nil {
		t.Fatal("accepted unsupported edge check")
	}
}
