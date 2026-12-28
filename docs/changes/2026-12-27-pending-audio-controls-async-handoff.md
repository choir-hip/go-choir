---
date: 2026-12-27
title: pending pause, Previous, seek and Keep listening controls across async audio handoff and clip locate
class: orange
---
What: `Deck.swift` keeps the latest audio intent (`PendingAudio`: absolute seek/seekBy target, clearEnd/Keep, pause/playing state) while a clip is locating and while the Keep listening handoff is starting, maps a locating clip's episode-time seek/Previous into the cut file's start position or keeps it, passes pause into player creation before the first play call, and carries seek/Previous through the fallback from the resolved URL to the clip's `audio_url`; stop, wipe and replacement clear the intent and the handoff Task guards before its fallback so no stale fallback plays over a new item. `RemoteAudioPlayer.swift` tracks startup-in-flight, pending seek, initial start position and boundary suppression: pause/level/held intent during `ready` or the initial seek is not overwritten by the start's tail, the latest seek supersedes or follows the initial seek, `clearEnd` during startup prevents a boundary being installed afterwards, and stop/replacement invalidates the start without leaking intent. Failure list and interleaving tests were added first in `DeckTests` (39-47) and `PendingAudioControlTests` (P1-P9); `docs/reference/exact/deck.md` and problem record `docs/problems/pending-audio-controls-lost-during-async-deck-and-player-transitions-2026-12-27.md` record the behavior.
Why: Review found Pause/Previous/seek during the async Keep listening handoff, and pending Keep/pause/seek while locating a cut, were lost by `RemoteAudioPlayer`'s `ready`/initial-seek/unconditional play tail and by `Deck`'s async locate/handoff paths (including the fallback URL using the original handoff start and stale fallback playback after stop/replacement).
Proof: Before the fix, `swift test -j 2 --filter PendingAudioControlTests` failed 8 tests with 15 assertions (P1-P7 red; P8 already guarded token isolation) and `--filter 'DeckTests/test(39|40|41|42|43|44|45|46|47)'` failed 9 tests with 16 assertions. After the fix, `/usr/bin/lockf -k -t 7200 ~/.cache/autoradio-mac-build.lock nice -n 15 swift test -j 2 --filter 'PendingAudioControlTests|DeckTests/test(39|40|41|42|43|44|45|46|47)|PlaybackContinuityTests'` executed 25 tests with 0 failures (18 new pending tests + 7 continuity). `swift test -j 2 --skip 'MailSealTests|ContentFullScreenTests|NavigationTests'` executed 1003 tests, 2 skipped, with only 2 assertions failing in `PlaybackContinuityTests.testForegroundDoesNotAutoResume...` when preceded by `Build3SeekLaunchTests` (the pre-existing ChoirApp `sessionReady`/level leak into `Deck.shared`; the test passes alone and in the focused run, and this change does not touch PlaybackContinuity or ChoirApp). An unfiltered `swift test -j 2` earlier hit a Keychain prompt in `MailSealTests`, and the untouched `ContentFullScreenTests`/`NavigationTests` contract checks had 12 pre-existing assertion failures; none are in the touched Swift deck/player or tests. `python3 -I scripts/check-autoradio-native-boundary` -> `native boundary holds` (ceiling unchanged at 30 files / 2760 lines / 12 names; both edited Swift sources are on the voice/deck list); `python3 -I scripts/check-entries` -> ok; `python3 -I scripts/check-doc-standing --base 865ab3fe62` -> 429 Standing lines ok. Not proved on a device or simulator: real AVPlayer readiness/seek timing and audible pause/handoff behavior remain outstanding.
Replaced: The ad-hoc handling where `Deck.act` sent controls straight to a stopped/old engine while locating or handing off, the handoff Task's original-start fallback without an intermediate stale guard, and `RemoteAudioPlayer.play`'s unconditional `wantPlaying = true`/`play()` and initial seek overwriting newer controls.
Undo: Revert `Deck.swift`, `RemoteAudioPlayer.swift`, the new `PendingAudioControlTests.swift`, the failure-list and interleaving tests in `DeckTests.swift`, the deck reference paragraph, the problem record and this entry; no data migration.

Follow-up review. Keep the iPhone fingerprint through session retries until
the cut is located. A player prepared while paused waits for resume before
producing sound. On Web, use the pending target for relative seeks until
episode metadata arrives. Android uses the fingerprint start for Previous,
carries seeks through the episode handoff and stops a late handoff only if
the engine still owns that generation. HTTP worker detachment and interruption
are serialized. The Web regression failed before the change. Both Web deck
suites passed afterward (59 tests). Native tests queued, device proof pending.
Revert this follow-up to undo it.

Session readiness follow-up. Keep Pause through session refusal and retry an
unloaded item on resume. A superseded remote resume cannot restart the player.
Only before preview synthesis, bind to the node established by startup while
preserving explicit-stop and account checks. Web retries a refused metadata
seek on canplay. The queue preserves the entire reply when enqueue starts an
item. Both Web regressions failed first, then 159 affected Bun tests passed.
On the parent candidate, 113 distinct Swift and 82 JVM tests passed. Native
tests for these additional cases are queued. No device claim. Revert this
follow-up to undo it.

### Native queue and route loss

Native enqueue dispatches without waiting for playback and now returns no snapshot. This preserves the last observed item, position and journal until the next native read. Web can still supply a full snapshot. System pause and engine loss invalidate deferred iPhone resume requests, and a refused session cannot resume audio. Deferred resume also notifies observers.

The native adapter regression failed before the change. All 165 focused Bun tests and 116 focused Swift tests passed afterward. The native boundary check passed. Real route loss and background playback on a phone remain unverified. Roll back by reverting this correction.

The generated package bridge also discards the eventual native Play reply. Both dispatch-only commands now leave the observed deck intact. System pause reaches the remote player during startup without recording a listener tap. A deferred resume checks ownership before and after session activation and reports refusal to the current deck so it remains paused and retryable. Two Play assertions failed before the correction. All 165 focused Bun tests and 117 Swift tests passed afterward, including a fake-engine refusal and retry. Actual device timing remains open. Roll back by reverting this correction.

Listener resume now uses the coordinator's explicit resume reason after an interruption without a resume recommendation. A held item retried by the listener carries the same reason. Automatic item starts keep their passive reason. Clip, episode and continuation startup share one pause policy so a system pause preserves continuity memory. The shared journal recognizes resume-session-refused. Focused Bun checks passed (165 tests). Coordinator and suspended startup tests are included for Swift verification. Revert the correction to roll back.
