package platform

// Diagnostic and bounded SQL regression: what a warm ListPodcastClips answer
// costs since delivered clips are revalidated on every read
// (filterPublicDeliveredClips). It reports counted, measured and derived
// figures and latencies; the only pass/fail count bound is the deterministic
// route-resolution statement bound W9 (no latency threshold).
//
// Failure list (written before the code; W9/W10 added with batch route
// resolution, before that runtime change) - ways this measurement can lie or
// break:
//   W1. the sample is not warm: the 30 s cache entry expires mid-run and the
//       loader's work is billed to the warm read;
//   W2. fewer than 300 clips are delivered, or the "unique" and "repeated"
//       shapes do not have 300 and 50 distinct delivered routes;
//   W3. the real handler is not what was timed (a refused caller, a 4xx, a
//       direct service call);
//   W4. a database statement is missed (one of the two pools' helpers bypasses
//       the counter): every graph read goes through the counted *sql.DB;
//   W5. statements from writes during setup are counted;
//   W6. a modeled number is read as a counted one: each line says which;
//   W7. a slow or shared runner makes the test fail: no latency threshold
//       exists (only the deterministic statement bound W9 is asserted);
//   W8. the numbers are lost on success: they are t.Logf lines, which the
//       lane's `go test -json` shard log prints for passing tests too;
//   W9. batch route resolution regresses to per-route SQL: route-resolution
//       statements (lookup_key_seek + route_batch + route_get_by_metadata)
//       exceed 4 (one key seek and one object batch per chunk of up to 1000
//       route values), or total counted statements exceed 16, in either the
//       300x1 or 50x6 shape. Pre-fix 437a4d3a54 counted 605 and 105 total
//       (600 and 100 route-resolution statements);
//   W10. the counted warm read runs a loader or a non-batch route path, so the
//       bound does not measure delivery revalidation: the classes are logged
//       and only the three route-resolution classes are summed.
//
// counted  = statements, rows, body bytes and CAS-external rows seen by a
//            database/sql driver wrapper on the graph pool.
// measured = wall time in this test process (race-built on lane CI).
// derived  = anything computed from the two, including the "baseline", which
//            is the handler's warm path with revalidation left out, emulated
//            here; it is not the old binary.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

const (
	clipWarmClips   = 300
	clipWarmSamples = 11
	clipWarmMarker  = "CLIPWARMDIAG"
)

type clipWarmClass struct {
	statements, rows, bodyBytes, casRows int
	// dbTime is the time inside the driver: the query call and each Next.
	dbTime time.Duration
}

type clipWarmStats struct {
	mu      sync.Mutex
	on      bool
	classes map[string]*clipWarmClass
}

func (s *clipWarmStats) start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.on, s.classes = true, map[string]*clipWarmClass{}
}

func (s *clipWarmStats) stop() map[string]*clipWarmClass {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.on = false
	return s.classes
}

func (s *clipWarmStats) add(name string, d clipWarmClass) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.on {
		return
	}
	c := s.classes[name]
	if c == nil {
		c = &clipWarmClass{}
		s.classes[name] = c
	}
	c.statements += d.statements
	c.rows += d.rows
	c.bodyBytes += d.bodyBytes
	c.casRows += d.casRows
	c.dbTime += d.dbTime
}

// clipWarmStatementClass names a statement by its text. Object batches are
// further split by the object kind of the first row read.
func clipWarmStatementClass(q string) string {
	switch {
	case strings.Contains(q, "og_lookup"):
		return "lookup_key_seek"
	case strings.Contains(q, "has_version"):
		return "version_edges"
	case strings.Contains(q, "FROM og_edges"):
		return "other_edges"
	case strings.Contains(q, "SELECT canonical_id FROM og_objects WHERE tombstone"):
		return "live_ids"
	case strings.Contains(q, "SELECT canonical_id, object_kind") && strings.Contains(q, "((metadata::json) #>> ?::text[]) IN ("):
		return "route_batch"
	case strings.Contains(q, "SELECT canonical_id, object_kind") && strings.Contains(q, "canonical_id IN ("):
		return "object_batch"
	case strings.Contains(q, "SELECT canonical_id, object_kind") && strings.Contains(q, "object_kind = "):
		return "route_get_by_metadata"
	case strings.Contains(q, "SELECT canonical_id, object_kind") && strings.Contains(q, "canonical_id = "):
		return "object_by_pk"
	default:
		return "other"
	}
}

type clipWarmConnector struct {
	inner driver.Connector
	stats *clipWarmStats
}

func (c *clipWarmConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &clipWarmConn{inner: conn, stats: c.stats}, nil
}

func (c *clipWarmConnector) Driver() driver.Driver { return c.inner.Driver() }

// clipWarmConn rebinds placeholders as dbx's connector does and counts.
type clipWarmConn struct {
	inner driver.Conn
	stats *clipWarmStats
}

func (c *clipWarmConn) Prepare(q string) (driver.Stmt, error) { return c.inner.Prepare(dbx.Rebind(q)) }
func (c *clipWarmConn) Close() error                          { return c.inner.Close() }
func (c *clipWarmConn) Begin() (driver.Tx, error)             { return c.inner.Begin() } //nolint:staticcheck

func (c *clipWarmConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.inner.(driver.ConnBeginTx).BeginTx(ctx, o)
}

func (c *clipWarmConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	started := time.Now()
	res, err := c.inner.(driver.ExecerContext).ExecContext(ctx, dbx.Rebind(q), args)
	c.stats.add("exec", clipWarmClass{statements: 1, dbTime: time.Since(started)})
	return res, err
}

func (c *clipWarmConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	started := time.Now()
	rows, err := c.inner.(driver.QueryerContext).QueryContext(ctx, dbx.Rebind(q), args)
	if err != nil {
		return nil, err
	}
	return &clipWarmRows{Rows: rows, stats: c.stats, class: clipWarmStatementClass(q), sum: clipWarmClass{statements: 1, dbTime: time.Since(started)}}, nil
}

func (c *clipWarmConn) Ping(ctx context.Context) error {
	return c.inner.(driver.Pinger).Ping(ctx)
}

func (c *clipWarmConn) ResetSession(ctx context.Context) error {
	return c.inner.(driver.SessionResetter).ResetSession(ctx)
}

func (c *clipWarmConn) CheckNamedValue(nv *driver.NamedValue) error {
	return c.inner.(driver.NamedValueChecker).CheckNamedValue(nv)
}

type clipWarmRows struct {
	driver.Rows
	stats *clipWarmStats
	class string
	kind  string
	sum   clipWarmClass
}

func (r *clipWarmRows) Next(dest []driver.Value) error {
	started := time.Now()
	err := r.Rows.Next(dest)
	r.sum.dbTime += time.Since(started)
	if err != nil {
		return err
	}
	r.sum.rows++
	// The full object projection: body_ref at 7, body_size at 8.
	if cols := r.Columns(); len(cols) == 14 && cols[1] == "object_kind" {
		if r.kind == "" {
			r.kind = fmt.Sprintf("%s", dest[1])
		}
		if ref := dest[7]; ref != nil && fmt.Sprintf("%s", ref) != "" {
			r.sum.casRows++
		}
		if n, ok := dest[8].(int64); ok {
			r.sum.bodyBytes += int(n)
		}
	}
	return nil
}

func (r *clipWarmRows) Close() error {
	name := r.class
	if name == "object_batch" && r.kind != "" {
		name += ":" + r.kind
	}
	r.stats.add(name, r.sum)
	r.sum = clipWarmClass{}
	return r.Rows.Close()
}

// newClipWarmService is openTestPlatformStore with a counted graph pool.
func newClipWarmService(t *testing.T) (frontFixture, *clipWarmStats) {
	t.Helper()
	root := t.TempDir()
	controlDSN, graphDSN := clonePlatformTemplates(t)
	control, err := dbx.OpenPostgres(controlDSN, dbx.PGOptions{})
	if err != nil {
		t.Fatalf("open control: %v", err)
	}
	cfg, err := pgx.ParseConfig(graphDSN)
	if err != nil {
		_ = control.Close()
		t.Fatal("parse graph DSN")
	}
	stats := &clipWarmStats{}
	graph := sql.OpenDB(&clipWarmConnector{inner: stdlib.GetConnector(*cfg), stats: stats})
	graph.SetMaxOpenConns(16)
	graph.SetMaxIdleConns(4)
	store := NewStore(control, graph)
	t.Cleanup(func() { _ = store.Close() })
	if err := placement.NewStore(control).SeedHome(context.Background(), placement.DefaultHomeSiteID); err != nil {
		t.Fatalf("seed home: %v", err)
	}
	markPlatformTemplateRetrievalLive(context.Background(), store)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	return frontFixture{svc: svc, store: store, routes: map[string]string{}}, stats
}

// seedClipWarmShape publishes `stories` public stories with `perStory` clips
// each, all from one featured episode.
func seedClipWarmShape(t *testing.T, f frontFixture, stories, perStory int) {
	t.Helper()
	ctx := context.Background()
	episode := podcastFixtureEpisode("g1", 600)
	listFeeds(t, f, episode.FeedURL)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{episode}); err != nil {
		t.Fatal(err)
	}
	episodeID := PodcastEpisodeID(episode.FeedURL, episode.GUID)
	seedTranscript(t, f, episodeID, 600, "the harbor reopened after repairs", nil)
	var batch []PodcastClipIn
	flush := func() {
		if n, err := f.svc.PutPodcastClips(ctx, batch); err != nil || n != len(batch) {
			t.Fatalf("put clips: n=%d of %d err=%v", n, len(batch), err)
		}
		batch = batch[:0]
	}
	for i := 0; i < stories; i++ {
		title := fmt.Sprintf("Warm cost story %d", i)
		route := publishStoryRevision(t, f.svc, fmt.Sprintf("doc-warm-%d", i), 1, title,
			fmt.Sprintf("# %s\n\nThe harbor reopened after repairs, report %d.", title, i), nil).RoutePath
		for j := 0; j < perStory; j++ {
			start := float64(j * 10)
			batch = append(batch, PodcastClipIn{StoryRoute: route, EpisodeID: episodeID, Start: start, End: start + 9, Quote: "the harbor reopened", Support: 0.9})
			if len(batch) == podcastMaxClipsPerRequest {
				flush()
			}
		}
	}
	if len(batch) > 0 {
		flush()
	}
}

func clipWarmLatency(label, path string, samples []time.Duration) string {
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return fmt.Sprintf("%s shape=%s measured=latency_us path=%s n=%d min=%d p50=%d max=%d",
		clipWarmMarker, label, path, len(s), s[0].Microseconds(), s[len(s)/2].Microseconds(), s[len(s)-1].Microseconds())
}

func TestWebListPodcastClipsWarmCostDiagnostic(t *testing.T) {
	for _, shape := range []struct {
		name              string
		stories, perStory int
	}{
		{name: "unique", stories: clipWarmClips, perStory: 1},
		{name: "repeated", stories: clipWarmClips / podcastClipsPerStory, perStory: podcastClipsPerStory},
	} {
		t.Run(shape.name, func(t *testing.T) {
			ctx := context.Background()
			f, stats := newClipWarmService(t)
			seedClipWarmShape(t, f, shape.stories, shape.perStory)
			f.svc.podcastCache.reset()
			h := NewHandler(f.svc)

			handlerRead := func() (time.Duration, int, []PodcastClip) {
				req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("%s?limit=%d", PodcastClipsPath, clipWarmClips), nil)
				req.RemoteAddr = "127.0.0.1:40000"
				req.Header.Set("X-Internal-Caller", "true")
				rec := httptest.NewRecorder()
				started := time.Now()
				h.HandlePodcastClips(rec, req)
				took := time.Since(started)
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
				}
				size := rec.Body.Len()
				var out PodcastClipsResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
					t.Fatalf("decode: %v", err)
				}
				return took, size, out.Clips
			}

			_, _, primed := handlerRead()
			routes := map[string]bool{}
			for _, c := range primed {
				routes[c.Story.Route] = true
			}
			if len(primed) != clipWarmClips || len(routes) != shape.stories {
				t.Fatalf("shape precondition: clips=%d routes=%d, want %d and %d", len(primed), len(routes), clipWarmClips, shape.stories)
			}
			// "*" is the unfiltered read's cache key.
			cached, ok := f.svc.podcastCache.get("*")
			if !ok {
				t.Fatal("no warm cache entry after priming")
			}
			og := f.svc.ogStore()

			var handlerTimes, filterTimes, baselineTimes []time.Duration
			var bytesOut int
			for i := 0; i < clipWarmSamples; i++ {
				// Refresh the entry's age so every sample is a cache hit (W1).
				f.svc.podcastCache.put("*", cached)

				// Baseline emulation: cache hit, copy, limit, encode.
				rec := httptest.NewRecorder()
				started := time.Now()
				val, hit := f.svc.podcastCache.get("*")
				clips, _ := val.([]PodcastClip)
				if len(clips) > clipWarmClips {
					clips = clips[:clipWarmClips]
				}
				resp := &PodcastClipsResponse{GeneratedAt: time.Now().UTC(), Clips: []PodcastClip{}}
				resp.Clips = append(resp.Clips, clips...)
				writeJSON(rec, http.StatusOK, resp)
				baselineTimes = append(baselineTimes, time.Since(started))
				if !hit || len(clips) != clipWarmClips {
					t.Fatalf("baseline: hit=%v clips=%d", hit, len(clips))
				}

				started = time.Now()
				kept, err := f.svc.filterPublicDeliveredClips(ctx, og, clips)
				filterTimes = append(filterTimes, time.Since(started))
				if err != nil || len(kept) != clipWarmClips {
					t.Fatalf("revalidation: kept=%d err=%v", len(kept), err)
				}

				took, size, delivered := handlerRead()
				handlerTimes = append(handlerTimes, took)
				bytesOut = size
				if len(delivered) != clipWarmClips {
					t.Fatalf("handler delivered %d clips", len(delivered))
				}
			}

			// One more warm handler read, counted.
			f.svc.podcastCache.put("*", cached)
			stats.start()
			countedTook, _, _ := handlerRead()
			classes := stats.stop()
			if c := classes["object_by_pk"]; c != nil {
				t.Fatalf("counted read was not warm: %d primary-key object reads (the loader reads the featured index so)", c.statements)
			}

			names := make([]string, 0, len(classes))
			for name := range classes {
				names = append(names, name)
			}
			sort.Strings(names)
			var total clipWarmClass
			for _, name := range names {
				c := classes[name]
				total.statements += c.statements
				total.rows += c.rows
				total.bodyBytes += c.bodyBytes
				total.casRows += c.casRows
				total.dbTime += c.dbTime
				t.Logf("%s shape=%s counted class=%s statements=%d rows=%d body_bytes=%d cas_external_rows=%d measured_db_us=%d",
					clipWarmMarker, shape.name, name, c.statements, c.rows, c.bodyBytes, c.casRows, c.dbTime.Microseconds())
			}
			t.Logf("%s shape=%s counted class=TOTAL clips=%d distinct_routes=%d statements=%d rows=%d body_bytes=%d cas_external_rows=%d measured_db_us=%d counted_read_us=%d response_bytes=%d",
				clipWarmMarker, shape.name, len(primed), len(routes), total.statements, total.rows, total.bodyBytes, total.casRows, total.dbTime.Microseconds(), countedTook.Microseconds(), bytesOut)
			t.Log(clipWarmLatency(shape.name, "warm_handler", handlerTimes))
			t.Log(clipWarmLatency(shape.name, "revalidation_only", filterTimes))
			t.Log(clipWarmLatency(shape.name, "baseline_emulated_no_revalidation", baselineTimes))
			p50 := func(s []time.Duration) time.Duration {
				c := append([]time.Duration(nil), s...)
				sort.Slice(c, func(i, j int) bool { return c[i] < c[j] })
				return c[len(c)/2]
			}
			t.Logf("%s shape=%s derived handler_minus_baseline_p50_us=%d statements_per_distinct_route=%.3f",
				clipWarmMarker, shape.name, (p50(handlerTimes) - p50(baselineTimes)).Microseconds(), float64(total.statements)/float64(len(routes)))

			routeStatements := 0
			for _, name := range []string{"lookup_key_seek", "route_batch", "route_get_by_metadata"} {
				if c := classes[name]; c != nil {
					routeStatements += c.statements
				}
			}
			// Deterministic bounded SQL regression: one key seek and one object
			// batch per chunk of up to 1000 route values with lookup keys live
			// (or one JSON scan per chunk before backfill), never per route. Both
			// 300 and 50 distinct routes fit one chunk. Pre-fix 437a4d3a54 made
			// 600 and 100 route statements (605 and 105 total).
			const maxRouteStatements = 4
			const maxTotalStatements = 16
			if routeStatements > maxRouteStatements {
				t.Fatalf("%s shape=%s: route resolution used %d statements for %d distinct routes, want at most %d (bounded by batches, not routes)",
					clipWarmMarker, shape.name, routeStatements, len(routes), maxRouteStatements)
			}
			if total.statements > maxTotalStatements {
				t.Fatalf("%s shape=%s: warm read used %d statements for %d distinct routes, want at most %d",
					clipWarmMarker, shape.name, total.statements, len(routes), maxTotalStatements)
			}
		})
	}
}
