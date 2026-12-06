package siterelay

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

// The ingress reads the real `sites` table, made by vmctl through
// internal/placement: an enrolled site is admitted by key and state, a site
// whose state changes is refused within the cache TTL, and a missing row is
// an unknown site.
func TestSQLRegistryReadsThePlacementSitesTable(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	st := placement.NewStore(db)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sites (site_id, host_key_id, class, roles, arch, backend, capacity, state, epoch, updated_at)
		VALUES ('node-a', 'ed25519:abc', 'server', 'edge,site', 'x86_64', 'firecracker', '{}', 'joining', 1, now())`); err != nil {
		t.Fatal(err)
	}
	reg := SQLRegistry{DB: db}
	got, err := reg.Lookup(ctx, "node-a")
	if err != nil || got.KeyID != "ed25519:abc" || got.State != "joining" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
	if _, err := reg.Lookup(ctx, "node-z"); !errors.Is(err, ErrUnknownSite) {
		t.Fatalf("missing row: %v", err)
	}
	// home itself: seeded active, no key on record, so no relay is admitted as it.
	if s, err := reg.Lookup(ctx, placement.DefaultHomeSiteID); err != nil || s.State != placement.SiteActive || s.KeyID != "" {
		t.Fatalf("home row = %+v, %v", s, err)
	}
	// An operator's state change reaches the door within the TTL.
	now := time.Unix(1000, 0)
	cached := &CachedRegistry{Inner: reg, TTL: 5 * time.Second, Now: func() time.Time { return now }}
	if _, err := st.SetSiteState(ctx, "node-a", 1, placement.SiteActive); err != nil {
		t.Fatal(err)
	}
	if s, _ := cached.Lookup(ctx, "node-a"); s.State != "active" {
		t.Fatalf("state = %q", s.State)
	}
	if _, err := st.SetSiteState(ctx, "node-a", 2, placement.SiteDraining); err != nil {
		t.Fatal(err)
	}
	if s, _ := cached.Lookup(ctx, "node-a"); s.State != "active" {
		t.Fatal("cache should still hold the old answer inside the TTL")
	}
	now = now.Add(6 * time.Second)
	if s, _ := cached.Lookup(ctx, "node-a"); s.State != "draining" {
		t.Fatalf("after the TTL, state = %q", s.State)
	}
}
