---
date: 2026-12-19
title: Painted Cinnabar launch screen, seamless Keep listening, Voice-on 1-simplex, softer docked Simplex strokes, borderless Play/Pause, no segment bar, and top safe-area weave
class: orange
---
What: (1) Replaced the black iOS static launch screen (`launch-mark.png`) with a full-bleed Mark Rothko rectangular Cinnabar-inside-Chardonnay painting (`mobile/AutoradioLab/launch-bg.png`, 1206×2622 RGB rendered directly by `simplexWashFragment` at `t=0`, no simplex, `"background_color": "#DBB86B"` in `mobile/AutoradioLab/app.json`), replaced the oval superellipse reverse vignette in `SimplexMetalShaders.swift` with a zero-miter separable rectangular Rothko brush mask (`insideX * insideY`), added an opaque synchronous `launchCurtain` (`zPosition = 9998`, removed only after Metal frame 0 presents) in `SimplexMetalHost.swift` so Exact's underlying yellow page never flashes between `UILaunchScreen` and Metal, and added a smooth 0.38 s `figureAlpha` entrance reveal in `SimplexPhysics.swift`. (2) Wired Autoradio's `"Keep listening"` clip action (`radio-bridge.ts:643` and `radio-runtime.ts:keepListening`) to `keepEnd()` (`deck.act('clearEnd')`) instead of re-calling `deck.play(it)`, eliminating the 2-second audio rebuffer pause while keeping `known.end = 0` updated. (3) Updated `bar.contract` `simplexMode` so turning the voice microphone on (`micOn`) switches the docked Simplex into 1-simplex line-segment listening mode (with thinking taking precedence during active model turns). (4) Softened docked button-scale Simplex strokes in `SimplexPhysics.swift` and `SimplexMetalShaders.swift` (fuller compact width, livelier organic curve bow, active spine meander/edge jitter, softer corner taper and dry-brush feather at button scale). (5) Removed the vertical `fieldQuoteBar` to the left of on-air segment text in `radio.contract` and removed the `FieldWash` horizontal rule beneath `MastheadOrnament()` from `ornament.contract`, `radio.contract`, and `paper.contract`. (6) Replaced the flat colored `radio-play` square button in `radio.contract` with a borderless, theme-native editorial `Play`/`Pause` control matching all themes. (7) Removed the opaque `radio-statusbar-band` overlay from `radio.contract` so the entire Radio page (both scrolling content and the Color Field diamond weave background) flows edge-to-edge into the top safe area behind the status bar and Dynamic Island.
Why: Owner Build 15 device screenshots and testing reported a black static launch screen with the old blue mark before the painted red canvas appeared, a 2-second audio pause on Keep listening, Voice on leaving the Simplex as a triangle instead of the 1-simplex line, sharp/angular strokes on the 44pt Simplex button, a vertical line left of the segment text, a flat solid teal square Play button, and an untextured top status-bar band.
Proof: Not yet proved on a physical iPhone (Build 18 still needs a cold launch on hardware). Local: `bun test rothko-typography.test.ts autoradio-artwork.test.ts contract-design-rules.test.ts contract-typography-rules.test.ts glass-spacing.test.ts radio-runtime.test.ts build3-seek-launch.test.ts`, `swift test --filter SimplexTests` (behind Mac build lock), `EXACT2=... bun exact.mjs contract build app.contract --json --errors-only` (`[]`), and repo gates (`check-autoradio-native-boundary`, `check-native-stores`, `check-entries`, `check-doc-standing`).
Replaced: The static black `launch-mark.png` `UILaunchScreen` config, the stream-restarting `keepListening` path, the `micOn`-unaware `simplexMode` rule, the sharp compact Simplex stroke falloff, the vertical segment quote bar, the flat `background-color=th.accent` `radio-play` button, and the untextured `radio-statusbar-band`.
Undo: Revert the corresponding commit. The Build 18 refinement has no state migration.

Build 18 refinement

The earlier wash spread the red edge across about 19 points in the scanline
test. The border had little variation. Uptime and a dock light could both
change the first Metal frame. The new wash layers horizontal glazes over
linen in both pigments. Four separate brush pulls form a thin stain around a
firmer coat. The launch PNG uses the same shader and writes opaque 8-bit
RGB directly from the 1206 × 2622 Metal render. The outer 16 points average
`#DBB86B` and the interior averages `#8E1717`. The curtain uses the same
ochre as the manifest and stays until presentation on the normal path.

The old perimeter crossed the triangular face and left opposing half-strokes
in the middle. The new cycle follows the original icon's winding. Each broad
outer stroke covers three quarters of an edge and lifts outward. The three
inner strokes share a projected fourth vertex and fade as they approach it.
A small tilt and unequal projected lengths show the depth. The six edges
carry the same localized pulses over resting `#046E74`. The 5-cell opens
into five separated corners. The v1 snapshot remains 128 bytes.

Local proof for this refinement used the locked Swift Simplex suite and
`bun test autoradio-artwork.test.ts tetramark.test.ts`. The export and the
first loading render matched at 3× with different dock geometry and clock
values. The decoded RGB export matched the previous RGBA render of this
same shader in every color byte. Inspection covered the zoom, hero, and all
four modes at hero and dock scale. Real iOS launch compositing, other screen
sizes, and the owner's visual verdict remain unproved.

Brush and edge rework (second Build 18 pass)

The owner rejected the first pass: the strokes were constant width and the
same at both ends, and the red rectangle was too clean. Each stroke now has
a direction. The brush is loaded at the corner, full and dense with a slight
swell. Pressure drains along the pull. At the lifted end the width falls to
about a quarter, the opacity fades over the last third, and the bristles
part into separate tracks along the pull. The edge hairs drop out first. The
penumbra scales with the present brush width, so no constant-width glow is
left around a tail. The lifted cap is drawn out to a point and the loaded
cap stays round. The inner rays taper and fade toward the shared fourth
vertex. Geometry, winding, perspective and the snapshot are unchanged from
the first pass.

The red field is now three translucent coats over the ochre, each stopping
a little short of the one beneath it. On the left and right, horizontal
passes end at staggered lengths in brush-width bands. Along the top and
bottom the edge wavers slowly and dry bristles drag streaks of ochre into
the red. The scanline test still bounds the transition to 9 points, so the
edge stays painted, not blurred. A new rendered test checks that each outer
arm is narrower and thinner near its tail than at its corner. The border
mean is still `#DBB86B`, so the manifest, curtain and artwork test are
unchanged.

Evidence: the locked `swift test --filter SimplexTests` run passed 37 of 37
with the export written (including tail-point continuity across `d = 4 -> 5`),
`bun test autoradio-artwork.test.ts tetramark.test.ts` passed 55 of 55, and
the four repo gates held. The owner approved the rendered Metal frames
("Yeah that's good"); a cold launch on physical iPhone hardware in Build 18
remains unproved (claim `20261219T2225Z-build18-launch-continuity`).

Centered launch alignment (Build 19)

The owner's Build 18 iPhone screenshots showed the static `UILaunchScreen`
drawing `launch-bg.png` centered 1:1 at 402×874 pt inside 440×956 pt with a
19 pt L/R and 41 pt T/B flat `#DBB86B` matte band, while live Metal anchored
the red rectangle to the 440×956 pt viewport, so the border jumped outward at
handoff. Claim `20261219T2225Z-build18-launch-continuity` is settled false
(Brier 0.64).

Now `simplexWashFragment` anchors every wash, glaze, linen and grain
coordinate to screen center on a fixed 440×956 pt reference canvas
(`REF_SHORT = 440.0`, `REF_TALL = 956.0`, shifted by the reference half
extent so 440×956 samples the same noise as before) with a fixed-in-points
360×808 pt inner red rectangle (`fixedHalfBox = float2(180.0, 404.0)`, only
shrunk on smaller viewports for a painted border). The three-coat crimson
palette and brush style are unchanged. `launch-bg.png` is re-exported at
1320×2868 (440×956 pt @ 3×, opaque 8-bit RGB, IHDR color type 2), the
manifest `launchImage.width` is 440, and `launchCurtain.contentMode` is
`.center`, so the static launch screen, curtain, and live Metal frame 0 are
the same centered crop on every modern iPhone (440×956, 402×874, 393×852,
390×844). The outer 16 pt border mean is still `#DBB86B` (interior `#8E1717`),
so `background_color`, the curtain colour and the artwork test stay in sync.

Build 19 evidence: locked `swift test --filter SimplexTests` passed 38 of 38 with the
export written, including byte-exact centered-crop equality between 440×956
and 402×874 (also 390×844) and between the exported PNG crop and live
402×874 frame 0, plus 393×852 outer-edge/red-border continuity;
`bun test autoradio-artwork.test.ts tetramark.test.ts` passed 55 of 55; the
four repo gates held. Real iOS cold launch remains to be proved by the owner
on Build 19 (claim `20261219T2315Z-build19-centered-launch-alignment`).
