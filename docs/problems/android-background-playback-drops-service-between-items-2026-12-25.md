# Android drops background playback at an item boundary (2026-12-25)

Status: a Kotlin-only fix is built and host-tested. It is not proved on the phone
([change entry](../changes/2026-12-25-android-background-playback-keep-service.md)):
the Motorola screen-off proof waits for the lead's APK build.
Mutation class: orange.

## Problem

With the screen off, the Android radio stops at some item boundary and cannot
start again until the screen is on.

## Evidence

Motorola `ZY22H5K8QR`, `news.choir.autoradio.lab.one`, `targetSdk=36`, Android 14,
screen off. It played from `04:10Z` to `04:28Z`. From `04:35:32Z` until screen-on
(about `04:42Z`), logcat repeated, about every 15 s:

```
W/exact: Android refused to start background playback
ForegroundServiceStartNotAllowedException: startForegroundService() not allowed due to mAllowStartForeground false: service news.choir.autoradio.lab.one/dev.exact.video.PlaybackService
```

The call path was `PlaybackService$Companion.claim <- DeckMediaEngine.prepareSession
<- DeckController.begin <- scheduleRetry`.

## Root cause (from source)

- `DeckMediaEngine.stop()` always called `releaseSession()`, which closes the
  playback claim. `PlaybackService.end()` then ran `finish()`:
  `stopForeground(STOP_FOREGROUND_REMOVE)` and `stopSelf()`.
- `DeckController.skip()`, `remoteNext()` and `finishFromEngine()` (every end and
  failure) called `engine.stop()` just before `playOn()`. So every item boundary
  destroyed the foreground service, and the next item called
  `startForegroundService()` from the background, which Android 14 refuses.
- A dry held list (shared code is still fetching the next item) had no window in
  which the service stayed.
- `scheduleRetry` repeated every 15 s for ever in the background, although no
  start can succeed there.
- `prepareSession()` also released the whole session before claiming focus again,
  which would end a live service.

## Belief and fix

Keep the media service across items; keep it for one non-extending 60 s window
when the deck runs dry (cancelled on `onSessionLost` if the service drops the
claim while dry); never close a live claim to renew audio focus; read
synchronous `context.visible` for foreground checks; and while not visible,
hold the item without a background retry timer (whether service or focus was
refused) and retry once when the app returns to the foreground.

## Remaining error

- Not proved on the phone (recipe below).
- A refill that takes more than 60 s while the screen is off still loses the
  service, and then waits for the foreground.
- The deck holds no wake lock between items. The 60 s timer counts awake time
  only, and a dozing phone may delay the refill itself. Not observed.
- A pause from outside the deck (the service dropping the player) still releases
  the session; the item is then held until the app is opened.
- The Android engine has no host test; only the controller's rules do.

## Motorola `ZY22H5K8QR` capture recipe

Monitor, each in its own terminal, saving the output:

```sh
adb -s ZY22H5K8QR logcat -v time -s exact choir.deck AndroidRuntime | tee deck-logcat.txt
```

Snapshots, before screen-off, at an item boundary, and at 30 minutes:

```sh
adb -s ZY22H5K8QR shell dumpsys activity services news.choir.autoradio.lab.one/dev.exact.video.PlaybackService
adb -s ZY22H5K8QR shell dumpsys media_session
adb -s ZY22H5K8QR shell dumpsys power
```

30-minute proof:

1. Install the APK built from the fix commit and record its SHA.
2. Unplug from the charger if adb runs over Wi-Fi (USB power keeps the phone from
   dozing; say which it was in the record).
3. `adb -s ZY22H5K8QR logcat -c`, then start the logcat capture above.
4. Open the app, start the radio with several items held, take the three
   snapshots.
5. Turn the screen off (`adb -s ZY22H5K8QR shell input keyevent KEYCODE_SLEEP`)
   and leave the phone for 30 minutes.
6. Wake nothing until the 30 minutes end. Then take the three snapshots before
   turning the screen on.
7. Pass: sound at the end; at least two `ended` lines and the following `started`
   lines with the screen off; no `ForegroundServiceStartNotAllowedException`;
   `isForeground=true` in the service dump; a `session-claim` only at the start
   and no `session-release` between items.
8. Also read any `held-dry`: a `started` should follow within 60 s, else
   `session-grace-released` is expected and the run records it.
