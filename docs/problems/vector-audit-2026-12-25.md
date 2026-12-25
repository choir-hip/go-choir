# Vector audit: what has a vector, what searches cost, and what to fix

Read only on Node B, 2026-12-25 02:40Z to 03:35Z. "Built" below means in a
change of this date that is not yet proved live; each has its own record.

## In short

The vectors are sound: one model, complete indexes, and on 15 random captures
the index gave 150 of the 150 true nearest neighbours. What was wrong is around
them, in order of cost:

1. PostgreSQL has 4 GiB of cache for 35 GB of databases and reads 145 MB a
   second from disk.
2. The vector worker re-read whole tables after every publication, and new
   captures waited behind it, so most reached the event flush with no vector.
3. The story half of every search returned nothing for 14 hours, by our own
   change, and nothing alarmed.
4. A neighbour lookup counted the whole corpus before it looked.
5. Podcasts, clips, takes and public owner Textures have no vectors at all.

## What has a vector

| Text | Live objects | With a vector | New a day |
| --- | --- | --- | --- |
| Public captures | 449,033 | 448,990 rows | about 5,600 |
| Published story versions | 69,629 versions, 19,107 publications | 150,657 passages | about 340 stories |
| Corpus images | not counted | 250 rows | few |
| Podcast transcripts | 5,509 (mean 32 kB) | none | 344 |
| Podcast clips | 1,765 | none | 173 |
| Public owner Textures | 7 publications | none | few |
| Takes | 2, both deleted | none | none yet |

All vectors are EmbeddingGemma 2 Q8_0, `halfvec(256)`, one model hash, no
refused rows. The HNSW indexes are valid: captures 347 MB, stories 98 MB,
images 0.2 MB. pgvector is 0.8.7.

The transcripts are about 97,000 passages, some 44 million tokens. That is
about 35 hours at the 350 tokens a second measured for the embedder's four
threads, about 4 hours on the lead's Mac (3,000 a second), and nothing to pay
on either. The Mac makes them and corpusd imports them.

## What the searches cost (24 hours to 03:20Z, corpusd's journal)

| Operation | Calls | Median ms | 95th ms | Empty | Total s |
| --- | --- | --- | --- | --- | --- |
| Worker: sweep of both tables | 331 | 33,909 | 53,247 | - | 11,680 |
| Neighbours of captures | 1,579 | 2,371 | 12,911 | 209 | 5,487 |
| Embedding captures | 3,219 calls | 852 | 3,417 | 0 | 3,941 |
| Embedding story passages | 630 calls | 775 | 1,611 | 0 | 536 |
| Search: stories | 267 | 283 | 3,594 | 110 | 363 |
| Search: captures | 230 | 218 | 534 | 26 | 58 |
| Embedding a query | 270 | 85 | 907 | 0 | 59 |

The `embed_gap` lines are left out: their `ms` is the time since the pass
began, not the cost of a statement.

- Stories: none of 158 searches was empty before 2026-12-24 13:10Z; all 72 that
  ran to their end after it were.
- Neighbours: between 02:40Z and 02:47Z, 348 of the 534 captures the event
  flush asked about had no vector yet. From 02:53Z to 03:12Z most lookups named
  only such captures.
- Neighbours of a brief (at most four ids) by the index: mean 3.7 s, of which
  the count of the scope is most (5.9 s when run alone, against 0.9 s for the
  search itself).

## Who reads vectors

| Reader | Reads | State |
| --- | --- | --- |
| Event flush (`CaptureNeighbours`) | captures of some days, exact | waited on 2 and 4 |
| Research brief digest | captures of all time, index | failed at 8 s on 4 |
| Ranked capture search | captures and stories | lost its stories to 3 |
| Related stories | stories near a version | same statement as 3 |
| Published ask | stories | lost its stories to 3 |
| Image choice | images, exact (the index has never been used; 250 rows need none) | fine |
| Podcast matching | nothing: words only | see 5 |
| `published/search` | nothing: a linear text read | to be moved to vectors |

## Fixes, in order

| # | Fix | State |
| --- | --- | --- |
| 1 | PostgreSQL's memory limit 4 to 12 GiB (`postgres-page-cache-is-capped-at-4-gib-2026-12-25.md`) | built |
| 2 | The worker reads only what changed and embeds just-written captures first; the story search reads by distance, then asks who is public (`corpusd-story-search-returns-nothing-2026-12-25.md`) | built |
| 3 | The neighbour lookup's count (`capture-neighbours-count-the-whole-corpus-2026-12-25.md`) | built |
| 4 | Vectors for takes, transcripts, clips and public Textures, made when written; the backfill on the Mac; coverage and freshness for each table | being built |
| 5 | Podcast clips chosen by meaning, from the story's own vectors | after 4 |
| 6 | Podcasts and clips as sources that can be cited and related | the Textures lane, after 4 |
| 7 | An alarm when a vector read is empty or partial in most of an hour's calls | not started |
| 8 | PostgreSQL's planner and disk settings are near their defaults on NVMe disks: `random_page_cost` 4, `effective_io_concurrency` 1, `effective_cache_size` 4 GB, `work_mem` 4 MB. One at a time, after 1, since each can change a plan | not started |
| 9 | `vec_captures` and `vec_story_passages` were last vacuumed on 2026-12-16 | look again after 1 |

Fix 7 matters most for the next time: the search said "partial" on every call
for 14 hours and nothing read it.

## Not settled

- Whether a capture should wait for its vector at the flush. A change that did
  so is written and its review found three defects; it is parked until fix 2
  is live and the share of captures without a vector is measured
  (claim `20261225T0252Z-flushed-captures-have-their-vectors`).
- Recall was measured on 15 captures, without a scope or a day filter.
- How much of a capture its title and lead passage miss: the rest of a page
  has no vector and is found by words only.
