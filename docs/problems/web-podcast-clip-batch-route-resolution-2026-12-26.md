# filterPublicRoutes resolves one route object per SQL round trip and its `LIMIT 1` is unordered (2026-12-26)

Status: recorded before the fix, on `web-clip-batch-resolution` atop
`a83091c0c13a06f9369114c1921ea21937cd7374` (Web main plus the prior
ListPodcastClips visibility/cache fix). Not deployed.
Class: red (public read query shape; public disclosure boundary).

## Problem and evidence

CI run `52054909320`, job `160955531831`, at `437a4d3a54` ran
`TestWebListPodcastClipsWarmCostDiagnostic` on the identical 300-clip shapes
(the 300x1 distinct-route cohort and the 50x6 repeated-route cohort). Its
counted lines showed:

- 300 distinct routes: **605 SQL statements**, 300 manifest rows, warm
  `HandlePodcastClips` race median **437.644 ms**;
- 50 distinct routes (six clips each): **105 SQL statements**, 50 manifest
  rows, warm handler median **69.266 ms**.

The count is explained exactly by `filterPublicRoutes`
(`internal/platform/podcast.go:1654`). For each input route it calls
`og.GetObjectByMetadata(ctx, "choir.public_route", "$.route_path", route)`.
With lookup keys live (`choir.public_route`/`$.route_path` is the legacy
primary lookup key), every call runs two statements: a seek into
`og_lookup_keys` and an object read by primary key. That is 300 x 2 + 5
batched publication/version/live/manifest statements = 605, and 50 x 2 + 5 =
105. Before the lookup-key backfill finishes, `metadataPredicate` falls back to
one JSON scan per route, so that mode also scales with the route count. The 5
remaining statements are already batched: publication `GetObjects`,
`publishedVersionsOf`, `liveObjectIDs`, `firstEdgeTargetsOf(has_manifest)` and
manifest `GetObjects`.

The same single-object read has a correctness edge. `GetObjectByMetadata`
(`internal/platform/objectgraph_store.go:768`) uses `LIMIT 1` with no
`ORDER BY`. When more than one `choir.public_route` object matches the same
`route_path` (for example duplicate route objects from different owners or a
stale tombstoned row beside a live one), the returned object is whichever the
database plan yields; the visibility answer is arbitrary. Batch resolution
must not carry that arbitrary choice forward.

## Existing graph batch primitives and lookup key modes

- `ObjectGraphStore.GetObjects` (`objectgraph_store.go:248`) reads objects by
  canonical ID in chunks of 1000 (`ogGetObjectsChunk`); absent or tombstoned
  rows are as returned, callers filter. `latestVersionsPublic`,
  `liveObjectIDs`, `firstEdgeTargetsOf` and `publishedVersionsOf` already use
  chunks of 1000 IDs.
- `metadataPredicate` (`objectgraph_store.go:681`) has two modes for a
  metadata equality read:
  - a registered key (`lookupKeyTarget`, live only after backfill through
    `Store.lookupKeyLiveFor`) seeks `og_lookup_keys` for primary fields or
    `og_lookup_field_keys` for extra fields, capped at 1000 candidate ids, and
    keeps `((metadata::json) #>> ?::text[]) = ?` as the deciding filter so
    truncated keys or non-string JSON values cannot change the answer;
  - otherwise (`json_scan`) it scans the kind with the same JSON comparison.
- The existing batch primitives are all canonical-ID or edge based; there is no
  batched metadata-value resolver and no batch route resolver.

## Structural assessment (one mechanism, narrow)

The authoritative public check is already one function (`filterPublicRoutes`)
and its publication/version/manifest part is already batched. Only resolving
the input route names to `choir.public_route` objects is per-route. Put the
batch there, using the same two lookup-key modes as `metadataPredicate`:

- add an unexported `ObjectGraphStore` helper that takes a kind, a top-level
  JSON path and a set of exact values, and returns every matching object grouped
  by its exact metadata text; values are chunked by 1000;
  - with the key live: one key seek per chunk (legacy or field key table) and
    one primary-key object batch per chunk of up to 1000 candidate ids, with
    the JSON comparison in SQL as the deciding filter and malformed metadata
    still failing the query closed;
  - with the key not live (or unregistered): one JSON scan per chunk of values
    with the same JSON comparison;
  - it returns all matches per value (no `LIMIT`), so the caller can detect
    ambiguity.
- `filterPublicRoutes` filters malformed/empty input names as before, gathers
  the distinct valid names, resolves them in batches, and keeps the existing
  caller-order loop over the input routes (duplicates preserved). A route with
  zero matching route objects, more than one matching route object (ambiguous;
  fail closed, whether either match is tombstoned), a tombstoned object, a
  non-active/missing target or a malformed state is skipped exactly as before.
  Publication liveness/state (`published` or `merged`) and
  `latestVersionsPublic` remain unchanged.
- Expected statements after the fix (lookup keys live): 2 route statements
  (one key seek + one object batch) + 5 visibility statements = 7 for both the
  300x1 and 50x6 cohorts, independent of distinct route count until a 1000
  chunk boundary. In json-scan mode: 1 route statement + 5 = 6.

## Merged public semantics inspected

Current code accepts both `published` and `merged` publication states in
`filterPublicRoutes`, `resolvePublicationHead`, `readCanonicalPublicationVersion`
and citation targets. A merged duplicate leaves the front list and related
stories (those read `state == "published"` only), while its old route still
resolves its own immutable version history and returns
`merged_into`/`merged_into_route`/`canonical_route` redirect metadata
(`internal/platform/publication_merge_test.go`). No public read path verifies
that the surviving publication is itself public; the merged duplicate's own
latest `has_version` target and latest `has_manifest` target decide the access
policy. This fix preserves that contract: a merged duplicate route stays
public only while its own latest version/manifest can be verified as public;
if that visibility cannot be verified (missing/tombstoned version or manifest,
missing manifest edge, private latest manifest) the route is dropped. Adding a
survivor-visibility rule would be a separate public-semantics change in other
readers too and is out of scope.

## Belief and remaining error

Static call-chain and SQL reading only; no local Go build, `go test` or race
suite is run by this lane's sub-agent, and staging is not checked. The
published 605/105 statement counts are CI evidence from `437a4d3a54`; the 7/6
post-fix count and latency are predictions to be proved by lane CI (reporting
only, no latency threshold). The only behavior tightening is ambiguity:
previously an ambiguous duplicate route could resolve to one arbitrary row;
now it is dropped fail-closed. No cache, proxy, HTTP, publication merge or
other `GetObjectByMetadata` caller changes.

## Next check

Lane CI must pass the new batch route resolution tests (order/malformed/
duplicates, both lookup-key modes, ambiguity, visibility states and merged
fail-closed, lookup errors, bounded SQL, coalesced reads, host HTTP controls)
and `TestWebListPodcastClipsWarmCostDiagnostic`, whose bounded assertions require
route resolution statements <= 4 and total statements <= 16 for the identical
300x1 and 50x6 cohorts while logging latency and manifest rows without a
latency threshold. Forecast: `docs/calibration/claims/20261227T0452Z-web-clip-batch-route-resolution.md`.
