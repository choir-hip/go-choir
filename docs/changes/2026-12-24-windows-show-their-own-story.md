---
date: 2026-12-24
title: a story in an Exact Web window shows its own text
class: orange
---
What: `AxisView` (`mobile/AutoradioLab/axis.contract`) slides its track by a percentage of the track's own width plus the drag, and its `inset` prop is gone. This fixes the Reader, the Paper's sections, Shows and Autoradio's queue card inside a desk window. Each mounted story takes its index and its neighbours' names from its own address (`reader.contract`), and only the page in front follows a swipe. Swipe limits use the width of the window (`topPaneW`), not the browser's.

Why: The owner reported that Autopaper articles fail to load in windowed mode only. The text was loaded and drawn outside the window ([record](../problems/exact-web-windows-slide-to-the-wrong-page-2026-12-24.md)).

Proof: `desk-axis.test.contract`, eleven cases on the Exact web runtime, all passing; of the first nine, run on main, eight fail and the narrow one passes. A local build relaying the live paper, in Playwright WebKit and Chromium at 932x350, 1180x820 and 1440x900: 18 of 18 stories sat flush in their window with their own title and text, and 6 of 6 at 393x852. On choir.news/exact after the deploy of `420e80815`, the same two engines and sizes: 18 of 18, and 6 of 6 narrow. Not proved: a real iPhone, iPad or Android phone; native builds were not run.

Replaced: An offset of index times the browser's width less an inset each caller passed. `axis.test.contract` A2 also expected Sports to be the last section; it failed on main since Opinion was added, and now expects Opinion.

Undo: `git revert` the landing commit, then `scripts/deploy-exact-web --rollback`.
