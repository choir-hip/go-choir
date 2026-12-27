# Android clip relocation review findings (2026-12-27)

Standing: governing | kind: happened | settled-by: the Android clip host-JVM suite and `AndroidClipDecoder` compile check pass with every regression below

## Problem

Combined review of the Android fingerprint-matched clip work (`7df7f17171`) found six correctness and resource-safety defects in the Android-only path:

- `ClipFingerprint` is a process-wide singleton and kept one mutable FFT pair (`re`, `im`); concurrent `track` calls raced and produced corrupted frame tracks.
- `DeckController` dropped `clearEnd`, `seekBy` and `seekTo` issued while a clip was still locating, sending them to the stopped engine; the measured clip start also had to be retained for Previous after the Keep listening handoff.
- `prefetchHeldLocked` started a ranged fetch/locate for every held clip at once instead of bounding overlapping prefetch to the next eligible held clip.
- `HttpUrlClipFetcher` applied the deadline per attempt/read, so a retry or a trickling response could outlive the total fetch deadline.
- `AndroidClipDecoder` accumulated decoded PCM without a cap, and the locator did not reject oversized decoder output.
- `ClipLocator` wrote fixed `clipID.ext` files after wipe with no generation fence, and stale cleanup could delete a newer file for the same clip id; `release` also left located prefetch files behind.

## Evidence

Failure list written first and observed failing on the host JVM before the fixes (one worker, no daemon, build lock):

- `ClipFingerprintTest.concurrentTrackCallsDoNotShareMutableFftBuffers`
- `DeckControllerClipTest.seeksAndClearEndDuringLocateAreQueuedAndPreviousUsesMeasuredStart`
- `DeckControllerClipTest.prefetchIsBoundedToTheNextEligibleHeldClip`
- `DeckControllerClipTest.releaseCleansLocatedPrefetchFile`
- `HttpUrlClipFetcherTest.totalDeadlineBoundsATricklingBody`
- `HttpUrlClipFetcherTest.totalDeadlineIncludesTheRetryAttemptAndBackoff`
- `ClipLocatorTest.wipeDuringDecodePreventsAStaleFileWrite`
- `ClipLocatorTest.decodedPcmOverTheLocatorCapIsRefused`
- `ClipLocatorTest.repeatedLocateForSameClipIdKeepsNewerFileSafeFromStaleDiscard`

An additional integration regression, `DeckControllerClipTest.endingAClipKeepsANextPrefetchThatReusesTheSameClipId`, covers a held item reusing the active clip id without the old item's cleanup discarding the next prefetch.

## Belief and remaining error

The host JVM verifies the shared logic, HTTP deadline/fake-server behavior, locator file fencing, controller rules and that `AndroidClipDecoder.kt` compiles against the installed Android SDK platform jar. It does not verify MediaCodec output on a phone, a real device audio session or a live host; those remain unproved until the Android build and device proof.
