# A window drag stops after a few points on iPhone and iPad (2026-12-24)

Standing: built | kind: happened | settled-by: the owner's word that window dragging works on their iPhone/iPad (given 2026-12-24)

## Seen

The owner: dragging a window on `choir.news/exact` "stutters" on iPhone and iPad,
with Reduce Motion on or off. Android Chrome is fine.

## Found

iPad Pro 13-inch simulator, iOS 27.3, Safari, real touch input, a story window
pulled 230 points by its title: Safari delivered every move (about 90), and the
window moved **7 points** and stopped. Frames stayed at 17 ms. It was a cancelled
drag, not slow drawing.

The order of events, from the page: the title (a button inside the bar) is
pressed; after 4 points Exact's `pan` moves the pointer capture from the title to
the bar; Safari then sends the title a `pointerout` with no `relatedTarget`. The
`pan` code in Exact (`host/web/input-glue.js`, `outside`) reads a `pointerout` with no
`relatedTarget` as the pointer leaving the page, gives up the capture and ends the
drag. A finger that lifts and tries again gets a few more points: the stutter.

Exact's `pointer.js` ignores that event for a mouse or pen whose capture is held and
no `pan` has taken; for a finger, or a pan's contact, nothing did.
Playwright's WebKit on a Mac does not send it, so every earlier browser check passed.

## Belief

Any `pan` that begins on a child of its own node had this on iPhone and iPad:
window title bars, the swipe between stories and sections, the queue scrubber and
the speed slider. Only the title bar was measured before and after; the swipe was
seen to keep its capture with the fix. The native apps do not use this code.

## Fix

`mobile/exact-patches/0005-web-pan-keeps-its-touch-on-ios.patch`: a `pointerout` sent
to another element while the pan's node holds the capture does not end the pan.
A mouse that leaves the window still ends it, as Exact's tests require.

## Remaining error

None for our pages: the owner confirmed on their real iPhone/iPad that dragging works
on the live site (2026-12-24, built from `0716d0f23`).

Exact has the same rule in two more places, not patched: `host/web-js/pointer.js`
(`up`) and its copy in `host/web/input-glue.js`. There a node with its own
`pointerdown`, `pointermove`, `pointerup` or `pointercancel` handler, on, inside or around a
`pan`, would get a false `pointercancel` when the pan begins on iPhone or iPad
(found in review, read from the code, not run). No page of ours declares such a
handler (`grep` over the contracts, 2026-12-24), so it cannot happen today; the
first page that does needs those two patched, by asking whether the pan's node
holds the capture (`holdsPointerCapture` is always false for a finger).

Two costs were found on the way and
left alone, because frames stay on time without a change:

- While motion is on, WebKit repaints the bottom bar (1180x162) on every frame,
  even at rest. With Reduce Motion it does not.
- While motion is on, Exact measures every element that declares
  `-exact-layout-transition`, and its ancestors, before and after each commit:
  about 130 box reads and 180 style reads per drag move with one story open,
  3 ms a frame in WebKit on this Mac.
