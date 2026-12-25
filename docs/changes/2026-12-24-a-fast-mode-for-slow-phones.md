---
date: 2026-12-24
title: Slow phones get a fast mode by themselves, and every device does less work
class: orange
---
What: The landing page, the desktop, Autopaper and Autoradio under `/exact/` decide once whether the machine is slow (`frontend/src/lib/slow-host.js`; the same text runs in the head of the Exact app, `mobile/AutoradioLab/app.json`). Slow means 4 GB of memory or less, data saving, a 2G line, or late frames in three scrolls of a visit made by wheel or finger (which holds for a day; until 2026-12-25 two, and any scroll). A slow machine gets the fields' tier T1 (the same outline on 4 coats in place of 13, no brushstrokes), no glass, no large shadows, a still Simplex, and motion as under Reduce Motion. The choice is automatic and there is no setting.

For every device: the Simplex mark on the landing page stops drawing when it is scrolled away; in Chromium browsers the first press no longer waits for the audio output to open, which happens at the next idle moment (Safari and Firefox keep the old way); as first landed (`66f6357fe`) this threw an error in every browser and opened nothing until something was played, corrected on 2026-12-25 ([record](../problems/exact-web-first-press-asks-a-blocked-idle-callback-2026-12-25.md)); and the Exact engine no longer searches the whole page for timelines after each update (`mobile/exact-patches/0006`).

Why: Owner, 2026-12-24, of an old 32-bit Android phone (Galaxy A13): it "works but is slow and stutter-y"; the owner wants weak devices put on a low-resource mode automatically. That phone reports 4 GB and eight cores, so the brushwork's old limit of 2 GB did not catch it.

Proof: measured on a stand-in only (Chromium, 360 by 800, processor slowed six times, 4 GB reported; four flicks up and down), on a busy Mac, one or two runs each. Autopaper front page, before and after: 31 and 57 frames a second in a scroll, script and layout work in the scroll 3.4 s and 0.6 s, longest frame 1,133 ms and 84 ms, slowest tap on the menu 1,208 ms and 408 ms, memory 34 MB and 27 MB. Landing page against the live site of that day: work in a scroll 2.7 s and 0.2 s (0.75 s on a capable machine). Tests: `mobile/AutoradioLab/slow-host.test.ts`, B6 and B8 in `rothko-brush.test.ts`, `rothko-parity.test.ts`, `frontend/tests/rothko-field-surface.test.mjs`. The owner tried `choir.news` on the Galaxy A13 on 2026-12-25: "a13 on the web is good with the low resource mode. it looks really good actually!" Not proved: the native apps, which never choose the slow tier.

Replaced: the limit of 2 GB in `brushRoom` (removed), which only left the strokes out.

Undo: revert the commit; patch 0006 may stay.
