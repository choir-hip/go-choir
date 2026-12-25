---
date: 2026-12-25
title: Autoradio rotates DJ voices naturally across segments (Exact Web Phase 1)
class: orange
---
What: Shared Exact only (`mobile/AutoradioLab/`, docs and this entry; no
`.swift`, `.kt`, contract, or native files changed). `voice-choice.ts` adds
`AUTO_VOICE_ID = 'auto'`, `DJ_ROTATION_CAST` (ten voices, Heart first, US/UK
timbres alternating), `COMPACT_ROTATION_CAST` (Heart, Miles, Maeve, Hadley),
`NATIVE_VOICE_MAP` (all ten voices to unique iOS Kokoro ids and Android TTS
slots), `currentVoicePreference()` / `loadVoicePreference()` (default `'auto'`
when absent, corrupt, or saved as `'auto'`; reset on sign-out/wipe),
`pickSegmentVoice(...)` (script voice wins, then explicit accessibility pin,
else rotation advancing from `castIndex`, skipping unavailable voices and
never repeating `lastVoiceId`), and keeps `currentVoiceId()` /
`loadVoiceChoice()` backwards-compatible as Heart for single-voice callers.
The Settings picker's row 0 is "Natural rotation" (selected by default;
preview plays Heart; subtitle names the active tier: ten voices, four voices
or one Heart voice) followed by the ten voices that can still be pinned;
`models.contract` renders `vpk.rows` dynamically and was left unchanged.
`deck-web.ts` rotates speech per segment by default (`preference`, `compact`
via `choirWeb.slow()`, and a data-saver/2g budget via `navigator.connection`
that keeps `'auto'` on Heart with no multi-voice downloads or prefetch while
still honoring an explicit accessibility pin; explicit `deps.voice` stays a
fixed test override), remembers one voice per `itemId` in a bounded 256-entry
session map so Back/restart/replay keeps its voice, records `lastSpokenVoice`
and `castIndex` per deck (reset on `wipe()`, with a wipe generation guarding
in-flight prefetch state), and when an auto-chosen voice fails before sound (including replays and
`NO_SOUND_MS` loading timeouts) replays the SAME item in the last good voice
and then Heart (may repeat that fallback voice to keep playback running; fails
cleanly if both fail). Heart is never removed from the session cast, failed
non-Heart voices are only marked unavailable once a fallback voice proves the
item speakable (so an unspeakable item bans no voice), and a failure while
paused parks any fallback until explicit resume and never advances aloud to the
next item while paused. It measures cumulative `switchMs` at real first sound onset (using the
player's first-sound clock when available, excluding paused time before sound,
and retaining wait across fallback attempts), records zero-PII voice telemetry (explicitly pinned segments excluded from
`consecutiveRepeats`), and prefetches the next held speech item's rotated voice
in both `startSpeech` and `enqueue` without duplicating loaded/in-flight
voices. `mesm-tts.ts` adds cache-only `prefetchMesmVoice(voiceId)` (same-origin
`verifyMesmAssetBase` gate, `.pdn` files only, never loads a second WASM
engine), passes `AbortSignal` through asset fetches so a superseded voice load
aborts on rapid skip, caches verified shared assets/modules/the v3 runtime per
loader (Heart fetches no `/pv/` or `/voices/` file; switching fetches only the
new Phonon `.pdn`), and calls an old engine's `release()` before replacing it
so only one voice's buffers stay referenced. `telemetry.ts` adds allowlisted
`voice` events plus `recordVoiceSegment` / `voiceRotationStats` (`segments`,
`rotations`, `consecutiveRepeats`, `distinctVoices`, `switchMsMax`), reset on
sign-out/wipe and `wipe()`. `voice-choice.ts`'s default previewer reference is
now lazy to avoid a module-init cycle on standalone `voice-demo.test.ts`
imports; `deck-web-audible.test.ts` pins its engine-load rig to Heart so its
loading assertions stay isolated from rotation. No switch or flag: rotation is
on for every listener by default.
Why: Owner directive (2026-12-25): "podcast/radio should have many voices,
never a single voice; the AI DJ voice should rotate naturally... across
segments (mesm voices / native voices), preserving voice choice
accessibility; no switch; measure." Previously every Autoradio segment spoke
in one default or pinned voice.
Proof: `bun test voice-choice.test.ts voice-demo.test.ts deck-web.test.ts
deck-web-audible.test.ts telemetry.test.ts settings.test.ts account.test.ts
mesm-tts.test.ts desk-listen.test.ts` in `mobile/AutoradioLab` at this HEAD:
283 pass, 0 fail, 2315 expect() calls, Ran 283 tests across 10 files;
`bun test radio-runtime.test.ts radio.test.ts`: 111 pass, 0 fail, 827
expect() calls, Ran 111 tests across 2 files.
Review-fix tests cover rotated-voice fallback (B1), stable per-item voice
(R1), superseded fetch abort + loader shared/runtime reuse (R2), data-saver/2g
Heart budget (R3), play-then-enqueue prefetch dedupe (R4), first-sound-onset
`switchMs` excluding paused time (R5), truthful tier subtitle and pinned
segment repeat exclusion (NITs). Measured with fake deck clock: four
consecutive speech segments recorded `segments: 4, rotations: 3,
consecutiveRepeats: 0, distinctVoices: 4, switchMsMax: 40`; compact
five-segment walk over the four-voice cast had `consecutiveRepeats: 0,
distinctVoices: 4`; an explicit `edwin` pin recorded `rotations: 0,
distinctVoices: 1, consecutiveRepeats: 0`; no-poll 45 s segment recorded
`switchMs: 100` (real onset) and a paused-before-sound segment recorded
`switchMs: 1100` after excluding 10 s paused. Loader reuse measured in Bun:
heart -> maeve -> heart on one loader called `loadParadee` once, imported
`v3/paradee.mjs` once and `pv/engine/pdn.mjs` once, fetched `v3/models/v3.pdn`
once and `voices/maeve.pdn` once, never fetched a Heart `.pdn`, and Heart alone
fetched no `/pv/` or `/voices/` file. Gates at this HEAD: `check-entries: ok`,
`check-doc-standing: 415 Standing lines ok`, `check-goal-files: 95 files
scanned, all goal files pass`, `guest-security-epoch: PASS: 32fe2e29a..HEAD
(security_epoch 129)`. No Exact build ran in the review-fix round (brief
forbade Exact builds); the pre-review commit's exact contract build printed
`[]`. Not proved: live browser audio in Chrome/Safari, live browser RSS and
publisher WASM heap reclamation (only one voice engine is referenced after
`release()`), real device switch latency, and Phase 2 native rotation.
Replaced: The single-voice default (Heart) and ten-row-only picker; web radio
previously used the listener's one voice for every segment.
Undo: `git revert` the commit (rollback: revert). `voice-choice.json` keeps
`v: 1`; an `'auto'` value read by older code falls back to Heart via
`resolveVoice`, so no stored-format migration is needed. Phase 2 follow-up:
native decks adopt `DeckItem.voice` from the same shared cast using
`NATIVE_VOICE_MAP`.
