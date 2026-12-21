# Podcast clip locator: window ends at the clip's start, fetch is per byte, joint threshold refuses agreeing ends (2026-12-20)

Standing: governing | kind: happened | settled-by: the lead's live 12-clip probe against staging `/api/platform/podcast-clips` locating at least 10 of 12 clips with median fetch_ms under 1500 (claim `20261221T0318Z-clip-locator-live-reliability`)

Recorded before the fix lands
([docs/memo-problem-documentation-first.md](memo-problem-documentation-first.md)).
Mutation class of this record: green (docs). The fix is orange; rollback: revert.

## Problem

After the locator was wired to the deck
([podcast-clips-play-at-the-workers-seconds-not-relocated-2026-12-20.md](podcast-clips-play-at-the-workers-seconds-not-relocated-2026-12-20.md)),
a live probe of 12 clips on staging located 7 and refused 5. Three defects in
`mobile/AutoradioKit/Sources/AutoradioKit/Choir/ClipLocator.swift`:

1. **Window ends at the clip's start.** `locate` fetched
   `[rec.start - margin, rec.start + margin]` (margin 240 s). The end of the window
   was anchored to `rec.start`, not `rec.end`, so any clip longer than 240 s (10 of
   55 live staging clips, up to 898.6 s), or about 180 s with a pre-roll ad, has its
   tail outside the fetched bytes. Repro: Bloomberg Businessweek
   (`clip-e2ace761caffa0d78713200f`, 103.2 to 342.8 s): head matched at 0.99 with a
   +2.80 s offset, then refused with "the tail of the clip is not in the window".
2. **Per-byte fetch.** `URLSessionClipFetcher` iterated `URLSession.AsyncBytes` one
   byte at a time and appended each. A 7.68 MB window is about 7.7 million async
   iterations; World News Tonight (7.68 MB) took 29.8 s on gigabit fiber against a
   30 s request timeout, so on iPhone Wi-Fi or cellular it reaches
   `ClipFetchError.deadline`. The World returned a transient HTTP 502 that was never
   retried.
3. **Half-hop phase misalignment and joint threshold.** `ClipFingerprint` uses
   `frameLen = 1024` (64 ms) with `hop = 1600` (100 ms), leaving a 36 ms gap between
   frames; a DAI splice shifting audio by ~50 ms (half a hop) dropped correlation on
   the exact same episode from ~0.97 to 0.67–0.78. In addition, both ends had to
   clear `found` (peak 0.80, margin 0.19), refusing agreeing pairs such as BBC Global
   News Podcast (head 0.78 / margin 0.29, tail 0.81, offset 33.81 s) and Up First
   (head 0.81 / margin 0.44, tail 0.75, offset 16.14 s), and pre-roll DAI shifts up
   to +246 s exceeded the 240 s margin.

## Evidence

The live probe of 2026-12-20 (the lead's, 5 of 12 failed): the cases above plus the
World News Tonight timeout. Follow-up probing with quarter-hop phase search raised
The New Yorker from peak 0.67 to 0.99 and Vibe Coding from 0.78 to 1.00 on the same
downloaded bytes. The window arithmetic is in `ClipLocator.locate`; the fetch loop is
`URLSessionClipFetcher.fetch`.

## Belief

Fixing all four together takes the probe to 10 of 12 or better with median fetch
around 1.5 s. The remaining misses are expected to be real DAI changes inside a clip
(head and tail disagree by more than 0.3 s, or one end is absent), which stay refused.

## Fix

1. Window end is `rec.end + margin` with `margin = 300 s`, clamped to the file; one
   window is at most `32 MiB` (covering 15-minute clips plus 5-minute margins even at
   256 kbps).
2. A chunked `URLSessionDataDelegate` stream: refuses non-206 in the response
   callback without downloading the body, appends whole chunks, stops at the range
   length; one retry after 0.5 s on 502/503/504 or a transient transport error; never
   on 200, 4xx or cancellation.
3. Quarter-hop phase search (`0, 800, 400, 1200` samples = 0/50/25/75 ms), with a
   phase-0 fast path when both ends are `found` and agree within `agreeSeconds`.
4. Joint rule (`ClipLocator.jointRefusal`): accept when both ends are `found`, when
   one end is `found` and the other has peak >= 0.68 and margin >= 0.15, or when both
   ends have peak >= 0.72 and margin >= 0.18, provided head and tail offsets agree
   within `agreeSeconds`. `Match.found` is unchanged.

## Remaining error

Pre-landing live probe reached 10 of 12 `ok=true` (zero fetch timeouts; the 2
remaining refusals show genuine mid-clip divergence: Reuters World News head 0.92 /
tail 0.51 and Vibe Coding head 0.73 / tail 0.48). On-device iPhone verification
awaits TestFlight Build 23.
