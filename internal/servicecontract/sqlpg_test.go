package servicecontract_test

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

// The migration text, executed on a real PostgreSQL (the repository's own
// throwaway cluster): idempotent, the precheck names exactly the rows
// IsComputerID refuses, the constraint accepts every other computer row and the
// shapes of a service row, and refuses a mismatched pair.
func TestPrecheckAndMigrationAgainstPostgres(t *testing.T) {
	ctx := context.Background()
	db := dbxtest.Postgres(t)
	exec := func(q string, args ...any) error { _, err := db.ExecContext(ctx, q, args...); return err }
	must := func(q string, args ...any) {
		t.Helper()
		if err := exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// The REAL schema: placement.Store's own DDL, its CHECKs and its seeded home
	// site, with S1's kind step wired into EnsureSchema. The legacy state the
	// step must meet is made by taking its constraint away again.
	st := placement.NewStore(db)
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	must(`ALTER TABLE placements DROP CONSTRAINT ` + sc.PlacementsKindConstraintName)

	hostile := []string{
		"u_1:desktop", "vm-abc", "computer-1", "service-probe", "a", "a b", "\u00a0x", "ſervice:x", "é" + strings.Repeat("a", 90),
		"service:x", "Service:x", "SERVICE:probe", "sErViCe:", " service:x", "x ", " ", "", "a\tb", "a\nb", "a\x01b", "a\x1fb", "a\x7fb",
		strings.Repeat("é", 49), strings.Repeat("a", 96), "ab\u2028cd",
	}
	var want []string
	for _, id := range hostile {
		if strings.ContainsRune(id, 0) {
			continue
		}
		must(`INSERT INTO placements (computer_id, site_id, epoch, state, updated_at) VALUES ($1, 'node-b', 1, 'placed', now())`, id)
		if !sc.IsComputerID(id) {
			want = append(want, id)
		}
	}
	// EnsureSchema's step must refuse, naming at most five of the rows
	// IsComputerID refuses (the same five the precheck returns), and must
	// refuse again until every one is gone; the union it names is exactly what
	// IsComputerID refuses, and it rewrites no computer row.
	var got []string
	for round := 0; round < 40; round++ {
		serr := st.EnsureSchema(ctx)
		if serr == nil {
			break
		}
		rows, err := db.QueryContext(ctx, sc.PlacementsKindPrecheckSQL)
		if err != nil {
			t.Fatal(err)
		}
		var batch []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			batch = append(batch, id)
		}
		rows.Close()
		if len(batch) == 0 || len(batch) > 5 {
			t.Fatalf("EnsureSchema failed (%v) but the precheck names %d rows", serr, len(batch))
		}
		for _, id := range batch {
			if !strings.Contains(serr.Error(), fmt.Sprintf("%q", id)) {
				t.Errorf("the refusal does not name %q: %v", id, serr)
			}
		}
		got = append(got, batch...)
		for _, id := range batch {
			must(`DELETE FROM placements WHERE computer_id = $1`, id)
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("the schema step names %q but IsComputerID refuses %q", got, want)
	}
	var one int
	if err := db.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&one); err != nil {
		t.Fatalf("the schema step did not add the constraint once the table was clean: %v", err)
	}
	must(sc.PlacementsKindColumnSQL)
	// Now the constraint lands, twice (idempotent through the catalog read), and
	// the remaining computer rows satisfy it.
	for i := 0; i < 2; i++ {
		var one int
		err := db.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&one)
		if err == nil {
			continue // already there
		}
		must(sc.PlacementsKindConstraintSQL)
	}
	must(sc.ServiceStateTableSQL)
	must(sc.ServiceStateTableSQL)
	must(sc.PlacementsRecoveringScopeSQL)
	must(`INSERT INTO placements (computer_id, site_id, epoch, state, kind, updated_at) VALUES ('service:probe', 'node-b', 1, 'placed', 'service', now())`)
	must(`INSERT INTO placements (computer_id, site_id, epoch, state, kind, updated_at) VALUES ('service:old', 'node-b', 2, 'removed', 'service', now())`)
	must(`INSERT INTO placements (computer_id, site_id, epoch, state, kind, stuck, updated_at) VALUES ('service:mv', 'node-b', 2, 'moving', 'service', 'x@y', now())`)
	for _, bad := range []string{
		`('service:x1', 'node-b', 1, 'placed', 'computer', now())`,
		`('u2:d', 'node-b', 1, 'placed', 'service', now())`,
		`('service:Bad', 'node-b', 1, 'placed', 'service', now())`,
		"(E'service:ab\\n', 'node-b', 1, 'placed', 'service', now())",
		`('service:x5', 'node-b', 1, 'placed', 'weird', now())`,
	} {
		err := exec(`INSERT INTO placements (computer_id, site_id, epoch, state, kind, updated_at) VALUES ` + bad)
		if err == nil || !strings.Contains(err.Error(), "placements_kind_form") {
			t.Errorf("the constraint must refuse %s by name, got %v", bad, err)
		}
	}
	if err := exec(`INSERT INTO service_state (name, updated_at) VALUES ('Bad', now())`); err == nil {
		t.Error("service_state accepted a bad name")
	}
}
