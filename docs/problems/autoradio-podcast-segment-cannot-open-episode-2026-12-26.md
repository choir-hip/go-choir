# Autoradio: a PODCAST segment cannot open its podcast episode

Recorded 2026-12-26 before the fix. Status: open until the landing is proved on
the deployed Exact Web radio and on an iPhone build.

## Problem

Owner report, 2026-12-26T09:10Z (`IMG_0997.png`): with a `PODCAST` segment on
air on the Autoradio page, there is no way to open the podcast episode the clip
was cut from. It fails on iOS and on Exact Web.

## Evidence

The screenshot, and three causes read from the code at `8f683c6b1`:

1. **The server drops the episode's identity.** The public clips route answers
   `feed_url` and `episode_guid`, but `platformClipsAnswer`
   (`internal/agentcore/api_autoradio_programme_serverclips.go`) does not read
   them, so `programmeClip`, `programmeSegment`
   (`api_autoradio_programme_lines.go`), the `ev["clip"]` payload
   (`segmentEvent` in `api_autoradio_programme.go`) and the stored segment record
   (`api_autoradio_programme_records.go`) do not carry them.
2. **The phone never names the episode on the entry.** `entryFrom`
   (`mobile/AutoradioLab/programme-model.ts`) sets `source.ref` to
   `clip:<clip_id>` with no `#pod:<feed>/<guid>` suffix, and `clipLookup`
   (`radio-writer.ts`) omits `feed_url` and `episode_guid` for clips the phone
   holds. So `audioSpec(e).episode_id` is undefined and `canOpenEpisode` is
   always false for a desk clip: neither "Open episode" control is drawn.
3. **The opener is native-only.** `openEpisodeOf` (`radio-bridge.ts`) opens the
   page through `nativeLater()`, which is null on Exact Web, so even an entry
   that does name its episode cannot be opened there.

## Belief

The data exists at the source and is dropped on the way. Carrying `feed_url` and
`episode_guid` to the entry's ref, and handing the screen the episode page's
address so `radio.contract` calls the shared `openPage`, fixes all three on both
hosts without any native change.

## Remaining error

Not reproduced on a device by the author; the causes are from the code and the
screenshot. Entries already on a run sheet, and segment records already written,
have no feed or guid and stay unopenable. A clip whose source gives no usable
`feed_url`, or whose ref would pass the 2048-byte bound, stays unopenable too.
