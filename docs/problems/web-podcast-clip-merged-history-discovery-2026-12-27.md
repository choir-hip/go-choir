# A merged duplicate leaves story discovery but not clip discovery (2026-12-27)

Status: diagnostic record on `web-clip-merged-history-probe` atop
`e949a903d14278f9452ed7c6a6859dab17afc618`, before its characterization tests.
No runtime, policy or schema change. Not landed on main.
Class: red surface read only (public read boundary); this record is green.

## Contract as written

[Reversible merge](../changes/2026-12-22-story-version-churn-control-and-reversible-merge.md):
a merged duplicate "leaves the front list and related stories immediately while
keeping all versions/manifests and serving the old route with
`merged_into`/`merged_into_route`/`canonical_route`". The
[batch route change](../changes/2026-12-26-web-clip-batch-route-resolution.md)
keeps the duplicate's clips public while its own latest version and manifest
verify public, with no survivor visibility check. Neither says whether a
merged duplicate's *clips* should leave discovery.

## Observed (static reading of source; nothing was executed)

D is the merged duplicate, S the survivor.

| Path | D after merge | Why |
| --- | --- | --- |
| Front list | hidden | `frontRow` requires state `published` |
| Ask story rows, Related links computed fresh | hidden | same `frontStory` check |
| Related for D's own route, fresh walk | no links, no clips | `relatedWalk` returns early |
| Unfiltered `ListPodcastClips` | D's clips absent | `recentPodcastStoryRoutes` requires `published` |
| Named `ListPodcastClips` | D's clips served | `filterPublicRoutes` accepts `merged` |
| Ask / Related `podcast_clips` | D's clips served | same; this is discovery, not an old link |
| Direct clip read | served | same |
| Bundle, nav, permalink, version read, story blocks by D's route | served | `published` or `merged` |

S is checked only when the merge is made (`MergeDuplicatePublication`). After S
stops being public, D's reads are unchanged, and the bundle, nav and version
read still carry `merged_into` (S's publication id) and `merged_into_route` /
`canonical_route`. The route is `slugify(S's first title or slug)-shortID`, so
it carries S's title words in slug form. That is the one survivor-derived text
found on D's reads; no S title, dek, body, quote or audio URL field was found
there. Clip fields come from D's clip row and its episode.

`RelatedStories` for D has a second, already recorded path: the answer cache
key does not include publication state, so an entry stored before the merge is
served as-is for up to 5 minutes, including a link to S after S is withdrawn
([stale Related links](web-related-cache-stale-nonclip-links-2026-12-26.md)).

No publication writer for state `withdrawn` was found; the existing fixtures
set it directly. A private latest version of S is a real publish path.

## Hypothesised, not observed

- Lane CI will pass the characterization tests in
  `internal/platform/web_clip_merged_history_probe_test.go`.
- Whether serving a merged duplicate's clips in Ask and Related is intended.
  "Leaves related stories" names stories; this is an open policy question, and
  nothing here changes it.
- Whether the slug in `merged_into_route` after S is withdrawn matters. The old
  route of a withdrawn S is itself the same string, previously public.
- Citation cards on a D version that cites S were not traced (article citation
  resolution is a separate recorded gap).

## Calibration exclusion

These are pre-main diagnostics and are uncalibrated. The source was read before
any forecast could be precommitted, so no claim is entered in the ledger. The
CI result of these tests is excluded from calibration on timing grounds and
must not be reused to settle or support a later claim.

## Remaining error

No local Go build, `go test` or race run. Execution evidence is owed to lane
CI. No staging or live check.
