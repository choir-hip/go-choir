# The Simplex as applied art

I wrote this on December twentieth, 2026, after about an hour of reading, as a blind critique of the Simplex that the Autoradio app draws on iPhone. It covers the code and the launch artwork as they stand on the main branch, a figure that was built over a single day, December nineteenth.

The Simplex is strong applied art whose best ideas are mathematical, and its main weakness is that the painting lives at hero size while the instrument lives at button size.

Here is where it stands. The Simplex is one figure that changes dimension with the app's mood. Listening is a line, paused is a triangle, playing is a tetrahedron, and thinking is the four-dimensional five-cell. The geometry is honest, and the brushwork on top of it is more careful than I expected from a graphics program. The launch screen is a quiet red field on ochre, and the figure breathes out of it. The craft is real in at least six places that I name below. The weak points are a few. The painterly detail switches off at the size where the figure spends most of its life. The red and the teal are nearly the same brightness, so they hold together by hue alone. And the most poetic moment, a line becoming a triangle, is a dissolve rather than a bend. I could not run the app. Everything I say about motion is read from the math, and you should check it with your eyes.

## What I looked at

I read the physics file, the shader file and the host that drives the display, plus the launch artwork and the web mark that the figure descends from. I did not take the commit messages' adjectives as evidence. When a message said the stroke was luminous or the field was silky, I went to the numbers and asked whether the numbers said so. Where I quote a ratio or an overshoot, I worked it out myself from the constants in the code.

## The ladder of dimensions

The form is a regular simplex: the simplest shape you can build with a given number of corners, where every corner is joined to every other. Two corners make a line, three a triangle, four a tetrahedron, five a five-cell. Each step adds one more participant and joins it to all the rest. For a computer that is a listener, a page, a player and a thinker, that is an apt emblem, because the shape itself says that adding a part changes every relationship.

The code makes this continuous. The dimension is a number from one to five, and between whole numbers the new corner grows out of the centre of the shape below it, so nothing pops. The point, the zero-dimensional case, never appears, and I think that is right. A point has no gesture. The line does, and the code says that it never collapses to zero length. The sixth corner, the five-dimensional simplex, appears only in the instant that the dimension spring overshoots four. It is a ghost that visits and leaves.

The projection is careful in a way that shows taste. Perspective from higher dimensions is applied in stages, and each stage is switched on only once the dimension passes its threshold. So a flat triangle is never bent by terms it should not feel, and a tetrahedron is never skewed by the fourth and fifth axes. For the five-cell, the code first turns it so that its five corners land at the angles of a regular pentagon. As I read the numbers, that is the classic picture of the five-cell, a pentagon with its inner star. The diagonals are then drawn only about two thirds of the way across, so the star does not close up into a knot.

Here is my first honest reservation about form. The tetrahedron is viewed almost squarely into one face, on purpose. The relief factor cuts the tilt by about four fifths. What you see is a triangle with three rays meeting at a fourth point near its centre. Depth is suggested by stroke weight and by a slow edge flip every seven and a half seconds, in which the whole figure lifts about one edge and settles turned by a third of a turn. The reading is legible and lovely, but it is closer to a triangle with a hub than to a solid. That is a defensible trade for a small icon. It does mean that the jump from paused to playing is subtler than the jump from playing to thinking.

The mapping itself, listening as one, paused as two, playing as three, thinking as four, is an assignment, not a derivation. Nothing in the geometry says that thinking is four-dimensional. The listener has to be told once, and the app does not yet do that.

The best form decision in the whole piece is smaller than any of this. The triangle is not closed. It is three separate strokes, each loaded at its own corner and lifting off about three quarters of the way to the next, so there is a gap at every vertex and the gaps turn together. That open pinwheel is the old three-bladed web mark, translated from cut shapes into brush strokes. It gives rotation a visible direction, it makes the figure look drawn by a hand and not by a library, and it survives every dimension because the higher figures reuse the same strokes.

## Paint against projection

The ground is a Cinnabar rectangle laid in three translucent coats over an ochre field, with linen threads and per-pixel tooth under it. I looked at the exported launch image directly. It is a still, deckled red slab with streaked ochre margins, and it reads as a canvas with a margin more than as a copy of Rothko. Rothko's edges hover. These edges are dragged. I like it more for a launch screen, because a margin tells you the thing is an object. One technical kindness deserves credit: every wash coordinate is measured on a fixed reference phone, so every iPhone shows the same centred crop of the same painting.

The strokes are where the surface dialogue is best. A stroke has a round loaded corner and a tapering, lifted tail where the bristles part into separate tracks. Across its width, a luminous core darkens smoothly into a deep pine edge that mists into the field, with no outline. A resting stroke is deliberately not bright. It is a moody deep teal, and it lights up only where a pulse of energy travels along it, rising through a halo and mint to a hot pale crest. So the glow is not decoration. It is information, a visible bloodflow inside the figure, and when a pulse leaves a stroke it flies across the open space as a warm Chardonnay crescent. I find that the best sentence in the visual language: energy is inside the paint, and only the free energy touches the air.

The tension is that the red and the teal are close in brightness. By my arithmetic their contrast is about one and a third to one against the mid red, and about one and a half against the deep red. They separate by hue alone, and two such colours at equal brightness tend to vibrate at their borders. The dark pine rim is the code's answer, and it is a good one. But a resting stroke that never glows puts the whole burden on that rim. I cannot tell from here whether the vibration reads as richness or as strain.

The second tension is that the painting is applied to a projected skeleton. The strokes are curves between projected points, with a small hand bow of a few percent of their length, and the bristle texture lives in stroke space. That is a sensible calligraphic choice, and it keeps the paint from swimming. It also means the brushwork never reacts to the depth of the thing it describes, except for width and opacity falling off with distance. That is fine. I only note it because the five-cell is the case where the paint and the projection start to compete, and the code visibly spends effort keeping ten strokes from clotting: finer diagonals, a thinner stroke, truncated reach.

## Choreography

The sequence is the real instrument. At launch the canvas is pure painting and the figure's opacity is zero for exactly one frame. Then the figure fades in over a bit more than a third of a second while it zooms out from about two and a half times its resting size, easing over one and eight tenths of a second. The easing is front-loaded. By my arithmetic, when the figure becomes fully opaque it is still about one and a half times its resting size. So the stillness the launch art promises is a handoff and not a held breath. If you want the canvas to hold its silence before the figure arrives, the cheapest change is to delay the reveal, not to slow the zoom.

During loading the figure starts as a lively tetrahedron and cools toward the flat triangle, while its spin is steered to land on a painted face a few degrees past upright. Hand-offs to the dock follow a path that carries the figure's own velocity, with the zoom easing in logarithmic space so that it feels even, and the red wash dissolves as the flight completes. That is zero-cut in the animator's sense: no segment ever restarts from rest.

Listening is the most beautiful state. The line is pinned at both ends and shaped as a standing wave of three harmonics, driven by the microphone level with a fast attack of twenty-five milliseconds and a slower release of a hundred and sixty. It has a faint idle shimmer before the first syllable, so the line is alive before you speak. Between listening and the triangle, the line and the triangle trade places by crossfade while the third corner grows from the line's midpoint. As geometry it works. As art it is the one moment where the single painted object is replaced and not bent.

Every mode change rides on the same underdamped spring. By my arithmetic its damping ratio is about two thirds, which gives an overshoot of around six percent of the step, so going from the triangle to the five-cell passes about a tenth of a dimension beyond four and then settles. That is a small, physical reason the figure feels like it arrives and does not simply switch. Reduce Motion is honoured everywhere, and the figure also remembers. A small state file records where it was, and when you return the code cools the figure analytically across the time you were gone, then blends from the launch pose to it. A mark that ages while you are away is, to me, the most original idea in the piece.

## Where it sings, where it strains

It sings in the open corner; in the loaded corner and lifted tail; in the pulse that lives inside the stroke; in the listening line; in the spring that overshoots; and in the cooling of the saved state. These are all places where the geometry has become a gesture, and not decoration.

It strains at button size. The docked figure is about twenty-seven points across. Below a figure width of thirty-six points, the detail control reads zero, and the stroke keeps the same proportion as at hero size, about fourteen percent of the figure's width, so a docked stroke is only about four points wide. The bristle tracks, the stipple and the tooth are effectively gone there, and the five-cell is further thinned. In other words, the painting is a hero-scale phenomenon, and the figure that lives all day in the corner is a clean soft-edged vector. Second, once the wash dissolves into nothing at the dock, the teal strokes meet whatever the app's own chrome is, light or dark. I could not check either theme, and a teal that is moody on red may simply be dim on near black.

## What would make it unforgettable

I would try four things, in this order. First, teach the ladder once. A slow first-run ascent from the line to the five-cell, with the app saying nothing, would give each mode its meaning for good. Second, let the brush touch the ground. Right now the strokes and the canvas are separate layers. When the figure flies to the dock it could leave a faint stain of teal in the ochre, so the launch screen remembers who was there. Third, choose three poster stills, the line mid-word, the open triangle at rest and the pentagon with its star, and tune them as single images, since people remember stills. Fourth, give the dock a hairline of warm light on the dark rim, so the teal has an edge against dark themes.

## The one thing worth remembering

The Simplex is honest geometry and honest paint at the same time, and its best idea is the gap at each corner, because that gap is where the hand shows. If I were holding the phone, I would render the four docked states at their true size on both themes, look at them side by side, and then decide whether the painting should be brought down to button scale or the button should be brought up to the painting.

## Names and receipts

Primary sources read, all under mobile/AutoradioKit/Sources/AutoradioKit/: SimplexPhysics.swift, SimplexMetalShaders.swift, SimplexMetalHost.swift, SimplexState.swift. Launch artwork: mobile/AutoradioLab/launch-bg.png. Web lineage: frontend/src/lib/tetramark.ts and frontend/src/lib/TetraMark.svelte. Background docs: docs/design/tetramark-motion-2026-11-18.md, docs/changes/2026-12-18-tetramark-fluid-4style-redesign.md, docs/changes/2026-12-19-autoradio-continuous-metal-simplex.md.

The four commits that built the Metal Simplex on December nineteenth: 3138192f1, 006f5968b, 6ac126b2f, 1eee9191d.

Colours named in the code: Cinnabar deep 8F1D18, Cinnabar mid 9D1E1C, resting Verdigris 046E74, Chardonnay mid E0BD63. Contrast ratios computed with the standard relative luminance formula: resting teal against Cinnabar mid 1.32, against Cinnabar deep 1.48.

Derived numbers are mine, from the constants: reveal finishes with the figure at about 1.5 times hero radius; dimension spring damping ratio about 0.67, overshoot about 6 percent; docked figure about 27 points across with detail at zero. Not verified: anything on a device, either theme at dock scale, and whether the red and teal vibrate.
