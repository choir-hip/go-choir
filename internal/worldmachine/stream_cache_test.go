package worldmachine

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Interpose below SQLStore so the production streaming dispatch stays intact.
type streamConnector struct {
	drv          driver.Driver
	dsn          string
	beforeCommit func() error
	commits      atomic.Int32
}

func (s *streamConnector) Driver() driver.Driver { return s.drv }
func (s *streamConnector) Connect(context.Context) (driver.Conn, error) {
	c, err := s.drv.Open(s.dsn)
	if err != nil {
		return nil, err
	}
	return &streamConn{c, s}, nil
}

type streamConn struct {
	driver.Conn
	hook *streamConnector
}

func (c *streamConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &streamTx{tx, c.hook}, nil
}

type streamTx struct {
	driver.Tx
	hook *streamConnector
}

func (tx *streamTx) Commit() error {
	if tx.hook.commits.Add(1) == 1 {
		if err := tx.hook.beforeCommit(); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Tx.Commit()
}

func TestStreamCache(t *testing.T) {
	for _, mode := range []string{"pending", "tombstone", "malformed", "commit", "missing"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			db := dbxtest.SQLite(t)
			w := objectgraph.NewSQLStore(db.Write)
			if err := w.EnsureSchema(ctx); err != nil {
				t.Fatal(err)
			}
			hook := &streamConnector{drv: db.Read.Driver(), dsn: dbx.SQLiteDSN(db.Path, dbx.SQLiteOptions{}, true)}
			r := sql.OpenDB(hook)
			defer r.Close()
			cache := NewSnapshotCache()
			scope := Scope{OwnerID: "owner", ComputerID: "computer"}
			wm := NewStoreReadWrite(objectgraph.NewSQLStore(r), w, scope, cache)
			put := func(id string) error {
				return wm.PutEntity(ctx, Entity{ID: id, Kind: EntityOther, Label: id, CreatedAt: time.Now().UTC()})
			}
			for _, id := range []string{"first", "second"} {
				if err := put(id); err != nil {
					t.Fatal(err)
				}
			}
			commitErr := errors.New("read commit failed")
			hook.beforeCommit = func() error {
				if err := put("later"); err != nil {
					return err
				}
				if mode == "commit" {
					return commitErr
				}
				if mode == "tombstone" || mode == "malformed" {
					body := []byte("{")
					if mode == "tombstone" {
						body = []byte(`{"id":"first"}`)
					}
					cache.ApplyObjects(scope, []objectgraph.Object{{OwnerID: scope.OwnerID, ComputerID: scope.ComputerID, ObjectKind: KindEntity, Tombstone: mode == "tombstone", Body: body}})
				}
				return nil
			}
			if mode == "missing" {
				if _, err := db.Write.Exec("DELETE FROM og_bodies WHERE obj_id=(SELECT obj_id FROM og_objects ORDER BY canonical_id DESC LIMIT 1)"); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := wm.SharedSnapshot(ctx)
			switch mode {
			case "missing", "commit":
				want := commitErr
				if mode == "missing" {
					want = objectgraph.ErrMissingBody
				}
				if snap != nil || !errors.Is(err, want) {
					t.Fatalf("partial result or wrong error: %v", err)
				}
				if _, ok := cache.entries[scope]; ok {
					t.Fatal("failed entry cached")
				}
				if mode == "missing" {
					return
				}
				snap, err = wm.SharedSnapshot(ctx)
				if err != nil || len(snap.Entities) != 3 || snap.Entities["later"].ID != "later" {
					t.Fatalf("retry failed: %v", err)
				}
			default:
				if err != nil || snap.Entities["later"].ID != "later" || len(snap.Entities) != 3 {
					t.Fatalf("lost concurrent write: %v", err)
				}
			}
			want := int32(2)
			if mode == "pending" {
				want = 1
			}
			if got := hook.commits.Load(); got != want {
				t.Fatalf("read commits=%d want %d", got, want)
			}
		})
	}
}
