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
