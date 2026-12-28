---
date: 2026-12-27
title: Clean Exact 3 Autoradio first journey on Web
class: orange
---
What: A clean Exact 3 Autoradio app at [mobile/Autoradio3](../../mobile/Autoradio3/app.contract)
implementing the first signed-out journey: public front and podcast clips
joined by canonical story route, real public audio playback through the
built-in Exact 3 `audio` element, one `Playing Next` queue with `Heard`,
on-air Play/Pause/Next controls, a pushed `/read?page=...` AUTOPAPER reader
using the resolved canonical Texture revision (`choir.texture_doc.v1` and
`render_model` blocks with source span identity retained), a persistent player
bar while reading, and browser/visible/window-close returns that preserve
radio scroll anchor, article position, focus and playback. It also adds a
dismissible signed-out public-paper banner, actual Rothko Triad palette and
brush PNG materials, reduced-motion gating, and a rerunnable Web proof harness
([journey.mjs](../../mobile/Autoradio3/journey.mjs),
[regressions.mjs](../../mobile/Autoradio3/regressions.mjs),
[domain.test.ts](../../mobile/Autoradio3/domain.test.ts)). Clip source
version and article revision stay separate (`clipVersion` vs
`articleRevision`); a newer resolved article is called out explicitly.
Why: Start the clean Exact 3 rewrite from the edited first journey and real
public reads, preserving the Autoradio/Autopaper visual standard without the
Exact 2 runtime, compatibility adapter, duplicate public-paper card or
TinyVoca. The clean slice also corrects a discovered version identity problem
and records the remaining Texture/theme/motion/phone/voice gaps before parity
claims.
Proof: Local lane only, no push/deploy/store action. Live signed-out proof
served the static Web build through a same-origin proxy to
`https://choir.news`; `exact check web .` passed (warnings tracked);
`exact --static-web build . --out /tmp/autoradio3-dist` passed; `BASE=... OUT=...
node mobile/Autoradio3/journey.mjs` passed at 430x932 and 1440x1000
(`journey.log`, recordings/stills and `captures.sha256` in
[docs/evidence/exact3-clean-journey-2026-12-27/](../evidence/exact3-clean-journey-2026-12-27/));
`AUTO=1` passed automatic advance while reading; `regressions.mjs` passed
empty overlap, stale resolve after Back+Next, and live-captured
older-clip-vs-newer-front version handling (v3 clip / v4 front / v4 resolved
note); `bun test domain.test.ts` 3 pass, 0 fail. Evidence record:
[exact3-clean-first-journey-2026-12-27.md](../evidence/exact3-clean-first-journey-2026-12-27.md).
Not proved: clean phone builds (macOS pressure; default `exact check ios/android`
refuses `node.Audio`/iOS backgroundModes without standalone source host and
Android refuses `scrollBy`), Android system Back / iOS stack Back on device,
native Mesm narration or voice rotation, full Texture renderer/editor,
theme/system parity, and sign-in/account access.
Replaced: Added a separate clean app; did not modify the parked staged preview,
Exact 2 app, production app, or the baseline records on the M0 branch.
Undo: Revert this commit in the lane; no deployment or runtime route exists.

On December 28 the clean prototype resumed after the 1.2 submission.
The queue now keeps every distinct usable front match in order, skipping
invalid intervals and duplicate IDs. Two new domain tests failed on the
five-track implementation. All five passed after the change. The static
Web build emitted 114 warnings. In headless Chromium the empty and ten-track
fixtures passed five checks, including nine upcoming rows in order. The live
stale-response case was not rerun. Clip supply still determines queue depth.
Recorded timestamps cannot verify shifted excerpts. Keep this prototype off
production routes until fingerprint relocation and narrated refill are proved.
Revert the queue change to restore the five-track sample.

Review follow-up on December 28 fixed cross-route clip collisions, repeated
Heard keys and reader identity refusal. A low queue refreshes on advance
or row selection and appends new matches without replacing the active row.
Six domain tests and 16 offline Chromium checks passed on the revised
build with 115 warnings. The dated logs and hashes preserve both runs.
Revert this follow-up to restore the one-shot queue.

A terminal advance now checks both lists even when the queue began with
one story. If a fresh row appears after completion, Play selects that row.
The terminal fixture failed before the change and passed afterward.
The replay fixture simulates media events and ignores transport errors.
The live journey now looks for the actual reader refusal state.

The subsequent 18-check offline run pressed Play after the terminal
refresh, observed Later on air, and confirmed one Heard entry. The initial
15-check and intermediate 16-check logs remain separately hashed alongside
the Play run. These synthetic events establish selection, not audible output.
