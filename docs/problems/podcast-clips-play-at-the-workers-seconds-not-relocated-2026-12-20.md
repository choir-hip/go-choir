# Podcast clips play at the worker's seconds without fingerprint relocation (2026-12-20)

Status: fixed-pending-device-proof (substrate fix written 2026-12-20; device
proof pending). Mutation class of this record: green (docs). Recorded before
the fix lands ([docs/memo-problem-documentation-first.md](../memo-problem-documentation-first.md)).

## Problem

Podcast clips played in Autoradio frequently start mid-sentence or play the
wrong passage (off by 10 to 74 seconds). The podcast transcription worker's
own word timestamps and fingerprints are accurate; the drift happens on the
phone because:

1. **Dynamic ad insertion (DAI) shifts the served audio file** relative to the
   copy the worker transcribed.
2. **The phone never runs fingerprint relocation.** `ClipLocator.swift` still
   lives in `mobile/AutoradioKit/Sources/AutoradioKit/Choir/ClipLocator.swift`
   with its unit tests (`ClipLocatorTests.swift`), but nothing calls it since
   the Swift-to-Exact deck flip on 2026-11-21/23 (`mobile/AutoradioLab/clips.ts:4-8`,
   `mobile/AutoradioLab/clip-play.ts:2-3`). Both `clipEntryOf` and the DJ
   programme writer pass raw `c.start` / `c.end` straight into `playRemote`,
   which executes `AVPlayer.seek(to: s, toleranceBefore: .zero, toleranceAfter: .zero)`
   on whatever DAI-shifted file the publisher currently serves.
3. **Repaired clips carry an additional offset before DAI.** For 113 of 1,177
   stored clips, the repair pass kept the original top-level `c.start` as clip
   identity and recorded the corrected bounds in `fingerprint.start` /
   `fingerprint.end` (`docs/reference/PODCAST-CLIP-FINGERPRINT.md:166-173`,
   which states the phone never plays from top-level `start`). Because
   `clipEntryOf` plays from `c.start` / `c.end`, repaired clips start off by
   up to −171 s to +164 s even before DAI shift.

## Evidence

Forensic audit on 2026-12-20 against Node B's `podcast_clips` / `podcast_episodes`
database, public enclosure URLs, and `internal/podcastfp.Locate`:

- **Enclosure churn (40 recent episodes):** Roughly half differed in byte
  length between the worker's recorded `file_bytes` and the live enclosure
  served on 2026-12-20, by up to ±4 MB (roughly ±260 s at 128 kbps). The rest
  were byte-identical.
- **Live relocation check (12 recent clips via `podcastfp.Locate`):** Nine of
  12 clips were shifted in the currently served file; eight were shifted by
  10 s or more. In every shifted case the head and tail fingerprint offsets
  agreed within 0.1 s (a constant per-file shift consistent with DAI or an
  edited enclosure):

| Clip | Show | Measured offset in served file |
| --- | --- | --- |
| `clip-ee4552db…` | Hold Your Fire! | 0.0 s |
| `clip-b1c73364…` | Super Data Science | 0.0 s |
| `clip-7d09ec80…` | CBS Evening News | 0.0 s |
| `clip-7413561d…` | Newshour | +70.4 s |
| `clip-02a9a43c…` | BBC Global News Podcast | +33.4 s |
| `clip-3eecb824…` | Newshour | +15.7 s |
| `clip-24f052b5…` | World News Tonight | −10.5 s |
| `clip-070e6063…` | Marketplace Morning Report | −60.0 s |
| `clip-63636463…` | Up First | −65.2 s |
| `clip-54f5c2ce…` | Consider This | −74.1 s |
| `clip-f13791af…` | WSJ What's News | −33.8 s |
| `clip-68e6fa27…` | Tech Brew Ride Home | −2.7 s |

- **Repaired-clip divergence:** 113 of 1,177 stored clips have top-level
  `start != fingerprint.start`, ranging from −171 s to +164 s (example:
  `clip-f13791af…` stores `start = 714.8` while `fingerprint.start = 688.2`, a
  26.6 s error before DAI shift).
- **Ruled out:**
  - Worker transcription / word timing: on the three byte-stable files,
    silence-detect places pause onsets within 0.1 s of clip start and 0.25 s
    of clip end (e.g. `clip-7d09ec80…` end `461.54 s` lands on silence
    `461.46–461.68 s`), and head/tail fingerprints match at `0.0 s` with
    peak `1.000`.
  - Units mismatch (s vs ms): seconds throughout.
  - VBR MP3 seekability: only 8 of 1,177 clips are marked non-seekable and are
    already excluded.
- **Unwired code paths confirmed directly:**
  - `mobile/AutoradioLab/clip-play.ts:18-22` (`clipEntryOf`) emits raw `c.start`
    and `c.end`.
  - `mobile/AutoradioLab/radio-writer.ts:111` (`clipLookup`) passes raw
    `k.start` and `k.end` and sets `relocatable: usable(k.fingerprint)`.
  - `internal/agentcore/api_autoradio_programme_serverclips.go:157,182` marks
    server-attached clips `Relocatable: true` based solely on fingerprint
    presence, without sending the fingerprint itself when the phone lacks it.
  - `mobile/AutoradioKit/Sources/AutoradioKit/Choir/ClipLocator.swift`
    implements ranged fetch, MP3 frame alignment, 16 kHz PCM decode, head/tail
    fingerprint search centered on `fingerprint.start`, and cutting the exact
    measured bytes to a local playable `.mp3` file, plus `offsetSeconds` — but
    has zero production callers since commit `4024ae23d` / `877b8b17d`.

## Belief

Wiring the existing native `ClipLocator.swift` (justified native boundary:
decoding compressed podcast audio to PCM for fingerprint correlation) into the
Exact deck before `playRemote` — and prefetching during the DJ lead-in so
transition playback stays gapless — will eliminate both the DAI shift and the
113-clip repaired-start bug in one substrate change, while giving "Keep
listening" the exact measured `offsetSeconds` so continuing into the full
episode resumes at the true end of the clip.

## Remaining error

- **Owner's specific played clips:** Not directly verified because the owner's
  run-sheet ops and deck journal live inside the guest VM tape (not read
  during this read-only host audit). Every clip passes through `clipEntryOf`
  or `radio-writer.ts` without relocation, so any clip from a DAI-shifted or
  repaired episode is affected.
- **Server-attached programme clips:** `api_autoradio_programme_serverclips.go`
  attaches clips for routes the phone did not supply, without carrying the
  `fingerprint` payload; wiring relocation must either include the fingerprint
  (or resolve it from `GET /api/platform/podcast-clips` by `clip_id`) so
  server-attached clips relocate on the same path as phone-supplied clips.
- **Android / low-RAM clients:** On iOS, `ClipLocator.swift` already exists
  and matches `mobile/fixtures/podcast-clip-fingerprint-v1.json`; Android and
  ultra-low-RAM thin clients (512 MB RAM) will either need an equivalent
  native locator or an explicit owner decision on whether a shared media/speech
  service cuts clips server-side.

## Options

1. **Wire existing `ClipLocator.swift` into the Exact deck (recommended substrate fix):**
   - Expose a narrow native op on `@choir/autoradio` (`locateClip` / `discardClip`)
     backed by `ClipLocator.swift`, called by `radio-runtime.ts` before
     `playRemote` (and prefetched in `prepareNext` during lead-in speech).
   - Center the search window on `fingerprint.start` (already what
     `ClipLocator.swift` does), play the exact cut local `.mp3` bytes, refuse
     or fall back to the full episode if head/tail disagree or miss, record
     `offsetSeconds` in the deck journal, and apply `offsetSeconds` when the
     user taps **Keep listening**.
2. **Short-term honesty guard (only if relocation is deferred):** Stop claiming
   `Relocatable: true` and offer clips as full episodes until relocation is
   wired.
3. **Server-side clip audio hosting (requires owner decision):** Serve cut
   clip audio from the platform/worker directly. Avoids phone relocation but
   reverses the 2026-11-17 decision not to host third-party podcast audio.

## Fix (2026-12-20, orange; rollback: revert)

The substrate fix (this lane's commit) wires the existing native `ClipLocator.swift` into the deck:

- `DeckItem` carries an additive `clipRecord` string (the clip's server row as
  JSON, fingerprint included) in `interface/deck.json`, `exact.json`, `deck.ts`,
  `deck-types.contract`, `Deck.swift`, the Apple adapter and Android's
  `DeckState.kt` / `DeckAndroid.kt`.
- Shared Exact (`clips.ts`, `clip-play.ts`, `radio-writer.ts`, `radio-runtime.ts`,
  `radio-bridge.ts`) always supplies the record (`clipRecordFor` / `ensureClipRecord`,
  one deduped `GET /api/platform/podcast-clips` on a cache miss, generation-checked),
  uses `fingerprint.start` / `fingerprint.end` instead of repaired top-level
  times, does not hold a clip ahead until its record is usable, and refuses to
  play a clip with no usable record when the locator is configured.
- On iOS, `Deck.swift` prefetches `locator.locate(clip)` when a clip is enqueued,
  plays the exact cut local file from 0 to its end (never the DAI-shifted stream
  at the worker's seconds), logs `clip-located offset_s=<seconds>` in the deck
  journal, discards the cut file on end/skip/wipe, and on "Keep listening"
  (`clearEnd`) lets the local clip finish with no interruption then continues
  the full episode at `clipEndInEpisode` on `resolvedURL ?? audio_url`. Refused
  locates and unusable records fail cleanly and advance; the lock screen's
  previous on a located clip seeks to 0.
- Android carries the schema field (compiles, schema-aligned) but relocation
  still waits for an Android-native locator (see Remaining error).

Status stays `fixed-pending-device-proof` until the Build 21 device play of a
DAI-shifted clip shows the logged `clip-located offset_s=` line and the accurate
opening/ending (claim `20261220T0615Z-podcast-clip-relocation-wired`).
