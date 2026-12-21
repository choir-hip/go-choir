# Opinion front section times out with HTTP 502 on staging (2026-12-21)

Standing: governing | kind: happened | settled-by: a staging GET `/api/platform/publications/front?section=opinion` answering 200 promptly instead of a proxy 502, and the front tests proving one SQL query over 50+ non-opinion publications with a kind-index plan and no `idx_og_objects_updated` walk

Recorded before the fix lands
([docs/memo-problem-documentation-first.md](memo-problem-documentation-first.md)).
Mutation class of this record: green (docs). The fix is orange; rollback: revert.

## Problem

On 2026-12-21, `GET https://choir.news/api/platform/publications/front?section=opinion&limit=3`
timed out twice with `HTTP 502 {"error":"failed to list stories"}` after roughly
35 to 37 seconds, past the proxy's 30-second upstream deadline.

After `3d252900b` (the SQL `publish_mode` filter) deployed, the live request
STILL returned `HTTP 502` at 30.26 s (a 15 s curl timed out with 0 bytes). Moving
the filter into SQL was not enough because the planner still served the query
with `idx_og_objects_updated`.

## Evidence

- The live staging request returned 502 twice, each after ~35-37 s.
- In `internal/platform/publication_front.go`, `ListFrontStoriesInSection`
  splits scored news sections into `listFrontSection` (bounded scans), but for
  `section == FrontSectionOpinion` it originally fell through to the unfiltered
  news-front loop.
- That loop calls `frontPublicationBatch(ctx, after, limit+1)`, so a
  `limit=3` request reads only 4 rows per query, and `frontPublicationBatch`
  walks `readNewestWindows` time windows. With hundreds or thousands of
  non-opinion `choir.publication` rows and few or no opinion pieces, one request
  made hundreds or thousands of tiny round trips until the upstream timeout.
- Opinion rows are stored as `choir.publication` objects with
  `publish_mode = 'opinion'` in `metadata`. The verified `responds_to` link
  was stored only in the version metadata (`versionMetadata.RespondsTo`), not
  in the hashed `publicationManifest`.
- **Planner trap (after `3d252900b`):** `og_objects` has
  `idx_og_objects_kind_owner (object_kind, owner_id)` and
  `idx_og_objects_updated (updated_at)`, but no `(object_kind, updated_at)`
  index. With `ORDER BY updated_at DESC, canonical_id DESC LIMIT 25` and zero
  opinion rows, PostgreSQL 17 chose:
  `Limit -> Incremental Sort -> Index Scan Backward using idx_og_objects_updated`,
  filtering across every object kind. Reproduced on PostgreSQL 17 with 300,000
  `choir.web_capture` rows + 5,000 non-opinion `choir.publication` rows:
  `Rows Removed by Filter: 305000`, `Execution Time: 49.448 ms`
  (`shared hit=19010`). On staging's millions of `choir.web_capture` and
  `choir.attribution` rows that walk exceeds the proxy's 30-second deadline.
- Removing `MATERIALIZED` from the CTE reproduces the same backward
  `idx_og_objects_updated` plan (PostgreSQL inlines the CTE): `Execution Time:
  43.795 ms`, so the fence is essential.

## Belief

Pushing the `publish_mode = 'opinion'` predicate into one keyset-paginated SQL
query, guarded by `pg_input_is_valid(metadata, 'jsonb')` for malformed rows,
AND fencing the inner scan in a `MATERIALIZED` CTE makes an empty Opinion
section one fast query instead of a walk over the paper or over
`idx_og_objects_updated`. The inner query reads only `object_kind =
'choir.publication'` rows through `idx_og_objects_kind_owner`; the outer query
sorts and limits only those materialized rows. Pinning the public `responds_to`
link into new opinion manifests and reading the stored version link as fallback
exposes it on `FrontStory` for Autoradio Magazine without changing normal
stories or standalone essays.

## Fix

1. Add `frontOpinionPublicationSQL` and `frontOpinionPublicationBatch`: a
   single `WITH opinion_pubs AS MATERIALIZED (...) SELECT ... ORDER BY
   updated_at DESC, canonical_id DESC LIMIT ?` query with the opinion
   `publish_mode` predicate in PostgreSQL and a cursor keyset. The materialized
   CTE fences the planner: on the 300,000 + 5,000 row PostgreSQL 17 fixture the
   fixed query uses `Bitmap Index Scan on idx_og_objects_kind_owner` with
   `Execution Time: 8.077 ms` (7.943 ms with a cursor), no `idx_og_objects_updated`.
2. Route `section=opinion` through `listFrontOpinion`, with a batch of at
   least `frontOpinionBatchMin` (25) and a `NextCursor` only when another
   opinion publication remains after the last row scanned.
3. Add optional `RespondsTo *types.OpedRespondsTo` (`json:"responds_to,omitempty"`)
   to `publicationManifest`, `FrontStory` and `frontManifestFields`, populated
   only for opinion rows with a non-empty link; older opinion pieces fall back
   to their stored version metadata link.
4. Add `TestOpinionFrontSectionPlanAvoidsUpdatedAtFullTableWalk` with 12,000
   captures and 300 non-opinion publications: on the pre-fence query it fails
   with `Index Scan Backward using idx_og_objects_updated`; with the fence both
   the nil-cursor and cursor `EXPLAIN` plans avoid `idx_og_objects_updated` and
   use `idx_og_objects_kind_owner`, and `ListFrontStoriesInSection(ctx, 3, "",
   FrontSectionOpinion)` returns an empty `[]` in under 1 ms (timer 0.70 ms).
5. Keep `frontPublicationWindowSQL` and the retrieval schema unchanged. No
   `CREATE INDEX` is added: `Bootstrap` DDL over millions of rows takes minutes
   (retrieval_schema.go:24), and the query fence needs no DDL to take effect on
   deploy.

## Remaining error

Not yet proved on staging (this change was not pushed). An empty Opinion section
still scans the few thousand `choir.publication` rows to apply the JSON
`publish_mode` predicate, which takes milliseconds; a partial expression index
is deliberately not added because `metadata::jsonb` casts are not safe in a
partial index predicate and an index build over live rows would not be
instantaneous on deploy.
