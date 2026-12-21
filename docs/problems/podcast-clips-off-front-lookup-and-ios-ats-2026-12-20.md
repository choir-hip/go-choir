# Podcast clips skipped on the owner's iPhone: off-front lookup misses and iOS ATS blocks BBC (2026-12-20)

Standing: governing | kind: happened | settled-by: the next iPhone build's diagnostic report (Build 24) showing podcast clips from off-front stories and BBC podcasts starting, or its clip failures named by the new reason codes; claim 20261221T0515Z-podcast-clip-route-and-ats-fix | note: nothing here was seen on a phone after the fix

## Problem

On Build 23 the owner's Autoradio skipped podcast clips. The run sheet's clips were
all skipped or failed before any audio played. Two separate causes, and a third
fault that hid them.

1. **The clip's record was never found.** `ensureClipRecord(clipID)`
   (`mobile/AutoradioLab/clips.ts`) fetched only the unfiltered
   `GET /api/platform/podcast-clips?limit=200`, which is today's front page
   (58 clips). Every clip on the owner's sheet belonged to a story that had
   rotated off the front page, so the fetch missed, the id went into
   `missedIDs`, and `radio-runtime.ts` failed the entry with
   `'the clip could not be relocated'` before the native `ClipLocator` ever ran.
   `warmClipRecord` also never marked the deck dirty when a warm fetch landed, so
   a found record was not handed to `deck.hold()` for background prefetch until
   the start itself.
2. **iOS App Transport Security refused BBC's plain-http CDN.** Every BBC podcast
   redirects `open.live.bbc.co.uk` to `http://bbc.pdn.tritondigital.com/v1/variant/...`,
   and Triton Digital answers HTTP 403 if the last hop is forced to https. Build
   23's `Info.plist` had no `NSAppTransportSecurity` key, so ATS failed every BBC
   `URLSession` fetch with `-1022`.
3. **The failure had no name.** `reasonCodeOf` (`radio-runtime.ts`) mapped every
   clip failure (`'the clip could not be relocated'`, `'clip locate failed: ...'`,
   `'clip fingerprint unusable'`) to the generic `'failed'`, so the diagnostic
   report could not tell which step broke.

## Evidence

- The owner's Build 23 report `autoradio-diag-20261221T045849Z.json`: two skipped
  clips, `clip-3209864dd784557a01f4dd80` (World Business Report) and
  `clip-4d3a6c829773e854a2ec8f2c` (PBS News Hour), with the generic reason
  `failed` (the code that hid the cause); three more clips (all BBC) were ahead.
- Live staging probe, 2026-12-21: all 5 clips on the owner's sheet are absent from
  `GET /api/platform/podcast-clips?limit=200` and all 5 are present, with complete
  usable fingerprints, in `GET /api/platform/podcast-clips?route=<bare story route>&limit=20`.
  Every desk clip entry already carries its story in `cites[0].ref`
  (`pub:/pub/texture/<slug>@v<n>`).
- ATS audit of the 58 front-page clips: 8 are BBC podcasts and follow the
  plain-http Triton hop; 4 of the owner's 5 clips are BBC. Forcing https on the
  final hop returns 403 from Triton.
- Build 23's `Info.plist` has no `NSAppTransportSecurity`. Exact's
  `app.schema.json` supports `host.ios.appTransportSecurity` with
  `allowsArbitraryLoads`.

## Belief and remaining error

Belief: with the route lookup, the two skipped non-BBC clips find their records and
reach `ClipLocator`; with the ATS key, the BBC clips can be fetched. The fix is
proved only by unit tests here (`clips.test.ts` O1 to O4, `radio-runtime.test.ts`
T21, T22) and by reading the live responses.

Remaining error: what `ClipLocator` does with those fetched clips on a phone is not
shown (DSP, window and fetch faults may remain); `allowsArbitraryLoads` turns ATS
off for every connection the app makes, so first-party traffic stays https by our
own code and not by iOS; App Review must accept the justification
(`docs/ship/review-notes.md`, "NETWORK SECURITY").

## Clustering assessment (three bugs in one subsystem in a week)

Three podcast-clip faults in the week of 2026-12-14 to 12-21 in one subsystem
(clip playback on the phone):

1. the locator was built and unwired, so clips played at the worker's seconds on
   served audio that DAI had shifted (`docs/changes/2026-12-20-podcast-clip-relocation-wired-to-deck.md`);
2. `ClipLocator` itself: its DSP, its search window and its fetch of the episode;
3. this record: the clip's row is looked up by the front page only, and iOS blocks
   the plain-http host that carries the audio.

What they share: each was a link in one chain (find the clip's row, fetch its audio,
locate it, play it) that failed silently, and each looked like "the clip did not
play". The substrate fault is the chain's observability, not any one link: no step
named its own failure, so each was found only by the owner listening. This change
repairs that (distinct reason codes) beside the two causes. The next step is to
write the chain's per-step outcomes into the diagnostic report and read them there
before the next clip fix, not to patch a fourth link blind.
