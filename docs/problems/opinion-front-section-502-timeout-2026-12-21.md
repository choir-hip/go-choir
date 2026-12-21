# Opinion front section times out with HTTP 502 on staging (2026-12-21)

Standing: governing | kind: happened | settled-by: a staging GET `/api/platform/publications/front?section=opinion` answering 200 promptly instead of a proxy 502, and the front tests proving one SQL query over 50+ non-opinion publications

Recorded before the fix lands
([docs/memo-problem-documentation-first.md](memo-problem-documentation-first.md)).
Mutation class of this record: green (docs). The fix is orange; rollback: revert.

## Problem

On 2026-12-21, `GET https://choir.news/api/platform/publications/front?section=opinion&limit=3`
timed out twice with `HTTP 502 {"error":"failed to list stories"}` after roughly
35 to 37 seconds, past the proxy's 30-second upstream deadline.

## Evidence

- The live staging request returned 502 twice, each after ~35-37 s.
- In `internal/platform/publication_front.go`, `ListFrontStoriesInSection`
  splits scored news sections into `listFrontSection` (bounded scans), but for
  `section == FrontSectionOpinion` it fell through to the unfiltered news-front
  loop.
- That loop calls `frontPublicationBatch(ctx, after, limit+1)`, so a
  `limit=3` request reads only 4 rows per query, and `frontPublicationBatch`
  walks `readNewestWindows` time windows. With hundreds or thousands of
  non-opinion `choir.publication` rows and few or no opinion pieces, one request
  made hundreds or thousands of tiny round trips until the upstream timeout.
- Opinion rows are stored as `choir.publication` objects with
  `publish_mode = 'opinion'` in `metadata`. The verified `responds_to` link
  was stored only in the version metadata (`versionMetadata.RespondsTo`), not
  in the hashed `publicationManifest`.

## Belief

Pushing the `publish_mode = 'opinion'` predicate into one keyset-paginated SQL
query, guarded by `pg_input_is_valid(metadata, 'jsonb')` for malformed rows,
makes an empty Opinion section one fast query instead of a walk over the paper.
Pinning the public `responds_to` link into new opinion manifests and reading
the stored version link as fallback exposes it on `FrontStory` for Autoradio
Magazine without changing normal stories or standalone essays.

## Fix

1. Add `frontOpinionPublicationSQL` and `frontOpinionPublicationBatch`: a
   single `ORDER BY updated_at DESC, canonical_id DESC LIMIT ?` query with the
   opinion `publish_mode` predicate in PostgreSQL and a cursor keyset.
2. Route `section=opinion` through `listFrontOpinion`, with a batch of at
   least `frontOpinionBatchMin` (25) and a `NextCursor` only when another
   opinion publication remains after the last row scanned.
3. Add optional `RespondsTo *types.OpedRespondsTo` (`json:"responds_to,omitempty"`)
   to `publicationManifest`, `FrontStory` and `frontManifestFields`, populated
   only for opinion rows with a non-empty link; older opinion pieces fall back
   to their stored version metadata link.
4. Keep `frontPublicationWindowSQL` and the retrieval schema unchanged.

## Remaining error

Not yet proved on staging (this change was not pushed). The SQL predicate still
scans `choir.publication` rows in one query until enough matches are found; a
partial expression index is deliberately not added because `metadata::jsonb`
casts are not safe in a partial index predicate.
