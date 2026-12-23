---
date: 2026-12-23
title: Exact Web speech and audio deck over mesm-tts
class: orange
---
What: `mobile/AutoradioLab/deck-web.ts` adds a browser `DeckPort`
(`createWebDeck`, singleton `webDeck`) that plays `speech` items through
`MesmTtsPlayer` with the listener's chosen voice from `voice-choice.ts`
(synchronously on Play, cached in memory and reset to Heart at sign-out) and
`audio` items through an HTML audio element (start/end/clearEnd/seek and failed
audio recovery), with a monotonic `started`/`sounding`/`ended` journal,
estimated speech duration/seconds and a place for sentence follow. On a browser
host (`AudioContext` present) `deck-native.ts` `deckPort()` returns `webDeck()`,
and `effectiveDeckState()` reads the live browser deck synchronously, because
the `@choir/autoradio` web substitute answers `why: "empty"` and would otherwise
shadow it; `radio-bridge.ts` uses it for `radioPulse`, `barRun` and
`radioPageFacts`, and `app.ts` `readerFollowShared` uses it for sentence follow.
`mesm-tts.ts` finds the inter-sentence stop window with `scheduler.yield()` or
a `MessageChannel` task (never a `setTimeout` Exact Web drops when an answer
settles); its optional deadlines tolerate a refused timer. One shared browser
`AudioContext` serves every sentence and auto-advanced item (stop disconnects
its own sources and resets the cursor without closing the context); the shared
`AudioContext` and `HTMLAudioElement` are unlocked synchronously inside the
user's gesture (`unlockWebAudio()` at the start of the radio play verbs and a
capture `pointerdown`/`keydown` listener installed by `webDeck()`). A locked or
suspended context never starts speech, claims `playing` or emits `sounding`:
the deck stays `paused_listener` and Play starts it once unlocked. A pause
during a pending `el.play()` ignores the resulting `AbortError` (and any
rejection after the token changed or while not playing) rather than failing
the item or auto-advancing. `radio-bridge.ts` loads the persisted Reading Voice
choice before speaking after a reload. Native iPhone and Android paths are
unchanged (`isWebDeckHost()` is false without `AudioContext`).

Why: the owner reported that audio was not playing on Exact Web and asked to
hook up the low-resource models; the 27 Apache-2.0 mesm-tts assets are already
served at `/mesm-tts/`, but the native deck package throws `NotSupportedError`
on web, so Play on Autoradio, Paper, Reader and the bar did nothing.

Proof: `bun test` in `mobile/AutoradioLab` (including `deck-web.test.ts`
W1 to W8: shared AudioContext reuse across auto-advance, no sounding/playing on
a locked or suspended context, pause-during-pending-play AbortError, and a
reloaded Reading Voice; `mesm-tts.test.ts` B1 with dropped timers), and
`bun exact.mjs contract build app.contract` (exit 0). Not proved: no live
browser listening run, no exact web `test web`/`agent web`, and no device or
simulator run in this lane; Phonon pronunciation by ear remains unproved.

Replaced: the browser's silent native deck port (`NotSupportedError` on Play);
native iOS/Android deck ports are untouched.

Undo: revert the commit; web Play returns to the native package port.
