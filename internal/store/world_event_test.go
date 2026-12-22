package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	sqlite "modernc.org/sqlite"
)

// Failure modes of reading one capture's event membership by its primary key
// instead of scanning every choir.event_membership object's $.capture_id
// metadata (the scan held the paper's router guard for minutes):
//  1. existing membership found, including whitespace-trimmed arguments;
//  2. another owner, computer or capture's membership is returned;
//  3. missing/empty arguments error instead of reading absent;
//  4. a tombstoned membership reads as present;
//  5. the read still scans event memberships by metadata;
//  6. the custodian read check is lost (wrong/undeclared readers pass).

// querySpyRecorder records SQL sent through a *sql.DB.
type querySpyRecorder struct {
	mu      sync.Mutex
	queries []string
}

func (r *querySpyRecorder) record(query string) {
	r.mu.Lock()
	r.queries = append(r.queries, query)
	r.mu.Unlock()
}

func (r *querySpyRecorder) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queries)
}

func (r *querySpyRecorder) since(mark int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.queries[mark:]...)
}

type querySpyConnector struct {
	driver driver.Driver
	dsn    string
	rec    *querySpyRecorder
}

func (c *querySpyConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &querySpyConn{Conn: conn, rec: c.rec}, nil
}

func (c *querySpyConnector) Driver() driver.Driver { return c.driver }

type querySpyConn struct {
	driver.Conn
	rec *querySpyRecorder
}

func (c *querySpyConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.rec.record(query)
	q, ok := c.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return q.QueryContext(ctx, query, args)
}

func (c *querySpyConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.rec.record(query)
	e, ok := c.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return e.ExecContext(ctx, query, args)
}

func TestEventMembershipOfReadsByKeyWithoutMetadataScan(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner, computer := storyOwner, storyComputer
	if _, _, err := s.PutEventMembership(ctx, EventMembership{
		OwnerID: owner, ComputerID: computer, CaptureID: "cap-1", EventID: "ev-cap-1", P: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, _, err := s.PutEventMembership(ctx, EventMembership{
			OwnerID: "other-owner", ComputerID: "other-computer",
			CaptureID: fmt.Sprintf("cap-%d", i), EventID: "ev-other", P: 0.5,
		}); err != nil {
			t.Fatal(err)
		}
	}

	rec := &querySpyRecorder{}
	spyDB := sql.OpenDB(&querySpyConnector{
		driver: &sqlite.Driver{},
		dsn:    dbx.SQLiteDSN(s.StatePath(), dbx.SQLiteOptions{}, true),
		rec:    rec,
	})
	spyDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = spyDB.Close() })
	oldRead := s.ogReadStore
	s.ogReadStore = objectgraph.NewSQLStore(spyDB)
	t.Cleanup(func() { s.ogReadStore = oldRead })

	scansBefore := eventMembershipScanCalls(s)
	mark := rec.mark()
	m, found, err := s.EventMembershipOf(ctx, owner, computer, "cap-1")
	if err != nil || !found {
		t.Fatalf("EventMembershipOf = %+v found=%v err=%v; want the membership", m, found, err)
	}
	if m.OwnerID != owner || m.ComputerID != computer || m.CaptureID != "cap-1" || m.EventID != "ev-cap-1" {
		t.Fatalf("EventMembershipOf = %+v; want the stored membership", m)
	}
	if n := eventMembershipScanCalls(s) - scansBefore; n != 0 {
		t.Fatalf("EventMembershipOf made %d event-membership scans; want reads by key", n)
	}
	sawPrimaryKey := false
	for _, query := range rec.since(mark) {
		if strings.Contains(query, "json_extract") || strings.Contains(query, "json_type") || strings.Contains(query, "$.capture_id") {
			t.Fatalf("EventMembershipOf ran a metadata scan query:\n%s", query)
		}
		if strings.Contains(query, "canonical_id = ?") {
			sawPrimaryKey = true
		}
	}
	if !sawPrimaryKey {
		t.Fatalf("EventMembershipOf did not read og_objects by canonical_id; queries = %v", rec.since(mark))
	}
}

func TestEventMembershipOfScopingEdges(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner, computer := storyOwner, storyComputer
	put := func(owner, computer, capture string) EventMembership {
		t.Helper()
		stored, _, err := s.PutEventMembership(ctx, EventMembership{
			OwnerID: owner, ComputerID: computer, CaptureID: capture,
			EventID: "ev-" + capture, P: 0.8, Outlet: "reuters",
		})
		if err != nil {
			t.Fatalf("PutEventMembership(%s,%s,%s): %v", owner, computer, capture, err)
		}
		return stored
	}
	want := put(owner, computer, "cap-1")
	put(owner, "another-computer", "cap-1")
	put("other-owner", computer, "cap-1")
	put(owner, computer, "cap-2")

	got, found, err := s.EventMembershipOf(ctx, " "+owner+" ", " "+computer+" ", " cap-1 ")
	if err != nil || !found || got != want {
		t.Fatalf("trimmed lookup = %+v found=%v err=%v; want %+v", got, found, err, want)
	}

	absent := []struct {
		name                string
		owner, computer, id string
	}{
		{"missing capture", owner, computer, "no-such-capture"},
		{"wrong owner", "third-owner", computer, "cap-1"},
		{"wrong computer", owner, "third-computer", "cap-1"},
		{"empty owner", "", computer, "cap-1"},
		{"empty computer", owner, "", "cap-1"},
		{"empty capture", owner, computer, ""},
		{"blank arguments", " ", " ", " "},
	}
	for _, tc := range absent {
		got, found, err := s.EventMembershipOf(ctx, tc.owner, tc.computer, tc.id)
		if err != nil || found || got != (EventMembership{}) {
			t.Fatalf("%s: EventMembershipOf(%q,%q,%q) = %+v found=%v err=%v; want absent nil", tc.name, tc.owner, tc.computer, tc.id, got, found, err)
		}
	}

	// A tombstoned membership reads as absent.
	put(owner, computer, "cap-tombstoned")
	canonicalID, err := objectgraph.BuildCanonicalID(ogKindEventMembership, owner, objectgraph.StableSuffixFromKey(worldEventKey(computer, "cap-tombstoned")))
	if err != nil {
		t.Fatal(err)
	}
	obj, err := s.ogStore.GetObject(ctx, canonicalID)
	if err != nil {
		t.Fatalf("get membership object %s: %v", canonicalID, err)
	}
	obj.Tombstone = true
	if err := s.ogStore.PutObject(ctx, obj); err != nil {
		t.Fatalf("tombstone membership %s: %v", canonicalID, err)
	}
	if got, found, err := s.EventMembershipOf(ctx, owner, computer, "cap-tombstoned"); err != nil || found {
		t.Fatalf("tombstoned membership = %+v found=%v err=%v; want absent", got, found, err)
	}

	// Custodian read scoping is preserved.
	defer objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)()
	wrongCtx := objectgraph.WithReader(ctx, objectgraph.WriterEngineering)
	if got, found, err := s.EventMembershipOf(wrongCtx, owner, computer, "cap-1"); !errors.Is(err, objectgraph.ErrWrongReader) || found {
		t.Fatalf("wrong reader = %+v found=%v err=%v; want ErrWrongReader", got, found, err)
	}
	if got, found, err := s.EventMembershipOf(ctx, owner, computer, "cap-1"); !errors.Is(err, objectgraph.ErrUndeclaredReader) || found {
		t.Fatalf("undeclared reader = %+v found=%v err=%v; want ErrUndeclaredReader", got, found, err)
	}
	custodianCtx := objectgraph.WithCustodianReader(ctx, ogKindEventMembership)
	if got, found, err := s.EventMembershipOf(custodianCtx, owner, computer, "cap-1"); err != nil || !found || got != want {
		t.Fatalf("custodian read = %+v found=%v err=%v; want %+v", got, found, err, want)
	}
}

// eventMembershipScanCalls counts metadata scans of event memberships.
func eventMembershipScanCalls(s *Store) uint64 {
	var n uint64
	for op, st := range s.EngineMutexStats() {
		if strings.HasPrefix(op, "(*DoltStore).ListObjectsByMetadata") && strings.Contains(op, "choir.event_membership ") {
			n += st.Calls
		}
	}
	return n
}
