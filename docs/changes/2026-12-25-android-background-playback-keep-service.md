---
date: 2026-12-25
title: Android keeps the media service across items and short gaps
class: orange
---
What: In the Kotlin deck only (`mobile/exact-package/android/`), an item boundary ends the item (`stopItem`) and keeps the foreground media service and audio focus. A dry held list keeps them for 60 s (`SESSION_GRACE_MS`). Stop, wipe, release and two silent items release at once. Renewing audio focus no longer closes a live claim. With no session and no activity, a held item is not retried on a timer; it is retried once when the app returns to the foreground. `choir.deck` logcat lines record session and item events, with no titles, text or addresses.
Why: On the Motorola with Android 14 and the screen off, playback stopped and `startForegroundService()` was refused every 15 s until screen-on ([problem record](../problems/android-background-playback-drops-service-between-items-2026-12-25.md)).
Proof: Kotlin JVM deck tests and the four Bun deck and package tests pass, and the Android Kotlin type-checks against the lead's compiled Exact classes. Not proved: the Motorola 30-minute screen-off proof waits for the lead's APK build; the capture recipe is in the problem record.
Replaced: Ending the whole audio session at every item boundary, and the endless 15 s background retry.
Undo: `git revert` of this commit (orange; rollback: revert). No stored format, shared TypeScript, Exact pin or server change.
