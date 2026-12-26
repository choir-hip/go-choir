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

## Review findings (2026-12-26)

Recorded before the review fixes, on the first fix (`f21510d5e`). Same problem
report, two defects in that fix:

1. **The server's sheet entry loses the clip's playback and episode.** The
   programme route places each committed segment on the listener's server run
   sheet before the phone's own copy (a later place of the same entry id is
   answered `duplicate_id`), and a phone that adopts the server sheet
   (`RunSheetStore.adopt`, a full `sheet` stream event or a repair epoch) plays
   that copy. `programmeEntry`
   (`internal/agentcore/api_autoradio_programme_place.go`) still wrote
   `source: {ref: "clip:<id>", label: <segment title>, clip_id: <id>}`: it
   dropped the stored `clip_audio_url`, `clip_start`, `clip_end`, `clip_show`
   and the `clip_feed_url` / `clip_episode_guid` identity. Adopting the sheet
   therefore lost the clip's audio range, its show label and its episode page,
   and an old segment record (which has playback fields and no feed or guid)
   had to keep its playback with the plain `clip:<id>` ref.
2. **The phone validates a clip feed address with a different rule than shared
   `podcast-model.webURL`.** `programme-model.ts`'s decoder and `clipFromRef`
   used `/^https?:\/\/[^\s/]+/i`, which accepts a malformed `https://?x` as a
   feed identity, and `clips.ts` used the same loose check for held clips and
   stored `feed_url` unvalidated. A malformed feed address could produce a
   broken `#pod:` ref instead of playing the clip without an episode, and an
   invalid audio address from a decoded or held clip was judged by a different
   rule than the rest of the podcast code.

Belief: the server-sheet clip source must carry the same fields the phone's
`entryFrom` builds (`ref` with a bounded shared-Exact `#pod:` key, `label` the
show, `url`, `start`, `end`, `clip_id`) and keep usable playback when the
identity is invalid or too long; old records keep playback with the plain
`clip:<id>` ref. Both decoded and held phone clips must validate addresses with
`podcast-model.webURL` and preserve playback when the identity is invalid.

Remaining error after the review fixes: old entries already on a sheet stay as
placed; a phone-supplied clip's playback lives only on the phone, so the
server's copy of that clip has no audio URL or feed to include.
