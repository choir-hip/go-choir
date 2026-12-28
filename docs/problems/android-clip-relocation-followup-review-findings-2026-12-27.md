# Android clip relocation follow-up review findings (2026-12-27)

Standing: governing | kind: happened | settled-by: the Android clip host-JVM suite passes with every regression below

## Problem

Follow-up combined review of the Android fingerprint-matched clip work (`809606c85a` and the review corrections before it) found correctness and resource-safety defects in the Android-only path:

- `HttpUrlClipFetcher` cancellation only disconnected the currently stored `HttpURLConnection`; cancellation before the first connection or between redirects left the worker running, and neither executor was ever shut down.
- `DeckController` prefetch cleanup kept any prefetch sharing the active clip's clip id even when its owner item had been trimmed, and discarding prefetches by clip id could remove the active clip's file for the same clip id; prefetch owners were not distinguished in pruning.
- `remotePrevious` while a clip was locating called the stopped engine directly, so it did not override an earlier queued seek target and the stale target won when the clip started.
- `ClipLocator` built its temporary file name from the raw clip id; a hostile clip id with path separators could fail the locate or target a path outside the clip directory.

## Evidence

Failure list written first and observed failing on the host JVM before the fixes (one worker, no daemon, build lock):

- `HttpUrlClipFetcherTest.cancellationBeforeFirstConnectionDoesNotOpenTheHost`
- `HttpUrlClipFetcherTest.cancellationBetweenRedirectsStopsBeforeTheNextConnection`
- `HttpUrlClipFetcherTest.closeStopsInFlightFetchAndShutsDownExecutors`
- `ClipLocatorTest.hostileClipIdLocatesSafelyInsideTheClipDirectory`
- `DeckControllerClipTest.remotePreviousDuringLocateOverridesPriorQueuedSeek`
- `DeckControllerClipTest.trimDropsSameClipIdDifferentOwnerPrefetchWhileActive`
- `DeckControllerClipTest.trimWhileSameClipIdPrefetchInFlightKeepsTheActiveClipFile`
- `DeckControllerClipTest.releaseClosesLocatorFetcherExecutors`

## Belief and remaining error

The host JVM verifies worker cancellation before connect and between redirects, worker/watchdog executor shutdown on release, owner-scoped prefetch trimming without deleting the active same-id file, queued Previous overriding a pending seek, and safe temporary/final clip names. It does not verify MediaCodec output, a real Android audio session or a live host; those remain unproved until device proof.
