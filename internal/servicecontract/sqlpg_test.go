package servicecontract_test

import (
	"context"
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
	// site. (When S1 wires the migration into EnsureSchema, the steps below that
	// the schema now does itself are idempotent no-ops, the hostile rows whose
	// insert the constraint now refuses are skipped, and S1 retargets the
	// precheck half of this test at the step's refusal.)
	if err := placement.NewStore(db).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}

	hostile := []string{
		"u_1:desktop", "vm-abc", "computer-1", "service-probe", "a", "a b", " x", "ſervice:x", "é" + strings.Repeat("a", 90),
		"service:x", "Service:x", "SERVICE:probe", "sErViCe:", " service:x", "x ", " ", "", "a\tb", "a\nb", "a\x01b", "a\x1fb", "a\x7fb",
		strings.Repeat("é", 49), strings.Repeat("a", 96), "ab cd",
	}
	var want []string
	for _, id := range hostile {
		if strings.ContainsRune(id, 0) {
			continue
		}
		if err := exec(`INSERT INTO placements (computer_id, site_id, epoch, state, updated_at) VALUES ($1, 'node-b', 1, 'placed', now())`, id); err != nil {
			if strings.Contains(err.Error(), "placements_kind_form") {
				continue // S1's constraint is already in the schema and refused it
			}
			t.Fatalf("insert %q: %v", id, err)
		}
		if !sc.IsComputerID(id) {
			want = append(want, id)
		}
	}
	must(sc.PlacementsKindColumnSQL)
	// Run the precheck repeatedly, deleting what it names, until it is clean:
	// the union of what it names must be exactly what IsComputerID refuses.
	var got []string
	for round := 0; round < 40; round++ {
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
		if len(batch) == 0 {
			break
		}
		got = append(got, batch...)
		for _, id := range batch {
			must(`DELETE FROM placements WHERE computer_id = $1`, id)
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("the precheck names %q but IsComputerID refuses %q", got, want)
	}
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
