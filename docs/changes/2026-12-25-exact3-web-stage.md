---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots and a playback director for the radio window.

Why: The old launch path always focused Radio and the frame serializer had no production caller. Web needs a persistent trusted module and the playing document without a new window or a focus change.

Proof: Local Bun tests cover the adapters, generated browser bundle, playback selection, geometry and account changes. The local static build emitted 13 files. Signed-out playback, story display, pause and two-window reload worked locally. Visual inspection caught a retained launch overlay. Full browser sweep, auth and staging remain unproved.

Replaced: No deployment or native pin changed. The staging copy substitutes browser providers for native package imports.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through a65d944a3 showed that a persistent
Web module can run the shared desk. Review found that missing-file errors,
picked files, an origin grant on untrusted frames, stale restore replies,
retained window state and late downloads all crossed adapter boundaries.
The review fix makes those boundaries explicit. A new account starts with
its own frames and no active drag, tile, minimization or maximization.

Protected surfaces: WebAuthn and same-origin session cookies, generation
changes, frame storage, file selection, downloads and iframe isolation.
The server, native app and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests and static
browser checks. Chromium restored all 16 frames on a65d944a3. No signed-in
staging proof. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, bearer fallback, feature switch or
permission to deploy. The staged copy adapts browser effects only.

Before staging traffic, verify all four remaining boundaries.

1. Check web_previews and CSP frame-src against the opaque document PDF
   frame and YouTube embeds, including the YouTube referrerPolicy.
2. Check browser fetch handling of exactBodyTo and exactTimeout with real
   downloads, cancellation and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB exact-storage:<appId>
   without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads,
   downloads and desktop writes. In-memory generations alone cover one tab.
