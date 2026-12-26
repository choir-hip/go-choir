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
