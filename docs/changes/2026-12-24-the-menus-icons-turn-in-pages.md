---
date: 2026-12-24
title: The menu's icons turn in pages like a phone's home screen, and Choir Desk is an icon on the second
class: orange
---
What: the three by three grid of the menu (`mobile/AutoradioLab/launcher.contract`) is the first of two pages that swipe sideways and rest page by page. Choir Desk leaves its own row and is an icon on the second. A mark under the grid for each page says which is shown and turns it by a tap, a key or a screen reader. The rule is C15 of the design system.

Why: owner, 2026-12-24: Choir Desk becomes an icon like the others, in a grid that swipes like a home screen; each further GitHub repository will be one more icon there. No second repository desk exists yet, so the second page holds one icon.

Proof: local only so far. `launcher.test.contract` 4/4 (L3 and L4 are new). In headless WebKit and Chromium at phone width and Chromium at 1180 points, the second mark turns the grid by exactly one page, the marks follow a scroll back, and the menu itself does not move sideways. Not proved: a finger's swipe on a phone, and the native apps.

Replaced: the Choir Desk row (`launcher-desk-card`).

Undo: revert the commit.
