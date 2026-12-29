package platform

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Failure list for PostgreSQL template cloning (written before the code):
//   - CREATE DATABASE ... TEMPLATE refuses a template with open connections;
//     the builder must close every pool to the template and serialize clones.
//   - The template must not capture rows written by first open (for example
//     placement.NewStore's node-b home row with now()) or in-memory retrieval
//     flags; each clone must be row-free schema and get fresh home seeding and
//     retrieval-live flags equal to a real MigrateRetrieval cold open.
//   - Templates must be dropped at process exit (including external
//     CHOIR_TEST_PG_DSN) and names must be per-process so packages and
//     worktrees cannot collide.
//   - Tests creating fresh databases or exercising full migrations/bootstrap
//     stay on real dbxtest.PostgresDSN/Postgres paths, and at least one real
//     full-migration test remains.
//   - Clone schema and runtime state must equal a cold open's; a test compares
//     both databases and retrieval flags against a fresh full-migration open.

type platformTemplateSet struct {
	once  sync.Once
	err   error
	admin string
	// control and graph are the template database names.
	control string
	graph   string
	// cloneMu serializes CREATE DATABASE ... TEMPLATE so two tests never read
	// the template concurrently.
	cloneMu sync.Mutex
}

var platformTemplates platformTemplateSet

// openPlatformStoreFullMigration is the real cold-open path: two fresh
// databases, the platform Bootstrap, placement schema and retrieval
// migration. seedHome=true runs the test constructor's node-b seed (the old
// openTestPlatformStore behavior); false builds a row-free template.
func openPlatformStoreFullMigration(ctx context.Context, controlDSN, graphDSN string, seedHome bool) (*Store, error) {
	control, err := dbx.OpenPostgres(controlDSN, dbx.PGOptions{})
	if err != nil {
		return nil, fmt.Errorf("open control: %w", err)
	}
	graph, err := dbx.OpenPostgres(graphDSN, dbx.PGOptions{})
	if err != nil {
		_ = control.Close()
		return nil, fmt.Errorf("open graph: %w", err)
	}
	s := NewStore(control, graph)
	if err := s.Bootstrap(ctx); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	if seedHome {
		if err := placement.NewStore(control).EnsureSchema(ctx); err != nil {
			_ = s.Close()
			return nil, fmt.Errorf("seed today's home: %w", err)
		}
	} else {
		// Bootstrap already ensured the placement schema with the control
		// constructor; run it again without the test-only home seed so the
		// template stays row-free.
		if err := placement.NewControlStore(control).EnsureSchema(ctx); err != nil {
			_ = s.Close()
			return nil, fmt.Errorf("placement schema: %w", err)
		}
	}
	if err := s.MigrateRetrieval(ctx); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("migrate retrieval: %w", err)
	}
	return s, nil
}

func platformRandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// platformDSNWithDatabase rewrites the database name in a libpq URL or
// key=value DSN, as dbxtest.withDatabase does for its own clones.
func platformDSNWithDatabase(dsn, name string) string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err == nil {
			u.Path = "/" + name
			return u.String()
		}
	}
	fields := strings.Fields(dsn)
	kept := fields[:0]
	for _, f := range fields {
		if !strings.HasPrefix(f, "dbname=") {
			kept = append(kept, f)
		}
	}
	return strings.Join(append(kept, "dbname="+name), " ")
}

func verifyRowFreePlatformTemplate(ctx context.Context, db *sql.DB) error {
	tables, err := dbx.Tables(ctx, db, dbx.Postgres)
	if err != nil {
		return fmt.Errorf("list template tables: %w", err)
	}
	for _, table := range tables {
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+strings.ReplaceAll(table, `"`, `""`)+`"`).Scan(&n); err != nil {
			return fmt.Errorf("count template table %s: %w", table, err)
		}
		if n != 0 {
			return fmt.Errorf("template table %s has %d rows from migration; clones would share them", table, n)
		}
	}
	return nil
}

// platformAdminDSN is the connection that may create databases: the server a
// caller named, else the throwaway cluster's maintenance database. It is read
// from a test database's DSN so that dbxtest, which the deploy classifier
// counts as product code, needs no change.
func platformAdminDSN(t testing.TB) string {
	t.Helper()
	if dsn := strings.TrimSpace(os.Getenv("CHOIR_TEST_PG_DSN")); dsn != "" {
		return dsn
	}
	return platformDSNWithDatabase(dbxtest.PostgresDSN(t), "postgres")
}

func ensurePlatformTemplates(t testing.TB) {
	t.Helper()
	platformTemplates.once.Do(func() {
		admin := platformAdminDSN(t)
		platformTemplates.admin = admin
		platformTemplates.err = buildPlatformTemplates(admin)
	})
	if platformTemplates.err != nil {
		t.Fatalf("platform templates: %v", platformTemplates.err)
	}
}

func buildPlatformTemplates(admin string) error {
	ctx := context.Background()
	adminDB, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 2})
	if err != nil {
		return fmt.Errorf("open admin: %w", err)
	}
	defer adminDB.Close()

	suffix := fmt.Sprintf("%d_%s", os.Getpid(), platformRandomHex(4))
	controlTpl := "choir_tpl_ctrl_" + suffix
	graphTpl := "choir_tpl_graph_" + suffix
	scratchControl := "choir_scratch_ctrl_" + suffix
	scratchGraph := "choir_scratch_graph_" + suffix

	var created []string
	createDB := func(name string) error {
		if _, err := adminDB.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
			return err
		}
		created = append(created, name)
		return nil
	}
	dropDB := func(name string) error {
		_, err := adminDB.ExecContext(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		return err
	}
	fail := func(err error) error {
		for i := len(created) - 1; i >= 0; i-- {
			_ = dropDB(created[i])
		}
		return err
	}
	for _, name := range []string{scratchControl, scratchGraph, controlTpl, graphTpl} {
		if err := createDB(name); err != nil {
			return fail(fmt.Errorf("create %s: %w", name, err))
		}
	}

	// Build the control template with the graph side on the scratch database.
	s, err := openPlatformStoreFullMigration(ctx, platformDSNWithDatabase(admin, controlTpl), platformDSNWithDatabase(admin, scratchGraph), false)
	if err != nil {
		return fail(fmt.Errorf("build control template: %w", err))
	}
	if err := s.Close(); err != nil {
		return fail(fmt.Errorf("close control template: %w", err))
	}
	// Build the graph template with the control side on the scratch database.
	s, err = openPlatformStoreFullMigration(ctx, platformDSNWithDatabase(admin, scratchControl), platformDSNWithDatabase(admin, graphTpl), false)
	if err != nil {
		return fail(fmt.Errorf("build graph template: %w", err))
	}
	if err := s.Close(); err != nil {
		return fail(fmt.Errorf("close graph template: %w", err))
	}
	// Verify both templates are row-free before any clone reads them.
	for _, name := range []string{controlTpl, graphTpl} {
		db, err := dbx.OpenPostgres(platformDSNWithDatabase(admin, name), dbx.PGOptions{MaxOpenConns: 1})
		if err != nil {
			return fail(fmt.Errorf("open template %s for verification: %w", name, err))
		}
		err = verifyRowFreePlatformTemplate(ctx, db)
		_ = db.Close()
		if err != nil {
			return fail(fmt.Errorf("template %s: %w", name, err))
		}
	}
	// Drop the scratch databases; templates stay until process exit.
	for _, name := range []string{scratchControl, scratchGraph} {
		if err := dropDB(name); err != nil {
			return fail(fmt.Errorf("drop scratch %s: %w", name, err))
		}
	}
	platformTemplates.control = controlTpl
	platformTemplates.graph = graphTpl
	return nil
}

// clonePlatformTemplates creates a fresh control and graph database from the
// process templates. The template connections are closed by
// buildPlatformTemplates before cloning starts.
func clonePlatformTemplates(t testing.TB) (string, string) {
	t.Helper()
	ensurePlatformTemplates(t)
	admin := platformTemplates.admin
	platformTemplates.cloneMu.Lock()
	defer platformTemplates.cloneMu.Unlock()
	controlName := "t_c_" + platformRandomHex(8)
	graphName := "t_g_" + platformRandomHex(8)
	adminDB, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 2})
	if err != nil {
		t.Fatalf("open admin for clone: %v", err)
	}
	drop := func(name string) {
		_, _ = adminDB.Exec(`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`)
	}
	if _, err := adminDB.Exec(`CREATE DATABASE ` + controlName + ` TEMPLATE ` + platformTemplates.control); err != nil {
		_ = adminDB.Close()
		t.Fatalf("clone control template: %v", err)
	}
	if _, err := adminDB.Exec(`CREATE DATABASE ` + graphName + ` TEMPLATE ` + platformTemplates.graph); err != nil {
		drop(controlName)
		_ = adminDB.Close()
		t.Fatalf("clone graph template: %v", err)
	}
	if err := adminDB.Close(); err != nil {
		// The databases exist; cleanup below still tracks them.
		_ = err
	}
	t.Cleanup(func() {
		db, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 1})
		if err != nil {
			return
		}
		defer db.Close()
		_, _ = db.Exec(`DROP DATABASE IF EXISTS ` + controlName + ` WITH (FORCE)`)
		_, _ = db.Exec(`DROP DATABASE IF EXISTS ` + graphName + ` WITH (FORCE)`)
	})
	return platformDSNWithDatabase(admin, controlName), platformDSNWithDatabase(admin, graphName)
}

// markPlatformTemplateRetrievalLive sets the in-memory retrieval state and
// baseline side effects that MigrateRetrieval reaches on an empty, fully
// migrated database. The template clone already has every retrieval table
// and index, so this is the cheap equivalent of the setup MigrateRetrieval
// used to perform in every test: it records the one "checked" reconcile
// shape and leaves the term table vacuumed/analyzed as the migration's
// covering-index build did.
func markPlatformTemplateRetrievalLive(ctx context.Context, s *Store) {
	s.retrievalState.lookupKeysReady.Store(true)
	s.retrievalState.lookupKeyLive.Store(true)
	for _, k := range metadataLookupKeys {
		if primary, _ := lookupKeyField(k.Kind); k.Field != primary {
			s.setFieldLookupLive(k.Kind, k.Field)
		}
	}
	s.retrievalState.captureIndexReady.Store(true)
	s.retrievalState.captureResolutionReady.Store(true)
	s.retrievalState.captureReadinessReady.Store(true)
	s.retrievalState.embeddingUsageReady.Store(true)
	s.retrievalState.captureIndexComplete.Store(true)
	done := s.retrievalTimer(retrievalCaptureIndexSync)
	done("checked", 0, nil)
	if _, err := s.corpus().ExecContext(ctx, `VACUUM (ANALYZE) `+captureTermsTable); err != nil {
		log.Printf("corpusd retrieval migrate vacuum table=%s err=%v (autovacuum will do it)", captureTermsTable, err)
	}
}

// cleanupPlatformTemplates drops this process's template databases. Called
// from TestMain after the tests (a local throwaway cluster is removed by its
// watchdog; an external CHOIR_TEST_PG_DSN needs these explicit drops).
func cleanupPlatformTemplates() {
	platformTemplates.cloneMu.Lock()
	defer platformTemplates.cloneMu.Unlock()
	admin, control, graph := platformTemplates.admin, platformTemplates.control, platformTemplates.graph
	if admin == "" || control == "" || graph == "" {
		return
	}
	db, err := dbx.OpenPostgres(admin, dbx.PGOptions{MaxOpenConns: 1})
	if err != nil {
		return
	}
	defer db.Close()
	_, _ = db.Exec(`DROP DATABASE IF EXISTS ` + control + ` WITH (FORCE)`)
	_, _ = db.Exec(`DROP DATABASE IF EXISTS ` + graph + ` WITH (FORCE)`)
	platformTemplates.admin = ""
	platformTemplates.control = ""
	platformTemplates.graph = ""
}

// TestPlatformTemplateClonesAreIsolated proves two fixtures get private
// control and graph databases and that a write in one clone is invisible to
// the other.
func TestPlatformTemplateClonesAreIsolated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _ := openTestPlatformStore(t)
	b, _ := openTestPlatformStore(t)

	if _, err := a.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a', 'server', 'site', 'active', 1, now())`); err != nil {
		t.Fatalf("insert site in A: %v", err)
	}
	if _, err := a.corpus().ExecContext(ctx, `INSERT INTO platform_texture_documents (doc_id, owner_id, title, created_at, updated_at) VALUES ('doc-a', 'owner-a', 'title', now(), now())`); err != nil {
		t.Fatalf("insert document in A: %v", err)
	}
	var n int
	if err := b.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE site_id = 'node-a'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("clone B saw clone A's control row: n=%d err=%v", n, err)
	}
	if err := b.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM platform_texture_documents WHERE doc_id = 'doc-a'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("clone B saw clone A's graph row: n=%d err=%v", n, err)
	}
	// Both clones still have their own seeded home row.
	for name, s := range map[string]*Store{"A": a, "B": b} {
		var homes int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE roles LIKE '%home%'`).Scan(&homes); err != nil || homes != 1 {
			t.Fatalf("clone %s home rows = %d err=%v, want 1", name, homes, err)
		}
	}
}

// TestPlatformTemplateSchemaEqualsColdOpen compares a template clone against
// a real full-migration open on fresh databases: catalog (tables, columns,
// indexes, constraints, triggers, sequences), retrieval-live flags and the
// seeded home row must match on both control and graph.
func TestPlatformTemplateSchemaEqualsColdOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cold, err := openPlatformStoreFullMigration(ctx, dbxtest.PostgresDSN(t), dbxtest.PostgresDSN(t), true)
	if err != nil {
		t.Fatalf("cold open: %v", err)
	}
	defer func() { _ = cold.Close() }()
	clone, _ := openTestPlatformStore(t)

	for _, pair := range []struct {
		name        string
		cold, clone *sql.DB
	}{
		{"control", cold.db, clone.db},
		{"graph", cold.corpus(), clone.corpus()},
	} {
		coldFP := platformSchemaFingerprint(t, pair.cold)
		cloneFP := platformSchemaFingerprint(t, pair.clone)
		if len(coldFP) == 0 || strings.Join(coldFP, "\n") != strings.Join(cloneFP, "\n") {
			t.Fatalf("%s schema differs from cold open\ncold:\n%s\nclone:\n%s", pair.name, strings.Join(coldFP, "\n"), strings.Join(cloneFP, "\n"))
		}
	}
	coldFlags := platformRetrievalFlags(cold)
	cloneFlags := platformRetrievalFlags(clone)
	if coldFlags != cloneFlags {
		t.Fatalf("retrieval flags differ: cold=%s clone=%s", coldFlags, cloneFlags)
	}
	if want := "{captureIndexComplete captureIndexReady captureResolutionReady lookupKeyLive lookupKeysReady}"; coldFlags != want {
		t.Fatalf("cold retrieval flags = %s, want %s", coldFlags, want)
	}
	coldShapes := cold.RetrievalSnapshot().Ops[retrievalCaptureIndexSync].Shapes
	cloneShapes := clone.RetrievalSnapshot().Ops[retrievalCaptureIndexSync].Shapes
	if coldShapes["checked"] != cloneShapes["checked"] || coldShapes["checked"] == 0 {
		t.Fatalf("baseline reconcile shapes differ: cold=%v clone=%v", coldShapes, cloneShapes)
	}
	for name, s := range map[string]*Store{"cold": cold, "clone": clone} {
		var siteID, roles string
		var epoch int
		if err := s.db.QueryRowContext(ctx, `SELECT site_id, roles, epoch FROM sites WHERE roles LIKE '%home%'`).Scan(&siteID, &roles, &epoch); err != nil {
			t.Fatalf("%s home row: %v", name, err)
		}
		if siteID != placement.DefaultHomeSiteID || epoch != 1 || !strings.Contains(roles, "home") {
			t.Fatalf("%s home row = site %q roles %q epoch %d", name, siteID, roles, epoch)
		}
	}
}

// TestPlatformColdOpenStillRunsMigrations keeps a real full-migration open on
// fresh PostgreSQL databases and checks the migration's tables and indexes.
func TestPlatformColdOpenStillRunsMigrations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := openPlatformStoreFullMigration(ctx, dbxtest.PostgresDSN(t), dbxtest.PostgresDSN(t), true)
	if err != nil {
		t.Fatalf("cold open: %v", err)
	}
	defer func() { _ = s.Close() }()
	for _, table := range []string{"sites", "computer_event_append_receipts"} {
		var ok bool
		if err := s.db.QueryRowContext(ctx, `SELECT to_regclass(?) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Fatalf("control table %s present=%v err=%v", table, ok, err)
		}
	}
	for _, table := range []string{"og_objects", "og_lookup_keys", "og_lookup_field_keys", "proj_capture_index", "platform_texture_documents"} {
		var ok bool
		if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass(?) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Fatalf("graph table %s present=%v err=%v", table, ok, err)
		}
	}
	for _, index := range []string{idxObjectsKindOwnerComputerUpdated, idxEdgesToKind, "idx_og_lookup_keys_object", "idx_og_lookup_field_keys_object"} {
		ok, err := dbx.IndexExists(ctx, s.corpus(), dbx.Postgres, index)
		if err != nil || !ok {
			t.Fatalf("graph migration index %s present=%v err=%v", index, ok, err)
		}
	}
	if got := platformRetrievalFlags(s); got != "{captureIndexComplete captureIndexReady captureResolutionReady lookupKeyLive lookupKeysReady}" {
		t.Fatalf("cold retrieval flags = %s", got)
	}
}

func platformRetrievalFlags(s *Store) string {
	var flags []string
	for _, f := range []struct {
		name string
		on   bool
	}{
		{"lookupKeysReady", s.retrievalState.lookupKeysReady.Load()},
		{"lookupKeyLive", s.retrievalState.lookupKeyLive.Load()},
		{"captureIndexReady", s.retrievalState.captureIndexReady.Load()},
		{"captureResolutionReady", s.retrievalState.captureResolutionReady.Load()},
		{"captureIndexComplete", s.retrievalState.captureIndexComplete.Load()},
	} {
		if f.on {
			flags = append(flags, f.name)
		}
	}
	sort.Strings(flags)
	return "{" + strings.Join(flags, " ") + "}"
}

func platformSchemaFingerprint(t *testing.T, db *sql.DB) []string {
	t.Helper()
	queries := []string{
		`SELECT 'table|' || table_name || '|' || table_type FROM information_schema.tables WHERE table_schema = current_schema()`,
		`SELECT 'column|' || table_name || '|' || ordinal_position || '|' || column_name || '|' || data_type || '|' || is_nullable || '|' || COALESCE(column_default, '') || '|' || COALESCE(character_maximum_length::text, '') || '|' || COALESCE(numeric_precision::text, '') || '|' || COALESCE(numeric_scale::text, '') FROM information_schema.columns WHERE table_schema = current_schema()`,
		`SELECT 'index|' || tablename || '|' || indexname || '|' || indexdef FROM pg_indexes WHERE schemaname = current_schema()`,
		`SELECT 'constraint|' || c.relname || '|' || con.conname || '|' || pg_get_constraintdef(con.oid) FROM pg_constraint con JOIN pg_class c ON c.oid = con.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema()`,
		`SELECT 'trigger|' || event_object_table || '|' || trigger_name || '|' || action_statement FROM information_schema.triggers WHERE trigger_schema = current_schema()`,
		`SELECT 'sequence|' || sequence_name FROM information_schema.sequences WHERE sequence_schema = current_schema()`,
		`SELECT 'view|' || table_name || '|' || view_definition FROM information_schema.views WHERE table_schema = current_schema()`,
	}
	var out []string
	for _, q := range queries {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatalf("schema fingerprint query: %v", err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				_ = rows.Close()
				t.Fatalf("scan schema fingerprint: %v", err)
			}
			out = append(out, line)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("schema fingerprint rows: %v", err)
		}
		_ = rows.Close()
	}
	sort.Strings(out)
	return out
}
