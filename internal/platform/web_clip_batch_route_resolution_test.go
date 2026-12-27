package platform

// Failure list for the batch route resolution behind filterPublicRoutes,
// written before the runtime change on top of a83091c0c13a (and before the
// batch helper exists):
//
//  BR1. filterPublicRoutes resolves one choir.public_route per input route with
//       GetObjectByMetadata, costing two SQL statements per distinct route when
//       lookup keys are live (605 statements for the warm 300-clip read, 105
//       for 50 repeated routes) and one JSON scan per route otherwise. Batch
//       resolution must bound route SQL by chunks (one key seek and one object
//       batch per chunk with lookup keys live; one JSON scan per chunk before
//       backfill), independent of the number of routes.
//  BR2. Batched route resolution must preserve caller order and duplicate input
//       entries, skip empty/NUL/invalid-UTF-8/missing/tombstoned routes, and
//       return the same still-public controls in both lookup-key and JSON-scan
//       modes.
//  BR3. GetObjectByMetadata uses LIMIT 1 with no ORDER BY; if more than one
//       choir.public_route object has the same route_path an arbitrary one wins.
//       Batch resolution must return every match and filterPublicRoutes must
//       fail closed (drop the ambiguous route) while keeping unrelated routes,
//       whether the duplicate match is live or a tombstoned stale row.
//  BR4. Batch resolution must keep the existing publication checks: missing
//       route/publication, withdrawn/unpublished/tombstoned publication, merged
//       publication whose own latest version/manifest cannot be verified fails
//       closed; a merged duplicate's public route with a public latest
//       version/manifest stays readable (current merged public semantics:
//       front/related exclude it, the old route resolves its immutable version
//       history with redirect metadata, no survivor visibility check); still-
//       public controls stay.
//  BR5. Route or publication lookup errors (lookup-key table failure, JSON scan
//       metadata cast failure, publication batch read failure) must return an
//       error and fail closed, never serve unverified routes or fall back to
//       per-route lookups.
//  BR6. Warm cache hits and coalesced concurrent paths must still run the
//       batched delivery-time route check with bounded SQL and hide a withdrawn
//       story's clip while keeping a still-public control.
//  BR7. Existing HTTP handler and proxy controls stay intact: the host handler
//       serves the filtered pair on warm/duplicate named routes, clip-bearing
//       bulk proxy replies remain no-store, clip-free complete replies keep
//       max-age=60, and guest/host handler tests remain unchanged.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func clipBatchStatements(classes map[string]*clipWarmClass, names ...string) int {
	total := 0
	for _, name := range names {
		if c := classes[name]; c != nil {
			total += c.statements
		}
	}
	return total
}

func clipBatchTotalStatements(classes map[string]*clipWarmClass) int {
	total := 0
	for _, c := range classes {
		total += c.statements
	}
	return total
}

func webClipPublicationID(t *testing.T, doc string) string {
	t.Helper()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatalf("publication identity %s: %v", doc, err)
	}
	return ident.PublicationID
}

func TestWebListPodcastClipsBatchRouteOrderMalformedAndDuplicates(t *testing.T) {
	p := newWebListClipsFixture(t)
	ctx := context.Background()
	og := p.f.svc.ogStore()
	if got, err := p.f.svc.filterPublicRoutes(ctx, og, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty route list = %v, %v; want empty, nil", got, err)
	}
	if got, err := p.f.svc.filterPublicRoutes(ctx, og, []string{"", "/\x00", "/pub/texture/\xff"}); err != nil || len(got) != 0 {
		t.Fatalf("malformed-only route list = %v, %v; want empty, nil", got, err)
	}
	routes := []string{
		p.targetRoute,
		"",
		"/\x00",
		"/pub/texture/\xff",
		"/pub/texture/does-not-exist",
		p.controlRoute,
		p.targetRoute,
		p.controlRoute,
	}
	want := []string{p.targetRoute, p.controlRoute, p.targetRoute, p.controlRoute}
	got, err := p.f.svc.filterPublicRoutes(ctx, og, routes)
	if err != nil {
		t.Fatalf("filterPublicRoutes(lookup key): %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("filterPublicRoutes(lookup key) = %v, want %v (caller order and duplicates preserved)", got, want)
	}

	// Same answers through the JSON-scan mode used before lookup keys are live.
	p.f.store.retrievalState.lookupKeyLive.Store(false)
	t.Cleanup(func() { p.f.store.retrievalState.lookupKeyLive.Store(true) })
	got, err = p.f.svc.filterPublicRoutes(ctx, og, routes)
	if err != nil {
		t.Fatalf("filterPublicRoutes(json scan): %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("filterPublicRoutes(json scan) = %v, want %v", got, want)
	}
}

func TestWebListPodcastClipsBatchRouteAmbiguityFailsClosed(t *testing.T) {
	for _, tombstoneDuplicate := range []bool{false, true} {
		name := "duplicate live route"
		if tombstoneDuplicate {
			name = "duplicate tombstoned route"
		}
		t.Run(name, func(t *testing.T) {
			p := newWebListClipsFixture(t)
			ctx := context.Background()
			og := p.f.svc.ogStore()
			routeObj, err := og.GetObjectByMetadata(ctx, "choir.public_route", "$.route_path", p.targetRoute)
			if err != nil {
				t.Fatalf("find target route: %v", err)
			}
			targetID := routeTarget(routeObj.Metadata)
			if targetID == "" {
				t.Fatalf("target route metadata has no target: %s", routeObj.Metadata)
			}
			putTestObject(t, og, "choir.public_route", "duplicate-owner", "", "duplicate-route", time.Now().UTC(), map[string]any{
				"handle":      "",
				"route_path":  p.targetRoute,
				"target_kind": "publication",
				"target_id":   targetID,
				"state":       "active",
			})
			if tombstoneDuplicate {
				dupID, err := objectgraph.BuildCanonicalID(objectgraph.ObjectKind("choir.public_route"), "duplicate-owner", "duplicate-route")
				if err != nil {
					t.Fatalf("duplicate route canonical id: %v", err)
				}
				webListTombstone(t, p.f, dupID)
			}
			got, err := p.f.svc.filterPublicRoutes(ctx, og, []string{p.targetRoute, p.controlRoute})
			if err != nil {
				t.Fatalf("filterPublicRoutes: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint([]string{p.controlRoute}) {
				t.Fatalf("ambiguous route filter = %v, want only control %v", got, p.controlRoute)
			}
			p.f.svc.podcastCache.reset()
			resp, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute, p.controlRoute}, nil, 0)
			if err != nil {
				t.Fatalf("ListPodcastClips: %v", err)
			}
			webListAssertClips(t, "ambiguous named read", resp, p, false, true)
		})
	}
}

func TestWebListPodcastClipsBatchRoutesVisibilityAndTargets(t *testing.T) {
	p := newWebListClipsFixture(t)
	ctx := context.Background()
	og := p.f.svc.ogStore()

	// Still-public controls in caller order.
	got, err := p.f.svc.filterPublicRoutes(ctx, og, []string{p.controlRoute, p.targetRoute})
	if err != nil {
		t.Fatalf("still-public filter: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{p.controlRoute, p.targetRoute}) {
		t.Fatalf("still-public filter = %v", got)
	}

	// A route object whose publication target is missing fails closed.
	missingTargetRoute := "/pub/texture/missing-target"
	putTestObject(t, og, "choir.public_route", "paper-owner", "", "missing-target-route", time.Now().UTC(), map[string]any{
		"handle":      "",
		"route_path":  missingTargetRoute,
		"target_kind": "publication",
		"target_id":   "choir.publication:missing-target",
		"state":       "active",
	})
	got, err = p.f.svc.filterPublicRoutes(ctx, og, []string{missingTargetRoute, p.targetRoute})
	if err != nil {
		t.Fatalf("missing target filter: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{p.targetRoute}) {
		t.Fatalf("missing target filter = %v, want only %v", got, p.targetRoute)
	}

	// Withdrawn story fails closed and the control stays; warm cold service
	// and host HTTP paths agree.
	webListSetPublicationState(t, p.f, webListPublicationCanonical(t, "doc-bridge"), "withdrawn")
	got, err = p.f.svc.filterPublicRoutes(ctx, og, []string{p.targetRoute, p.controlRoute})
	if err != nil {
		t.Fatalf("withdrawn filter: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint([]string{p.controlRoute}) {
		t.Fatalf("withdrawn filter = %v, want only control", got)
	}
	p.f.svc.podcastCache.reset()
	resp, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute, p.controlRoute}, nil, 0)
	if err != nil {
		t.Fatalf("withdrawn ListPodcastClips: %v", err)
	}
	webListAssertClips(t, "withdrawn named pair", resp, p, false, true)
}

func TestWebListPodcastClipsBatchRoutesMergedSemantics(t *testing.T) {
	ctx := context.Background()
	merge := func(t *testing.T, p *webListClipsFixture) {
		t.Helper()
		targetPub := webClipPublicationID(t, "doc-bridge")
		survivorPub := webClipPublicationID(t, "doc-harbor")
		merged, err := p.f.svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
			DuplicatePublicationID: targetPub,
			SurvivorPublicationID:  survivorPub,
			Reason:                 "same story in batch route test",
			ActorID:                "batch-route-test",
		})
		if err != nil {
			t.Fatalf("merge duplicate: %v", err)
		}
		if merged.State != "merged" || merged.MergedInto != survivorPub {
			t.Fatalf("merge response = %+v", merged)
		}
	}

	t.Run("merged public target stays readable", func(t *testing.T) {
		p := newWebListClipsFixture(t)
		merge(t, p)
		got, err := p.f.svc.filterPublicRoutes(ctx, p.f.svc.ogStore(), []string{p.targetRoute, p.controlRoute})
		if err != nil {
			t.Fatalf("merged public filter: %v", err)
		}
		if fmt.Sprint(got) != fmt.Sprint([]string{p.targetRoute, p.controlRoute}) {
			t.Fatalf("merged public filter = %v, want target then control", got)
		}
		p.f.svc.podcastCache.reset()
		resp, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
		if err != nil {
			t.Fatalf("merged public ListPodcastClips: %v", err)
		}
		webListAssertClips(t, "merged public named target", resp, p, true, false)
	})

	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, p *webListClipsFixture)
	}{
		{
			name: "merged with private latest manifest fails closed",
			mutate: func(t *testing.T, p *webListClipsFixture) {
				webListSetManifestPrivate(t, p.f, webListManifestID(t, p.f, webListLatestVersion(t, p.f, "doc-bridge")))
			},
		},
		{
			name: "merged with tombstoned latest version fails closed",
			mutate: func(t *testing.T, p *webListClipsFixture) {
				webListTombstone(t, p.f, webListLatestVersion(t, p.f, "doc-bridge"))
			},
		},
		{
			name: "merged with missing latest manifest edge fails closed",
			mutate: func(t *testing.T, p *webListClipsFixture) {
				webListDeleteManifestEdge(t, p.f, webListLatestVersion(t, p.f, "doc-bridge"))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newWebListClipsFixture(t)
			merge(t, p)
			tc.mutate(t, p)
			got, err := p.f.svc.filterPublicRoutes(ctx, p.f.svc.ogStore(), []string{p.targetRoute, p.controlRoute})
			if err != nil {
				t.Fatalf("merged unverified filter: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint([]string{p.controlRoute}) {
				t.Fatalf("merged unverified filter = %v, want only control", got)
			}
			p.f.svc.podcastCache.reset()
			resp, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute, p.controlRoute}, nil, 0)
			if err != nil {
				t.Fatalf("merged unverified ListPodcastClips: %v", err)
			}
			webListAssertClips(t, tc.name, resp, p, false, true)
		})
	}
}

func TestWebListPodcastClipsBatchRouteLookupErrorsFailClosed(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		p := newWebListClipsFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := p.f.svc.filterPublicRoutes(ctx, p.f.svc.ogStore(), []string{p.targetRoute, p.controlRoute})
		if err == nil {
			t.Fatalf("filterPublicRoutes with canceled context = %v, nil; want error", got)
		}
		if len(got) != 0 {
			t.Fatalf("filterPublicRoutes leaked routes on canceled context: %v", got)
		}
	})

	t.Run("lookup key table read error", func(t *testing.T) {
		p := newWebListClipsFixture(t)
		ctx := context.Background()
		if _, err := p.f.store.corpus().ExecContext(ctx, `DROP TABLE og_lookup_keys`); err != nil {
			t.Fatalf("drop og_lookup_keys: %v", err)
		}
		got, err := p.f.svc.filterPublicRoutes(ctx, p.f.svc.ogStore(), []string{p.targetRoute, p.controlRoute})
		if err == nil {
			t.Fatalf("filterPublicRoutes after lookup key failure = %v, nil; want error", got)
		}
		if len(got) != 0 {
			t.Fatalf("filterPublicRoutes leaked routes after lookup key failure: %v", got)
		}
		p.f.svc.podcastCache.reset()
		if resp, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0); err == nil {
			t.Fatalf("ListPodcastClips served %+v after lookup key failure; want error", resp)
		}
	})

	t.Run("json scan metadata cast error", func(t *testing.T) {
		p := newWebListClipsFixture(t)
		ctx := context.Background()
		og := p.f.svc.ogStore()
		bad := putTestObject(t, og, "choir.public_route", "malformed-owner", "", "malformed-route", time.Now().UTC(), map[string]any{
			"handle":      "",
			"route_path":  "/pub/texture/malformed-route",
			"target_kind": "publication",
			"target_id":   "choir.publication:malformed",
			"state":       "active",
		})
		webListExecOne(t, p.f, `UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, `{"route_path":`, bad.CanonicalID)
		p.f.store.retrievalState.lookupKeyLive.Store(false)
		t.Cleanup(func() { p.f.store.retrievalState.lookupKeyLive.Store(true) })
		got, err := p.f.svc.filterPublicRoutes(ctx, og, []string{p.targetRoute, p.controlRoute})
		if err == nil {
			t.Fatalf("filterPublicRoutes with malformed route metadata = %v, nil; want error", got)
		}
		if len(got) != 0 {
			t.Fatalf("filterPublicRoutes leaked routes on metadata error: %v", got)
		}
	})

	t.Run("publication batch read error", func(t *testing.T) {
		p := newWebListClipsFixture(t)
		prev := graphStatementHook
		t.Cleanup(func() { graphStatementHook = prev })
		graphStatementHook = func(op string) error {
			if op == "objects_get" {
				return errors.New("injected publication batch failure")
			}
			return nil
		}
		got, err := p.f.svc.filterPublicRoutes(context.Background(), p.f.svc.ogStore(), []string{p.targetRoute, p.controlRoute})
		if err == nil {
			t.Fatalf("filterPublicRoutes after publication read failure = %v, nil; want error", got)
		}
		if len(got) != 0 {
			t.Fatalf("filterPublicRoutes leaked routes after publication read failure: %v", got)
		}
	})
}

func TestWebClipBatchRouteResolutionSQLBoundedAcrossModes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		routes   int
		jsonScan bool
	}{
		{name: "lookup_key_4_routes", routes: 4},
		{name: "lookup_key_24_routes", routes: 24},
		{name: "json_scan_4_routes", routes: 4, jsonScan: true},
		{name: "json_scan_24_routes", routes: 24, jsonScan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, stats := newClipWarmService(t)
			routes := make([]string, tc.routes)
			for i := range routes {
				resp := publishStoryRevision(t, f.svc, fmt.Sprintf("doc-batch-%d", i), 1, fmt.Sprintf("Batch route %d", i), "Batch route body.", nil)
				routes[i] = resp.RoutePath
			}
			if tc.jsonScan {
				f.store.retrievalState.lookupKeyLive.Store(false)
			}
			stats.start()
			got, err := f.svc.filterPublicRoutes(context.Background(), f.svc.ogStore(), routes)
			classes := stats.stop()
			if err != nil {
				t.Fatalf("filterPublicRoutes: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(routes) {
				t.Fatalf("filtered routes = %v, want %v", got, routes)
			}
			routeStatements := clipBatchStatements(classes, "lookup_key_seek", "route_batch", "route_get_by_metadata")
			total := clipBatchTotalStatements(classes)
			if routeStatements > 2 {
				t.Fatalf("route resolution used %d statements for %d routes, want at most 2 (one chunk, batched not per route)", routeStatements, tc.routes)
			}
			if total > 9 {
				t.Fatalf("filterPublicRoutes used %d statements for %d routes, want at most 9", total, tc.routes)
			}
			if tc.jsonScan {
				if c := classes["lookup_key_seek"]; c != nil && c.statements != 0 {
					t.Fatalf("json scan used lookup key seeks: %+v", c)
				}
				if c := classes["route_batch"]; c == nil || c.statements != 1 || c.rows != tc.routes {
					t.Fatalf("json scan route batch = %+v, want 1 statement and %d rows", c, tc.routes)
				}
			} else {
				if c := classes["lookup_key_seek"]; c == nil || c.statements != 1 || c.rows != tc.routes {
					t.Fatalf("lookup key seek = %+v, want 1 statement and %d rows", c, tc.routes)
				}
				if c := classes["route_batch"]; c == nil || c.statements != 1 || c.rows != tc.routes {
					t.Fatalf("lookup key route batch = %+v, want 1 statement and %d rows", c, tc.routes)
				}
			}
		})
	}
}

func seedCountedNamedClipRoutes(t *testing.T, f frontFixture, stories int) []string {
	t.Helper()
	ctx := context.Background()
	episode := podcastFixtureEpisode("batch-coalesce-ep", 900)
	listFeeds(t, f, episode.FeedURL)
	if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{episode}); err != nil {
		t.Fatalf("record featured episode: %v", err)
	}
	episodeID := PodcastEpisodeID(episode.FeedURL, episode.GUID)
	seedTranscript(t, f, episodeID, 900, "the harbor reopened after repairs", nil)
	routes := make([]string, 0, stories)
	clips := make([]PodcastClipIn, 0, stories)
	for i := 0; i < stories; i++ {
		title := fmt.Sprintf("Coalesced batch story %d", i)
		route := publishStoryRevision(t, f.svc, fmt.Sprintf("doc-coalesce-%d", i), 1, title, fmt.Sprintf("# %s\n\nThe harbor reopened after repairs, report %d.", title, i), nil).RoutePath
		start := float64(i * 10)
		clips = append(clips, PodcastClipIn{StoryRoute: route, EpisodeID: episodeID, Start: start, End: start + 9, Quote: "the harbor reopened", Support: 0.9})
		routes = append(routes, route)
	}
	if n, err := f.svc.PutPodcastClips(ctx, clips); err != nil || n != len(clips) {
		t.Fatalf("put coalesced clips: n=%d of %d err=%v", n, len(clips), err)
	}
	return routes
}

func readCoalescedClips(t *testing.T, ctx context.Context, s *Service, routes []string, label string, callers, want int, forbiddenRoute string) {
	t.Helper()
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, callers)
	responses := make([]*PodcastClipsResponse, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			responses[idx], errs[idx] = s.ListPodcastClips(ctx, routes, nil, 0)
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("%s caller %d: %v", label, i, errs[i])
		}
		if responses[i] == nil || len(responses[i].Clips) != want {
			t.Fatalf("%s caller %d: clips=%+v, want %d", label, i, responses[i], want)
		}
		for _, c := range responses[i].Clips {
			if forbiddenRoute != "" && c.Story.Route == forbiddenRoute {
				t.Fatalf("%s caller %d leaked withdrawn route clip: %+v", label, i, c)
			}
		}
	}
}

func TestWebListPodcastClipsCoalescedBatchRoutePaths(t *testing.T) {
	ctx := context.Background()
	const stories = 5
	const callers = 4
	f, stats := newClipWarmService(t)
	routes := seedCountedNamedClipRoutes(t, f, stories)
	f.svc.podcastCache.reset()

	stats.start()
	readCoalescedClips(t, ctx, f.svc, routes, "cold coalesced", callers, stories, "")
	classes := stats.stop()
	routeStatements := clipBatchStatements(classes, "lookup_key_seek", "route_batch", "route_get_by_metadata")
	if routeStatements > 2*(callers+1) {
		t.Fatalf("cold coalesced named read route resolution = %d statements for %d routes x %d callers, want at most %d (batched per request)",
			routeStatements, stories, callers, 2*(callers+1))
	}

	webListSetPublicationState(t, f, webListPublicationCanonical(t, "doc-coalesce-0"), "withdrawn")
	stats.start()
	readCoalescedClips(t, ctx, f.svc, routes, "warm after withdrawal", callers, stories-1, routes[0])
	classes = stats.stop()
	routeStatements = clipBatchStatements(classes, "lookup_key_seek", "route_batch", "route_get_by_metadata")
	if routeStatements > 2*(callers+1) {
		t.Fatalf("warm coalesced named read route resolution = %d statements for %d routes x %d callers, want at most %d (batched per request)",
			routeStatements, stories, callers, 2*(callers+1))
	}
}

func TestWebListPodcastClipsBatchHTTPControls(t *testing.T) {
	p := newWebListClipsFixture(t)
	ctx := context.Background()
	if _, err := p.f.svc.ListPodcastClips(ctx, []string{p.targetRoute, p.controlRoute}, nil, 0); err != nil {
		t.Fatalf("warm named pair: %v", err)
	}
	h := NewHandler(p.f.svc)
	namedQuery := "?route=" + url.QueryEscape(p.targetRoute) +
		"&route=" + url.QueryEscape(p.controlRoute) +
		"&route=" + url.QueryEscape(p.controlRoute) +
		"&limit=200"
	serve := func(label string) *PodcastClipsResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, PodcastClipsPath+namedQuery, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		h.HandlePodcastClips(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status %d body %s", label, rec.Code, rec.Body.String())
		}
		var out PodcastClipsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s decode: %v", label, err)
		}
		return &out
	}
	webListAssertClips(t, "host warm pair", serve("host warm pair"), p, true, true)
	webListSetPublicationState(t, p.f, webListPublicationCanonical(t, "doc-bridge"), "withdrawn")
	webListAssertClips(t, "host warm withdrawn pair", serve("host warm withdrawn pair"), p, false, true)
}
