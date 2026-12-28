# Exact 3 listening controls

The first journey in the Autoradio 1 spec requires speed, seek and Previous.
The clean client at 1bd034a614 can play and skip ahead but has no such controls.
Use the already selected verified audio element. Check pause, restart at local
zero, bounded forward/backward movement, rate, and unchanged queue and media
request count. A cut must never seek into raw episode bytes. This is an orange
shared Exact change, reversible by reverting before public routing.

### Speed after reload

The clean client keeps speed only in component memory. The Exact 2 Web
player reads a saved preference. After selecting 1.5×, reopen the clean
radio and check the newly verified audio itself. Do not bring back the
last selection, a playing state or downloaded episode bytes on reload.

The public queue only offers Play now. Choosing a later story advances
past earlier rows and cuts off the current story. A listener who wants
the current story to finish cannot schedule the next one. Require a move
from the tail, unchanged current item and history, no duplicate after
refill, and Next consuming the moved item first.

Section-only stories have no path into radio. A reader must not have to
interrupt listening or lose the page to queue one. Check an existing
upcoming route moves once and an absent one inserts once. Check the
current item, paused element and section cursor survive selection, then
verify Next narrates the selected item. Keep earlier history out of the
action until replay has its own explicit treatment.

A successful Play next disables the focused Paper control. Exercise
Enter while narration advances. Require focus on the story's read
action and the same advancing audio node. Check the section insertion
path independently. Keyboard activation is separate from pointer focus.

### Reader queue access

A listener reading a section story has to go Back to queue it, although
the matching row stays mounted. Test Enter on the opened story, no
navigation or autoplay, correct queue head, disabled duplicate and Back
to the same section offset. Never offer another route on a failed resolve.
Direct articles outside the listing still need a separate source.

### Radio geometry and labels

On 020a9a4f98 the masthead overran its parent by 16px at 320, 390 and
1280px in the packaged browser probe. The padding sits outside its declared
width. The queue buttons compute centered text despite flex alignment on a
block button. The speed label announces “1 times”. Check the actual bounds,
left alignment in both lists, a centered Simplex glyph and the normal and
fractional speed labels. This is Web evidence only.

### Native admission at 81c3f0415d

[Probe](../evidence/exact3-clean-journey-2026-12-27/host-check-20261228.sh.txt)
and [results](../evidence/exact3-clean-journey-2026-12-27/host-check-20261228.log).
Run the script from the lane root with the pinned Exact 3 binary on PATH under
the Mac build lock. It checks disposable copies and publishes nothing.

The Web bundle passes Web checking. Both native hosts reject the TypeScript
import suffixes. Resolving imports without suffixes exposes an undeclared
prepareClips export. Keeping that helper internal exposes the fingerprint
FFT's dynamic typed-array write. Android also rejects fastSeek, scrollBy
and two background images. Removing Web-only dependencies from the shared
domain entry and isolating host audio work should be tested before changing
the signal processing code. These are the first surfaced errors. No clean
native build, playback, permission or renderer parity follows from this check.
