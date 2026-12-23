---
date: 2026-12-23
title: desktop web Autopaper columns, uncropped photos and phone-only tap mode
class: orange
---
What: On the Exact page the Autopaper front page is laid out by its pane's
width (the desk window's, else the viewport's): one column under 700, two
from 700 (leads across the top, the other bands in two columns), three from
1080 (leads beside a rail of the next band, the rest in three columns). Front
story photos are contained in a quiet field, not cropped. The section strip
is centred when it fits. A desk window is titled "Autopaper" and the page
inside drops its own "AUTOPAPER" headline. Full-screen reading on a tap is
the phone's alone; on the web a tap on a page or story does nothing.

Why: Owner and a three-model panel, 2026-12-23: the wide page was one long
column, fixed-height crops cut portraits to a nose and mouth, the name showed
twice, and the tap mode was a nuisance in a browser.

Proof: `contract build app.contract` clean; `bun test` in
`mobile/AutoradioLab`; web `reading.test.contract` (R1, W1, W2),
`paper-desk.test.contract` and `desk-stage.test.contract` pass; web
screenshots with a portrait photo at 1440 and 390 wide. Not proved: not
deployed; the phone's full-screen reading cases
(`reading-phone.ios-test.contract`, run with `bun exact.mjs test ios`) have
not run on a simulator, because the harness's `prefer platform` fails on the
web host. They passed once on the web host with the gate removed by hand.

Replaced: the single wide column, the `object-fit="cover"` front-page crops,
and tap-to-read on the web.

Undo: revert the commit.
