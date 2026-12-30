---
date: 2026-12-28
title: Publish clean Autoradio3 at the separate Web preview
class: red
---
What: Replace the desktop adapter with public radio and reader. The local
Simplex menu selects persistent palettes and system, light or dark mode.
Full desktop opens Exact 2. Run scripts/publish-exact3-web for every release.
Why: The old preview forced colors. The owner observed slow menu activation.
Proof: Offline Chromium passed 55 playback and reader checks and persisted
Newsprint across reload. Five click-to-two-frame samples measured 91, 30,
29, 31 and 30 ms. 18 client tests, 172 desktop sync tests and 43 installer
checks passed. The compiler emitted 143 warnings. Live timing, device
typography, full desktop parity and the earlier delay's cause remain open.
Replaced: The adapted preview and its motion WASM requirement. Clean builds
require a hashed application module. Only the exact3 static install changes.
Conjecture: A direct shared-state menu can open under 200 ms on Chromium.
Protected surfaces: No proxy, auth, guest, root or Exact 2 release change.
Heresy delta: None. The owner reopened the isolated preview on December 28.
Undo: scripts/deploy-exact-web --site exact3 --rollback and revert the change.

Review follow-up. Scope generated media helpers and reject unrecognized
asset paths and install manifests. Require loaded brushes, post-render
focus and uninterrupted audio on palette changes. The calibration samples
came from the first run, the figures above from the release rehearsal.
Typography still uses system and serif families. Material parity is open.

Live proof on December 28. The isolated site serves ea6a12a4af. Chromium
at 390 × 844 measured 844 ms on one old launcher open and 80, 30, 31, 31,
31 ms on the new appearance menu. Both intervals cover the click through
the visible control and two animation frames. The menus have different
contents, so these samples cannot isolate a cause. The extended check
verifies no brushes on Newsprint and all three after returning to Rothko
and reloading. A real public reader route survived reload and Back.
See [the captured output](../evidence/exact3-clean-journey-2026-12-27/live-preview-20261228.log).
Paper stayed ready on 583eee8e7299 after the static swap. No service restart.
The full desktop link still goes to Exact 2. No iPhone or Safari proof.

Reading type follow-up (orange). The palette data already names the first
reading family. Conditional Exact classes now apply it to cards, articles
and radio text instead of forcing serif throughout. Chromium failed the
Chrome Pastel card on the prior release, then passed every card and theme,
including Signal to Newsprint on an open article. All 19 unit tests and 58
offline journey checks passed. The full shared Exact 2 rerun passed 3,866
tests with two skipped after a cold compiler timeout in the first run.
The platform still chooses fallback fonts. Roll back by reverting the type
change and publishing the previous preview.

Live reading type proof. [Selected output](../evidence/exact3-clean-journey-2026-12-27/live-type-20261228.log)
starts with the pre-fix Chrome Pastel failure, followed by the offline
rehearsal, the public Chromium run and a separate public WebKit run on
2f806ba4ee. The latter two measured median click-to-two-frame times of
32 and 29 ms. Both persisted Newsprint, restored three Rothko layers and
opened, reloaded and closed a public story. The brand masthead stays serif.
Reading family applies to article text, story titles and palette names.
This does not test an installed iPhone or the full desktop launcher.

### Appearance verification with an empty front (yellow)

The release check now reads the displayed radio heading and identifies
each palette name directly instead of guessing by font size. Preview paths
come from BASE. Against the public 2f806ba4ee build the populated journey
passed through story reload and Back. Intercepting the front with an empty
stories array reproduced the old heading timeout. The updated check passed
appearance and explicitly skipped the reader in that case. A simulated 503
failed verification. Revert the check to undo. No client or routing change.

### Complete reading stacks (orange)

Generate literal classes from the shared reading stacks. This replaces
first-token selection and the implicit serif fallback for unknown stacks.
Apply selection to the root, masthead and card subtitles too. The expanded
check failed on the previous default and passed for all choices in local
Chromium and WebKit. Static build still reports 143 warnings. Computed CSS
does not establish which fonts are installed. Public proof follows below.
Undo by reverting this change and restoring the prior preview.

Independent review identified that an incorrectly inherited card stack
would also pass while selected. Force a different page stack and check
both card labels for each of the nine unselected cards. All nine passed
locally in both engines. Set THEME_BROWSER=webkit for the WebKit run.

[Public release proof](../evidence/exact3-clean-journey-2026-12-27/live-stacks-20261228.log)
for 7a6ddc1353 now covers all nine unselected cards, reader reload and
Back in Chromium and WebKit. Median click to two frames was 31 ms and
29 ms respectively for the appearance menu. The release passed 19 unit
tests and 59 offline Chromium checks. No physical phone or full desktop
parity claim. Restore the prior preview with scripts/deploy-exact-web
--site exact3 --rollback.

### Keyboard dismissal and focus (orange)

Replace the manually layered appearance menu and delayed focus task with
an Exact dialog. Previously Escape left the sheet open and the underlying
screen remained interactive by keyboard. The old package failed the new
Escape assertion. The local static build passed in Chromium and WebKit
with focus on Done, return to Simplex after three dismissal paths and
native modal ownership. The open-reader scenario and playback fixtures
passed in Chromium. Physical phone and assistive technology checks remain
open. Undo by reverting the dialog change and rolling the preview back.

### Simplex motion on Web

Replaced both triangle characters with a 36-point three-blade drawing.
The Exact 3 component uses the projection, 12-phrase sequence, small-mark
amplitude and pose capture from AutoradioLab/tetramark.contract. Its own
frame task follows idle, playing and tray transitions. Static Web requires
finite paint values, so facing opacity rounds to 1/32. Coordinates remain
continuous. Reduced motion settles on a fixed pose. The reference JSON
records SVG polygon points in paint order from /exact/ at 390 × 844 dark
with reduced motion, before opening and 800 ms after opening Simplex.

The old preview failed the three-blade check. Packaged Chromium and WebKit
matched the 46 vertices in both poses. 28 Bun tests and 144 offline Chromium
checks passed. See simplex-projection-20261228.log in the clean journey
evidence. Moving-frame equivalence, launcher layout, fields and native
rendering remain open. Undo with scripts/deploy-exact-web --site exact3
--rollback and revert the change.

### One persistent mark and the on-air field

One dock now stays mounted from an empty queue through playback, Paper
and the reader. The menu sits above the moving mark. Dismissal records its
own clock for the 380 ms closing motion. Only idle, playing, opening and
closing are wired in this public player. The signed-out reminder sits above
the dock and the Radio scroller ends above both. The player uses the Exact 2
masthead ornament, type sizes, transport before text and measured on-air
contour instead of the window title strip. The appearance label moved into
the sheet. Full launcher, queue fields and voice/chat states remain open.

The two clients share the same color parser and Rothko geometry. The parser
moved out of themes.ts so painting does not import the signed-in client.
PaintedField uses the first nine coats with the two palettes' current
projection colors and three untinted brush layers. It lacks Exact 2's
tinted clipping and playing bloom. Revert to undo, or swap exact3-previous
using scripts/deploy-exact-web --site exact3 --rollback.

Packaged checks in field-dock-20261228.log cover 144 Chromium assertions,
both browser theme runs, 29 clean tests and 118 Exact 2 theme and field tests.
Public and phone verification pending.

### Launcher before Settings

Simplex now opens the three-column Exact 2 destination grid, its search
field and three quick destinations. The search and grid use their own
measured Rothko fields. Search covers the current public listing by title.
Selecting a second search result replaces the open reader. Settings opens
the existing appearance and narration controls, with Back to the launcher.
Radio and Paper stay in this client. The six other destinations open
their full-client addresses in new tabs pending the Exact
Texture implementations. Opener and referrer are suppressed
by the launcher. Same-origin sessions remain available. Private search, the second icon page, editable pins,
dragging, physical devices and app parity remain open.

The old Appearance-only build failed the nine-icon assertion. Undo by
reverting and republishing or scripts/deploy-exact-web --site exact3 --rollback.

Packaged launcher-20261228.log records 146 Chromium assertions including
keyboard search, 29 Bun tests and Chromium and WebKit theme checks.
Live proof pending.

Radio and both launcher cards now use shared four-point ground measurement,
seeded pigment, light and dark tiles, contrast checks and the solid coat
clip. This replaces the three untinted rectangular page masks on cards.
The preview stylesheet consumes the Exact custom property for the polygon.
Reduced transparency and tier one omit card strokes. The page ground still
uses the old masks. Playing bloom, device rendering and live proof remain open.
Both field tests and the mask URL test failed before the fix. All 31 Bun
tests and both packaged browser theme runs passed. Undo by reverting and
republishing or scripts/deploy-exact-web --site exact3 --rollback.

Short fields and tier one now use their actual four Ground coats. The
static compiler requires literal SVG alternatives, so the renderer maps
the shared ink and opacity values to the supported palette literals.
Recheck these arms when changing the shared palette or coat tables.
The 32-point fixture failed beforehand. Packaged Chromium and WebKit
now verify four computed opacities, opaque body color and absent wash
on a simulated slow host. Public and device proof pending.

The launcher replaces the desktop header with a 44-point close handle,
moves Full desktop to Settings and restores the second icon page. Reach
Choir Desk by scrolling or a page button. The three quick links sit below
the scroller. These remain fixed shortcuts with plain backgrounds. The
full client's recent page dock, draggable sheet and live bar behind the
modal are still open. Packaged and public verification pending. Roll back
with scripts/deploy-exact-web --site exact3 --rollback.

A space on page two left the second page visible with the first dot lit.
The whitespace regression failed on 353c3e090c. Preserve that page while
the grid remains and remount the grid on reopen. Page buttons focus the
first destination so the browser scrolls it into view. This removes the
relative scroll command. Chromium and WebKit passed the packaged offset,
focus, reopen and whitespace checks. Physical swipe and native hosts remain
unverified.

Packaged 353c3e090c passed 32 Bun tests, 146 Chromium fixture assertions
and both theme runs. The short-screen dock and page controls ran in
Chromium and WebKit. See launcher-pages-20261228.log. The pinned static
compiler reported 198 warnings. Before replacement, five public clicks on
5d980fd025 had medians of 29 ms in Chromium and 46 ms in WebKit.
This measures from click through two animation frames after the dialog
is visible. It excludes readiness, real phone input and screen scanout.

To replay, set FRONTEND to the absolute frontend directory with Playwright
installed. Copy menu-latency-20261228.mjs.txt and simplex-motion-20261228.mjs.txt
from docs/evidence/exact3-clean-journey-2026-12-27 to temporary .mjs files
and run each with node. The motion comparison uses synchronized animation
frame timestamps and performance.now in both clients. It samples idle blade
coordinates only. It cannot establish device frame rate or shading parity.

The public preview at 8d0be3702c passed Chromium and WebKit checks on
December 28. See launcher-live-20261228.log. Both browsers matched all
46 vertices in both reduced poses and the 34 idle and 28 opening and
closing samples. The transition probe taps the Exact 2 mark to close
and uses Escape on the preview because its modal still covers the bar.
The largest coordinate difference was below 0.001 in the 512-unit viewBox.
Median click through two frames took 31 and 72 ms respectively, with one
238 ms WebKit sample. These are automated measurements. A one-second
phone delay remains unexplained. The preview does not install Exact 2's
slow-host detection script. The tier-one check supplies the signal itself.

The second swap published 08a3672398. Both public browsers passed paging,
whitespace, reopening, theme, Paper and reader playback checks. The 34 idle
and 28 transition poses still agreed. Click medians were 31 ms in Chromium
and 55 ms in WebKit. See tray-live-20261228.log and simplex-exact2 and
simplex-exact3 captures at 390 by 844. The captures compare launcher layout,
not identical feed content. Settings now pads the palette name. The remaining
differences include the sheet material, quick-link fields, title metrics,
bar controls and private destinations.

The Simplex dock now uses the Exact 2 address and title paint for
Autoradio, Autopaper and Textures. The three buttons scroll horizontally
on narrow screens. The persistent bar uses a 48-point mark button and
a 52 by 48 captioned play or pause glyph. This replaces flat rectangles,
a 44-point mark target and the text-only play control. The public reference
probe and packaged results are in dock-paint-20261228.log. The old build
timed out waiting for the first tile path. Both packaged browsers matched
the three Exact 2 coat sequences and checked Daylight, scroll and clipping.
32 Bun tests and 147 Chromium assertions passed. The compiler reported
198 warnings. Public proof pending. The private recent-page list, full bar
interaction while the sheet is open and native hosts remain open. Undo with
scripts/deploy-exact-web --site exact3 --rollback or revert and republish.

### Shared page wash and launcher veils

The preview now calls AutoradioLab brushPaint for the page and groundPaint
and groundTones for the measured launcher and bar. These replace the
fixed black page overlays and flat sheet and bar in both Rothko palettes.
Stage the original masks once. Paint the entire rectangular mask viewport
to remove sharp edges from the square SVG ink. The new 120 × 40 raster
check failed on 1b4b45e5b2. Chromium and WebKit passed both orientations
and both veil checks on the packaged build. See ground-extent-20261228.log
in the clean journey evidence. 34 Bun tests passed. Public proof pending.
Undo with scripts/deploy-exact-web --site exact3 --rollback and revert.

The full coat comparison caught a further Daylight defect before release.
Chromium painted the seventh veil coat at 1 instead of 0.0512541.
The Web generator now selects the closest shared opacity at boundaries
halfway between the original values. The packaged Chromium check failed
on 23ece5a4c and passed after the change for all four page colors and
22 veil opacities per palette. The same preview rollback applies.

At fd348cdacc the release package passed 34 Bun tests, 147 Chromium
fixture checks and 84 theme checks each in Chromium and WebKit.
One earlier Paper excerpt start timed out on 23ece5a4c. A traced run
showed the selected excerpt advancing, then the unchanged suite passed.
The timeout cause is unresolved.

The paired Chromium comparison against live Exact 2 at 390 × 844 matched
all four page layer colors and widths, plus 11 path fills and opacities on
each of the bar and tray, in both Rothko palettes. Isolating the page
background gave zero differing pixels in WebKit and in Chromium Daylight.
In Chromium night 175 of 329160 pixels differed by one channel level at
most. This measures only the page wash. It does not compare whole screens.
See ground-pair-20261228.log in the clean journey evidence. Copy
compare-ground-20261228.mjs.txt and page-pixels-20261228.mjs.txt to .mjs,
set FRONTEND to the installed frontend and STATIC_WEB to the packaged
preview, and run with node. Repeat with DAY=1 for Daylight and use
THEME_BROWSER=webkit on the pixel probe. Unset STATIC_WEB for live pairs.

Public follow-up for the dock, wash and veil expedites. The isolated
/exact3/ preview served fd348cdacc. The public checks passed 94 assertions
in each browser including both palettes. Public summary playback continued
through Paper and reader in Chromium and WebKit. The live background
comparisons repeated the packaged pixel results. Median Simplex click
to two frames measured 33 ms in Chromium and 131 ms in WebKit on the Mac.
Paper health passed after the swap. See ground-live-20261228.log.
The full-width bar still clips the outside rim at the viewport edge.
Queue and reader surfaces and device performance remain separate checks.

### Measured Simplex stack

The public bar was flush against the edges. Use the Exact 2 side and
bottom insets, the page indicator above the controls, and a tray at 62%
of the viewport with a 12 point gap. Preserve the mark position on open.
Use measured extents plus bleed on all painted fields. Only the contour
and viewBox use four-point buckets. Clip the root to prevent focus from
scrolling it into the bleed.

The geometry check failed on fd348cdacc. Both packaged browsers passed
the lens checks and 34 Bun tests passed. In Chromium, all 99 paths,
view boxes and bounds matched live Exact 2 at 390 × 844, 320 × 568
and 1280 × 800. See lens-20261228.log in the clean journey evidence.
Copy lens-20261228.mjs.txt to a temporary .mjs file and run with Node,
FRONTEND pointing at the installed frontend and STATIC_WEB at the package.
Omit STATIC_WEB to compare live sites. The first build timed out returning
to Radio after queue exhaustion. The cause is unconfirmed. Public proof,
physical safe areas and the modal bar controls remain open.
Undo with scripts/deploy-exact-web --site exact3 --rollback and revert.

### Keep the shared ground through Paper and the reader

Up next and Heard now sit on one measured radio-queue-card in both
Rothko palettes. This replaces the individual outlined tiles. The reader
and Paper reveal the same page wash. Covered pages remain inert and
mounted at zero opacity so earlier content cannot show through.
The new queue check failed on fde45f1e08. The packaged build passed 151
Chromium checks, 34 Bun tests and 85 theme checks in each of Chromium and
WebKit. See queue-wash-20261228.log in the clean journey evidence. A
100-story fixture measured 16900 px of queue height. Native performance
at that size, the Exact 2 horizontal queue axis and live proof remain open.
Undo with scripts/deploy-exact-web --site exact3 --rollback and revert.

### Keep the player usable in Simplex

The signed-out notice now uses the shared card calculation seeded by its
message. One bottom stack positions notice, tray and player with 12px gaps
and one safe inset. This replaces the modal that covered the notice and
blocked playback controls. Radio still reserves space above the closed bar.

The previous package failed the notice gap check. The new package passed
34 Bun tests, 153 Chromium fixture checks including Play and Pause with the
tray open, and 91 theme checks per browser in Chromium and WebKit. With
34px substituted for the safe inset both measured 14px bottom clearance
within 0.05px. The Exact 2 comparison checked 99 paths, their view boxes
and bounds at three widths. See stack-20261228.log in the clean journey
evidence. Live and physical phone checks remain open. Undo with
scripts/deploy-exact-web --site exact3 --rollback and revert.

### Request phone insets and match notice visibility

The preceding package omitted cover and resizes-content in the generated
viewport. Set both on the root. Match Exact 2's empty-layer rule by hiding
the notice on tray open. On dismissal of the notice, focus the mark.
The outside press is out of the Tab sequence. The pinned Web shortcut
handles Escape even when focus leaves the root or is in launcher search.

The old package failed the viewport assertion. The replacement passed
94 static checks each in Chromium and WebKit, including the notice paths
and view box against shared groundPaint at three widths, 153 Chromium
fixture checks and 34 Bun tests. See viewport-20261228.log. The substituted
34px inset verifies arithmetic only. Physical phone keyboard, live proof
and non-Rothko notice paint parity remain open. Roll back with
scripts/deploy-exact-web --site exact3 --rollback and revert.

### Live stack comparison at 9b2e5a7dff

The isolated preview reported this commit. Paper health passed before and
after the swap. Both Chromium and WebKit passed 104 theme and navigation
checks, focused-search Escape at 320 by 568, the public queue contour at
336 by 16900, and playback with focus preserved from Paper and the reader.
At 390 by 844, the 28 sampled Simplex poses differed from Exact 2 by less
than 0.001 coordinate units in each engine. The Chromium comparison at
three widths matched the 99 bar and tray paths, view boxes and bounds.

For the raster comparison, open the tray over Radio in both clients.
Opening over Settings changes the height of the Exact 2 player and moves
the tray 46px. Isolating the two veils over grey at 390 by 844 gave peak
channel differences of 6 and 5 in Chromium and 2 and 2 in WebKit for
Rothko and Daylight respectively. Paint is close but not pixel-identical.
This check excludes the content above the veils and physical phone behavior.

See live-stack-20261228.log in the clean journey evidence. Run the adjacent
mjs.txt probes as .mjs with FRONTEND pointing at the installed frontend
and STATIC_WEB unset. Use THEME_BROWSER=webkit for the second engine and
DAY=1 for Daylight in veil-raster. The log suffix 1 denotes Daylight.

### Composite the two translucent fields separately

The Web package hints will-change opacity on the bar and launcher veil
groups only. This replaces default browser grouping for those two surfaces.
The same Exact 2 strokes, paths and opacity functions still supply the paint.
Ordinary cards and the tall queue keep default compositing.

The prior package failed the veil style check. In the browser experiment
at 320 and 1280, both palettes improved in Chromium and WebKit's counts
were unchanged. The actual static package against public Exact 2 at 320,
390 and 1280 differed on 149, 68 and 179 pixels in Chromium for Rothko
and 54, 0 and 0 for Daylight. Results vary with rendering context.
The build passed 34 Bun tests, 153 Chromium fixtures and 97 theme checks
in each browser. The hint can cost compositor memory. Device memory and
live results remain open. Roll back the preview and revert the change.

See compare-layers-20261228.log and paired-veil-20261228.log in the clean
journey evidence. Run the matching mjs.txt probes as .mjs with FRONTEND
set, W and H in pixels, DAY=1 for Daylight and THEME_BROWSER=webkit for
WebKit. Omit STATIC_WEB to compare deployed builds.

### Public comparison of the same build with and without the Web hint

At 184d64aa08 the public theme check passed 107 checks in each browser.
The public queue retained default compositing. Its nine measured paths
matched Exact 2 and Paper and reader playback preserved focus and address.
The Chromium tray and bar over grey matched Exact 2 at 390 and 1280 in
both palettes. At 320 the count fell from 28838 to 40 pixels in Rothko
and from 25066 to 54 in Daylight. WebKit counts stayed unchanged.
These are isolated fields. Other content and physical displays are outside
the comparison. Paper health passed before and after the swap.

See compare-live-20261228.log in the clean journey evidence. Run its
adjacent probe as .mjs with the full deployed SHA as argument, FRONTEND
pointing to the installed frontend, STATIC_WEB unset, THEME_BROWSER set
to chromium or webkit and W and H set to 320 and 568, 390 and 844 or
1280 and 800. Set DAY=1 for Daylight and unset it for Rothko.

### Continuous Simplex shading

The packaged preview now passes each projected blade opacity through
the enclosing box in paint order. The static compiler refused custom
properties on polygons. The former 32 steps lost subtle changes in
facing and introduced a fade error of up to 0.015 in reduced motion.

See blade-alpha-20261228.log and its companion probe in the Exact 3
journey evidence. Run the probe as .mjs with FRONTEND set to the
frontend directory, STATIC_WEB set to the package, THEME_BROWSER set
to chromium or webkit and CALM unset or 1. Against public Exact 2,
all four runs matched computed opacity at 84 samples each. The 34 Bun
tests, 153 Chromium fixtures and 98 theme checks per browser passed.
WebKit first missed the 200 ms threshold twice. Consecutive baseline
and candidate runs measured 76 and 69 ms medians. Timing under load,
native rendering and unsampled transitions remain open. Revert and
run `scripts/deploy-exact-web --site exact3 --rollback` to undo.

Public verification of `e03744338f` passed in Chromium and WebKit.
Each browser passed 108 theme checks, Paper and reader playback, and
28 matched poses each with and without reduced motion. The earlier
0.015 figure was a spot check, with only its summary retained. A clean
package run timed out once returning to Radio after restoring a removed
row. The full suite passed on the same package on rerun. Cause open.

For the separate raster check see `blade-raster-20261228.log` and its
two companion scripts in the Exact 3 journey evidence. Copy them into
an empty directory without the .txt extensions. Set FRONTEND to the
absolute frontend directory, STATIC_WEB to the verified package and
CALM=1. Run the .mjs with Node once per THEME_BROWSER (chromium and
webkit), then the .py with Pillow. For nine transition frames per
browser, applying the public Exact 2 opacity values directly to the
preview polygons changed zero pixels. Forcing opaque blades changed
341–353 pixels per frame. This isolates fade rendering on the preview
geometry. Whole-screen parity and native rendering remain open.

### Light the playing Radio card

The preview previously left the on-air card unchanged during playback.
Reuse its measured Exact 2 ground coats for the unbrushed playing layer
in radio.contract. The two Rothko themes supply the elevated fill,
accent colors, opacity and fast transition. Wait for playback to start.
Pause, Reduce Motion and the slow host tier suppress the light.

The packaged preview passed 34 Bun tests, 156 Chromium fixture checks
and 98 theme checks in each browser. The new fixture timed out waiting
for the absent layer on e03744338f. See onair-layer-20261228.log and the
companion .mjs.txt in the journey evidence. Copy the probe to .mjs and
run it from the repo root with FRONTEND and STATIC_WEB set to absolute
directories. For a deployed check unset STATIC_WEB and pass the expected
SHA. Both browsers matched the shared coat geometry and colors for both
palettes. Physical devices and live proof remain open. Revert and use
`scripts/deploy-exact-web --site exact3 --rollback` to undo.

### Let Radio scroll under the lens

Move the 191-point viewport cutoff to the two Exact 2 BarClear end
spacings and focus padding. Clip oversized stroke images to their bleed
box. On the measured tall queue this removes 5,120 points of invisible
overscroll without changing the paint math. The playing layer follows
On air, including resume and media pause, instead of prior play history.
The package runs the shared slow-host detector before field selection.

The candidate passed 35 Bun tests, 158 Chromium fixtures and 99 theme
checks per browser. See radio-edge-20261228.log. Run the radio-edge,
radio-inset and radio-slow companion probes as .mjs from the repository
root with FRONTEND and STATIC_WEB set to absolute directories. Run
radio-edge with THEME_BROWSER set to chromium and webkit. The last row
cleared the stack by 54–68 points across both phone sizes. The 34-point
inset and 4 GB memory signal were simulated. Public and physical device
proof remain open. Revert the Radio changes and use
`scripts/deploy-exact-web --site exact3 --rollback` to undo.

### Move the Simplex sheet with its mark

The preview previously switched the tray instantly. Stage Exact 2's
rise and fade definitions from transitions.contract. Normal motion
rises 16 points in 260 ms and exits 8 points in 200 ms. Reduce Motion
fades for 160 and 120 ms. A rapid reopen during the inert fade used to
retain page two despite the first indicator. Each opening now owns
the icon scroller. The player and mark stay mounted.

The packaged client passed 36 Bun tests, 158 Chromium fixture checks
and 101 theme checks per browser. In the journey evidence see
tray-motion-20261228.log. Run its companion as .mjs with FRONTEND set
to the frontend directory and STATIC_WEB to the absolute package
directory or unset for live. Both engines matched the reference timing
and endpoints. The normal exit uses ease-in on the Web Animation effect
and linear keyframes. These traces measure declared effects, leaving
frame delivery, live and phone proof open. Revert and use
`scripts/deploy-exact-web --site exact3 --rollback` to undo.

### Share the motion decision on slow devices

Simplex now uses the same slow-host reading as Exact 2 alongside the
system motion preference. The previous system-only check left the mark
rotating and the tray rising on a simulated 4 GB device. Only a system
request needs the retained fade because Web still runs exit animations
on a slow host. The two causes of reduced motion share the same frames.
Physical device and live results remain open. Revert and use
`scripts/deploy-exact-web --site exact3 --rollback` to undo.

Both packaged browsers held the idle mark and ran one 160 ms entry and
one 120 ms exit at simulated 4 GB. See slow-simplex-20261228.log in
the journey evidence for the paired Exact 2 traces.

### Reverse Simplex fades from the visible frame

With system Reduce Motion, closing mid-entry could flash to opaque
and reopening could jump to transparent. The Web package now
transitions the retained sheet’s opacity using the shared fade durations and curves.
Only first insertion gets a transparent starting style. Older Web
engines without starting-style may show the first entry instantly.
Normal motion and slow-only exits keep their existing renderer.

The packaged Chromium and WebKit checks paused entry at 60 ms and
checked both reversals against the presented alpha. All eight
uninterrupted comparisons matched the reference durations, easing and
endpoints. See tray-reverse-20261228.log and its paired probe in the
journey evidence. Physical devices and exact retirement frame remain
open. Revert and use `scripts/deploy-exact-web --site exact3 --rollback`.


The final staging comparison against 77ea4b76ea produced identical
app.contract bytes. The Web override uses the same parsed timing
values. On reversal the browser can shorten a fade, leaving the
transparent sheet inert until the normal 120 ms retirement. The
tray-interrupt probe records the three opacity samples. Run either
probe as .mjs with FRONTEND and the optional STATIC_WEB directory.

### Keep Rothko paint attached during reflow

While the shared contour is recalculated, size its drawing, wash and
playing overlay against the live box with Exact 2's bleed on both sides.
The old measured width could stick out by 320 px during a 640 to 320
resize. The Web package now uses FieldGround's relative sizing rule
while other hosts retain their existing numeric dimensions.

In Chromium and WebKit the 48 px synchronous error fell to zero.
Across six viewport changes with the queue scrolled, the maximum
observed size error fell from 320 px to zero in each browser. This
checks geometry, leaving perceived texture and device rendering open.
See field-size-20261228.log and run the field-check and field-scroll
companions as .mjs with FRONTEND set and STATIC_WEB pointing to a
package or unset for public. Revert and use
`scripts/deploy-exact-web --site exact3 --rollback` to undo.

The contour correction alone left up to 256 px without brush coverage
when a field grew. On Web each brush picture now keeps at least its
original size plus any growth of the containing drawing until the
shared brushTiles result arrives. Seeded origins stay fixed. This
extends Exact 2's resize behavior while keeping its settled paint.
The on-air test checks the settled rectangles with and without the
minimum and all three pictures on expansion. The field-tiles probe
found zero uncovered pixels on the queue and bar across six viewport
changes in packaged Chromium and WebKit. See field-tiles-20261228.log.
This measures picture bounds. Live and physical device proof remain
open. Use the same revert and preview rollback.

### Give the Radio queue Exact 2's initial seven rows (orange)

One wash stretched across 16,900 px on the live preview. With the same
dimensions the two public clients painted identical isolated Radio and
queue fields in eight Chromium and WebKit comparisons. To repeat, copy
card-pair-20261228.mjs.txt to a temporary .mjs and run Node with FRONTEND
pointing to the installed frontend, THEME_BROWSER set to chromium or
webkit, DAY and QUEUE each empty or 1. See card-pair-20261228.log.

Follow radio.contract's seven-row default and All/Fewer control. Counts,
playback and refill use the full queue. Removing row seven focuses its
newly mounted successor. The previous package failed the initial count
test. The candidate passed 37 Bun tests and 162 Chromium fixture checks
(queue-seven-20261228.log). Expanded lists can still be tall. Exact 3's
row layout and separate Heard section remain different. Live verification
of the control is pending. Revert and roll back the exact3 site to undo.

### Size Up next rows like Exact 2 (orange)

Stacked actions stretched the seven-row queue field to 1314 px.
Follow radio.contract's 64 px rows, number, metadata above a one-line
headline and horizontal actions. Keep the preview's separate Read,
Play now, Play next and Remove actions. The last three now use icons.
Long titles truncate earlier and keep their full accessible names.
Heard still follows Up next. No change to the shared field functions.

The old package failed the 320 px row test. The candidate passed 37 Bun
and 168 Chromium checks including control bounds at 320, 390 and 430.
With 99 upcoming stories the initial 390 px queue measured 606 px in
Chromium and 603 in WebKit. See radio-rows-20261228.log. Run the adjacent
probe as .mjs with FRONTEND, STATIC_WEB and THEME_BROWSER set for each
browser. Live and device checks pending. Revert and roll back exact3.

The Rothko list drops the ten-point row gap. Read now announces the
metadata inside the button alongside the full title. The compact draft
failed this check. All 169 Chromium checks passed after the correction
(see row-label-20261228.log). Same rollback.

### Switch between Up next and Heard on one Radio field (orange)

Replace the vertical stack with Exact 2's two destinations and ornament
geometry. The active list sets the field height. The other stays mounted
and inert. Back selects the pane containing the story before focusing it.
Use host scroll snapping and scroll only the inner horizontal view.
The custom spring, velocity threshold and moving petals remain different.

37 Bun and 175 Chromium checks passed. At 390 × 844 both packaged browsers
measured 540 px for seven rows, 112 for empty Heard and 540 on return.
Chromium also accepted a simulated touch swipe. See radio-axis-20261228.log.
Run its adjacent probe as .mjs with FRONTEND, THEME_BROWSER and optionally
STATIC_WEB. Live and physical checks pending. Revert and restore exact3.

Nearest alignment in the first draft shifted Radio vertically. The
revised axis preserves the outer offset across expanded-list switches
and Heard reader return. See radio-axis-scroll-20261228.log. Height
changes at the midpoint without Exact 2's easing. The shorter page
may clamp to its new end. Android scrollBy support remains open.

### Ease Radio pane height with the shared AxisView timing (orange)

Measure both nonshrinking lists independently. Transition the viewport
to the selected height over 200 ms with ease, replacing the midpoint
jump. Skip the transition for reduced motion and slow hosts. Leave
horizontal snapping, petal geometry and the shared paint functions alone.

37 Bun and 181 Chromium checks passed. Packaged Chromium and WebKit
sampled 10–11 intermediate heights in each direction, zero under
Reduce Motion and zero SVG extent error. See radio-height-20261228.log.
Run the adjacent probe as .mjs with FRONTEND, THEME_BROWSER and optionally
STATIC_WEB, with public stories. Device and live proof pending. Revert
and restore the previous exact3 package to undo.

The initial clean run failed the shared paint assertion. The yellow
fixture update waits for the viewport to match the populated list
and the full paint to arrive. The same package then passed 181 checks
(see height-ready-20261228.log). Revert the test change to undo.

Keep initial measurement still until horizontal movement or All/Fewer.
Skip height easing on reader return. The packaged cold-start probe
went from one height animation to zero. Both browsers cancelled
transitions paused at 80 ms when Reduce Motion was enabled, with zero
remaining animations in either direction. See height-interrupt-20261228.log.
182 Chromium fixture checks passed. The Simplex interruption test now
requires initial Close focus before paging. Both theme suites passed.
Same orange rollback.

### Deliver queue measurements after the resize callback (orange)

WebKit reported five undelivered resize notifications on the live
theme journey. A populated fixture reproduced one per load. Defer the
parent height write with a one-shot Contract task. The packaged theme
suite now loads a populated queue and still fails on any page error.
Four loads in each engine settled at 492 px with no errors. See
axis-cycle-20261228.log and the adjacent probe, run as .mjs with
STATIC_WEB, FRONTEND and THEME_BROWSER. Both theme suites, 37 Bun
tests and 182 Chromium checks passed. Live recheck pending. Revert
and restore the previous verified exact3 package to undo.

### Test the same fractional field sizes as Ground (yellow)

Use fractional DOM bounds for the on-air and signed-out field checks.
At 320.25 by 480.25 the previous integer check timed out in WebKit.
Both engines produced 324 by 484 before bleed, as Exact 2 specifies.
The new boundary case and full theme suite passed on the packaged and
public a04690110 in WebKit and Chromium. All 37 Bun tests passed.
See field-fraction-20261229.log and its adjacent probe. This explains
a reproducible timeout, though the original live frames were not saved.
Revert the test change to undo. Rendering is unchanged.

### Move the Radio ornament with the queue (orange)

The static ornament now follows horizontal travel from the last
snapped edge. Use Exact 2 GzhelAxis reveal math (six points of wing
travel and eight percent diamond growth at 30% of viewport width)
and each shared theme's return spring. Reduce Motion and slow hosts
keep the ornament still. Web scroll snap still owns the track, so
smooth button turns can also move the ornament and the spring starts
at the snapped edge instead of finger release.

See radio-wings-20261229.log and the adjacent probe. Run the probe as
.mjs with FRONTEND and THEME_BROWSER set and optional STATIC_WEB.
The fixture disables snap to hold intermediate positions. It checks
both directions, saturation, return transitions, rest and reduced
motion. Physical drag and native rendering remain unproved.
Revert and restore the previous exact3 package to undo.

Keep the moving wing lit until the track settles. The pane controls
still follow the midpoint for input. The radio-spring-20261229 probe
caught a dim dot after halfway and now checks both return directions.
Default Rothko produced a 0.645833 s linear() curve in both engines.
Other themes use their own settings with the shared resolver defaults.

### Compact Heard entries in the shared queue (orange)

Replace the checked, padded rows with Exact 2's kind label, semibold
headline, outcome and chevron. Use the whole row to read the story.
Keep the preview's show name and Read behavior. All themes use the
same row, dropping individual borders outside Rothko as well. The
empty state stays unchanged. Three default-size rows now occupy 164
points including pane padding, down from 247 at 320 wide.

See heard-row-20261229.log for packaged Chromium geometry and names
at 320, 390 and 430, and the adjacent probe for chevron activation
and Back focus in WebKit and Chromium. Run it as .mjs with FRONTEND
and STATIC_WEB set, or omit STATIC_WEB and pass the live commit.
It uses the public feed. Physical phones remain unverified. Revert
and restore the previous exact3 package to undo.

The visible summary caption now reads “Summary · Autopaper” so
it fits at 320 points. Read still announces “Story summary”.
The heard-width-20261229 probe logged about 151px in 182px available
for the public summary sample in both engines. Long podcast names
can still truncate to one line.

### Use Radio typography for Up next (orange)

Center tabular numbers in the Exact 2 index column. Use the body
token and semibold serif headline, with an uppercase kind above
public narration. Keep the preview's separate controls and show
plus duration for excerpts. At 320 points the second row has 84px
of text space. Summary fits in 64px where Story summary took 85.5px.
Long headlines still truncate visually. Read retains the full name.

See up-next-type-20261229.log for Chromium and WebKit at 320, 390
and 430. Run the adjacent probe as .mjs with FRONTEND, THEME_BROWSER
and optionally STATIC_WEB. It supplies synthetic stories and checks
the label width and title alignment. Physical phones remain open.
Revert and restore the previous exact3 package to undo.

### Open the Paper front from Simplex (orange)

The grid and dock now honor paper:front from an open section or its
reader. Replace the retained Paper entry after removing any reader,
clear the previous story focus and focus Radio at the top. Previously
these actions left the section in place. Reader Back keeps its usual
section and scroll restoration. This selects a route without forcing
a feed refresh.

See simplex-front-20261229.log and the adjacent .mjs.txt probe for
packaged Chromium and WebKit checks. Run as .mjs with FRONTEND,
THEME_BROWSER and optionally STATIC_WEB. The probe supplies a fixture
feed. The Chromium suite checks audio identity and ordinary Back.
Physical phone behavior remains open. Revert and restore the previous
exact3 package to undo.

Only restoring a specific story waits for listings. On a held feed
the Radio control now receives focus immediately. Browser Back after
the reader shortcut can leave two Paper entries in the stack. Render
the latest one, the entry already driving section and cursor. Both
engines showed one pane after Back and Forward in the packaged
paper-history-20261229 and paper-pending-20261229 probes. This does
not change the browser's history or remove older stack entries.

### K26 continuation after preview publication

The campaign and mission previously pointed the next session back to Radio
and reader checks. Both now require desktop windowed mode and the missing
in-client workflows before M3 acceptance. This changes planning only.

### Desktop Simplex dismissal

Chromium on Paper retained a fully opaque departing launcher five seconds
after dismissal, with its animation at zero and rectangular patches of
paint. The old path gave a renderer copy responsibility for finishing the
exit. Keep one inert tray mounted for the Exact 2 rise or fade duration
and retire it through the existing cancellable Exact task. Leave the mark,
brushes and field calculations unchanged. The browser test compares the
same Paper region before opening and five seconds after closing, and
checks for remaining copies. Live proof pending. Revert and restore the
prior preview with scripts/deploy-exact-web --site exact3 --rollback.

The three exit failures shared two independent owners of time and layout.
A renderer clone could remain opaque. A keyframe swap could reset opacity.
A timer started before style resolution could retire the last visible frame.
The sheet now reverses a CSS transition from its displayed opacity, leaves
the restored bar in flow, and stays mounted through the first completed
frame. The regression checks transitionend at zero opacity, including slow
and reduced motion, before checking the settled pixels.

The release rehearsal for fc763dd8c1 disproved frame counting as a
completion signal. On repeated 1440 × 900 Chromium dismissals a connected
frame at 0.134 or 0.261 opacity was followed by removal and transitioncancel.
The Web projector has no transitionend action. Observe computed opacity on
the retained sheet and return its visit to Exact after a zero frame. A
reopened visit cannot be retired by an older result. Native keeps authored
timing. The release check now repeats same-mark dismissal four more times.

Review exposed a boundary problem. The browser alone can report painted
opacity, but the shared app must also compile without a DOM and complete
when observation fails. Keep the retirement decision in Exact. Stage the
browser observer only for Web and use the native frame path for missing,
failed or stalled observations. Check the native stage for accidental DOM
access and repeat the Chromium exit under CPU throttling. This replaces
the native wall timer. An observation failure proves cleanup only.

### Desktop frames and pinned public reading

The clean client previously used one foreground route at all widths. At
840 CSS pixels on Web, give Radio, Paper and the reader floating frames.
Save position and size on release. The first press on covered content raises
the frame. Adjust exposes keyboard move and resize actions. Leave the
player mounted, pause it when closing Radio, and keep Simplex after the
last close. Keep a resolved publication version in another window for
comparison. Reject a mismatched permalink when loading a pinned address.

The packaged Chromium test in mobile/Autoradio3/desktop-check.mjs covers
movement, resizing, keyboard adjustment, reload, crossing the breakpoint
during resize, last close and revision comparison. The full theme check
passed on repeat after a search-clear timeout. Live proof pending.
Open documents and focus across reload, private workspace isolation and
drafts remain open. Revert this change and restore the previous preview
with scripts/deploy-exact-web --site exact3 --rollback.

The empty queue exposed an activation race. Chromium delivered the next
Enter to Browse Paper at 1892 ms and focused Paper at 1900 ms. The new
window was still inert. Raise it with the navigation change and let an
immediate queue action supersede deferred page focus. Assert the first
mounted queue control is interactive and receives the key itself.

The search-clear timeout was another delayed focus transfer. Input arrived
at 6104 ms, Close took focus at 6112 ms and the deletion key went to Close.
Cancel the initial focus task once the listener chooses the search input.
Check that the search field still owns focus when no matches appear and
that clearing restores Settings. Revert this focus change to undo.

### Shows inside the clean client

The Shows tile previously opened Exact 2. The clean route browses popular
shows, searches the directory, follows shows locally and reads publisher
feeds with the shared parser. Full episodes use the single player and queue.
The browser fixture verifies a follow across reload, unavailable media,
queueing without a media request and playback resuming after reload.
Publisher CORS, live audio, account sync, video and device proof remain open.
Revert this change and restore the previous preview with
scripts/deploy-exact-web --site exact3 --rollback.

Review found that a covered Shows route could lose resources, duplicate on
relaunch or close Paper instead. A publisher could also hold the loader
indefinitely or exhaust memory before parsing. Exercise stacked close and
relaunch, cancellation, declared and chunked oversized responses.

### Browser account in Exact 3 Settings

Red. The appearance panel handed account work to another client. The
conjecture is that the shared passkey ceremony and a fresh cookie read can
confirm sign-in and sign-out here, including when a finish reply is lost.
Protected surfaces are the existing session, assertion and logout endpoints.
No server, grant, token storage or routing changes. The only Web-specific
work converts browser WebAuthn options and assertions. No change to the
shared-code rule. A malformed or changed session must stop the operation.
A stalled browser request must end, and a signed-in listener must not see
the sign-in prompt.

Evidence is limited to unit cases and an intercepted browser ceremony with
a disposable authenticator. Real account, cross-tab races, registration,
recovery and private workspace acceptance remain open. Revert this client
change and restore the previous preview with
scripts/deploy-exact-web --site exact3 --rollback. A completed session
change is independent of that rollback.

Account replaces the former Full desktop link. Review found that browser
assertion serialization included unnecessary extension results, a pending
deletion lost its cancellation offer, and reload displayed signed-out copy
before checking cookies. Request no extensions, submit only assertion
fields, keep the one-use offer through outages, distinguish expiry from removal already underway and check
the session on launch and return to the page. No change to server policy.

Repeated refusal findings came from treating transport status as the
lifetime of an offer. The server owns that lifetime. Spend the offer on
confirmed success, expiry, purge, explicit dismissal or an account change.
For any other cancellation failure reconcile the cookie first. An unresolved
offer stays available to the person, with no automatic second request.

### Ask in the clean player

Red. The player lacks an in-place question and reply. Test whether a
frozen question, source and turn identifier can reconcile through the
existing Autoradio thread after a lost reply. Refuse a changed owner or
computer, a response for another thread and a malformed reply. Keep new
typing separate. Never repeat a POST when checking delivery.
Protected surfaces are browser session, computer selection and chat turn
submission. No new server authority, persistence, grants or route changes.
Use intercepted browser traffic and scripted failures before staging.
Rollback by reverting the client and restoring the prior preview. This
does not retract an accepted question.

The first live 2103f31d1b comparison found zero launcher copies but
different Paper pixels. A trace showed the queue arrived between captures.
There were zero queue actions before opening and 100 afterwards. The next
story moved from y 326.83 to 386.83 with no change in scroll position.
Wait for the independent player and its Paper actions before taking the
baseline. Keep byte equality, the painted-open control and the five-second
dismissal check unchanged.

The focus transfer had coupled three things. Route history identifies
the reader, window order identifies the interactive pane, and the last
explicit action owns keyboard focus. A queue action in a raised Paper
pane must win even when Reader owns history. Suppress deferred focus
for that visit and clear suppression when Paper leaves the foreground.
On narrow Browse, return through history to the retained Paper instead
of raising a hidden pane beneath another route. Desktop Browse keeps
Reader open. Verify the route, two window counts and the focused row.

Review exposed a second instance of the same history assumption.
A single Back from Reader may expose Shows, and replacing Reader to
open the first Paper destroys the article. Treat the stack as history
and the latest live visit of each kind as its window. Return to the
retained Paper URL on narrow screens. Release queue focus ownership
when Paper loses the foreground. Cover both stack shapes in the empty
queue fixture. Orange, revert the navigation change to undo.

### Texture archive visibility

The owner list and direct document response both omitted archived_at.
The store returns archived records alongside live ones. A failed fork
can therefore look like a live notebook document even when a client
checks the archive field. Include the existing timestamp only for
archived documents on the authenticated owner response. Test both
fork outcomes. The desk story index is separate. This additive read
change is orange and leaves storage, grants and canonical writes alone.
Revert the response change to undo it. Live client behavior is unproved.

### Opening private documents in the clean desktop

Red. Five launcher destinations still handed the listener to Exact 2.
Test whether independent Exact windows can browse files, imports, inbox,
Texture documents and the notebook with the current browser session.
The protected surfaces are session and computer selection, file bytes,
message contents and document revisions. Read only. No new server grants,
storage or writes. Browser fixtures must reject changed owners, changed
computers, malformed or mismatched documents, unsafe paths and oversized
files. Render text as text. No HTML execution. Verify the real endpoints
before accepting private parity. Revert the client and restore the prior
preview with scripts/deploy-exact-web --site exact3 --rollback.

Inbox rows lacked the existing Mail subject grouping and HTML-only mail
lost its readable text. Reuse Mail's subject and body models. Group within
the current server page and resolve the selected thread on that page again
before opening it. A vanished thread must fail instead of opening a different
message. Keep private headings and navigation controls off screen while
checking the account. The folder and thread reads have the same protected
surfaces and rollback as the private windows. No send or write authority.

On session outage the prior visit could wait forever. Offer Check again
without releasing the previous owner's data. A first-run missing Imports
folder is empty, while missing child files and other failures stay errors.
Thread dates are unused, so pass a constant to the shared formatter.
The reader is still text only. PDF, EPUB, media, extraction and import
creation remain unaccepted.

Private windows could retain an old computer's title after an account-only
check, and the workspace client lacked its own origin check. Bind the first
directory to a verified computer too. On account check, foreground return,
window activation or refresh, invalidate the displayed ticket while checking
the computer. Never follow the old path into another computer. Test switching
computers and owners, an off-origin client, streaming oversize and a mismatched
revision. These are intercepted checks, not live account acceptance.

### Reading earlier private revisions

The first document view always requested the head. Follow the actual
parent revision ID from the owner's revision response instead of assuming
consecutive version numbers or fetching thousands of full documents.
Keep old snapshots read only. Check both document and revision IDs and
retain the selected notebook document across a change of edition. Test
an incorrect parent response, a skipped version and Back to the head.
Orange, revert to remove the parent navigation. This adds no writes.

Publication of f8a653298f passed scripts/publish-exact3-web on December 29.
The first combined run restored identical live Paper pixels and left zero
launcher copies. Required lane run 52455778135 passed. The five new private
views and parent navigation are separate fixture results. Check flat owner
responses for both list filtering and direct refusal before reading a revision.

### Close returns to the prior desktop window

Publishing 8d22d4423c stopped in the offline window test before swapping
the preview. The test raised Radio above Reader and opened Paper, then
assumed Reader was next. One run timed out. Another trace saw the Reader
route active with no focused control. Route activation and focus restoration
each ran a one-millisecond task and the winner determined the front window.
The route exposed by closing a frame is not a new activation. Remember
that specific return entry across the two tasks and consume it once. Test
that Radio retains focus through paint, then explicitly raise Reader before
closing it. Browser history navigation must still activate routes. Revert
this change to undo the focus rule.

The Reader's own Back and close controls bypassed frame dismissal, and
a direct URL has no prior stack entry. Route all desktop close controls
through the frame action. Consume the next route activation only for a
close that changes navigation, including reset and skipped closed entries.
Check a direct Reader with a kept revision and an in-content close.

### Persistent prompt and field surfaces

Owner direction supersedes the keyboard window adjustment experiment.
Remove its actions and buttons. Keep pointer dragging, the resize grip
and prior-window focus. Expose the prompt itself in the bar. Preserve
typing through focus and session checks without exposing another owner's
draft. Apply shared Rothko contours to visible controls and rectangular
surfaces in both Rothko palettes. Keep transparent capture targets clear.
Check phone and desktop pixels, dismissal, dragging, input, no Adjust,
theme switching and the slow host. Roll back by reverting the client.

### Follow Exact 2 for the queue and article (orange, rollback by revert)

The queue had a promote button instead of the Exact 2 grip. Check arbitrary
upward and downward drops, the current cut, hidden tail and playback.
The article repeated its headline, page controls, technical metadata and
selection state above the body. Check a single heading and close target,
no text-size or keep controls, and inline expansion of linked evidence.
Exact also replaces inline styles during projection. A painted frame must
keep its field after the next render. Preview and live proof pending.

During the guest refresh to 61b6f264307d the health and memory probes
timed out at boot minute zero. Two new checks at minute one showed matching
guest and staging builds, HTTP 200 ready, no OOM kills or alerts and over
6 GiB available. No manual restart.

The grip exposed a root-relative dynamic import of Exact motion. Its module
must load inside the preview, and the list id must match its handles. The
live Distrobox article repeats [1] with different quotes. Bind public
snapshots to the paragraph's source_ref anchor, never the last quote for
a whole source. The initial Web background compressed the bleed into its
control. Give the paint a larger drawing area without enlarging hit targets.

A pointer trace captured motion starting normally, then edge-scrolling
the horizontal pager over to Heard and cancelling when Up next became
inert. While the grip is engaged only, prevent horizontal scroll on that
pager. Retain vertical scrolling and ordinary swiping at rest. Keep the
outer wash around button content outside the hit box.

### Preserve the full Exact 2 ground (orange, rollback by revert)

Cluster assessment. Compressed backgrounds, clipped rims and hard corners
all came from treating the paint as a background within a rectangle. Exact
2 sizes the body to the content box and projects its rim outside. Use the
full SVG and a CSS border image with its measured outset. Buttons on cards
use the paper ground. Retain the distinct source-field palette for evidence.
Compare rendered pixels beyond Play with and without its paint, keeping the
layout unchanged. The previous local crop is not a release candidate.

Chromium on the local release build showed a repeatable rim beyond Play,
and identical desktop Paper pixels after dismissal. Center the reorder grip,
leave space for neighboring fields and use the Exact 2 playback symbols.
The public preview still needs the corresponding deployed checks.

### Reading Markdown in private windows

A document opened as uninterrupted source text. Share the existing
reader's Markdown parser across clients. Preview headings, paragraphs,
lists, quoted material, code and table rows. Keep source one action away.
Display HTTPS destinations with their hosts. Never fetch embedded images
or interpret HTML. Reject credential-bearing and unsafe links. Test
source fidelity, switching documents, code fences and link destinations.
Orange, revert the shared extraction and preview to restore plain text.

### Writing a private Texture

Red. Reading a head gave no path to change it. Test whether explicit
Create and Save in the same window can use the established owner routes
and shared Markdown body merge. Protect owner, computer, document, parent,
lifecycle version and opaque content. Recheck the selected computer and
session before posting. Require readback by document and revision before
claiming a save. Never replay a lost create automatically. No new authority,
publication or server changes. Use intercepted fixtures only. Live acceptance
and durable offline drafts remain open. Reverting the client stops future
writes and does not remove revisions already committed.

A real pointer click after narrowing the editor hit Ask over Save. Move
the edit actions above the scrolling source and reserve player clearance
after the draft. Keep the pointer click in the browser test.

A first save has no parent. The existing handler resolves an omitted
parent to the latest head, so an edit arriving between the browser check
and the handler read could be overwritten. For the clean editor's first
save, require an empty head in that same handler read. The store still
compares the parent under its lock. Earlier clients retain their existing
semantics. An older server rejects the unknown field safely. Red, protect
the first revision with a two-writer test. No new grant. Revert client and
server together to undo.

Three editor failures share a cause. The result of a write belongs to a
specific editor, not the visibility of its window when the response lands.
Hold confirmed results until the same window and computer are available,
and disable repeated submissions. Keep drafts on a different computer
hidden and offer an explicit discard. On conflict show the current head
beside the retained draft and require a deliberate choice of the new base.
Advance the head during the fixture's 409 and require the next save to
name the replacement parent.

The editor review found that a source reference without its entity cannot
pass strict validation, and imported literal text needs the owner's existing
plain edit path. The response can name that distinction without granting
write authority. Test missing source entities, unsupported schemas, literal
brackets, definite refusals and uncertain delivery separately. The revision
validator and parent checks remain authoritative. Revert the response hint
and client together. No live signed-in proof yet.

The first cited fixture duplicated a paragraph. Match blocks without generated
numbers and submit their original entities only when the resulting projection
matches the edited source. Refuse changed markers and unsupported schemas.
The server identifies owner-literal parents from its stored record and
still validates that condition on the write. Definite refusals explain how
to retry. The 76 Exact 3 tests and the focused Go owner-literal test passed.
### Reopening Chat from Ask

Red. The quick composer had no way to find an older conversation.
Use the private window scope for thread pagination, readback and return
to the existing Autoradio target. Validate thread, computer, desk and
owner before reusing a thread. Opening history must never send a turn or
replace a pending question or typed draft. Show failures and truncation,
keep other desks read only. No server or grant changes. Test with intercepted
turns, including a mismatched thread. Revert to remove the history entry.

A thread ID alone groups turns but the desk reads prior context from
history. On explicit continuation, re-read and validate the selected
thread before dispatch and carry up to eight recent lines of 1,000 UTF-8
bytes each, the handler limits. Do not include failed desk answers.
Reject a changed identity before sending. Test the actual body and cursor.


A second review found that the test acknowledged a save with unrelated
readback text. Assert the actual saved state for cited and owner text,
including CRLF and final line breaks. Preserve intentionally unused source
IDs, reject missing entities, and never offer the same parent as a conflict
resolution. A lifecycle refusal without a newer head needs a fresh check.

### Uploading to Files and Imports

Red. The clean views can read but cannot add an original. Use the Web
picker only on an explicit Upload action because the pinned Web host
refuses a Contract file input. Keep the file out of Contract state.
Verify browser, account and selected computer after selection. The
Files PUT can replace an existing path. Write a new temporary UUID in
the selected directory, then use the server's no-replace move to install
a free name. On a move conflict or a lost response, preserve the staged
file and tell the person to check the folder. No automatic repeat, delete,
new server grants or storage change. Test intercepted writes only. Revert
to disable future uploads without altering files already added.

### Open an imported document as a Texture

A PDF, EPUB or Office document currently ends in a viewer notice. The
computer already resolves a source path to a Texture, potentially creating
one. Only an explicit press may create that alias. A background load or
Back must never do so. Verify scope on both sides and read the returned
revision as a snapshot. Reject unsafe path, missing or mismatched identity,
empty extraction and changed computer. An alias may predate a replacement
file, so identify the result as a Texture copy. Intercepted proof only.
Revert the client to remove the action. Existing aliases remain intact.

### Mail drafts and owner approval

The Inbox reader had no way to reply. Red change. Test whether the existing
Mail API supports composing, saving, reopening and requesting an approval
email privately. Keep the user and selected computer fixed across calls.
Do not send a message, follow a review URL, persist a token or retry a
lost write. Test wrong owner, invalid address, lost save, mismatched draft,
changed version and a separate approval press. Use fixtures only. The
approval email is distinct from delivery to the recipient. Reverting the
client leaves existing drafts and the server approval boundary intact.

### Bind imported copies at the write

Red. The proxy's computer header selects an API key target, while cookie
requests resolve the authenticated user's desktop. A browser preflight
cannot exclude a cookie change before dispatch. Compare expected user and
computer with authenticated identity and the running computer before
reading the source or creating an alias. A distinct route makes an older
guest refuse instead of ignoring new fields. Existing clients retain the
old route and no authority changes. Reject empty and mismatched snapshots
before offering to read. Test wrong and missing identities, replay, lost
response and recovery. Handler and intercepted browser evidence only.
Roll back the client and scoped endpoint together. No automatic fallback.

Review found that quarantined senders could prefill a reply and that
starting another draft could erase the unknown outcome of an approval
email. Check both before release. Keep the request record separate from
the editor, scoped to owner and immutable draft version for this tab.
Do not infer recipient delivery from an approval email.

### Mail completion across a scope change (red, rollback by revert)

Clearing a composer cannot cancel a dispatched write. An older result
could otherwise replace another account's local text. Bind each completion
to its attempt, owner and computer. Protect drafts and approval requests,
leave server authority, delivery and grants unchanged. Intercept delayed
writes across switches and count requests. No real email or live acceptance.

### Attach files to a Mail draft

Red. Mail drafts had no file picker. Use the existing outbound staging
route and bind only selected IDs on an explicit save. Test a cancelled
selection, oversize and total byte limits, changed account, wrong returned
metadata, removal, save and review. Compare the bound list with the
selection before confirming the save. Removing a staged attachment from
the composition leaves its bytes for the existing server cleanup. Never
download an inbound attachment from the outbound route. Intercepted
requests only. Revert the client to withdraw this behavior without
changing saved drafts or delivery authority.

An untagged rejected mutation must not lock another composer's Save.
Never clear an in-flight mutation slot. New typing is independent of the
old write. Guard saves while a previous call drains, and retire a pending
approval to unconfirmed on a verified change of computer. Test an actual
202 while switched, and check the next owner's Save state before and
after a delayed response. Show inbound attachment metadata only.

### Integrated prompt and private workflows (red, revert the merge to withdraw)

Verify that history returns to the exposed prompt without losing text or
adding article context to a resumed thread. Stage both Web host modules.
The protected writes are the same scoped Texture, chat and mail operations
described above. No grant, automatic send or cutover change. Run the
combined browser fixtures before publication. Live private proof remains open.

### Restore the Exact 2 composition (orange, revert to undo)

Owner review rejected separate patches of color on every control.
The reference uses one painted stage, a second queue card and a shared
bar. Keep each group over its field and leave the icons and labels
transparent. Check rendered brush rims at the stage, no paint patches on
Play, Next or queue actions, title navigation, row playback and dragging.
Keep explicit read access on the queue chevron. Compare at 430 by 932.

The owner reported that Story summary and FRONT v1 were still competing
with the headline. Radio should carry story titles and real show credits,
with no generated category or build-style version labels in the stage,
Up next or Heard. Check the version mismatch through the resolved address
and a plain warning when the story changed. Exercise backward seek using
the existing 15-second control. Orange, revert the presentation change to
undo it. Live appearance remains unproved.
The player bar drops its internal navigation depth and the footer keeps a permalink and previous version without revision numbers.
The regression checks that the deck count stays out of the visible bar.
The footer check verifies the plain Previous version label and the actual v2 destination from v4 when v3 is missing.

### Activity in the workspace (orange, revert to undo)

There was no Activity destination. Reuse the shared event parser and
owner-scoped changelog, without updating the seen cursor. Check missing
and malformed feeds, owner change, repeated subjects, paging, an inert
external route, document opening and Back. The voice runtime's own turns
and live machine telemetry remain separate work. No live proof yet.

### Hear the selected narrator (orange, revert to undo)

Voice selection silently saved a name. Restore the Exact 2 tap to hear the
voice, using its sample sentence and the existing speech engine. Verify
that sampling leaves the paused programme in place, a different choice
cancels an old sample, closing Settings stops playback, and reload stays
silent. A playing programme pauses during selection and stays paused until
the listener resumes. No live or device proof yet.

Review found that independent object URLs still shared the narrator
generation counter. A sample could invalidate an in-flight story. Give
each sample a temporary renderer sharing the loader, release its engine
after synthesis, and test completion of a delayed programme load.

### Follow projected citations (orange, revert to undo)

A blank line inside code can split one source node into several display
blocks. A positional join could then show another passage from the same
source. Check repeated and adjacent markers, nested lists and quotes, and
ambiguous counts. Use the document's ordered anchors and omit uncertain
bindings. The current host selector already excludes palette preview cards.

The blocker is a mismatch between a tree, a flat display projection and
Exact's finite source types. Recursive shapes fail admission. Unrolling
the entire server JSON budget also exceeds the 64-level value and 32-level
script argument bounds. Keep a finite source view covering quote, nested
list and table cells. Traverse its nodes in order, group adjacent markers
and decline ambiguous joins. The public endpoint and deadlines stay the
same. Beyond eight node levels the reader can still show the source link
but may omit the anchored quote.

A story opened from Activity returned to the route behind the window.
Exercise a Unicode story address through the phone reader and close back
to the same event. Use the public slug grammar for Activity, with the
optional pinned revision. Keep desktop recency and owner checks intact.

### Expanded Chat transcript (orange, revert to undo)

Expand only grew the last answer, and had nothing to show after resuming
a thread. Use the scoped history reader for earlier turns. Check a
resumed thread before typing, an answer with an earlier pair, duplicate
suppression, foreign threads, inaccessible history and draft preservation.
The current turn stays visible even if the history read fails. Read only,
no new message dispatch. Live account proof remains open.

The Activity route test also covers a story called v2. Validate bare
addresses first so a slug that resembles a revision stays navigable.

### Computers in Exact 3 (red, revert client to undo)

The clean launcher lacks the computer status, wake and planned update
workflow. Conjecture: the existing owner-authorized routes are sufficient
when the client shows the current state, checks the owner and selected
computer again on each explicit action and reads back status after it.
Protect the session, current computer and planned restart. No changes to
authority, vmctl, automatic recovery or the update decision. No automatic
POST, retries or claim of completion from an accepted request. Check
scope drift, malformed identity, absent update, busy, unavailable and lost
responses with fixtures. No real computer changes in this proof.

### Bind Wake at recovery

The cookie can change after the last status read. Legacy Wake resolves
primary under the new cookie. Red change to proxy recovery and client.
Test another owner, a replaced computer, missing identity, matching identity,
all recoverable states and deferred versus refused updates. A distinct action
requires both identities before route work and carries the computer through
recovery. Older proxies reject the action. No new grant or lifecycle operation.
Evidence is local and intercepted only. Revert both sides to undo.

### Choir Desk in the clean client

The launcher still left Exact 3 for the previous Web client. Orange, revert
this change to restore the link. Check public Texture evaluation, owner-tier
refusal, stale readings, disclosure of chart and graph detail, and closing
back to the same client. Keep operator readings separate. No private calls.

### Takes and listener controls

Clean Web lacked a Takes surface. Red change. A request for one listener
must never moderate for a different signed-in listener. Test a missing
owner and cookie switch before corpusd, malformed or yanked rows, an
explicit report and no replay on a lost response. Reuse the shared take
model and require the cookie owner on a distinct path. No new grant or
change to corpusd authority. Revert client and proxy to roll back.
Evidence limited to intercepted and local tests until deployed.

### Record and review a Take

Chromium reported AAC support but a synthetic 3.45 second capture yielded
zero bytes. Its Opus in MP4 capture decoded to 3.34 seconds. Prefer that
supported container, then use the browser MP4 default. Orange Web recorder
and red publication boundary. Test interrupted access, review and discard
without a POST, transcription, publish once under the initiating owner and
no replay after an uncertain response. Reject invalid media before review.
The microphone and temporary URL belong to the Web host. No stored audio,
automatic submission or new credential. Revert the capture change to undo.
Real device permissions, publication and listening remain unverified.

A focus change can clear the recording resource and restore its key
before the cleanup task. The Web host now consumes each numbered Record
press once, including denied access. An interrupted visit cannot acquire
the microphone again. The previous browser proof covered review, discard
and one intercepted publication. Lost reply and live access remain open.

### Library release management

The remaining package workflows required the legacy shell. Red change
to the client of the existing computer install service. Listing or reading
must never change an install. Check the selected release, track, permissions,
current computer and effective install again before explicit confirmation.
Test a withdrawn installed release, changed authority, pending review,
replaced install, and a lost reply. No change to review requirements,
grants or package execution. Local fixtures only. Revert to undo.

### Switch signed-in browser accounts

Exact 3 ignored other signed-in members and the next account on logout.
Red, browser session. Preserve server membership authority. Verify active
and chosen membership before a switch and reconcile against the session
afterwards. Check stale or vanished targets, transport loss, a wrong final
identity, logout handoff and pending drafts. No token storage or change to
server authentication. Revert client changes to roll back. Browser and
unit fixtures only until live account acceptance.

### Registration and recovery mail

The signed-out panel could sign in but could not create an account.
Red. Reuse the email code and passkey creation ceremonies and require a
fresh matching session after registration. A spent attempt must not replay.
Keep the binding and credential out of Contract storage, strip extensions,
and never issue a code or request recovery on page load. Exercise invalid
codes, account drift and an intercepted virtual authenticator. Recovery
links still need a clean handler at cutover. Revert this client change.

### Email round trips

A visibility check while reading an emailed code returned the sign-in form.
The address proof now survives a signed-out session check and Cancel drops it.
Red, account recovery. Accept the recovery fragment in the Web host alone,
remove it from history, and verify it only on request. Show the server's
account before creating a passkey. Confirm the same email after finish.
Check no automatic verification, no fragment after load, explicit action,
cancellation and session drift. Local simulation only. The canonical mail
link stays on the current root until M3.5. Revert to undo.

Chromium measured 59 fragment characters after the initial history
replacement. Exact intercepted the host replacement as a link and opened
a spurious recovery frame. Limit the exception to removing a fragment
on the same recovery path, and return to Home after the initial check.
Verify the browser location itself and absence of a recovery frame.

### Independent desktop Texture readers

Orange, revert this window change to restore one visit per application.
The Textures list currently replaces itself on selection. Check that opening
two documents preserves the list and the first draft, selecting again raises
one existing frame, and closing cannot silently discard a draft. Check that
mobile still uses its existing trail. No live private proof yet.

### Choir Desk Live

Orange, revert the Live tab and shared validator extraction together. The
public Texture panels lack Exact 2's current reading. Check public requests
omit cookies, owner diagnostics cannot appear after an account change,
refusals fall back to public, unexpected tiers fail closed, and missing
server time cannot produce a fresh reading. No live owner proof yet.

Review found that creation still occupied the list, refresh could act like
selection after widening and returning to a narrower list duplicated readers.
Exercise title creation, refresh, focused close and narrow Back before reload.
Keep selection explicit and give new desktop documents a frame before saving.

### Public stories without scripts in the preview

Red routing. The Exact 3 preview currently returns only the application
shell. Use the same public corpusd export as the canonical route. Protect
the installed Exact 3 root boundary, canonical metadata, revision identity,
GET and HEAD, and the existing clients. No new identity or publication
authority. Test latest, pinned, missing, shell fallback and method refusal
before release. Revert this handler change to return to shell-only previews.

The focused proxy suite passed. With scripts off in a 390 × 844 Chromium
fixture using the built shell and a sample article, the first heading moved
from y=865 to y=21 and the article scrolled. The style is inside noscript
only in the Exact 3 response. Actual deployed article HTML remains unproved.

### EPUB originals in Files and Imports

Orange. Replace the extraction-only path for EPUB with the shared bounded
Exact 2 archive reader. Check the spine, selected chapter, folder return,
unsafe paths, changed owner, bad ZIP and oversized stream. Opening a book
must not create a Texture. Keep explicit extraction available. Revert this
reader change to restore the extraction-only page.

### Original file download

Orange, revert the download action and host adapter. The extraction page
leaves the source out of reach. Test explicit browser download, no directory
JSON saved as a file, foreign origin, changed session during transfer,
partial results, and paths outside Imports. The host offers bytes only as an
attachment. Download completion on the user's filesystem is unknown.

Review caught native media limits being applied to a Web memory download.
Reject declared and streamed excess at the shared Web memory limit, including
for PDF and video. Test both sizes before handing bytes to the browser.

### PDF pages

Orange. A PDF may have no extractable text. Reuse the verified download
and the browser's own PDF display only on explicit request. Check no early
file read, header and size refusal, no document creation, correct type, and
URL disposal on Back. Keep download and Texture extraction separate. Revert
the PDF display action to restore the download and text paths alone.

### Reader context in the prompt

Orange. The prompt sent the title and address alone, so the desk lacked
the sentence the listener was asking about. Exercise selection inside the
frontmost resolved public article, the exact revision link, removal, Unicode
limits, and no dispatch until Send. Never capture another window's text.
Revert the context path to return to address and title only.

The intercepted send contained the selected passage. On the next question,
refocusing after Remove reattached the entire article. Limit automatic source
capture to entering Ask. Keep the explicit New question action separate.

### Content first on small screens

The phone screenshots show a wrapped section list, sharp transclusions,
serif navigation, and a generic Mail list with three rows of actions.
The common cause is using list scaffolding and inherited reading type for
navigation. Check the first visible content, single-line category scrolling,
painted contours at expansion, Mail folder identity, and Settings navigation.
Orange presentation and read-only folder navigation. Revert to undo.

Tracing the first Enter after raising a window showed the pending focus
task could move focus from Close to Radio between focusin and keydown.
The same timing risk affected Browse and Reader. Treat a focused action
as the user's chosen target. Verify with the first-key desktop regression.

Settings now has a full page with Account, Appearance and Voice subpages.
The first nine Simplex destinations remain, with secondary tools in Settings.
Mail uses the shared thread model for sender, timestamp, unread state and
snippet. Inbox, Drafts, Sent and Quarantine share a folder strip. Narrow
workspaces put actions beside the title. The prompt uses Exact's keyboard
inset and the controls use system type. Every palette supplies its own
Ground and dock colors. The active source takes its paint from the shared
source host and quote function. Paper groups actions and headlines on the
same brush surface, with a single horizontal category strip.

Local proof at 110997c93b passed the 116 Bun tests, Chromium regressions
and theme checks, including simulated keyboard height and focus. At
9526a56185 the browser suite also checked the inbox position and sender.
Mobile WebKit at 390px confirmed the Paper width after containing the
brush overhang. Actual iOS keyboard appearance and live private mail
remain unproved. The presentation work changes no mail writes or grants.

### Conversation and keyboard

The phone screenshot shows the prompt shifted above the keyboard. History
also opened a second window over the original conversation. These, the
empty player marker and the gap below the player share a layout problem.
Keep one composer mounted, fit it and Settings to the visible viewport,
and browse history inside the conversation. Check for draft loss, extra
posts, stale scope, keyboard occlusion and empty player chrome. Local
fixtures cannot prove iPhone keyboard behavior. Orange UI change, revert
to restore the window. Session, message writes and approval stay unchanged.

The first Chromium conversation check passed. The tray test required a
now-playing marker without a track. Check the restored prompt and require
the marker exactly when playback controls exist. History separates the
listener and desk turns. Source paint uses the unabridged public quote,
canonical host or pub address. Mail uses the response date. Window controls
cancel queued focus when chosen. Public citation fixtures passed locally.

### Read office files in place

A Word or slide file offered only a Texture copy, which can be older than
the original. Check paragraph order, deleted text, slide relationships,
untrusted remote resources, inflated sizes, HTML scripts and changed scope
before displaying a read-only text preview. Preserve download and the
explicit copy action on failure. Orange client change. Revert to restore
copy-only behavior. No live document proof yet.

Word, OpenDocument text, PowerPoint and HTML now show text in reading
order with no remote resources. Layout and pictures are omitted. Four
local parser and scope tests passed. Chapter links replace the chapter in
place so Back reaches contents. File actions scroll away, folder hints
sit beside names, and Shows, composition and editing lose repeated headers.
The active Mail tab uses the same accent as Paper. Revert for prior chrome.

### Stable Paper brush layers

The deployed 85d3e845cf tray left zero copies but the strict desktop
comparison failed. A second live capture changed 254 of 763200 pixels by
at most two channel levels. Idle and focus controls were identical.
Hiding only the brush images eliminated the difference. Keeping each
brush SVG on a stable compositing layer did too, with the brushes visible.
Use that treatment on desktop Paper only. Keep the exact five-second PNG
comparison. Revert the Web CSS to undo. Check desktop GPU cost on long lists.

### Original images and page space

The PDF slot assumed 520 pixels even in a short frame, while Files had
no picture viewer. Check real decoded dimensions, refresh, file type
mismatch, Back and revoked object URLs. Use the remaining frame for the
original. Keep the same scoped reads and download budget. This is an
orange viewer change. Revert to restore PDF-only slots. No device proof.

### Safari prompt at reduced page zoom

An iOS 27.3 Simulator running the 6a1fc23429 shell at 75% page zoom
reported 536 CSS pixels across before focus and 428 after focus, with
scale changing from 0.75 to 0.94. At 100% Safari resized the layout
and scrolled the root another 98 points. The earlier Chromium simulation
only reduced visual viewport height, missing both effects.

Test effective type size, manual zoom, scroll of the outer page versus
the reader, and the keyboard on the same simulator. Keep the root still
only during unzoomed prompt editing. Preserve the user's zoom setting.
Restore the Exact 2 serif AUTORADIO masthead. Orange presentation change,
revert for prior behavior. No account or message transport changes.

Signal, Chrome Pastel and Liquid Metal now share the Rothko serif stack
for reading. Keep UI labels and actions in system sans across all themes.

On the rebuilt shell at 7e123dd0a2, Safari in iOS 27.3 Simulator at
75% kept the same scale and 536 CSS pixel width through focus. The outer
scroll offset stayed zero. The prompt ended at 502 of 512 available CSS
pixels, leaving only its usual 10 pixel field inset. The signed-in phone
path and a physical iPhone remain unproved. The original image fixture
decoded 120 by 80 pixels and verified URL revocation on Back, and the
PDF slot shrank with the available window height.

### Write directly in a Texture

The owner found three related obstacles to writing. A title form created an
empty object, a separate Edit action replaced the reader, and a short input
trapped text under fixed headings. These come from splitting a document
between three screens. Use one full-height Exact Markdown editor for current
Textures and Notebook documents. Keep historical snapshots read-only.
New starts locally. Autosave derives a title from the text, creates the identity
and commits its first revision against an empty head. Keep the draft when
either step fails and prevent duplicate creation after an uncertain reply.
Red. Existing owner, computer, parent and citation checks remain authoritative.
No new grants. Only changed documents schedule writes, one snapshot at a time. Back and close flush edits before leaving. Test with intercepted
Chromium and unit fixtures for partial failure, typing, sizing, history,
conflicts, switching and readback. Live writes unproved. Roll back by revert.

Compiler assessment. A dynamic Exact window can own a keyed read only
when it owns no timers. Local edit state cannot supply that read's key
or use the row family's aggregate request status. Keep identity at the
visit level, use ticket equality, and separate timer ownership from reads.
The keyboard and draft belong to the mounted window across acknowledgments.

The first long-page check measured 1659px of text in 700px and zero
scroll movement. Give the editor its own vertical scroll. The canonical
projection omits inline marks and destinations, so preserve source on
the revision only where it projects to exactly the verified content.
Exercise a delayed first response, more typing and a reload with links.

A paused writer can outlive a cookie change. The proxy only uses the computer
header to bind API keys. Browser autosaves therefore need the guest to check
the expected account and runtime before either write. Use a separate scoped
creation route because the legacy create decoder ignores unknown fields.
Revision decoding is strict already. Old guests must decline both autosave
requests. Older clients retain the existing owner endpoints. This is a
precondition on existing authority. Roll back the client before the guest.

The editor audit found three layout defects from treating a writing page
as a form. Keyboard focus framed the whole page, autosave collapsed its
toolbar and every desktop document covered its predecessor. Keep a stable
toolbar and caret, give windows the selected or derived title and stagger
their starting positions. Test the actual field bounds while typing and
after the delayed save. Orange presentation, no change to write authority.
Undo by reverting the presentation change. Physical phone not proved.

An unconfirmed autosave could strand the draft with only Discard. For a
known document, check the latest revision without resending. Resolve an
identical draft in place and require explicit choice for divergent content.
A lost creation without a verified ID must stay blocked. Warn before leaving
a tab with outstanding work where the browser permits. Red because this
changes when a parent may advance. Preserve guest authority, explicit
replacement and parent comparison. No new grant or durable storage.
Exercise a committed revision followed by failed readback and count POSTs.
Revert client to roll back. No live write claimed.

DeepSeek reproduced a 201 followed by a 503 leaving an orphan document.
Retain the scoped create identity immediately after validation. A read
failure before revision dispatch may retry with that ID and expect_empty.
A missing create reply remains ambiguous and cannot be retried. Count both
requests and verify the same ID on retry.

A shortened display excerpt could color a story citation differently from
its Exact 2 anchor. Use the public snapshot or its public reference quote,
never a display excerpt as the seed. Verify the computed SVG body pigment.
Pending window focus could also override a user's first control selection.
Let actual controls cancel it. Orange client presentation only. Revert to undo.

An aborted revision POST left Check latest unable to recover an unchanged
parent. Allow a deliberate Retry after a new, matching scoped GET for
unknown delivery only. Never retry an unidentified create or reinterpret a
lifecycle conflict. The existing expected parent or expect_empty remains
mandatory and allow_rebase stays off. Red, same authority. Verify aborted
and committed cases separately. Revert this recovery change to undo.

Small phone captures showed player overlap, lost envelope labels and
native form styling across Mail, Settings and Ask. Treat the player as
reserved space in private panes and group the envelope on one field.
Use a content-sized reply, retain context removal for follow-ups and
restore Exact 2's notice before passkey creation. Orange layout, unchanged
account and delivery APIs. Revert the presentation change to undo. Test
the notice destinations, typography, short replies and small-screen bounds.

The document reader still charged for the player twice, and a Markdown
link appeared once in the paragraph and again below it. Reserve the measured
space once, render validated HTTPS links inline and keep unsafe labels
inert. Test a mixed bullet with one real link and one unsafe destination.

Public links still depended on Svelte. Stage the existing Privacy, Terms
and Support documents through their current parser into the shared Exact
build. Open them without sign-in or computer resources, with a reading
column and links to the other documents. Compare all visible paragraphs
with the current public sources and test both trailing-slash forms. Orange
preview routes only. Revert this change to undo. Root cutover remains open.

My edition (orange, revert this change). The new Paper strip omitted the
personal front. Failure cases are a section filter that misses secondary
sections or entities, no matches hiding the front, topic leakage into URLs
or other accounts, and changing the radio queue. Reuse the Exact 2 matcher
on the current public front. Keep preferences local and clear on a change
of listener. No notebook write or server-side topic search.

Radio and Paper density (orange, revert). Neon observed the speed control
wrapping on playback, clipped queue titles and Heard lacking replay. The
existing progress line also lacks Exact 2's relative drag. Test at 320 and
390, seek without resuming or fetching, replay a previously heard clip and
retain story access. Keep verified cut and upcoming queue boundaries.

Browser fixtures matched one of eighteen stories by secondary section and
kept the general front for unmatched topics. Reload restored topics for
the same listener and cleared them for another. A one-third drag over a
paused 30-second clip reached 10.03 seconds without another media request.
The transport stayed one row at 320 and 390 pixels and Heard replayed the
named clip. Public Radio makes no promise of a personalized audio queue.
Device and production checks remain open.

Review found multi-topic matches lost their priority and replay left an
active clip in Heard. Apply the shared front ranker to matched rows using
the newest publication time and remove the replayed entry before advancing.

Chat composer (orange, revert). A long or pasted question disappears
sideways in the single line and paragraph breaks are stripped. Check the
idle and growing height, keyboard and Send clearance, Shift+Enter, Enter,
composition and pending-turn suppression, multiline wire text and collapse
after sending. The shared prompt stays mounted through history and reply.

Chromium and WebKit exercised multiline entry, a short visual viewport,
history and uncertain-reply recovery. Chromium replayed the original
clip with only its predecessor in Heard. All 127 app unit tests passed.
Touch Return adds a line. Desktop Enter sends and Shift+Enter adds a line.

Email sign-in entry (red, session). The sign-in fragment currently has
only a Svelte destination. A dedicated Exact route should consume nothing
until confirmation. Protect the one-use bearer, cookie and user identity.
Failure list: scanner redemption, visible fragments, wrong kind or path,
cancel and repeat, another member appearing, mismatched success and lost
delivery. Evidence is an intercepted browser and session unit fixtures.
No credential in Contract state, server changes, authority expansion or
root routing change. Revert this entry and its client patch to roll back.

In the intercepted Chromium test a malformed link lost its account notice
when two tasks raced. One action now resets the entry and presents Account.
Both URL forms, no redemption on load, explicit cancel, successful redemption,
wrong-kind rejection and the existing recovery passkey fixture passed.

Chat follow-up (orange, revert). Neon reproduced clipped delivery recovery
and answers starting below long questions. Test a short keyboard viewport,
a long history and a long question. The first answer line and recovery
action must be visible, without stealing focus or dropping the draft.

Reading and writing (orange, revert). The shared file and revision viewer
still offered a Markdown source mode. Remove that control and its state.
Check the actual notebook, existing and new live editor, file links and
immutable revision. Retain original-file download.

Simplex arrival (orange, revert). The owner's screenshot catches Ready,
empty-front copy and queue tabs between feed completion and the first
prepared track. Treat preparation and first selection as part of startup.
Delay the catalogue independently of the front, check motion and a static
reduced-motion pose, then release the catalogue. Keep real empty and
unavailable responses distinct and usable. Never delay playback for art.

The launch uses the existing projected three-blade Simplex with a close
camera, cooling turn and themed paint. It shrinks toward the phone bar
as the wash disappears. Desktop settles in place. The bar remains usable.
This approximates the iOS camera in shared Exact without the Metal shader.
Reduced motion skips both movements. Chromium held back the catalogue,
checked the moving and still poses, and observed zero false empty frames.
WebKit fixtures reached the first title, real empty result and HTTP 503
without blocking input. Compare static brush pixels after the handoff
retires. The offline journeys, all nine theme checks and 128 unit tests
passed locally. Device launch and deployed behavior remain unproved.

Radio launch recovery (orange, revert). A failed local queue projection
had no Try again. Inject a one-shot projection error over a good feed,
retry the local transformation without another download and check that
the same headline appears. The loader’s final turn must settle upright.

Public bookmarks (orange, revert). The preview proxy serves canonical
story URLs but the Exact router declares only /read. Check a pinned
story on direct, query and fragment entry, including reload, encoded
Unicode, a slug named v2 and a newer head. An account or policy link
must keep its own route. No production redirect changes.

Before the retry change the injected failure timed out waiting for Try
again. Afterward it recovered in one feed read. The packaged Chromium
checks opened v2 and reloaded it via all three bookmark forms while the
fixture offered v4 as latest. The offline suite, nine theme checks and
129 unit tests passed. No deployed bookmark proof yet.

EPUB illustrations (orange, revert). Chapter previews lost the raster
blocks already validated by the shared book reader. A chapter should
show its pictures in reading order after scope verification. Check a
repeated illustration, a missing reference, another chapter and a
changed account. No additional download, remote image, Texture write
or file bytes in the Exact model. Revoke local URLs on chapter exit.

Chromium decoded a 120 by 80 embedded PNG. Two occurrences shared one
local URL which no longer resolved after chapter navigation. The test
opened no Texture copy. The host without slots renders alternative text
as an ordinary paragraph. The 130 unit tests and packaged theme suite
passed. Real-device book layouts and memory pressure remain unproved.

Application bookmarks (orange, revert). Exact 2 app addresses under the
preview fell through to Radio. Check the root aliases for each supported
app on direct, query and hash entry, signed-out reload, close, sign-in
and return. Do not let an address choose an account, computer or action.
Do not rewrite nested addresses as if the app root preserved their meaning.

Chromium and WebKit opened private app roots without an account,
reloaded Mail, entered Account and returned, then closed to Radio.
Pasting the old hash into an open tab originally stayed on Radio because
Exact treats an anchor push as an HTML fragment. The preview now routes
recognized app and story bookmarks there too. The packaged Chromium
journeys and all themes passed. Nested private addresses and the root
cutover remain open.

In the meantime the loader alone was released on the viewer base at
bb1c1040c2ca77b80e3d1f62046191f8297d1f6d. The live preview in both
Chromium and WebKit showed moving Gzhel blades while the catalog was
held, then the first headline and no remaining launch surface when the
real response arrived. Paper stayed healthy. Undo that release with
`scripts/deploy-exact-web --site exact3 --rollback`.

Browser Back to a bookmarked app must raise it each time the route becomes
current. The entry id only gates cleanup on close. The phone fixture returns
from Paper to Mail before opening Account. Live traversal unproved.

Choir Desk belongs in the launcher. The earlier projection discarded the
Texture blocks, leaving disconnected sentences. Preserve chart geometry,
directed endpoints and scene words in the shared view and draw selectable
Exact panels over measured theme fields. Test with an unrelated temperature
series, stale public graphs and refused owner data. Live appearance unproved.
Rollback by reverting the Desk change.

The launcher matched only visible titles and the dock had three fixed
destinations. Use Exact 2 local ranking and archive decoding for app names,
open and recent pages, entities, summaries, and older publications. Only
the query goes to public search. Bring open pages forward from the dock.
Test a buried archive snippet and switch back to Shows and Choir Desk.
Live proof pending. Revert to undo.

Shows carried only feed titles and plain episode notes. Keep publisher
descriptions and episode snippets, and read the shared transcript using
the original feed and GUID. Filter lines locally. A line can start or seek
audio only when the duration agrees within the Exact 2 tolerance. Exercise
with intercepted RSS, transcript, byte ranges and playback. Live unproved.
Revert to undo.

The first mobile Desk run exposed a return arrow kink and clipped the
last graph rows behind the sign-in banner. Give the graph its own clear
scroll area, follow scene targets in graphs and charts, and show separate
readouts when minutes and counts would share a misleading scale. The
Chromium fixtures also found archive-only matches and sought to a spoken
line on a twenty-second test recording.

Desk, Shows and launcher proof on a5dbef295e: 135 Exact 3 unit tests,
the packaged Chromium suite and the offline regression suite passed.
Desk selection follows the fallback graph's Texture node. On the public
payload the architecture diagram shows the return edge to Object Graph.
The network and native hosts remain unproved for these changes.

Shows lacked the connected YouTube library and direct links. Read verified
subscriptions, playlists and latest videos through the existing Choir
routes. Only submit a search on Go. Reuse the Exact 2 decoders and fixed
embed origin, keeping the web iframe confined to an active selection.
Exercise account changes, links, paged search and playlist selection with
intercepted fixtures. Live library unproved. Revert to remove these tabs.

Latest reads podcast feeds without starting their enclosures. Sort by
publication date across subscriptions and retain other results on failure.
On owner switch, retire the previous YouTube query, list and cursor before
another owner can load them. The initial browser test caught disabled
video results because a playable video has a video id and no list id.
Use either, keeping removed videos disabled. Revert to undo.

An unknown bookmark reached Exact's missing route screen and could crash
the renderer. Recognize older launcher paths for Settings subpages, Mail
folders, apps, stories, sections and document IDs. Use Radio as the fallback
for unknown paths. Private entries still wait for a bound visit. Give the
public sign-in notice a direct Account action. Unit checks cover unknown
and malformed paths and signed-out routing. Revert to undo.

DeepSeek reproduced two navigation failures in intercepted Chromium. A
finished episode ignored the selected transcript position, and an existing
Radio window bypassed routing from Shows search. Exercise end → line and
Shows → search → Radio → reload. Reuse the replay path with the requested
line and dispatch named destinations before generic window focus. Revert
to undo. The signed-out field geometry check follows the shorter copy.

Neon's typed document fixtures exposed one shared cause. Flattening every
document to prose loses charts and lets the editor attempt unsupported
writes. Exercise ordered public charts, private read-only charts, hidden
claim removal and the existing v1 autosave path. Reuse Exact's document
projection and the Desk panels. Presentation only, revert to undo.

The first search check only covered phones. Desktop Radio also needs a
home address while Shows stays open. Test reload at both widths. Resolve
legacy mail threads, Imported paths, Notebook and Shows tabs inside their
apps. Notebook subpaths without a corresponding page open the notebook.
Public charts require the full nodes omitted by the v1 paragraph shape.
Re-read only the pinned public revision without credentials, comparing its
version and projection before rendering. Roll back by reverting.

A scenario flattened to defaults cannot answer what happens when an input
changes. Exercise adjustment and reset against the shared evaluator. Only
validated corpus IDs may render as figures. Structured views never post.

The compiler forbids a nested row resource and a row resource depending
on another answer. Scenario controls therefore use the defaults from the
document and an explicit local calculation on adjustment. No dependent
network read runs, and a missing answer retains the defaults.

Neon exercised the shared projection corpus on short phones. Flattening
mixed paragraphs dropped source markers and emphasis, the grid read like
one sentence, and the first halo overlapped the title. Test fixture order,
inline references, quantities, labels, annotations and aligned cells before
adjusting the shared view. Revert to undo.

At 390px each styled phrase started a new line and the third table
column extended past the field. Apply the existing inline prose flow,
fit small grids and reserve horizontal scrolling for wider ones.

Neon found that Settings swallowed Simplex and the dock offered no way
to close a retained window. Test pointer access, focus into Ask and
closing a parked Desk from the dock. Keep the bar live above Settings,
reclaim its space for the account keyboard, and route dock dismissal
through the existing draft-aware window action. Revert to undo.

Exact 3 allowed cancellation on sign-in but had no way to request account
deletion. Conjecture (red): the existing owner-bound passkey challenge can
restore the Settings flow without extending authority. Protect the active
member, pending work, cancellation, revocation and retained public stories.
No new server route, key storage or replay. Prove with intercepted WebAuthn,
owner changes on both sides of the challenge, reviewer refusal and a lost
finish reply. No real deletion as a test. Revert UI/client to roll back;
reversion does not cancel a deletion someone has already scheduled.

Check Settings for hidden controls with Tab while an account keyboard
is present. The dock is conditionally absent already. Use the bar's same
safe-area allowance for the page bottom and mark the collapsed bar inert.

DeepSeek found missing marks, references outside prose, scenario provenance
and private source actions. Keep the public visibility filter ahead of
attribution. Verify private HTTPS targets, reject credentials and unsafe
schemes, preserve distinct source numbers and avoid hidden claim refs.
No new requests on render. Undo by reverting.

All background windows used the same stacking level, so DOM order could
cover the window just used. Exercise three frames, minimize/restore,
maximize without losing the prior rectangle, and one-axis edge drags.
Keep the window mounted while minimized. Reuse the current dock and
drag geometry. Start Radio and Paper side by side on large desks.
Revert to undo.

Shows could read a connected library but could not attach or remove it.
A cookie switch between reading the channel and confirming disconnect
could affect another listener. Red. Require a matching owner on the new
proxy POST path, keep the session binding in memory and ask for explicit
confirmation of the inspected channel or removal. Protect grants and
session identity. No change to existing clients or authority. Test
mismatched owners, lost replies, cancel and tab switches with intercepted
traffic. Live Google consent unproved. Revert the client before the proxy.

Repeated loss of nested formatting came from representing independent
type choices as one exclusive run kind. Resolve weight, slant and fixed
pitch independently from both block and spans, and exercise computed
styles on marked text inside a code block and inline code. Presentation
only (orange). Revert to undo.

A legacy browser disconnect could also cross a cookie change. Red.
Echo the authenticated owner on a non-cacheable status read, and carry
that identity from the rendered status through confirmation. Refuse a
missing or mismatched browser expectation before revoking anything.
Older web builds need reload after rollout. App keys retain their own
identity. Redemption already checks completion owner and binding.
Drop late channel errors on shelf changes. No change to grants or custody.
Test the cookie transition with a fixture. Undo by reverting.

Neon reproduced lost section state from the dock and destructive desktop
Radio navigation. Exercise section retention, minimized cues, a drag out
of zoom and a drag from the background. Separate raising retained windows
from navigating to the front page. Give each new app a staggered position,
quiet inactive controls and the Reader its headline. Orange. Revert to undo.

The fresh Paper launcher retained the old front after desktop Radio
stopped destroying windows. Restore a minimized Paper unchanged, but
release the retained feed on explicit front-page launch. Stories also
lost the publication image and credit, and a widened Paper remained a
single narrow list. Exercise the shared artwork parser, one-column phone
and wider editorial rows, and the existing queue refill regression.
Orange. Revert to undo. Live imagery unproved.

Mail grouped messages but hid the unread count and could not find a
message by a sender or snippet behind a newer reply. Provide an optional
filter in the existing header, match each loaded member without fetching
bodies or sending search terms, and clear on folder change. Distinguish
a page with no matches from an empty mailbox. Show the inbox count from
maild and use the same alignment for drafts. Orange. Revert to undo.

Files treated CSV and TSV as prose, so quoted delimiters and uneven
rows made columns impossible to follow. Use the shared CSV parser and
Texture grid for a horizontally scrollable preview. State when only a
sample fits and keep the original available. Orange. Revert to undo.
No live private files tested.

Files offered only a download for recordings and movies. Show browser
media controls for supported originals within the existing 32 MB bound,
using the same verified attachment read as pictures. Never autoplay,
pause on focus loss and release the local URL on exit. Keep download
available when the browser cannot decode the file. Orange. Revert to
undo. Live private playback unproved.

Neon reproduced a covered reply at 375 × 568 with a 308 px visual
viewport, a moving desktop prompt, and excess space beside lead art.
Keep the desktop bar steady during Ask, move Attach into Mail’s action
row, clear the phone keyboard while composing, and put art beside the
lead on wide pages. Orange. Revert to undo. Verify with the packaged
browser layout checks. Physical keyboard transitions unproved.
A second browser window can take focus without hiding the tab. Pause
the private player on browser blur as well as tab and app changes.
The browser fixture exercises blur, explicit replay and Back.

Radio and Reader hid art already available to Paper. Use the on-air
track’s own picture, and the resolved edition’s own credited artwork
and file pictures for Reader. Keep playback controls above art. Never
borrow a newer edition’s picture for an older version. Orange. Revert
to undo. Check revision isolation and credits in the browser fixture.

Radio cycled only five speeds. Restore the Exact 2 range and 0.05×
steps with a measured drag track, slower, faster and normal speed
controls under the transport on demand. Reuse persisted speed and
change rate on the active audio element. Orange. Revert to undo.
Exercise paused and playing adjustments, reset and reload.
Touch browsers could cancel a horizontal speed drag for page scroll.
Give vertical scrolling to the browser, as on the seek track. Check
the computed gesture policy and an actual drag before nudging.

Ask hardcoded Autoradio even when the computer exposed more desks.
Choose a manual chat target for a new question from the computer’s
own roster. Preserve the draft, drop attached article context on a
desk change and bind follow-ups, prior turns and delivery checks to
the same desk. New questions default to Autoradio. Orange. No changes
to authority, turn storage or desk registration. Revert to undo.
Use intercepted targets and threads. No live prompts sent.

Ask treated computer skills as ordinary text. Reuse the Exact 2 slash
parser and skill grouping, with an in-panel picker for the selected
desk and no new persistent toolbar. Selection fills the draft only.
Verify the skill and its target on the same computer before sending.
Offer no client-only command as a server skill. No changes to the
computer’s skill store. Orange. Revert to undo. Intercepted proof only.
The Management fixture previously invented a completed reply. Management
queues a prompt and the document desk acknowledges a submission. Distinguish
these receipts from answers and missing replies. Replacement skills keep
the arguments only, and switching desks removes the selected command.

Desk command validation (red). DeepSeek found that typed commands nested on
picker replacement and that chat accepted stale targets and missing required
arguments. Expect the stored skill declaration to govern submission even when it
changes after selection. Protect chat dispatch and tape by rejecting mismatches
before composition. No change to the desk registry, grants or learning rules.
Proof sought with intercepted draft transitions and handler refusals. Revert the
command validation change to roll back.

Files browsing (orange, revert to undo). The name-only list hid modification
dates and file kinds, with no way to find a recent download or compare sizes.
Use the shared Files model on the loaded folder, keep directories first, and
test sorting in both directions, opening the sorted item and returning to the
folder without changing the path or requesting file contents while sorting.

Ask follow-up (orange, revert to undo). A manually typed command still survived
desk changes. Typed and picked prefixes now share one parser for selection,
recipient changes and starting fresh. Check both forms before sending.

Neon reproduced "NaN kB" on missing sizes and three Back presses to leave a
nested directory. Omit unknown sizes and expose the folder path from the
shared model, rooted at the active app. Search and sorting scroll with the
files. Check a short folder, a filtered list, a jump to root and a sorted open.

Mail reading (orange, revert to undo). Joining every mail paragraph dropped
Cc and made old quoted replies indistinguishable from the sender's words.
Keep shared mail block order, fold consecutive quotes in place and retain
signature spacing. Test Cc, interleaved replies, disclosure and inert HTML.

Notebook scorecard (orange, revert to undo). The notebook only opened the
current document. Restore its read-only listening scorecard from the shared
learning parser with settled, open and unheard outcomes kept distinct.
Check empty and incomplete records, account changes and return to the live editor.

Notebook evidence (orange, revert to undo). Only the first page of predictions
was reachable, with no route to the predictions behind individual lines. Use
the returned notebook refs, line filter and next claim cursor. Global counts
are not line counts. Test page boundaries, stale lines, changed scope and
return to the scorecard.

Simplex and painted lists (orange, revert to undo). At startup the dock still
had three destinations. Settings was displaced by Desk and search lacked a
clear action. Keep all app launch targets available, put Settings on the first
page and Desk on a second horizontally scrolling page. Use shared brush
geometry for theme previews and selectable rows. Exercise fresh launch, clear,
page switching, active-window reuse and palette recoloring. Live search returned
20 ranked stories even for the empty-state test query, so check the actual live
response and retain the zero-hit fixture offline.

The listening scorecard and DJ now resolve notebook lines with one function.
A steering tap previously opened a mine reference and could show false zero
forecasts. The N9 test reproduced both misses. Read-only reference projection
changes, no change to ledger records, writes or DJ input. Revert together
with the line links to undo.

Shows previously owned a separate YouTube player. Video selection now uses
the same Autoradio queue as episodes, with Queue, immediate playback,
transport and advance on player completion. No desk selection, persistence
or server writes. Restore the existing Shows view without replaying its
initial tab. Browser fixtures cover playlist and transcript restoration,
queueing, the player host and completion. Real provider playback unproved.
Revert the player change to restore the old embed.

Files and Imported documents now open PDFs and images directly in their
viewers. Right-click or the actions button offers the original download
and explicit Texture extraction for supported documents. A successful
copy opens in place. Existing owner, file and size checks still apply.
Previously PDFs needed a second click. The intercepted file check exercises
direct open, resize, release on Back and copy recovery. Revert this viewer
change to restore the intermediate screen.

The same-video path now adopts the selected timestamp. Radio retains
the player's last reported second in tab memory through a remount, clears
video entries on disconnect, and opens YouTube from a video detail action.
The intercepted player reports 81 seconds after a link at 47. Revert with
the queue change above.

Restoring Shows after Radio updates the home URL to Shows. The playback
test caught a reload returning to Radio after the window switch.

Keep the player at 16 by 9 inside its own window. Label YouTube details
as video navigation, put actions inside the row paint, and show the actual
default palette and fixed scheme in Appearance. Covered by the Shows and
theme checks. Revert these presentation changes to undo.

Palette samples now bind both ground colors. Download feedback follows the
selected file as well as the directory visit. A refused Markdown download
must not show an error on the next PDF. Revert these bindings to undo.
Activity (orange, revert to undo). The chronological list lost event category,
unseen state and the clock context. Group the loaded page by computer, desk
and paper, preserve order inside each group, show the local radio state and
derive age from the server time. Test interleaved events, unseen major events,
a minor event, activation and focus return. Reading never advances seen state.

Restoring Shows across intervening Paper and Radio visits now reuses the duplicate Radio navigation entry. Closing Shows retires its earlier history copies as well. Covered by the desktop Shows fixture. Revert this restoration change to undo.

Files and Imported documents showed raster pictures only at fit size, leaving
small print hard to read. Check enlargement, two-axis scrolling, return to fit,
and object URL cleanup on Back. The zoom belongs to the mounted picture.
Orange viewer change, yellow browser check. Revert the viewer change to undo.

Shows could retain an episode while the address still named the previous
window after a close and reopen. Multiple fixes to special-case adjacent
history entries missed the same invariant. Opening, raising and restoring
Shows must share one navigation decision. Check the address at every
transition including a nonadjacent reopen, and preserve the underlying
Paper window. Orange routing change. Revert to undo.

Neon's 390 × 667 check found cropped launcher labels, hidden pagination,
dock overflow and a clipped Subscriptions tab. These share a sizing error:
the lists assumed space without accounting for their fixed neighbors.
Give the grid its natural height where possible, expose dock paging and
page position, and let Shows tabs wrap. Explain fixed palettes beside the
mode control. Check scroll bounds and navigation in Chromium. Orange view
changes with yellow tests. Revert this patch to undo.
With the keyboard up, reserve space for the prompt and pagination, let
only the app list scroll and put away the dock. Check at 320 × 290 visible.
Native admission on the prepared app rejects dynamic SVG loops and view
boxes on both iOS and Android. The web checks do not prove native readiness.

Radio queue and horizontal travel. On the Chrome Pastel phone fixture,
390px Radio accepted 409px of content (320 → 344 and 430 → 444 too).
The field bleed should remain paint, outside scroll geometry. Queue rows
repeated the parent paper2 and one contour, leaving visible box rims.
Check direct horizontal movement, deliberate queue paging, and tinted,
distinct queue bodies at mobile sizes. Orange presentation, yellow tests.
Revert this change to undo. No playback or queue ordering change.
The owner also found that isolated rims made each row look boxed. Share
full Rothko contour across clickable lists. Cropping the projection
left straight sides even after the rows overlapped. Keep the feathers
inside the column and let adjacent rows share their paint. Reduce
queue pitch to 54px with 44px controls and test rendered alpha at
the sides and across the join. Scope horizontal overscroll to Radio.
The swipe viewport clipped the first and last washes. Give those edges
room to fade, widen the rows inside the frame and keep All/Fewer on
the Up next and Heard line. Verify compact and expanded geometry.
Reserve the All button width while Heard is visible to keep the
ornament steady. Fit captioned titles on the remaining line and
carry the shared wash under the row controls, including account choices.

### Simplex and now playing

The owner showed a sideways scroll bar under Search on iPhone. Painted
overflow gave the vertical scroller a second axis. Keep the sheet and
search fixed horizontally, swipe only the app grid, and page the dock with
its arrows. Remove Activity, Computers, Takes and Library from app entry,
Settings, search and dock. Keep Choir Desk on page two. No stored data
changes. Retire desk and skill picking and skill dispatch from new chat,
keep explicit conversation history, and open Autoradio from either
now-playing title without toggling playback. Verify menu geometry, removed
destinations, plain chat, title activation and Reader diagrams from a
direct link. Orange client change, yellow checks. Undo by reverting.
The former 13px status line was too short as a button. Give the
now-playing title 44px and keep the mark anchored. Verify uninterrupted
audio via both titles and retain the scoped recording test separately
from the retired app, using intercepted requests and synthetic audio.

### Reader sharing

The Exact 2 Reader offers Share. The clean Reader has only a permalink
below the sources and its phone exit scrolls out of reach. Both gaps arise
from keeping article actions inside long prose. Give the phone a fixed
action row. The owner reported that sharing a full article caused the system Copy
action to take prose instead of the link. Share only the validated public
version URL through Exact. Offer separate Copy link and Copy text buttons. Check a historical version,
a mismatched response, cancelled sharing and scrolling. Browser fixtures
cannot prove a physical share sheet. Orange UI, yellow checks. Undo by revert.

### Published versions in Reader

The clean Reader only linked to an older version in a new tab. The
public resolve response already supplies published neighbors and the
latest revision. Exact 2 enumerated integers, which can include gaps.
Use the published neighbors in one Reader, preserving the source window
and replacing the external previous-version jump. Test skipped numbers, return to latest,
revision identity and closing back to Paper. No private restore or writes.
The owner found the pinned sharing controls consumed reading space.
Replace Permalink at the article foot with a single Share disclosure.
Its actions replace the same row and leave the reading area unobscured.
Check the long article, dismissal and exact revision payloads.
Orange navigation, yellow checks. Undo by reverting the change.

The same-track test raced a 5.1-second narration. Three runs stopped
at resume, Back and section selection. A probe measured 2.28 seconds
already played before the second navigation sequence. Give that fixture
a longer spoken summary. Retain real audio, timeouts and identity checks.

### Show original in Mail

The Web message view flattened tables and emphasis even when the sender
supplied a formatted alternative. Exact 2 already has a bounded sanitizer.
Offer a second view on request and keep plain reading as the default.
Check for mismatched messages, identity changes, sender scripts, tracking
images, active links and a frame that survives navigation. No new mail
write, local file or remote content load. Orange UI and yellow tests.
Undo by reverting the change. Live private mail is unproved.

### Simplex swipes and continuous Paper fields

The phone dock required arrow presses. Pager buttons and a page count
occupied a second line. Paper separated painted rows by 38 pixels and
desktop columns by 32. Restore direct scrolling inside the dock and
launcher independently. Remove both sets of buttons and the counter.
Keep Search fixed horizontally. Let existing Paper fields overlap at
zero layout gap behind padded story controls. Check horizontal gestures,
short screens, both grid axes and phone story seams. Device proof pending.
Orange client change and yellow checks. Revert to undo.

Preview be11389ede passed the live gesture checks at 320 and 390 pixels.
The first and third live timing runs measured 241 and 242 ms. The second
timed out during navigation. Alternating the previous and new builds
with matching content showed that scheduling two frames after Playwright
returned from its visibility check included a variable runner delay.
For example, a single tap measured 88 ms to two frames in Chromium and
402 ms including the round trip. Start sampling on the click and count
two consecutive visible, non-inert menu frames in the page. Keep the
five samples and median below 200 ms. Live timings with this yellow
check were 155, 163, 173, 50 and 49 ms. Revert the check to restore the
runner-inclusive timing. Physical phone timing remains unverified.

### Desktop windows after a tab reload

The K26 desktop audit lost Mail, Files and open Textures on refresh even
though their rectangles survived. Rebuild the window list for a same-tab
desktop reload after the current member and computer agree. Remember
app roots, published document identifiers, stacking and minimized state.
Never save drafts, filenames, subjects, titles, bodies or playback in
this layout. Reloads fetch content through the existing scoped reader.
Verify wrong member, switched computer, malformed storage, closed windows,
duplicate documents, no writes, direct links and phone loads. This is
local restoration only. Cross-device sync and live private proof remain
unverified. Orange client behavior, yellow checks. Revert to undo.

A Chromium reload check on the deployed preview lost Choir Desk
when signed-out Mail was open. The serializer discarded all layout data for
a sign-in screen. Keep public layout while omitting that screen and continue
to refuse visits from a previous owner. Check by reloading with both open.
Revert the signed-out layout change to undo it.

Staging and Paper reached be11389ede together. The first probe during
refresh timed out, then the normal health check passed after minute seven
with routing progress and no OOM kills. The separate preview served
a86e9e329a. On that build, WebKit measured zero gap between stories at
320, 390 and 430 pixels and opened Reader from the third tested row.
Chromium and WebKit restored Choir Desk without reopening signed-out Mail.
The browser check in de17145a49 clears the preceding Desk snapshot before
opening Mail to prove that a fresh save succeeds. The deployed client ran
with intercepted private responses. No live member data was used.

### Maximized desktop windows

On a 1440 by 900 desktop, reloading the Science section shrank maximized
Paper from 1416 to 694 pixels wide. The window kept its zoom locally while
the desktop saved its other layout state. Keep maximized addresses with
the tab layout and preserve the original frame for Restore. Filter addresses
through the saved window order. Test reload and Restore as well as dragging
out of zoom. Device proof pending. Orange client change and yellow checks.
Revert this change to restore the prior behavior.

Browser Back and switching listeners originally retained zoom in a reopened
app. Clear zoom when a window leaves the desktop or its private scope changes.
Chromium and WebKit checks on the packaged build preserved the Science
section's full frame on reload, restored its original size, and reopened
Paper and a different listener's Mail at normal size. Mail used fixtures.

### Reader address on dock return

On the deployed 7750bf3483 shell with a historical article fixture, Chromium
and WebKit retained the 650px reading position when returning from Paper
and Shows but left the address on the other app. A copied address opened
the wrong app. As in the Shows and Paper return cases, window order and
route history can disagree. Exact go would discard the intervening windows.
Use Reader navigation for a dock return, preserve the clip and reading place,
and dismiss older retained visits together when closing the single Reader.
Verify address, Back, reload, window retention and close. Browser proof pending.
Orange client change, yellow checks. Revert to undo.

After browser Back to Shows, pressing the background Reader on the first
build exposed a remounted scroller at zero in Chromium and WebKit. Use the
same activation on direct presses and dock returns. Keep pointer drag on
the original frame until release so its target remains mounted.

The same window lifecycle caused a third failure. A 50px background drag
moved Reader only 6px in both browsers. Raising the window removed the
gesture target on the first move. Keep the lift target through the gesture
and change routes after committing geometry. Retire the active desktop
visit as well so Forward cannot reopen an explicitly closed Reader.

### Phone Reader across app switches

At 320px on 793ed6a8d4, Paper and Radio removed the Reader dock tile.
Textures and Files returned at zero after reading to 620px. Shows kept
620px. The first pair replaced or reset navigation and the second pair
focused the offscreen close button. Treat switching as retaining the
Reader, and return focus to the reading pane when partway down. Keep
the original close focus for a fresh article. Verify the five paths on a
historical article. Orange client, yellow tests. Revert to undo.

Desktop proof at 793ed6a8d4 supersedes the pending note above. The
preview served a live article and restored it after Shows in Chromium
and WebKit. Both browsers also passed the historical article fixture
including the full drag distance. WebKit reported a transient ResizeObserver
notification on the live journey, also seen on the prior preview.
Phone checks on the packaged build retained a 620px offset through all
five switches in Chromium and WebKit at 320px. Fixtures used signed-out
accounts. Physical devices remain unverified.

Repeated switches can put several Paper visits behind one window.
Dismiss the whole set on explicit close, and use one focus rule for
both routes and retained panes. Radio keeps intervening apps available
while an article is open. The browser can still traverse app switches.

### Settle Paper lead type outside the resize callback

WebKit reported undelivered notifications on a live Paper load and on
Reader reload with Paper underneath. Immediately before each, a callback
measured 100 story fields. As with the queue, a child measurement changes
its own parent's layout. Lead width selects the headline size, changing
line breaks and field height. Test a multiline lead across repeated loads
and resize. Orange client change and yellow browser check. Revert to undo.

A WebKit trace caught a lead growing from 164 to 176px while the callback
changed type from 25 to 30px. Replace direct writes to the layout dimensions
with a one-shot task after measurement. The old package changed type twice
inside the callback on initial display and maximize. The new one changed it
zero times. WebKit passed three wrapped loads at 30px and transitions to
36px and 25px on the packaged build. A concurrent regression run failed
the combined Paper return check once. An instrumented rerun saw one pane,
zero offset and the same audio element on both returns. All 214 checks
passed on rerun. Cause of the first failure is unknown.

### Measure selectable rows with their final spacing

Three live Paper loads and the desktop Reader journey on 64805b4b0c
were clean, but WebKit still reported an undelivered resize when Shows
opened on phone. A trace ended at measurement of 30 show rows. The shared
row painter was assigning inline padding after measuring each row, which
can wrap a title and change height. Use the same selector to apply row
layout once in the shared stylesheet before measurement. Leave per-field
paint and chapter alignment intact. Check the first measurement at phone
width. WebKit at 320px on c5baf42ada returned through all five apps at 275px with no resize notifications. Orange client, yellow regression. Revert to undo.


### Follow the spoken line in Shows

Exact 2 compares the full transcript with the playhead. Exact 3 only
filtered it for display, leaving the listener without a reading position.
The feed, search and seek paths all need the original line identity.
Use the same playback clock and duration check as seeking. Mark the
current timestamp in accent and bold and expose it to assistive technology.
Phone testing showed that changing paragraph weight moved subsequent rows
by up to 49px and adjacent washes veiled paragraph endings. Hold prose
metrics fixed. The overlap belongs to the background, so place row
contents, search and the recording mismatch notice above it. The phone
test on ee7dc29abb measured no movement through ten transitions.
Keep the reader in control of scrolling. On the deployed preview at
1fcd04e7d5, Chromium showsCheck passed first playback, a filter that hides
the current line, seeking, resume, completion and mismatched timing with
an intercepted account, transcript and ranged audio. Signed-out Chromium
and WebKit loaded 62 episodes from the live ABC News feed, displayed
description and notes, queued and played the first episode. Live signed-in
transcript availability remains unproved.
Orange client, yellow tests. Revert to undo.

### Bring computer podcast subscriptions into Shows

Exact 3 had only persistent browser follows. Exact 2 also reads the
computer subscription list. That list, local follows and the platform
transcription roster have different owners and lifetimes. The roster
endpoint replaces the whole snapshot. A partial local list cannot safely
stand in for it. The computer subscription handler has GET and POST but
no removal operation. Keep the computer list separate under Subscriptions,
read through the verified workspace, and let the listener deliberately
follow a show on this browser. Identify browser-wide visibility before
copying. Do not fetch publisher feeds just to list the computer's shows.
On 7d49cfba9b the workspace tests rejected stale owner, changed and
unavailable computer. WebKit at 320px discarded a late subscription
response after a listener change. Chromium showsCheck against the
deployed preview passed retry, duplicate filtering and local follow
and removal without a subscription write or a publisher fetch during
discovery. Local filtering avoids refetching the list on follow. The first
run used a standalone launcher for showsCheck. The deployed theme suite
also passed the journey in a fresh context. Fail on unhandled requests,
including platform roster writes, and check the browser sharing notice.
A real signed-in computer was not exercised. Orange client, yellow tests.
Revert to undo.

### Scroll the desktop window under the pointer

WebKit and Chromium both left an inactive Paper at zero after a wheel
delta of 380px over a 664px pane with more than 11,000px of content.
The same activation layer that protects first clicks and keeps the
inactive controls out of the tab order intercepted scrolling as well.
Keep activation separate from scrolling. Route deltas over visible
content to the scrollable pane under the cursor inside that frame.
Check both directions, focus, stacking, route, active pane position and
subsequent first click. A 220px touch swipe preserved Radio focus in
packaged Chromium. WebKit and Chromium also moved Paper 250px with
the wheel on 0d8f49b7f. Ignore clipped panes and apply deltas immediately
so smooth nested scrollers hand off only at their edge. On the deployed
6598cd7955 preview, Chromium and WebKit both moved Paper from 0 to 380px
with focus on Radio. Add a Chromium touch swipe to the same browser check
to catch accidental activation as well as blocked movement. It passed
against the preview. Physical touchscreen behavior remains unproved.
An independent Chromium pixel comparison after Simplex dismissal differed
once with zero tray copies left. The unchanged comparison passed on retry.
The cause of that difference is unknown.
Orange Web client, yellow tests.
Revert to undo.

### Settings and the shared desktop title

Settings occupied the whole desktop because it lived in the launcher.
The separate title row also stopped scrolling content 42px short of
the window edge. Check opening Settings, minimizing within Appearance,
restoring, zooming and closing, and scrolling behind fixed controls.
Use the common window, overlay the title and reuse Exact 2 paint dabs
in place of the three text buttons. Keep the phone page full size.
Orange client, yellow browser checks. Revert to undo.

The intercepted recovery check exposed a focus race when the link route
cleared to Home. Keep the Account window in front during that replacement.
No account operation or link handling changes. The first scrolling
screenshot also showed text colliding with the title. Feather a blurred
layer under the ink and put the Settings back control in the same row.
Review found that opening Account over Appearance could select two panes.
Use one pane name, key the desktop scroll surfaces, and stop voice preview
when the launcher opens. Ask returns to the source below Settings. Check
desktop Escape, account title, and phone focus on return to Apps.

Twice Chromium compared the compact 18px inset with the regular 28px
inset across a dock swipe. Both sizes fit without overflow. Wait for the
390×667 sheet geometry after resize before measuring horizontal movement.

Settings painted Account and Appearance as single-ink washes on a shared
field and omitted Voice. Give each row its own ordinary Rothko ground
with separate halo, undercoat and body. Keep neighboring rows touching.
Check distinct rendered path colors and adjacency, including the Voice
picker, mode controls and theme previews. Revert the row change to undo.

At 60eda84ab5 the packaged Chromium and WebKit checks passed, along
with 167 unit tests and the offline browser fixtures. On choir.news/exact3
both engines restored Appearance and kept the lights fixed while scrolling.
A separate live run of the row assertions against the main list, signed-out
Account, Voice, modes and preview cards passed at 320, 390 and 1440px
in both engines. Confirmation buttons remain plain. Paper was ready with
no open alerts and a disk warning at 85.4%.

The wider live suite intermittently saw changed Paper pixels after
dismissal with no remaining tray elements in Chromium. The instrumented
repeat captured identical pixels. WebKit also missed the closing
transition on the sampled frame in the interrupted fade check.
Both complete live suites passed on rerun. The cause of the
intermittent results remains unconfirmed. Main CI 52612335976 and
Exact Web 52612335947 passed.

### K26 — open the displayed Paper revision

The shared scripted replay showed an old score but opened its correction.
The list discarded the permalink and sent a bare route to Reader. Keep
row focus and audio identity on the bare route. Open the displayed
revision only when the front supplied a matching permalink. A missing
pin, revoked story or substituted revision must never open latest.
Test both orders and bodies, a fresh load, Back focus, refusal and the
same numeric revision on two different stories. No server, layout or
access changes. Orange client and yellow tests. Revert
to restore the old opening behavior.

The old package failed the pinned request assertion. On the new package
Chromium and WebKit opened A, the private selection from A and B with
the expected versions and refused withdrawal and substitution. The
private selection made no new front request. The offline regressions
and 168 unit tests passed. Preview 050814803b passed the first deployed
frontCheck using intercepted editions in Chromium and WebKit. A separate
public check matched 100 rows and opened the lead at v2 with focus restored.

The first post-deploy health gate timed out on both public checks and
the next on the front. The VM stayed ready with over 4 GiB available.
Two further unchanged gates passed with fresh stories and no open alerts
without a restart. The cause remains unresolved. Disk warned at 86.3%.

Review found that Simplex still sent a bare front hit and could restore
focus to the Radio link after reopening a recent revision. Carry the
validated permalink in local hits, suppress duplicate bare archive
results and restore focus by the row's bare identity. Check the
unchanged lead as well as the corrected story, recent and local search,
and invalid Share metadata for a bare route.

An archive-only phrase can also find a story on the open page. Search
returns a version ID but no numeric pin. For a matching route use the
displayed title and version label instead of attributing a later snippet
to that revision. Other archive entries still open by their own route.
Check the phrase case with a newer title and snippet in the archive.

### Measure Web UI work across both Exact clients

Add a developer-only [benchmark](../../scripts/bench-exact-ui.mjs) and
[results](../evidence/k26-ui-perf-2026-12-29.md) to supplement bundle
budgets. Local Chromium and WebKit runs show earlier lead display in the
median and higher Exact 3 idle script cost in Chromium. No runtime or
device change. Revert this measurement change to remove it.

### Let the settled Simplex tray rest

The mark keeps scheduling updates with the menu open even after all
three blades settle at 320 + 2 × 25 ms. Continuous idle and playback
phrases are intentional. A separate WebKit reversal assertion found
the tray inert with its controls restored and expected easing, but no
remaining exit animation one frame after reversing a paused transition.
The browser can shorten that transition. Capture it within the click turn
and keep the separate real-frame reopening and retirement checks.

Require a quiet open tray, unchanged blade coordinates, motion on close
and continued idle movement. Replace the always-running open-tray task
with a timer gated by the existing settling interval. Deployed WebKit
passed on b4c83129f4. The first Chromium run stopped earlier at the
desktop Paper comparison recorded below.
Undo by reverting and rolling the Exact 3 preview back.

The initial Chromium comparison measured 60 frame requests and 129 ms
of script per quiet second before the change, zero for both afterwards.
Both packaged engines passed reversal, retirement and idle wake checks.
Also compare the held pose to the Exact 2 reference, require zero frame
requests and sample blade movement during close. Run both engines in
the preview release script. The shared contract also feeds native
admission. Native devices and native frame timing remain unverified.

### Stabilize the first Paper view and paint the whole launch window

The phone captures showed every story moving when the queue arrived.
Paper renders before clips resolve and only then inserts the action line.
The lead also waited for a second measurement before receiving its field.
Reserve the playback line and the bottom title space on Paper. Without
the latter the bar still moved up 30 CSS pixels in the delayed clip test.
Use the shared row ground until the measured lead ground is ready.
The launch artwork covered only an inset rectangle over a flat accent.
Require readable links while clips are delayed, no change in row positions
when they resolve, paint on the first lead and full-window contours and
brush strokes behind the moving mark. Both deployed engines passed
the delayed front and early Reader check on b4c83129f4. The packaged
Chromium regression verified full launch coverage. Revert the client
and roll back the Exact 3 preview to undo.
The same 30px shift occurred opening Reader before clips arrived.
Keep the reservation through the Paper visit, including its Reader.
Provisional field geometry stretches to the window until measured, so
the painted contours can refine once, especially on a resized desktop.

### Background programme audio on the Exact 3 Web preview

An iPhone listener reports losing audible playback midway through a tab
or app switch. The generated player already allows audible hidden audio.
A full Shows episode uses a publisher URL while narration and verified
segments use local blobs. All three use radio-audio. The Web player
did not declare a browser Audio Session type or programme metadata.
Test both source types with a visibility change during real playback,
the playhead advancing, no replacement, and deliberate Pause respected.
Desktop visibility simulation cannot prove physical iPhone suspension.
The first replay on deployed 85fc493b06 passed in WebKit and Chromium.
Both the episode and the local summary continued while simulated hidden,
kept their titles through interruption and resumed on the same player.
No physical Lock Screen proof. Revert this client change and restore
the prior preview.
The listener also reports absent background transport controls after
interruption. Test explicit system Pause and Play as well as an external
pause. Keep controls bound to the current source while paused, release
them on retirement, and keep Exact's displayed state in sync.
An injected stale play event restarted a paused episode. Reject
superseded notifications and leave the natural pause/ended pair to ended.
Retire programme controls on other media playback and unmount the player
on recording, failure or completion. Verify narrator handoff, completion
and simulated background resume on the same element.
Files and Mail play media inside a shadow root. Forward an explicit
handoff there, clear paused programme metadata and restore it on the
same programme's next play. Exercise the real attachment player.

### Keep the desktop Paper wash stable across Simplex dismissal

Three reports of different pixels with no remaining tray point to a
painting problem. On the deployed b4c83129f4 preview two fresh Chromium
runs failed the exact comparison. A trace showed identical positions,
dimensions and view boxes across dismissal. Two captures on either side
agreed within each pair, but between pairs 110,799 pixels changed by up
to 3/255 per channel in the lower Paper rows. The switcher itself was gone.

The three brush images share a clip. Test the compositing boundary at
the shared wash instead of each individual image. Keep the existing
byte-for-byte screenshot assertion. Compare layer counts and rerun
the deployed check. The grouped wash used 166 layers down from 244.
On 85fc493b06 both packaged browsers and live WebKit passed. Live
Chromium twice found no tray copies but unequal pixels. Injecting an
unused CSS property before capture also produced equality, confounding
the original style comparison. See the K26 UI performance evidence.
Orange Web CSS, revert to undo.

The navigation check lost its audio element during the second trip back
to Paper. A Chromium trace showed one front pane at offset zero on both
returns, with a natural ended event at 5.399292 of 5.399292 seconds in
between. The player correctly advanced. Give the section story the same
longer narration as the multi-step queue test. Keep real playback and
the same element and position assertions. The full offline regressions
passed on 85fc493b06. Yellow fixture, revert to undo.

### Run the public Autoradio queue on mobile

The full client is refused by the pinned compiler with 112 iOS and 113
Android errors, chiefly dynamic SVG. The Web renderer also requires
browser APIs unavailable in ibex. Use one native Exact Contract for both
phones and iPad, consuming the same publication source and platform
speech through the pinned module. No store replacement. Failure list:
missing device family, unavailable or empty front, silent Play, late
completion advancing after Stop, a duplicate or skipped story on Next,
offscreen controls on a tablet, or eagerly laying out the entire queue.
Proof pending. Orange client, yellow simulator helper. Revert to undo.

Inspection of the installed speech providers found that a cancelled or
failed utterance emits the same idle state as completion. An idle-driven
queue could skip the interrupted story. Reject stale IDs, advance only
on normal completion and omit per-word callbacks that have no UI reader.

The native stage now generates literal Rothko contours before compilation
and mounts twelve upcoming stories initially. Each More stories action
expands that window by twelve. The pinned mobile module handles speech,
including iOS playback session activation, while Exact owns selection,
Stop, manual changes and natural advance. Play restarts a story.
The preview does not implement the Web player, Shows or private pages.

The first plain build loaded the live front on an iPhone simulator and
an Android phone. On the phone, selecting story 13 reset the scroll
position and natural completion advanced to 14. The Mac proof helpers
passed with iPad selection and mismatched type refusal. Painted device
checks and background playback remain unproved at this point.

The first painted iPhone build exposed the headline through accessibility
but its absolute SVG covered the ink. Give all four foreground siblings
a positive stacking order as in Exact's reach example. Check the staged
source for the explicit order and inspect actual pixels on each host.

On 04ed1eba5e the [painted preview](../evidence/k26-ui-perf-2026-12-29.md#native-public-queue-on-android)
showed readable stories on a Moto G Stylus 5G (2023), an iPhone 18 Pro
simulator and an 11-inch iPad Pro simulator. Android advanced from
story 13 to 14 and iPhone from 1 to 2. Stop retained the new story.
On iPad, More stories, Next, Previous and Stop worked. The first
post-main check-mobile.sh passed both host checks and four tests.
Fixed dark colors and the queue loop still produce compiler warnings.
Physical iOS, background audio and independent verification of audible
speech remain open. The Web preview and store apps did not change.

### Native Autoradio playback transport

The first native preview sends speech straight to the system synthesizer.
The pinned Exact Android build adds its playback service only when the
plan contains an audio node. Direct speech bypasses that service and has
no resumable track. Render just the current summary to scratch space and
give the resulting file to Exact audio. Test premature advance when
synthesis finishes, skipping while paused, stale output after Stop,
manual changes and end of queue. Inspect visible and background playback
on a device. Proof pending. Orange client change. Revert to restore direct
speech. No change to Web, publisher access or store builds.

The first Moto run paused offscreen at 10,823 ms and resumed at 10,829
ms. At the story boundary the media session disappeared until foreground
return. Both pinned hosts defer a new source while offscreen. A file
ready to play must not show On air until the player sends Play. Check
late replies, playback errors and terminal advance independently.
Android must discard an initializing voice on cancellation so its late
callback cannot affect a replacement.

On the iPhone simulator the first renderer waited for zero frames even
though the file already held 21 seconds of speech. An isolated voice
probe reported 256-frame buffers followed by one frame and didFinish.
Use the delegate as the completion signal, including cancellation, and
keep the writer private until it closes. Never treat synthesis completion
as a playback event.

Both Exact host checks and seven hostless tests pass. The two event tests
exercise the handlers through taps injected only into a temporary copy.
On the Moto G Stylus 5G (2023), the revised APK exposed the system
player and the background probe saw 3,995 ms paused, 3,998 ms playing
and 5,819 ms paused for the same story. Onscreen Pause, Resume and Stop
also worked. See the [replay](../evidence/k26-ui-perf-2026-12-29.md#media-controls-on-a-physical-android-phone).
The final iPhone and iPad simulator builds produced non-silent speech,
reused the file through Pause and Resume and removed it on Stop.
The iPhone also advanced in foreground in the preceding build. Physical
Apple playback and continuous background advance remain unproved.

On a file write failure the Apple completion closure must keep the
synthesizer until Stop detaches the delegate and cancels production.
Only successful completion can release it directly.

CI 52652736901 counted 140 lines of Android device speech as general
native code. Declare Speech.kt alone on the voice list. The gate then
passes with the existing ceiling. Revert the declaration with the provider.

### Prepare the next spoken summary during playback

A Moto poll saw 1,019 ms between the last playing observation of one
title and the first of its successor. The player lost its session while
Exact waited for another rendered file. Prior end, pause and handoff
defects share a boundary between preparing speech and playing a story.
Keep selection in Exact. During confirmed playback prepare only its
immediate successor. Preserve the current file and title during the
write and on refusal. Never repeat synthesis on Resume, reuse pending
or ready work on Next, discard a superseded result on a jump and
release both files on Stop. Test terminal playback separately. The
pinned hosts still defer new playback in background.
Revert this change to render only on selection.

Review found a failed successor exposed Play in place of Stop during
live playback. The new failure assertion reproduced it. Keep Stop while
a current source exists. Both host checks, five selection tests and six
transport tests pass. The first Android comparison measured a 315 ms
median title transition against 1,019 ms before preparation. See the
[device replay](../evidence/k26-ui-perf-2026-12-29.md#natural-title-transition-on-android).
The post-main foreground replay at b70f7950d1 observed 170 ms.
Both Apple simulators advanced while visible and retired both files on
Stop. On the Moto the media session still disappeared at completion
in background. Returning to Autoradio brought up story two.

### Read a native programme story

The native listening build stops at a summary. Reading must query the
displayed version, survive programme advance, and preserve the player
on return. Fail closed on a malformed pin, substitution, withdrawal,
or a reply from a previous selection. Test the K27 correction pair,
including the same route with a new score. Both platform checks and 22
contract tests passed. On the Moto, the first post-main live story opened
at v3 and kept playing. On iPhone and iPad simulators, Next changed the
programme while Reader stayed on v3. See the [device replay](../evidence/k26-ui-perf-2026-12-29.md#native-reader-during-playback).
Revert the
native article change to return to summary-only playback.

Use the Web validator before offering Read story. Capture the row, fetch
its versioned permalink only on demand, and compare the active route,
published publication and version against that row. An initial review
found that checking only an optional revision_id left live rows without
the ID check. Compute the ID from the publication and revision using
the producer's publicationVersionID rule and require an explicit ID to
agree. Show plain-text blocks and numbered source titles, with the
current programme near its independent controls.

Android packaging required the pinned standalone TS driver despite
both admission checks passing. Build it in the lead checkout under the
existing lock and stage a private tools directory with the build.

### Browse the native front during playback

The native queue binds a row tap to start and only the current summary
opens Reader. Reading a different headline therefore interrupts the
programme. Separate browsing from audio selection in shared Exact.
Check front order, no eager resolves or extra speech, refusal of a bad
pin or a substituted correction, return to Paper, and the programme
shortcut. Both platform checks and 25 contract tests passed. The
[device replay](../evidence/k26-ui-perf-2026-12-29.md#native-paper-during-playback)
kept the lead playing while the second article opened on the Moto.
System Back restored identical viewport pixels. Pause and Back worked
with the transport visible on iPhone and iPad simulators.
Revert this change for queue-only access.

On the Moto the first Paper candidate gave every button its minimum
162 pixels while the leading text extended over 1,200 pixels. The next
field covered most of each story. Size each row from its text and
stretch the tap target over it. Check the accessible bounds on device.

The second candidate still collapsed each parent column to its minimum
in the constrained scroll viewport. The bounds check caught it. Use
non-shrinking story rows with intrinsic text height. State-only navigation
also left Android Back without a history entry. Use Exact routes for
Paper and Reader so system Back follows the same path as the header.

Review found that a restored /read could lose its selected row, and
depth-one Back had no destination. Carry the versioned permalink in
the route. Resolve only a matching validated front entry. Otherwise
show unavailable. At depth one the header returns to Radio.

On the Moto, Stop kept the second headline in place, but opening Reader
and pressing system Back returned to the lead. A hidden display removes
Paper's layout. Keep its viewport sized behind Reader and exclude the
covered layer from input and accessibility. Keep audio outside the
navigation container. Compare the scrolled front before and after Back.

On both Apple simulators Reader acquired an empty 64-point band and
pushed transport offscreen. Reproduced without playback on iPhone.
Exact selects platform bar handling for keyed screens by default.
Use its documented navigationBar="none" for the custom header and
verify the header and transport stay in the same places through Back.

### Keep Android programme ownership through prepared story boundaries

On b70f7950d1 the Moto lost its background session after one summary
even though its next file was ready. The pinned host releases the
player on completion and defers new offscreen players. This also
explains why reducing preparation time improved only foreground gaps.
Test two offscreen advances without losing session visibility, working
system Pause and Play afterwards, no advance on pause, and retirement on
Stop or failure. Only a natural end and a prepared successor belonging
to that exact file should continue. Keep queue decisions in Exact.
Revert this Android change to restore per-file
transport retirement. The separate Apple host remains open.

A JVM probe of the staged host with a controlled player reproduced
a missed Pause between completion and the next source. Test Pause
on both sides of source replacement, loss of focus before replacement,
a mismatched successor and normal continuation. Carry the interruption
to the linked file even when Android has taken the session away.
All five sequences passed locally with a simulated player. The first
APK advanced twice offscreen on the Moto and retained Pause and Play.
On main dfb6ff36a9 the [Moto repeat](../evidence/k26-ui-perf-2026-12-29.md#android-programme-continuity-across-prepared-summaries)
observed two advances, resumed within 2 ms of Pause on story three
and released the session on Stop. Physical focus loss at the exact
boundary and playback failure cleanup remain unproved.

### Apple background summary continuity

The iPhone simulator retired its first CAF after Home but waited
for foreground before starting story two. The source-keyed player
remount and the Apple host both treat a replacement as a fresh Play.
Keep the programme node mounted and permit only a naturally ended,
audible background player to continue into the linked summary.
Reject mismatched, paused, muted and interrupted handoffs. Test
two offscreen advances on both simulator families and recheck
Android playback with the stable node. Revert this
orange change to return to foreground-only Apple transitions.

The first iPhone run stalled with the original two files. The Apple
builder uses EXACT_TOOLCHAIN_ROOT for its native host source and
ignores EXACT_ROOT. Check a finalized CAF data chunk rather than a
partly written file, and keep the simulated controls inside ready.
Swift then saw the same cached Darwin module under two paths.
Give the overlay its own skelios output and reuse the Rust products.

The [post-main simulator runs](../evidence/k26-ui-perf-2026-12-29.md#apple-background-transitions)
both advanced twice while Home was visible. Pause and Stop worked
after return. The Moto also advanced twice offscreen. Both host
checks and 25 shared tests passed. Physical Apple proof remains open.

### Refresh the native Paper independently of the programme

The native list can only show the initial public queue. Applying a
new edition directly to that queue could relabel an active player
and change its prepared successor. Test the A/B correction, no eager
requests, late completion after opening A, failed or empty replies,
withdrawal and the original Radio order after a refresh. Keep access
checks at open. This is an orange client change. Revert to restore
the single initial list.

The native Paper header requests the existing public front only
on Refresh. Wait until Reader closes before applying a replacement.
Start at the new lead on success and retain the current front on
failure. Both host checks and 30 Exact tests passed, including
repeated refresh and recovery. The [Moto and Apple simulator checks](../evidence/k26-ui-perf-2026-12-29.md#independent-native-paper-refresh)
returned to the lead and retained paused narration. Android reported
1,896 ms before and after the first post-main refresh.

### Move Exact 3 pin to `f8b8fc9bf6` for shared native admission

Moving `mobile/exact3-web.pin` from `f120c7b3c7` to `f8b8fc9bf6` (3,156 upstream
commits) eliminates all 14 `for`-in-SVG errors on both mobile hosts, all 30
Android dynamic `<path d>` errors, Android `fastSeek` (5) and `scrollBy` (8),
and `theme.glow` `background-image`, removing the need for a native-only SVG
rewrite script. `package-web.mjs` scopes the new single-quoted
`fetch('/assets/reader.*.wasm')` and JSON-escaped `\"/assets/` template paths
while continuing to fail closed on arbitrary single-quoted `'/assets/...'`.
Verified: `exact check web` 0 errors, `bun test mobile/Autoradio3` passing, and
packaged `regressions.mjs` plus Chromium and WebKit `theme-check.mjs` passing
with zero Web visual or functional regressions. Native device builds and the
remaining shared contract/TS admission work follow next. Undo by reverting the
pin and `package-web.mjs` commit.

### Mail folder navigation

The folder strip disappears during a list request and on failure because
the successful response owns the navigation. Keep the strip available
within the verified mailbox, detach previous rows immediately, and test
a delayed Sent request, a failed folder and a return to Inbox. Check
that tapping the selected root folder avoids another workspace read.
Proof pending. Rollback by revert.

A 100-message Chromium fixture also counted 12 paint discovery scans
over 1,808 descendant occurrences on Inbox to Sent. Check leaf nodes,
painted rows and inactive-window scrolling when consolidating the two
subtree searches. Text replacements should not sweep the control map.

The prior packaged Chromium build detached Sent during the held read.
The new package kept the same button through the hold and 503 in
Chromium and WebKit. Repeating the 100-message fixture with the combined
selector gave four searches over 904 descendant occurrences. These are
query counts, not elapsed time. Full workspace and release checks pending.

### Single-source `app.contract` admission on Web, iOS and Android

Made the single shared `mobile/Autoradio3/app.contract` pass `exact check`
with zero errors across Web, iOS and Android without a parallel mobile
contract or native-only rewrite pass:

- Normalized `PaintedField`, `onair-bloom` and `DeskWindow` title-dab
  contours into literal `0 0 4096 4096` / `0 0 20 20` viewBoxes with
  per-coat `<svg opacity=coat.alpha>` (preserving `fieldLayers` raw `d`
  and `view` for parity tests).
- Moved the queue ornament (`radio-axis-ornament`) diamond scale and wing
  translations onto positioned `<box>` wrappers over literal `0 0 72 20`
  SVGs; padded `SimplexMark` to literal `viewBox="-256 -256 1024 1024"`
  so the `-10.87` menu blade never clips without `overflow="visible"`.
- Removed dynamic `viewBox` and conditional `<circle>`/`<path>` paint
  ternaries in `TexturePanel` and `LibraryPane`; replaced computed
  `display`, `scroll-padding-bottom`, `scroll-behavior`, `user-select`
  and desktop `overflow-y` attributes with `aria-hidden`/CSS custom
  properties in `package-web.mjs`; replaced the Web-only HTML popover
  `fileMenu` with an explicit `fileMenuOpen` overlay and changed
  `appearance-menu` to `role="group"`.
- In `stage-app.sh`, non-Web builds rewrite the four `origin serving`
  root-relative public API sources to `https://choir.news/`.

Verified: `exact check web`, `exact check ios` and `exact check android`
all report `verdict=pass` (0 errors); `bun test mobile/Autoradio3` passes;
packaged `regressions.mjs` plus both Chromium and WebKit `theme-check.mjs`
pass 100% with zero Web visual or functional regressions. Native device
builds and live `/exact3/` verification follow next. Rollback: revert.

### Shared native boot, bundled Android Noto Serif, safe-area insets and desktop brush compositing

Built and verified the unmodified single-source `mobile/Autoradio3/app.contract`
+ `app.ts` directly on the physical Moto G Stylus 5G (2023) and slim iPhone
and iPad simulators (zero `mobile.contract`, zero host patches), fixing four
defects found in device and live `/exact3/` verification:

- Deferred `fetch` lookup inside `channelSession(get?: typeof fetch)` in
  `video.ts` (`(get ?? fetch)(...)`), clearing ibex3's module-load
  `ReferenceError: fetch is not defined` during `verify-hybrid`.
- Bundled SIL OFL `Noto Serif` (`Regular`, `Bold`, `Italic`, `BoldItalic`)
  under `mobile/Autoradio3/android-fonts/` and staged it exclusively for
  `stage-app.sh ... android` via `theme-data.mjs --android-serif`, so Android
  loads real editorial serif via `Typeface.createFromAsset` even when an OEM
  system font theme (Motorola `Exo2`) overrides `Typeface.SERIF`. Web and iOS
  keep their exact existing stacks (Apple New York on iOS/Web).
- Added `env(safe-area-inset-top)` clearance on mobile pages under
  `viewport-fit="cover"` (`radio-page`, `shows-page`, `paper-page`,
  `reader-page`, `desk-scroll`, `workspace-scroll`) and Android-specific
  `env(safe-area-inset-bottom) + 10px` clearance on `bottom-overlay`,
  `radio-page`, and `settings-page` so content clears Dynamic Island, status
  bars, and Android's 3-button navigation bar without changing Web or iOS
  bottom insets.
- Added `transform: translateZ(0)` on `[data-testid^="paper-field-"] [data-testid="field-strokes"] > svg`
  in `package-web.mjs` to stop Chromium from promoting the three masked brush
  SVGs mid-Simplex-overlay with a 1–3/255 alpha-rounding shift on live desktop
  Paper (`Paper dismissal` pixel equality).

Verified: `exact check web/ios/android` 0 errors; `bun test mobile/Autoradio3`
170 pass; physical Moto portrait Home/Simplex/Paper screenshots confirm crisp
Noto Serif and top/bottom safe-area clearance; slim iPhone screenshot confirms
Apple New York serif and Dynamic Island top clearance; Web suite and live
`/exact3/` verification in progress. Native Deck audio module (`Wave 3B`)
follows next. Rollback: revert.
