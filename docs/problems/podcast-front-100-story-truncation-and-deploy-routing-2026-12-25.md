# Podcast front reads truncate at 100 stories and worker deploy routing misses podcast packages (2026-12-25)

Status: 100-story front truncation fixed in lane
`podcast-front-window-pagination` (not yet deployed); deploy routing gap
recorded for a RED follow-up once Seat 1 reviewer quota is restored. Mutation
class: orange (this lane).

## Problem

On 2026-12-25T20:18Z, after the `$0` Mac Metal backfill reached `5,665/5,665`
(`100.0%`) transcribed episodes in `vec_podcast_passages` and all `1,927` clips
in `vec_podcast_clips`, the public clips endpoint
`https://choir.news/api/platform/podcast-clips?limit=300` returned only `26`
clips (`61.8 min`) across `16` stories even though Postgres held `418` live
podcast clips created in the last 72 hours (`214` distinct stories, `272`
distinct episodes).

Two separate substrate gaps caused this and left `full-segment-v4` un-deployed
to both podcast worker service VMs:

1. **100-story front truncation across platform and worker.** Paper publishes
   `649` `auto` stories per 24 hours (`924` per 72 hours), so a single
   `ListFrontStories(ctx, 100, "")` call spans only `2h 50m`
   (`16:15:28Z`–`19:05:05Z`). Yet:
   - `Service.recentPodcastStories` (`internal/platform/podcast.go:1375`) called
     `s.ListFrontStories(ctx, 100, "")` once with no cursor pagination, hiding
     `392/418` (`93.8%`) of live 72-hour clips from
     `GET /api/platform/podcast-clips` and causing `PutPodcastClips` to reject
     stories older than ~3 hours despite its 30-day window.
   - `Client.Front` (`internal/podcastworker/candidates.go:87`) made a single
     unpaginated `/api/platform/publications/front?limit=%d` request.
   - `Matcher.Run` (`internal/podcastworker/matchauto.go:223`) and
     `Repairer.Run` (`internal/podcastworker/fprepair.go:123`) hardcoded
     `B.Front(ctx, 100)`, blinding both to stories during the 3–24 hour podcast
     publication lag.
2. **Podcast-worker deploy routing gap (not changed in this lane).**
   `.github/scripts/deploy-impact-classify` has no explicit `mark_host_os_only`
   rule for `cmd/podcast-*/*`, `internal/podcastexec/*`,
   `internal/podcastmatch/*`, `internal/podcastworker/*`, or
   `config/podcast-feeds.json`. On Slot 4 (`bf4dff5dd`, carrying `af3ce40c0`
   `full-segment-v4`), `deploy_host_os` evaluated `false`, leaving both
   `service-podcast-worker` (`node-a`, image
   `cmf7pqka7n6yzhbn7n8xpjm3q61hvy2a`) and `service-podcast-worker-b`
   (`node-b`, image `0h81bv98zlpv8c4qvl007qp21amiif1h`) on `3cd58e6ef`. Neither
   worker imports `autoputer`, and neither binary is inside the guest digest.
   Additionally, both workers are >88% idle (`11.8%` CPU on `node-a`, `1.4%` CPU
   on `node-b`) polling `500` feeds (`233` episodes/24h).

## Evidence

- Live Postgres `graph` DB (`node-b`, 2026-12-25T20:18Z):
  - `og_objects` `choir.publication` (`publish_mode='auto'`): `19,487` total,
    `924` in 72h, `649` in 24h.
  - Top 100 `auto` publications span `2026-12-25 16:15:28+00` to
    `2026-12-25 19:05:05+00` (`2h 50m`); `16/100` hold clips (`27` clips total,
    `26` served after `podcast-clips` filtering).
  - `og_objects` `choir.podcast_clip` (live, 72h): `418` clips across `214`
    distinct `story_route`s and `272` distinct episodes.
  - `vec_podcast_passages`: `5,665/5,665` (`100.0%`) transcribed episodes;
    `vec_podcast_clips`: `1,927/1,927` (`100.0%`).
- Live `deploy-impact-classify` on `617bf503f..bf4dff5dd`: `deploy_host_os=false`,
  `host_services=checkpointd` (neither podcast worker service VM rebuilt).
- Live worker processes (2026-12-25T20:18Z): `service-podcast-worker` (`node-a`,
  `11.8%` CPU, `500` feeds) and `service-podcast-worker-b` (`node-b`, `1.4%`
  CPU).

## Fix (this lane: item 1 only)

1. Replace the `ListFrontStories` page walk with lightweight
   `frontPublicationBatch` metadata scans (`podcastFrontBatchSize = 500`,
   safety cap `podcastRecentFrontScanMax = 5000`, covering >7 days at ~650
   stories/day and logging if hit before `cutoff`):
   - `recentPodcastStoryRoutes(ctx, window)` feeds the unfiltered
     `ListPodcastClips` read with zero version, manifest, hero, or entity
     queries.
   - `recentPodcastStoriesFor(ctx, window, needRoutes)` calls `frontStory` only
     for rows matching `PutPodcastClips`'s `needRoutes` and stops as soon as all
     requested routes are resolved.
2. Add per-key singleflight (`podcastReadCache.do`) with reset-generation
   fencing so concurrent cache misses coalesce into one refresh and a mid-flight
   `reset()` cannot cache a stale result, and update the cache-bound comment.
3. Batch `ListPodcastClips` reads through `loadClipsForRoutes` (one
   `getPodcastIndexDocs` call, one chunked `og.GetObjects` call for clips, one
   chunked `og.GetObjects` call for episodes) while preserving exact route,
   `stable`-first, `Support`-desc order and the `podcastClipsPerStory = 6` cap.
4. Paginate `Client.Front(ctx, limit)` in `internal/podcastworker/candidates.go`
   using `next_cursor` (up to `frontMaxPages = 10`, deduplicating overlapping
   routes and guarding against stuck cursors), raise `defaultMatchStories` to
   `800` (~24–30h at ~650 stories/day, covering the 3–24h podcast lag), pass
   `limit` / `defaultMatchStories` in `Matcher.Run`, `Repairer.Run`, and
   `BuildCandidates`, and raise `Client.Clips` `limit` from `200` to `300` so
   50-route batches × 6 clips/story do not truncate.

## Remaining

- Add explicit `mark_host_os_only` routing for `cmd/podcast-*/*`,
  `internal/podcastexec/*`, `internal/podcastmatch/*`,
  `internal/podcastworker/*`, and `config/podcast-feeds.json` in
  `.github/scripts/deploy-impact-classify` (RED change; deferred until Seat 1
  reviewer quota returns). Worker-side changes in this lane (`candidates.go`,
  `client.go`, `matchauto.go`, `fprepair.go`) roll out on a
  `deploy_host_os=true` deploy (such as Slot 6) until that routing fix lands.
- Expand the clip liveness pass (`internal/podcastworker/liveness.go:85`)
  beyond its single 300-clip page once live served clips exceed 300.
- Expand feed catalog and worker utilization beyond `500` feeds / `233`
  episodes/24h toward ~50% Autoradio podcast airtime (separate slice).
