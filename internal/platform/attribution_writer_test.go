package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Failure list for the attribution writer on the corpus store (G2a commit 2;
// docs/design/graph-attribution-edges-2026-12-09.md sections 3, 6 and 8, tests
// 1, 3, 4, 9, 10, 22, and the orchestrator's cost and isolation rules).
// Postgres-backed: the memory store is not the corpus store. The pure half is
// internal/sourcegraph/attribution_test.go. Each clause names the change that
// turns its test red.
//
//  D1 A repeat poll and two concurrent writers of one capture leave one
//     resolution, one published_by and one relayed_by, and a third write leaves
//     every row byte-identical (the id includes the clock or a counter; the
//     insert becomes an upsert). TestAttributionRowsAreWriteOnceAndIdentical.
//  D2 A crash between the resolution and the capture (the capture write fails
//     as it can today): the retry completes and its rows equal a no-crash run;
//     after a key-function version change the retry leaves the counts and the
//     stored body unchanged (the capture is written first; the body is
//     recomputed instead of read back). TestACrashBeforeTheCaptureIsCompletedByTheRetry.
//  D3 Concurrent writers with different source ids leave one resolution body
//     (the first inserter's) and the reader's disagreement flag agrees with
//     the capture's own source (the second overwrites; the reader drops the
//     comparison). TestConcurrentWritersOfDifferentSourcesLeaveOneBody.
//  D4 Two owners with the same publisher get different node ids, and no edge of
//     one owner names the other's node (the node id loses the owner).
//     TestNodesAreOwnerScoped.
//  D5 Purge of owner A removes A's resolutions, nodes and edges, orphans
//     included, and none of owner B's; RemainingByKind has none of the new
//     kinds (the node id loses the owner; the edges are not deleted; orphans
//     are missed). TestPurgeRemovesOneOwnersAttributionRows.
//  D6 No retention or sweep reaches the rows: search_leads prune leaves them
//     (TestNoRetentionDeletesAttributionRows), and a static scan with no
//     database (TestOnlyTheStoreAndTheRollbackFileHoldGraphDeleteText) finds
//     delete text for og_objects or og_edges only in objectgraph_store.go and in
//     attribution_rollback.go, whose every delete text must be an element of
//     AttributionRollbackSQL and which declares no function (a planted extra
//     DELETE, in any case or spacing, turns it red). The slice is pinned to its
//     two documented texts and to the change entry by
//     TestAttributionRollbackSQLIsExactlyTheDocumentedText.
//  D7 The documented rollback statements remove only the two edge kinds and the
//     two object kinds (widen the WHERE). TestRollbackStatementsRemoveOnlyAttributionRows.
//  D8 The added statements per new capture are exactly: resolved registered 5,
//     resolved unregistered 3, unknown 1, repeated 0 (the writer reads or writes
//     more; a repeat writes). TestAddedStatementsPerCapture; the added time is
//     measured and logged by TestAddedTimePerCapture.
//  D9 The capture route passes the paper's key: a capture from the paper's own
//     host reads own (the field is left unset at captures.go).
//     TestCaptureRoutePassesThePapersKey.

type attrBodies struct {
	mu sync.Mutex
	n  int
}

func (b *attrBodies) PutBody(body []byte) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	return fmt.Sprintf("mem:%d", b.n), nil
}

// attrStore counts the calls the writer makes, fails the ones asked for, and
// is the durable store of a Service over the Postgres-backed ObjectGraphStore.
type attrStore struct {
	*ObjectGraphStore
	mu          sync.Mutex
	gets        int
	inserts     map[objectgraph.ObjectKind]int
	edgeInserts int
	failKind    map[objectgraph.ObjectKind]bool
	failEdges   bool
}

func newAttrStore(og *ObjectGraphStore) *attrStore {
	return &attrStore{ObjectGraphStore: og, inserts: map[objectgraph.ObjectKind]int{}, failKind: map[objectgraph.ObjectKind]bool{}}
}

var errAttrInjected = errors.New("injected store failure")

func (s *attrStore) GetObject(ctx context.Context, id string) (objectgraph.Object, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.ObjectGraphStore.GetObject(ctx, id)
}

func (s *attrStore) InsertObjectIfAbsent(ctx context.Context, obj objectgraph.Object) (bool, error) {
	s.mu.Lock()
	s.inserts[obj.ObjectKind]++
	fail := s.failKind[obj.ObjectKind]
	s.mu.Unlock()
	if fail {
		return false, errAttrInjected
	}
	return s.ObjectGraphStore.InsertObjectIfAbsent(ctx, obj)
}

func (s *attrStore) InsertEdgeIfAbsent(ctx context.Context, e objectgraph.Edge) error {
	s.mu.Lock()
	s.edgeInserts++
	fail := s.failEdges
	s.mu.Unlock()
	if fail {
		return errAttrInjected
	}
	return s.ObjectGraphStore.InsertEdgeIfAbsent(ctx, e)
}

// statements is the writes and reads counted so far, the capture's own insert
// included.
func (s *attrStore) statements() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = s.gets + s.edgeInserts
	for _, v := range s.inserts {
		n += v
	}
	return n
}

func attrFixture(t *testing.T) (*Service, *attrStore, *objectgraph.Service) {
	t.Helper()
	svc := newTakesService(t)
	st := newAttrStore(svc.ogStore())
	return svc, st, objectgraph.NewService(objectgraph.Config{Durable: st})
}

func attrRegistry() *sources.Registry {
	return &sources.Registry{Sources: []sources.Source{
		{ID: "rss:orig", URL: "https://www.example.com/feed.xml", RelayKind: sources.RelayKindOriginal},
		{ID: "rss:agg", URL: "https://news.agg.org/rss", RelayKind: sources.RelayKindAggregator},
	}}
}

func attrCfg(owner string, now time.Time) sourcegraph.CaptureWriteConfig {
	return sourcegraph.CaptureWriteConfig{OwnerID: owner, ComputerID: "computer-" + owner, Now: now, PaperKey: "paper.example", Registry: attrRegistry()}
}

func attrItems(source string, urls ...string) []sourcegraph.CaptureItem {
	fetched := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	var out []sourcegraph.CaptureItem
	for _, u := range urls {
		out = append(out, sourcegraph.CaptureItem{Item: sources.Item{ID: "item:" + u, SourceID: source, SourceType: sources.SourceTypeRSS,
			Title: "T " + u, Body: "Body of " + u, URL: u, FetchedAt: fetched}})
	}
	return out
}

// attrDump lists every attribution row of an owner as text, ordered, with
// created_at, so two runs can be compared byte for byte.
func attrDump(t *testing.T, og *ObjectGraphStore, owner string) []string {
	t.Helper()
	ctx := context.Background()
	var out []string
	var fromIDs []string
	for _, kind := range []objectgraph.ObjectKind{sourcegraph.AttributionObjectKind, sourcegraph.AttributionNodeObjectKind} {
		objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: owner, Limit: 10000})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objs {
			out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s|%s", o.CanonicalID, o.ObjectKind, o.ComputerID, o.Metadata, o.CreatedAt.UTC().Format(time.RFC3339Nano), o.Body))
			if kind == sourcegraph.AttributionObjectKind {
				var b sourcegraph.Attribution
				if err := json.Unmarshal(o.Metadata, &b); err != nil {
					t.Fatal(err)
				}
				fromIDs = append(fromIDs, b.CaptureID)
			}
		}
	}
	for _, from := range fromIDs {
		edges, err := og.ListEdgesFrom(ctx, from)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range edges {
			if e.Kind == sourcegraph.EdgeRelayedBy || e.Kind == sourcegraph.EdgePublishedBy {
				out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s|%s", e.EdgeID, e.Kind, e.FromID, e.ToID, e.Metadata, e.CreatedAt.UTC().Format(time.RFC3339Nano)))
			}
		}
	}
	sort.Strings(out)
	return out
}

func attrCount(t *testing.T, svc *Service, q string, args ...any) int {
	t.Helper()
	var n int
	if err := svc.store.corpus().QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAttributionRowsAreWriteOnceAndIdentical(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	items := attrItems("rss:orig", "https://example.com/story-1")
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, items, attrCfg("owner-a", now)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	first := attrDump(t, st.ObjectGraphStore, "owner-a")
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.attribution'`); got != 1 {
		t.Fatalf("%d resolutions, want 1", got)
	}
	for _, kind := range []string{"relayed_by", "published_by"} {
		if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges WHERE kind = ?`, kind); got != 1 {
			t.Fatalf("%d %s edges, want 1", got, kind)
		}
	}
	// A third write, later, from the same item: nothing changes.
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, items, attrCfg("owner-a", now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if again := attrDump(t, st.ObjectGraphStore, "owner-a"); strings.Join(again, "\n") != strings.Join(first, "\n") {
		t.Fatalf("rows changed on a repeat:\n%s\n---\n%s", strings.Join(first, "\n"), strings.Join(again, "\n"))
	}
}

func TestACrashBeforeTheCaptureIsCompletedByTheRetry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	items := attrItems("rss:orig", "https://example.com/story-1")

	// The no-crash run, for comparison.
	_, cleanSt, cleanGraph := attrFixture(t)
	if _, err := sourcegraph.WriteCaptures(ctx, cleanGraph, &attrBodies{}, items, attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	want := attrDump(t, cleanSt.ObjectGraphStore, "owner-a")
	if len(want) != 5 {
		t.Fatalf("a clean run left %d rows, want 5 (resolution, 2 nodes, 2 edges):\n%s", len(want), strings.Join(want, "\n"))
	}

	// The crash: the capture's insert fails, as it can today; everything the
	// writer wrote before it stays.
	svc, st, graph := attrFixture(t)
	st.failKind[objectgraph.WebCaptureObjectKind] = true
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, items, attrCfg("owner-a", now)); err == nil {
		t.Fatal("the capture write failure was swallowed")
	}
	if got := attrDump(t, st.ObjectGraphStore, "owner-a"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows after the crash differ from a clean run:\n%s", strings.Join(got, "\n"))
	}
	// The retry runs under another key-function version and registry: the
	// stored body is read back, so no row changes and the capture lands.
	st.failKind[objectgraph.WebCaptureObjectKind] = false
	cfg := attrCfg("owner-a", now)
	cfg.KeyFuncVersion = "publisher-key-v999"
	cfg.PaperKey = "other-paper.example"
	res, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, items, cfg)
	if err != nil || res.New != 1 {
		t.Fatalf("retry = %+v %v", res, err)
	}
	if got := attrDump(t, st.ObjectGraphStore, "owner-a"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the retry changed rows:\n%s", strings.Join(got, "\n"))
	}
	if n := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.web_capture'`); n != 1 {
		t.Fatalf("%d captures", n)
	}
}

func TestConcurrentWritersOfDifferentSourcesLeaveOneBody(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for _, src := range []string{"rss:orig", "rss:agg"} {
		src := src
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems(src, "https://example.com/story-1"), attrCfg("owner-a", now)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.attribution'`); got != 1 {
		t.Fatalf("%d resolutions, want 1", got)
	}
	objs, err := st.ListObjects(ctx, objectgraph.ListFilter{Kind: objectgraph.WebCaptureObjectKind, OwnerID: "owner-a", Limit: 10})
	if err != nil || len(objs) != 1 {
		t.Fatalf("captures = %d %v", len(objs), err)
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(objs[0])
	if err != nil {
		t.Fatal(err)
	}
	read, err := sourcegraph.ReadAttribution(ctx, graph, objs[0].CanonicalID, "paper.example")
	if err != nil {
		t.Fatal(err)
	}
	if read.Body.SourceIDClaimed != "rss:orig" && read.Body.SourceIDClaimed != "rss:agg" {
		t.Fatalf("body names %q", read.Body.SourceIDClaimed)
	}
	if want := read.Body.SourceIDClaimed != meta.SourceID; read.SourceDisagrees != want {
		t.Fatalf("disagreement = %v with body %q and capture %q", read.SourceDisagrees, read.Body.SourceIDClaimed, meta.SourceID)
	}
}

func TestNodesAreOwnerScoped(t *testing.T) {
	_, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, owner := range []string{"owner-a", "owner-b"} {
		if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1"), attrCfg(owner, now)); err != nil {
			t.Fatal(err)
		}
	}
	nodes := map[string]string{}
	for _, owner := range []string{"owner-a", "owner-b"} {
		objs, err := st.ListObjects(ctx, objectgraph.ListFilter{Kind: sourcegraph.AttributionNodeObjectKind, OwnerID: owner, Limit: 100})
		if err != nil || len(objs) != 2 {
			t.Fatalf("%s nodes = %d %v", owner, len(objs), err)
		}
		for _, o := range objs {
			nodes[o.CanonicalID] = owner
		}
		for _, line := range attrDump(t, st.ObjectGraphStore, owner) {
			if strings.HasPrefix(line, "edge:") {
				parts := strings.Split(line, "|")
				if nodes[parts[3]] != owner {
					t.Fatalf("an edge of %s names a node of %q: %s", owner, nodes[parts[3]], line)
				}
			}
		}
	}
	if len(nodes) != 4 {
		t.Fatalf("two owners share a node id: %v", nodes)
	}
}

func TestPurgeRemovesOneOwnersAttributionRows(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, owner := range []string{"user-a", "user-b"} {
		if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1", "https://example.com/story-2"), attrCfg(owner, now)); err != nil {
			t.Fatal(err)
		}
	}
	// An orphan of user-a: rows written, the capture never was.
	st.failKind[objectgraph.WebCaptureObjectKind] = true
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-3"), attrCfg("user-a", now)); err == nil {
		t.Fatal("expected the capture write to fail")
	}
	st.failKind[objectgraph.WebCaptureObjectKind] = false
	wantB := attrDump(t, st.ObjectGraphStore, "user-b")
	if n := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.attribution' AND owner_id = 'user-a'`); n != 3 {
		t.Fatalf("user-a has %d resolutions, want 3 (two captures and an orphan)", n)
	}
	c, err := svc.PurgeAccountData(ctx, "user-a", nil, acctOld, acctNow)
	if err != nil {
		t.Fatal(err)
	}
	if c.AttributionDeleted != 3 || c.AttributionNodesDeleted != 2 || c.AttributionEdgesDeleted != 6 {
		t.Fatalf("purge counts = %+v, want 3 resolutions, 2 nodes, 6 edges", c)
	}
	if left := attrDump(t, st.ObjectGraphStore, "user-a"); len(left) != 0 {
		t.Fatalf("user-a rows remain: %v", left)
	}
	for _, kind := range []string{"choir.attribution", "choir.attribution_node"} {
		if c.RemainingByKind[kind] != 0 {
			t.Fatalf("RemainingByKind[%s] = %d", kind, c.RemainingByKind[kind])
		}
	}
	if gotB := attrDump(t, st.ObjectGraphStore, "user-b"); strings.Join(gotB, "\n") != strings.Join(wantB, "\n") {
		t.Fatalf("user-b rows changed by user-a's purge")
	}
	if n := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges WHERE kind IN ('relayed_by','published_by')`); n != 4 {
		t.Fatalf("%d edges remain, want user-b's 4", n)
	}
	// Idempotent: a second purge deletes nothing and fails nothing.
	if c2, err := svc.PurgeAccountData(ctx, "user-a", nil, acctOld, acctNow); err != nil || c2.AttributionDeleted != 0 {
		t.Fatalf("second purge = %+v %v", c2, err)
	}
}

func TestNoRetentionDeletesAttributionRows(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	old := time.Now().UTC().AddDate(-3, 0, 0)
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1"), attrCfg("owner-a", old)); err != nil {
		t.Fatal(err)
	}
	before := attrDump(t, st.ObjectGraphStore, "owner-a")
	if len(before) != 5 {
		t.Fatalf("%d rows written", len(before))
	}
	// The sweep must really run: make the table ready, give it an old row to
	// delete, require the prune to succeed and to remove exactly that row.
	if err := svc.store.ensureSearchLeads(ctx); err != nil {
		t.Fatalf("the search_leads table could not be made ready: %v", err)
	}
	if _, err := svc.store.corpus().ExecContext(ctx, `INSERT INTO search_leads (owner_id, computer_id, url_key, url, first_returned_at, last_returned_at) VALUES ('owner-a', 'computer-a', 'old-lead', 'https://example.com/old-lead', ?, ?)`, old, old); err != nil {
		t.Fatalf("insert an old search lead: %v", err)
	}
	pruned, err := svc.store.PruneSearchLeads(ctx, time.Second, 1000)
	if err != nil {
		t.Fatalf("the prune did not run: %v", err)
	}
	if pruned != 1 || attrCount(t, svc, `SELECT COUNT(*) FROM search_leads WHERE url_key = 'old-lead'`) != 0 {
		t.Fatalf("the prune removed %d rows and the old lead is still there: it did not demonstrably run", pruned)
	}
	if after := attrDump(t, st.ObjectGraphStore, "owner-a"); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatal("a sweep changed the rows")
	}
}

// graphDeleteText matches a statement that deletes og_objects or og_edges rows,
// in any case and with any whitespace (the guard in internal/store does the
// same).
var graphDeleteText = regexp.MustCompile(`(?i)DELETE\s+FROM\s+og_(objects|edges)\b`)

// A static scan of the non-test files of internal/platform for statements that
// delete graph rows; no database, so it runs where the Postgres fixture skips.
// It covers WHICH FILES hold the text: the store's own delete methods
// (objectgraph_store.go: DeleteObject, DeleteEdgesFrom, called by the account
// purge, the graph event purge and the takes code) and the manual rollback
// file. It does NOT run a sweep or prove no code path calls those methods on a
// timer; that part is the retention drill above (search_leads prune only) and
// the reading of the callers. One file is exempt in exactly one sense:
// attribution_rollback.go holds the manual rollback statements, so every delete
// text in it must be an element of AttributionRollbackSQL and it may declare
// only consts and vars. A planted extra DELETE in any other file, or in the
// exempt file outside the slice, turns this red.
func TestOnlyTheStoreAndTheRollbackFileHoldGraphDeleteText(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	if len(files) < 50 {
		t.Fatalf("the scan found %d files: it would check nothing", len(files))
	}
	storeMatches, rollbackMatches := 0, 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// Positive control: the pattern must match where the text is known to be,
		// so a broken pattern cannot make the scan vacuous.
		switch f {
		case "objectgraph_store.go":
			storeMatches = len(graphDeleteText.FindAll(raw, -1))
			continue
		case "attribution_rollback.go":
			rollbackMatches = len(graphDeleteText.FindAll(raw, -1))
		}
		if f == "attribution_rollback.go" {
			assertOnlyTheRollbackStatements(t, f, raw)
			continue
		}
		if graphDeleteText.Match(raw) {
			t.Errorf("%s holds a statement that deletes graph rows: a retention path may reach the attribution rows", f)
		}
	}
	if storeMatches < 2 || rollbackMatches != 2 {
		t.Fatalf("positive control: the pattern matched %d times in objectgraph_store.go (want at least 2) and %d in attribution_rollback.go (want 2): the scan would be vacuous", storeMatches, rollbackMatches)
	}
}

// The rollback statements are exactly the two documented texts, and the change
// entry carries the same texts. Red when the kind list is widened, a statement
// is added, or the entry drifts from the code.
func TestAttributionRollbackSQLIsExactlyTheDocumentedText(t *testing.T) {
	want := []string{
		`DELETE FROM og_edges WHERE kind IN ('relayed_by','published_by')`,
		`DELETE FROM og_objects WHERE object_kind IN ('choir.attribution','choir.attribution_node')`,
	}
	if strings.Join(AttributionRollbackSQL, "\n") != strings.Join(want, "\n") {
		t.Fatalf("AttributionRollbackSQL = %q, want exactly %q", AttributionRollbackSQL, want)
	}
	entry, err := os.ReadFile("../../docs/changes/2026-12-09-a-new-capture-writes-its-attribution-rows.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range want {
		if !strings.Contains(string(entry), stmt) {
			t.Errorf("the change entry does not carry the statement %q", stmt)
		}
	}
}

func assertOnlyTheRollbackStatements(t *testing.T, name string, raw []byte) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); !ok || (g.Tok != token.VAR && g.Tok != token.CONST) {
			t.Errorf("%s declares something other than a const or var: it may only hold the statements, not run them", name)
		}
	}
	allowed := map[string]bool{}
	for _, stmt := range AttributionRollbackSQL {
		allowed[stmt] = true
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		if graphDeleteText.MatchString(text) && !allowed[text] {
			t.Errorf("%s holds a delete that is not an element of AttributionRollbackSQL: %q", name, text)
		}
		return true
	})
}

func TestRollbackStatementsRemoveOnlyAttributionRows(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1"), attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	// A row of another edge kind from the capture must survive.
	capIDs, _ := st.ListObjects(ctx, objectgraph.ListFilter{Kind: objectgraph.WebCaptureObjectKind, OwnerID: "owner-a", Limit: 10})
	if len(capIDs) != 1 {
		t.Fatal("no capture")
	}
	if err := graph.PutEdgeUnchecked(ctx, capIDs[0].CanonicalID, capIDs[0].CanonicalID, "cites_capture", now); err != nil {
		t.Fatal(err)
	}
	totalObjects := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects`)
	totalEdges := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges`)
	for _, stmt := range AttributionRollbackSQL {
		if _, err := svc.store.corpus().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects`); got != totalObjects-3 {
		t.Fatalf("objects %d -> %d, want 3 fewer (resolution, 2 nodes)", totalObjects, got)
	}
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges`); got != totalEdges-2 {
		t.Fatalf("edges %d -> %d, want 2 fewer", totalEdges, got)
	}
	if n := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.web_capture'`); n != 1 {
		t.Fatalf("the capture went with the rollback")
	}
	if n := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges WHERE kind = 'cites_capture'`); n != 1 {
		t.Fatalf("another edge kind went with the rollback")
	}
}

func TestAddedStatementsPerCapture(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, source, url string
		added             int
	}{
		{"resolved, registered source", "rss:orig", "https://example.com/a", 5},
		{"resolved, unregistered source", "rss:forged", "https://example.com/b", 3},
		{"unknown (no key)", "rss:forged", "https://bit.ly/c", 1},
	} {
		_, st, graph := attrFixture(t)
		if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems(c.source, c.url), attrCfg("owner-a", now)); err != nil {
			t.Fatal(err)
		}
		// Without the writer a new capture costs a lookup and an insert.
		if got := st.statements() - 2; got != c.added {
			t.Errorf("%s: %d added statements, want %d", c.name, got, c.added)
		}
		before := st.statements()
		if res, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems(c.source, c.url), attrCfg("owner-a", now)); err != nil || res.Repeated != 1 {
			t.Fatalf("repeat = %+v %v", res, err)
		}
		if got := st.statements() - before; got != 1 { // the lookup the repeat has always cost
			t.Errorf("%s: a repeat cost %d statements, want 1 (its lookup only)", c.name, got)
		}
	}
}

// A later capture of the same source and publisher finds both nodes: each
// existing node costs its insert attempt and the read of the stored node, so a
// resolved, registered capture adds 7, not 5.
func TestAddedStatementsWhenTheNodesExist(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	_, st, graph := attrFixture(t)
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/a"), attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	before := st.statements()
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/b"), attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	if got := st.statements() - before - 2; got != 7 {
		t.Fatalf("%d added statements with both nodes present, want 7", got)
	}
}

// TestAddedTimePerCapture measures, and logs, the median time of a new
// capture with the writer and with the writer's rows refused before any
// statement (the stand-in for no writer: the resolve step still runs). It
// asserts only that every capture landed.
func TestAddedTimePerCapture(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	const n = 200
	run := func(refuse bool) time.Duration {
		_, st, graph := attrFixture(t)
		if refuse {
			st.failKind[sourcegraph.AttributionObjectKind] = true
		}
		var durs []time.Duration
		for i := 0; i < n; i++ {
			items := attrItems("rss:orig", fmt.Sprintf("https://example.com/story-%d", i))
			start := time.Now()
			res, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, items, attrCfg("owner-a", now))
			durs = append(durs, time.Since(start))
			if err != nil || res.New != 1 {
				t.Fatalf("capture %d = %+v %v", i, res, err)
			}
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		return durs[n/2]
	}
	with, without := run(false), run(true)
	t.Logf("median per new capture over %d: with the writer %v, with the writer's rows refused before any statement %v, added %v", n, with, without, with-without)
}

func TestCaptureRoutePassesThePapersKey(t *testing.T) {
	svc, st, graph := attrFixture(t)
	h := NewObjectGraphHandler(graph, st)
	h.ConfigureReadyList(svc)
	svc.SetPublicBaseURL("https://paper.example")
	if got := h.paperKey(); got != "paper.example" {
		t.Fatalf("paperKey = %q, want paper.example", got)
	}
	if key, _ := outlet.PublisherKey(DefaultPublicBaseURL); (&ObjectGraphHandler{}).paperKey() != key {
		t.Fatalf("a handler with no service must default to the default base URL's key %q", key)
	}
}

// T2 (review r1): the capture ROUTE passes the paper's key. A POST through
// HandleCaptures of an address on the paper's own host reads own. Red when
// `PaperKey: h.paperKey()` is removed at captures.go (the row says resolved).
func TestCaptureRoutePostReadsOwnForThePapersAddress(t *testing.T) {
	svc, st, graph := attrFixture(t)
	svc.SetPublicBaseURL("https://paper.example")
	h := NewObjectGraphHandler(graph, st)
	h.ConfigureReadyList(svc)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{"10.200.1.2": &vmctl.GuestOwnership{Found: true, UserID: "owner-a", ComputerID: "computer-a"}}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())
	raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "owner-a", ComputerID: "computer-a", Items: attrItems("rss:forged", "https://paper.example/story/1")})
	req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
	req.RemoteAddr = "10.200.1.2:40000"
	rec := httptest.NewRecorder()
	h.HandleCaptures(rec, req)
	var out CaptureWriteResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.New != 1 {
		t.Fatalf("route = %d %s", rec.Code, rec.Body)
	}
	read, err := sourcegraph.ReadAttribution(context.Background(), graph, out.Captured[0].CaptureID, "")
	if err != nil || read.Status != sourcegraph.StatusOwn || !read.Body.Own {
		t.Fatalf("route-written attribution = %+v %v, want own (the route did not pass the paper's key)", read, err)
	}
}

// D1 (review r1): the purge. A resolution whose capture id cannot be read is
// NOT deleted (counted; its edges stay reachable for a later run); a
// resolution naming another owner's capture is deleted without touching that
// owner's edges and does not block the chunk. Red when the unreadable one is
// deleted, or the foreign id is passed to DeleteEdgesFrom (the whole chunk is
// refused and the real rows stay).
func TestPurgeLeavesAnUnreadableResolutionAndSurvivesAForeignId(t *testing.T) {
	svc, _, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var capB string
	for _, owner := range []string{"user-a", "user-b"} {
		res, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1"), attrCfg(owner, now))
		if err != nil {
			t.Fatal(err)
		}
		if owner == "user-b" {
			capB = res.CaptureIDs[0]
		}
	}
	insert := func(key, meta string) {
		id := canonicalForTest(t, sourcegraph.AttributionObjectKind, "user-a", key)
		if _, err := svc.store.corpus().ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by) VALUES (?, 'choir.attribution', 'user-a', 'c', '', 'h', ?, '', 0, ?, now(), now(), false, '')`, id, []byte{}, meta); err != nil {
			t.Fatal(err)
		}
	}
	insert("attribution:unreadable", `{}`)
	insert("attribution:foreign", fmt.Sprintf(`{"capture_id":%q}`, capB))
	bEdges := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges WHERE from_id = ?`, capB)
	c, err := svc.PurgeAccountData(ctx, "user-a", nil, acctOld, acctNow)
	if err != nil {
		t.Fatal(err)
	}
	if c.AttributionSkipped != 1 {
		t.Fatalf("skipped = %d, want 1 (counts %+v)", c.AttributionSkipped, c)
	}
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.attribution' AND owner_id = 'user-a'`); got != 1 {
		t.Fatalf("%d user-a resolutions remain, want only the unreadable one", got)
	}
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_edges WHERE from_id = ?`, capB); got != bEdges || bEdges == 0 {
		t.Fatalf("user-b's edges %d -> %d: another owner's edges were touched", bEdges, got)
	}
	// The nodes stay too: the skipped resolution's edges may still exist, and
	// deleting their nodes would leave them dangling (closing review r2).
	if got := attrCount(t, svc, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.attribution_node' AND owner_id = 'user-a'`); got != 2 || c.AttributionNodesSkipped != 2 {
		t.Fatalf("%d user-a nodes remain (counted %d), want the 2 nodes kept", got, c.AttributionNodesSkipped)
	}
}

type failingEdgeDelete struct{ *ObjectGraphStore }

func (failingEdgeDelete) DeleteEdgesFrom(context.Context, string, []string, []objectgraph.EdgeKind) (int64, error) {
	return 0, errAttrInjected
}

// D1: when the edges of a chunk could not be deleted, neither the resolutions
// nor the nodes are deleted (the retry still finds the capture ids and the
// nodes the edges name). Red when the node loop runs after an edge failure.
func TestPurgeLeavesNodesWhenTheEdgesWereNotDeleted(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/story-1"), attrCfg("user-a", now)); err != nil {
		t.Fatal(err)
	}
	var c AccountPurgeCounts
	err := svc.purgeAttribution(ctx, failingEdgeDelete{st.ObjectGraphStore}, "user-a", &c)
	if err == nil {
		t.Fatal("the edge failure was not reported")
	}
	if left := attrDump(t, st.ObjectGraphStore, "user-a"); len(left) != 5 {
		t.Fatalf("%d rows left, want all 5 (resolution, 2 nodes, 2 edges)", len(left))
	}
	if c.AttributionDeleted != 0 || c.AttributionNodesDeleted != 0 {
		t.Fatalf("counts = %+v", c)
	}
}

// The documented count of captures with no attribution matches what the
// writer skipped. Red when the SQL does not join the resolution to its capture.
func TestTheNotAttributedCountMatchesWhatABatchSkipped(t *testing.T) {
	svc, st, graph := attrFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/a"), attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	st.failKind[sourcegraph.AttributionObjectKind] = true
	if _, err := sourcegraph.WriteCaptures(ctx, graph, &attrBodies{}, attrItems("rss:orig", "https://example.com/b", "https://example.com/c", "https://example.com/d"), attrCfg("owner-a", now)); err != nil {
		t.Fatal(err)
	}
	if got := attrCount(t, svc, sourcegraph.CountNotAttributedSQL, "owner-a"); got != 3 {
		t.Fatalf("not attributed = %d, want 3 (one failure and two skipped)", got)
	}
	// A capture deleted in place is not "no attribution yet": it is gone.
	if _, err := svc.store.corpus().ExecContext(ctx, `UPDATE og_objects SET tombstone = true WHERE canonical_id = (SELECT canonical_id FROM og_objects WHERE object_kind = 'choir.web_capture' AND owner_id = 'owner-a' AND canonical_id NOT IN (SELECT (metadata::jsonb)->>'capture_id' FROM og_objects WHERE object_kind = 'choir.attribution') LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	if got := attrCount(t, svc, sourcegraph.CountNotAttributedSQL, "owner-a"); got != 2 {
		t.Fatalf("not attributed after a tombstone = %d, want 2", got)
	}
	if got := attrCount(t, svc, sourcegraph.CountNotAttributedSQL, "owner-b"); got != 0 {
		t.Fatalf("another owner's count = %d", got)
	}
}
