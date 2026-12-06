package platform

import (
	"context"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
)

// Failure list: the platform store's bootstrap must not decide which site is
// home. On a database with no home row it creates the tables and no home row;
// on today's database it leaves the home row alone.

func TestBootstrapNeverCreatesAHomeRow(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	if err := NewStore(db, db).Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sites`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sites after the platform bootstrap = %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a', 'server', 'edge,home,site', 'active', 1, now())`); err != nil {
		t.Fatal(err)
	}
	if err := NewStore(db, db).Bootstrap(ctx); err != nil {
		t.Fatalf("a bootstrap on a database whose home is node-a: %v", err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM sites`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sites = %d %v", n, err)
	}
}
