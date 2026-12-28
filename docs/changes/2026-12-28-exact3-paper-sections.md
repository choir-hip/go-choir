---
date: 2026-12-28
title: Browse public sections independently of radio in Exact 3
class: orange
---
What: Use the public section catalogue and fetch the selected section by
its ID. Keep the selection in the paper address. Show failed and empty
responses separately and let readers retry that section.
Why: A section can include articles outside the first hundred front rows.
Proof: 19 Bun tests and 69 offline Chromium checks passed. One fixture
reads an exclusive Technology article after reload, returns to Technology,
then receives a 503 and an empty result on retry in Science. The selected
radio source stays paused on the section change. Static build reports 157
warnings. No live or device proof yet.
Replaced: Front-only listing derived from the radio clip join.
Undo: Revert and publish the previous clean preview.

Review follow-up. Older stories continues a cursor even on an empty page.
The URL stores the opaque cursor for reload and reader return. The source
takes its decoded value. A first attempt doubled percent escapes. The
fixture checks the actual query with punctuation. A menu dismissal on
the front restores Simplex instead of focusing a control at the top.
Build warnings increased to 158. Browser Back twice and application Back
are checked separately. Mixing them can revisit the front.
All 74 offline Chromium checks passed after these changes.

Published 7289f98f25 to the isolated /exact3/ preview. Live Chromium and
WebKit verified the front address after reload, successful public section
response and address, return to the unfiltered front and radio. The live
check did not force a sparse section or play a podcast. See the
[release log](../evidence/exact3-clean-journey-2026-12-27/live-front-20261228.log).
