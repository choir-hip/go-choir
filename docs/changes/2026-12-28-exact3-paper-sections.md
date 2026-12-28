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
