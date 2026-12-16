# M34 Choir self-citation baseline (read-only, corpus Postgres `graph`, taken 2026-12-09 ~22:10Z)

Standing: built | kind: happened | settled-by: read-only SQL counts on corpus Postgres graph, 2026-12-09 ~22:10Z

Method as M30: `BEGIN READ ONLY; SET LOCAL statement_timeout='120s'; ... ROLLBACK;` via ssh to the home host and `sudo -u postgres psql -d graph`. Exact counts, no sampling. Nothing written on the host. SQL reproduced below.

## Headline
The paper almost never cites its own stories. By relies_on edges: 1 edge ever, against 503,274 cites_capture edges (0.0002%). Last 24 h: 0 of 9,697 cite edges, 0 of 1,017 citing versions. Last 7 d: 0 of 85,943 edges, 0 of 7,457 versions. Not an undercount from late start: relies_on writing began 2026-11-10 (commit 2026-11-10 01:03 -0500, code in internal/platform/publication_reliance.go) and 9,559 of the 15,474 publications with cites were published after that date. The one edge was created 2026-11-10 10:28Z.

Cross-check independent of relies_on (captures whose canonical_url names an own-story route pattern, /pub/texture/ or the publication export path): 68 such captures all time out of 359,354 web captures (0.019%), 13 of 43,494 in 7 d (0.03%), 0 of the 24 h set. Only 6 distinct such captures were ever cited, by 8 citing versions in all time (0.014% of 55,670 versions with cites), and none in the last 7 d. Two hosts account for the 68 (49 and 19); host not stated here, and not verified which is the paper's own host or an alias, so 6 and 8 are an upper bound for own-story citation by URL. That the one relies_on edge is fewer than the ~6 cited own-URL captures means some were not on the paper's own host, were not published-state targets, or were self/duplicates (the step skips those silently; its log line was not read).

## Table
| window | cites_capture edges | citing versions | relies_on edges | publications relying | publications cited |
|---|---|---|---|---|---|
| 24 h | 9,697 | 1,017 | 0 | 0 | 0 |
| 7 d | 85,943 | 7,457 | 0 | 0 | 0 |
| all | 503,274 | 55,670 | 1 | 1 | 1 |

Windows use edge created_at. Publications (non-tombstoned) 15,622; 15,474 have at least one cites edge via has_version. cites_capture first written 2026-10-13. relies_on tombstoned edges: 0.

Shares: stories with >=1 relies_on over stories with cites: 24 h 0%, 7 d 0%, all 1/15,474 = 0.006%. relies_on edges per cites edge: 0 / 0 / 0.0002%. Per-story relies_on distribution: median 0, p90 0, max 1 (all windows); distinct stories ever cited by another: 1.

## Caveats
- relies_on began 2026-11-10; earlier stories (about 5,900 publications) cannot have the edge, so all-time is undercounted for that period; the URL cross-check has no such gap and gives the same answer (near zero).
- Capture identity is stable, so a capture first seen long ago counts at its first created_at.
- URL pattern match was on metadata text then canonical_url regex; a capture of an own story under a different URL form (short link, redirect) would be missed. Of 68, all 68 matched the canonical_url regex.
- The step only counts a citation when the cited route is an active, published story of the same owner; research may read own stories through other paths that leave no capture (not measured).

## SQL (all inside BEGIN READ ONLY ... ROLLBACK)
```
-- edges by window (W in 'all', 7d, 24h)
SELECT count(*) FILTER (WHERE kind='cites_capture'), count(DISTINCT from_id) FILTER (WHERE kind='cites_capture'),
 count(*) FILTER (WHERE kind='relies_on'), count(DISTINCT from_id) FILTER (WHERE kind='relies_on'), count(DISTINCT to_id) FILTER (WHERE kind='relies_on')
FROM og_edges WHERE kind IN ('cites_capture','relies_on') AND NOT tombstone [AND created_at>=now()-interval 'W'];
-- stories with cites
SELECT count(DISTINCT h.from_id) FROM og_edges c JOIN og_edges h ON h.to_id=c.from_id AND h.kind='has_version' AND NOT h.tombstone WHERE c.kind='cites_capture' AND NOT c.tombstone;
-- own-pattern captures
SELECT count(*), count(*) FILTER (WHERE metadata ILIKE '%/pub/texture/%' OR metadata ILIKE '%/publications/export%') FROM og_objects WHERE object_kind='choir.web_capture' AND NOT tombstone [AND updated_at>=... AND created_at>=...];
```
Queries are inline above.
