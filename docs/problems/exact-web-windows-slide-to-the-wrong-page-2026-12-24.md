# In a desk window, Exact Web showed another story's title and no text (2026-12-24)

Status: fixed in shared Exact code; the deployed proof is in the change entry.

## Problem

The owner: on `choir.news/exact/`, on an iPhone and on Android, Autopaper
articles failed to load, only in windowed mode (a web page 840 px and wider).
On a narrow upright phone they loaded. A screenshot showed one story's title in
the title bar, another story's headline cut off in the body, and no text.

## Evidence

- The reader lays every story of the current list side by side on one track
  (`axis.contract`, `AxisView`) and slides it. The slide was
  `index * (browser width - inset)`. Each pane is as wide as its window.
- So a story at `index` was displaced by `index * (browser - window)`. Measured
  on staging at `14985165c` in Playwright's WebKit and Chromium, with the same
  numbers: a 688 px window at 1440 px wide, index 3, showed none of its story.
  The first story in the list was always right, which hid the defect.
- The panes that slid into view are the neighbours', which draw a title only.
  The text had loaded. No request failed.
- The Paper's sections, Shows and Autoradio's Heard pane use the same track and
  were displaced the same way.
- The index and the drag offset came from the page in front alone, so a story
  window behind took the front story's place, and changing the page in front
  replaced its scroller and lost its scroll position.
- The swipe threshold was 30% of the browser's width, not the window's.

## Belief

One cause: a width measured from the browser was used for a pane inside a
window. The track now slides by a percentage of itself, so there is no width to
get wrong. Each story finds its own index from its own address.

## Remaining error

Playwright's WebKit is not Safari on an iPhone. Nothing here was seen on the
owner's devices yet.
