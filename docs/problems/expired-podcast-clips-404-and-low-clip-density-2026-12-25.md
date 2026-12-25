# Expired podcast clips return 404 and podcast clip density is low (2026-12-25)

Status: fixed in lane podcast-clip-liveness-density, not yet deployed. Mutation
class: orange.

## Problem

Autoradio can offer a podcast clip whose publisher enclosure no longer exists,
so the listener taps play and hears a failure, while the full episode may still
play from the feed. On 2026-12-25T11:13Z, probing all 36 public clips from
`https://choir.news/api/platform/podcast-clips?limit=100` returned 33 HTTP 206
and 3 HTTP 404. All three 404 clips were from Bloomberg News Now: their
`podtrac -> swap.fm -> omny.fm` redirect chain ended at a deleted hourly
bulletin (HTTP/2 404). The owner hit one in Autoradio while the full episode
played. The clip store has no way to retire a permanently dead enclosure, so a
404 clip stays in the public read until its story leaves the front.

At the same time public clip density was only 36 clips across 21 stories
(146.8 minutes in all). Three caps held it there: `podcastClipsPerStory = 3`
(`internal/platform/podcast.go`, `podcast_read.go`),
`programmeMaxClipsPerCand = 3`
(`internal/agentcore/api_autoradio_programme.go:200`), and the programme
director prompt telling the model "one or two clips in all"
(`internal/agentcore/api_autoradio_programme_input.go:367`).

## Evidence

- Live public read, 2026-12-25T11:13Z: 36 clips, 21 distinct stories,
  146.8 minutes; 33 `HTTP 206`, 3 `HTTP 404` (all Bloomberg News Now,
  `podtrac -> swap.fm -> omny.fm -> HTTP/2 404`).
- `internal/platform/podcast.go:57` (`podcastClipsPerStory = 3`),
  `internal/agentcore/api_autoradio_programme.go:200`
  (`programmeMaxClipsPerCand = 3`),
  `internal/agentcore/api_autoradio_programme_input.go:367`
  ("one or two clips in all").
- `internal/podcastworker/fprepair.go` downloaded the enclosure for repair and
  counted a permanent 404/410 only as a generic failure.

## Fix

1. **Permanent dead-clip pruning.** `PrunePodcastClips(ctx, []PodcastClipPruneIn)`
   in `internal/platform/podcast.go`, the operator route
   `POST /internal/platform/operator/podcasts/clips/prune` (proxy and platform
   handler), and the worker client. Validation is fail-closed: a valid
   `clip_id`, a `status_code` of strictly 404 or 410 (any other status is
   refused with HTTP 400 so a transient 403/429/5xx or timeout can never prune
   a live clip), and a bounded batch. Under `s.podcastFeedMu` it tombstones the
   `choir.podcast_clip` object (`Tombstone: true`), removes the clip id from
   its `clips:<story_route>` index if present, and resets `s.podcastCache`; a
   missing or already tombstoned clip is a safe idempotent no-op.
   `PutPodcastClips` fingerprint protections are untouched.
2. **Worker clip-liveness pass.** `internal/podcastworker/liveness.go`
   (`ClipLivenessChecker`) runs periodically (`ServeConfig.LivenessEvery`,
   default 30 minutes) using the existing SSRF-safe `netguard` HTTP client:
   `HEAD`, falling back to `GET` with `Range: bytes=0-0` on 405/501 and
   confirming 404/410 with a ranged `GET` so HEAD-rejecting CDNs or DAI chains
   are not falsely pruned, with redirects followed by the guarded client.
   Probes deduplicate by `AudioURL` within a pass. Only permanent HTTP 404/410
   confirmed by `GET` sends the clip ids and status codes to the prune route;
   403, 429, 5xx and transport/DNS/timeout errors never prune. The fingerprint
   repair pass reports a permanent 404/410 download separately instead of only
   as a generic failure.
3. **Higher clip density toward ~50% podcast airtime.** Raise
   `podcastClipsPerStory` and `programmeMaxClipsPerCand` from 3 to 6, and
   update the director prompt to aim for about half of the stretch's podcast
   airtime across varied shows and voices when relevant verified clips are
   present, without forcing irrelevant filler.
4. **Read-only live evaluator.** `scripts/status-podcast-density` reads the
   public clip list, probes each distinct `audio_url` by `HEAD` (falling back
   to `GET` `Range: bytes=0-0` on 405/501 and confirming 404/410 with a ranged
   `GET`), classifies 200/206 playable, 404/410 dead, other/error, and
   optionally reads `og_objects` 24h/7d counts and `vec_podcast_passages`
   coverage over `--host node-b`.

## Remaining

- Deployment and live proof that the liveness pass prunes the three dead
  Bloomberg clips and that the raised caps and prompt lift podcast airtime
  toward ~50% without irrelevant filler; tracked in claim
  `20261225T1235Z-podcast-liveness-prunes-404-clips`.
- Clips that stop working with a non-permanent status (403/429/5xx) are
  deliberately not pruned until the publisher says 404/410.
- Client-side `MAX_CLIPS_PER_STORY = 3`
  (`mobile/AutoradioLab/radio-writer.ts:78`) stays at 3 in this change so
  computers still on cap 3 do not 400-refuse client requests; server-side fill
  already serves up to 6 for candidates arriving without clips, and the mobile
  cap rises in a follow-up once servers run `>= 6`.
- `PutPodcastClips` supersedes a tombstone if a matcher without `Written` state
  (or after a matcher version bump) re-emits the same clip id; the next
  liveness pass re-prunes it if still 404/410.
- The liveness pass probes one 300-clip page from the default 72-hour front;
  clips beyond 300 or on older stories requested by route are not checked in
  Slice 1.
