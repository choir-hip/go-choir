---
date: 2026-12-28
title: Adjust story text size in the clean Web reader
class: orange
---
What: Smaller and larger buttons change text by ten percentage points
from 80% through 200%. Press the percentage to reset. Save the preference
on the device independently of the palette. Scale article headings,
paragraphs, quotations, lists, fallback content and source excerpts.
Why: Fixed body text could not adapt to a reader's needs.
Proof: Before the change the larger button timed out. The static build
passed 80 offline Chromium checks including doubling paragraph size,
narrow layout, persistence through reload and font changes, smaller type
and reset. The scroll assertion waits for the final offset because one
run was five pixels away when focus first returned. 19 Bun tests passed.
Live proof, physical phones and assistive technology remain outstanding.
Replaced: Fixed reading sizes in the clean reader.
Undo: Revert the reader change and publish the previous Web build.

Review failure list. The outer scroller cannot detect clipping inside
the rounded card. At 200% require each line of a long unbroken title,
paragraph and citation excerpt to fit inside the card at 320 and 390 CSS
pixels. A short sentence alone cannot establish this.

The title failed at 320px before the wrapping change. Inherit
overflow-wrap anywhere inside the reader. All six text rectangle checks
passed on the rebuilt shell (86 browser checks total). An earlier run
timed out restoring front scroll before reaching the reader. The rerun
passed unchanged, so the intermittent Back failure remains open.
Rollback the preview with scripts/deploy-exact-web --site exact3 --rollback.

Public verification at af569b8d20 on December 28 passed in Chromium
and WebKit. Both opened a public story, enlarged its title, reloaded the
same address, confirmed the larger title and reset it. The publication
gate also passed 90 offline checks, including the six narrow line checks.
[Selected results](../evidence/exact3-clean-journey-2026-12-27/live-speed-20261228.log).
The deep scroll and saved audio speed checks used local fixtures.
