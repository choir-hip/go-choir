---
date: 2026-12-28
title: Read public summaries between verified podcast clips in clean Exact 3
class: orange
---
What: The off-route Web client keeps one entry per distinct front route.
It reads the public headline and dek with Heart when no usable fingerprint
is supplied. The reader opens the canonical publication. The shared voice
catalogue now lives separately from device preferences.
Why: Podcast coverage alone left three upcoming rows on a 100-story front.
Proof: The same public inputs produced 99 upcoming rows with no external
media requests before Play. Eleven Bun tests, 65 shared voice checks and
26 Chromium checks passed. With the catalogue returning 503, Chromium
played two successive summaries using local Mesm assets and showed seven
upcoming rows at launch. See [logs](../evidence/exact3-clean-journey-2026-12-27/captures.sha256).
The build reported 114 warnings. No live activation, physical phone,
Safari, authenticated queue or full-article speech proof. Different routes
can still describe the same event. A refused range remains a visible error.
Replaced: Clip-only queue supply and direct dependence on account settings
for browser voice metadata.
Undo: Revert the summary change, including the catalogue extraction.

The initial queue now waits for both feed requests to settle. Previously
a fast front could permanently reserve matching routes for summaries.
The delayed catalogue test failed before this change. The fresh build
(114 warnings) passed 30 offline browser checks and 11 Bun tests.
Chromium cancelled the superseded reader request and kept playing the
next story. See the [browser log](../evidence/exact3-clean-journey-2026-12-27/delayed-browser-20261228.log).
A failed catalogue still permits summaries. A later successful refresh
keeps already queued rows stable. Revert this commit to undo the wait.

If a podcast host refuses the excerpt, the listener can retry or choose
the front summary (headline alone when there is no dek). That choice
replaces the failed clip in this queue and keeps the story and position
in the list. Previously retrying or leaving the story were the only
options. The [offline checks](../evidence/exact3-clean-journey-2026-12-27/summary-choice-20261228.log)
passed with 11 unit tests and 34 Chromium checks, including a host ignoring
Range, one episode request, new labels and automatic advance with one
Heard entry. The build reported 115 warnings. No live host or device
proof. Revert the summary choice commit to undo it.

A [second run](../evidence/exact3-clean-journey-2026-12-27/headline-refusal-20261228.log)
passed 37 Chromium checks. With no dek and voice assets blocked, choosing
the headline after an excerpt refusal showed Retry, cleared the narration
offer and made no further episode request.

Simplex now offers the shared narrator catalogue. Each new cut captures
the saved preference once. Pausing and resuming retains the original
audio. Changing the preference alone loads no weights. Heart remains the
default. The loader test failed before this change and now passes for ten
IDs and an unknown ID. Browser and live proof pending. Revert and publish
the prior preview to undo.

At a06bf0a100 the offline Chromium suite passed 121 checks with the packaged app. The earlier 22-test Bun run preceded the contract edit and missed a stale retry assertion. Using the local package with public resources, Chromium and WebKit
both kept Maeve playing during a change to Miles, then loaded Miles on Next.
The probe supplies an empty clip catalogue for this playback check. See
narrators-20261228.log and its companion script in the clean journey evidence.
No phone or listening-quality result is implied.

Two consecutive Hadley briefings fetched weights twice in the first build.
The renderer now retains one ready engine between cuts. It releases displaced,
failed and obsolete engines and clears the idle engine on final page exit.
A stale selection marks Heart in the picker. The retry test now checks the
failed branch including its saved voice. All 24 Bun tests passed. Revert
the narrator changes together and republish the preceding preview to undo.

With the same fixture sentence and public model files, Chromium and WebKit
each played ten distinct WAVs and requested nine Phonon weight files.
Two Hadley summaries used one weight request in the separate reuse test.
See narrators-all-20261228.log and the adjacent probe. Run the probe with
FRONTEND pointing at the installed frontend and STATIC_WEB at the packaged
preview. Repeat with THEME_BROWSER=webkit. Distinct audio does not judge
pronunciation or naturalness.

Published /exact3/ at 5b4db32984. The publisher passed 24 Bun tests, 122
offline Chromium checks and Paper health before and after the swap.
The public build and real front retained Maeve without autoplay in both
Chromium and WebKit. With only the clip catalogue intercepted as empty,
both browsers played the public model, retained the moving audio while
selecting Miles, and fetched Miles on Next. See live-voices-20261228.log
and voice-switch-live-20261228.* in the same evidence directory. Undo
with scripts/deploy-exact-web --site exact3 --rollback.
