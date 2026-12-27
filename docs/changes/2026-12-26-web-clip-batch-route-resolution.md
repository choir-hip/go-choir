---
date: 2026-12-26
title: filterPublicRoutes resolves route objects in batches and fails closed on ambiguous duplicate routes
class: red
---
What: `filterPublicRoutes` (`internal/platform/podcast.go`) now resolves the
valid input route names in metadata-value batches through a new unexported
`ObjectGraphStore.objectsByMetadataValues` helper
(`internal/platform/objectgraph_store.go`) instead of calling
`GetObjectByMetadata` once per route. The helper mirrors `metadataPredicate`'s
two lookup-key modes: with the `choir.public_route`/`$.route_path` key live it
runs one seek per chunk of up to 1000 route values (`og_lookup_keys`, or
`og_lookup_field_keys` for an unregistered primary field) and one primary-key
object batch per chunk of up to 1000 candidate ids (`queryObjectsByMetadataValues`),
with `((metadata::json) #>> ?::text[]) IN (...)` as the deciding filter; before
the key is live (or for an unregistered kind/path) it runs one JSON scan per
chunk of values. It returns every matching object grouped by the exact metadata
value, with no `LIMIT`. `filterPublicRoutes` preserves input order including
duplicate entries, skips empty/NUL/invalid-UTF-8 routes as before, drops a route
with zero or more than one matching `choir.public_route` object (ambiguous
duplicates fail closed, whether either is tombstoned, replacing the old
unordered `GetObjectByMetadata` `LIMIT 1` choice), and keeps the unchanged
publication live/state (`published`/`merged`) and `latestVersionsPublic`
version/manifest checks. Merged duplicate public semantics are preserved: the
old route remains readable only when the merged duplicate's own latest version
and manifest verify public; an unverifiable target is dropped; no survivor
visibility check was added. No cache, proxy, HTTP, merge or other
`GetObjectByMetadata` caller changed.
Why: [batch route resolution problem](../problems/web-podcast-clip-batch-route-resolution-2026-12-26.md).
CI `52054909320` job `160955531831` at `437a4d3a54` counted 605 SQL statements
for the warm 300x1 distinct-route read and 105 for the 50x6 repeated-route read
(600 and 100 of those were per-route `GetObjectByMetadata` statements), with
437.644/69.266 ms race handler medians; the single-object read also had no
order for duplicate route matches. Follow-up to
[ListPodcastClips visibility/cache](2026-12-26-web-list-clips-visibility-cache.md);
forecast `20261227T0452Z-web-clip-batch-route-resolution`.
Proof: Not proved. No local Go build, `go test` or race suite was run per lane
brief; lane CI on this branch must run the new tests
`TestWebListPodcastClipsBatchRouteOrderMalformedAndDuplicates`,
`TestWebListPodcastClipsBatchRouteAmbiguityFailsClosed`,
`TestWebListPodcastClipsBatchRoutesVisibilityAndTargets`,
`TestWebListPodcastClipsBatchRoutesMergedSemantics`,
`TestWebListPodcastClipsBatchRouteLookupErrorsFailClosed`,
`TestWebClipBatchRouteResolutionSQLBoundedAcrossModes`,
`TestWebListPodcastClipsCoalescedBatchRoutePaths`,
`TestWebListPodcastClipsBatchHTTPControls`,
`TestWebListPodcastClipsWarmCostDiagnostic` in `internal/platform` (plus the
existing visibility/handler and proxy no-store tests). The diagnostic keeps the
identical 300x1 and 50x6 cohorts, latency and manifest row reporting, with no
latency threshold; its deterministic bounded assertion requires route-resolution
statements (`lookup_key_seek` + `route_batch` + `route_get_by_metadata`) <= 4
and total statements <= 16 in both shapes (predicted 2 route + 5 visibility = 7
with lookup keys live, or 1 + 5 = 6 in JSON-scan mode).
Replaced: One `GetObjectByMetadata` (one key seek plus one object read with
live lookup keys, or one JSON scan before backfill) per input route, and the
unordered arbitrary pick when duplicate `choir.public_route` objects shared a
route path.
Undo: Revert the runtime commit; no stored data, schema, cache or proxy change.
Conflicting or duplicate `choir.public_route` rows previously resolved
arbitrarily would again be picked by `LIMIT 1`.

### Red change record

- Conjecture delta. Batched route-object resolution using the existing
  metadataPredicate lookup-key and JSON-scan modes makes warm `filterPublicRoutes`
  route SQL constant per 1000-value chunk (7 total statements for both 300x1 and
  50x6 cohorts instead of 605/105) while preserving every existing visibility
  check and caller order, and makes ambiguous duplicate route matches fail
  closed instead of selecting an arbitrary row.
- Protected surfaces. Public `/api/platform/podcast-clips`, guest
  `/internal/platform/published/podcast-clips`, host `HandlePodcastClips`,
  Ask/Related/direct clip visibility calls into `filterPublicRoutes`, public
  route resolution (`choir.public_route`/`$.route_path`), `latestVersionsPublic`
  and merged publication route visibility. No auth, session, guest authority,
  proxy cache header, publication writer or schema surface changed. Tests:
  the eight batch-resolution tests and bounded diagnostic listed above; the
  existing `TestWebListPodcastClips...` visibility/handler/concurrent tests and
  `TestWebPlatformPodcastClipsClipResponsesAreNoStore` remain unchanged and in
  lane CI.
- Evidence class. Static reading, call-chain and SQL trace only until lane CI;
  staging unproved. The 605/105 pre-fix counts are CI evidence from `437a4d3a54`;
  post-fix counts and race latency are predicted until lane CI logs them.
- Ambiguity and fail-closed behavior. `GetObjectByMetadata` uses `LIMIT 1`
  without `ORDER BY`; when multiple `choir.public_route` rows matched one
  route path (two live duplicates or a live row beside a tombstoned stale row)
  the answer depended on the query plan. Batch resolution returns every match;
  `filterPublicRoutes` drops the route from the public result (no clip is
  served for it) while unrelated routes still resolve. A lookup error (key
  table read error, JSON-scan metadata cast error, publication batch read
  error or canceled context) returns an error from `filterPublicRoutes` and
  fails the read closed as before; there is no per-route fallback.
- Manifest policy assumptions preserved. A route is public only when the active
  `choir.public_route` target is a live `choir.publication` whose state is
  `published` or `merged`, whose latest `has_version` target is live, and whose
  latest `has_manifest` target is live with
  `publicationAccessPolicyAllowsPublicRoute` (visibility public and route
  empty/public). Missing/tombstoned versions, manifests or manifest edges and
  private latest manifests fail closed. For a merged duplicate the old route
  still resolves its own immutable version history with merge redirect
  metadata; no existing read path verifies the survivor's visibility and this
  change does not add or weaken that rule.
- Heresy delta. No new table, cache, writer, switch, background job or exported
  API; the batch helper is unexported and only `filterPublicRoutes` uses it.
  Other `GetObjectByMetadata` callers (`published_story.go`,
  `publication_citation_sources.go`, `service_publication_read.go`,
  `publication_reliance.go`, packages) are untouched.
- Rollback. Revert the runtime commit; no stored data, migration, cache or
  schema changes to undo. The diagnostic/test commits can be reverted with it.
- Residual. Other callers of `GetObjectByMetadata` still use the per-lookup
  path and unordered `LIMIT 1`; they are outside this narrow scope. Duplicate
  route objects that previously resolved to one arbitrary row now hide that
  route fail-closed until repaired. No latency threshold is added; only
  statement counts are asserted. Deployment/postdeploy proof is owed on staging
  after landing (run `scripts/check-live-paper-health` per contract); lane CI is
  the first execution evidence.
