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
else rotation advancing from `castIndex` and never repeating `lastVoiceId`),
and keeps `currentVoiceId()` / `loadVoiceChoice()` backwards-compatible as
Heart for single-voice callers. The Settings picker's row 0 is "Natural
rotation" (selected by default; preview plays Heart) followed by the ten voices
that can still be pinned; `models.contract` renders `vpk.rows` dynamically and
was left unchanged. `deck-web.ts` rotates speech per segment by default
(`preference`, `compact` via `choirWeb.slow()`; explicit `deps.voice` stays a
fixed test override), tracks `lastSpokenVoice` and `castIndex` per deck (reset
on `wipe()`), measures `switchMs` from `startSpeech` to first `markSounding`,
records zero-PII voice telemetry, and fires a best-effort prefetch for the next
held speech item's voice when different. `mesm-tts.ts` adds cache-only
`prefetchMesmVoice(voiceId)` (same-origin `verifyMesmAssetBase` gate, `.pdn`
files only, never loads a second WASM engine). `telemetry.ts` adds allowlisted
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
deck-web-audible.test.ts telemetry.test.ts settings.test.ts account.test.ts`
in `mobile/AutoradioLab`: 213 pass, 0 fail, 1484 expect() calls across 8 files
(standalone `voice-choice.test.ts` 23/0; `voice-demo.test.ts` 7/0; extra
`mesm-tts.test.ts desk-listen.test.ts deck-web-audible.test.ts` 46/0).
Measured with fake deck clock: four consecutive speech segments recorded
`segments: 4, rotations: 3, consecutiveRepeats: 0, distinctVoices: 4,
switchMsMax: 40`; compact five-segment walk over the four-voice cast had
`consecutiveRepeats: 0, distinctVoices: 4`; an explicit `edwin` pin recorded
`rotations: 0, distinctVoices: 1`. Exact check:
`EXACT2=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src bun
exact.mjs contract build app.contract --json --errors-only` printed `[]`.
Gates: `./scripts/check-entries` ok, `./scripts/check-doc-standing` 415
Standing lines ok, `./scripts/check-goal-files` 95 files scanned, all goal
files pass. Not proved: live browser audio in Chrome/Safari, real device
switch latency, and Phase 2 native rotation.
Replaced: The single-voice default (Heart) and ten-row-only picker; web radio
previously used the listener's one voice for every segment.
Undo: `git revert` the commit (rollback: revert). `voice-choice.json` keeps
`v: 1`; an `'auto'` value read by older code falls back to Heart via
`resolveVoice`, so no stored-format migration is needed. Phase 2 follow-up:
native decks adopt `DeckItem.voice` from the same shared cast using
`NATIVE_VOICE_MAP`.
