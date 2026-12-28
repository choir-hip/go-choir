---
date: 2026-12-28
title: Independent ages for Paper storage measurements
class: yellow
---
What: The read-only report pairs chunk, image and receipt values with
their individual ages. The newest timestamp wins on unordered lines.
Missing samples have null ages in JSON.
Why: A daily chunk measurement could look as recent as an hourly image.
Proof: The mixed-age fixture failed before the fix. All 231 status checks
passed afterward. At 15:14 UTC the live report showed 62.8 GiB of chunks
measured 20.2 hours earlier and a 95.9 GiB image measured 0.2 hours earlier.
The six-hour drain warning still returned exit 1. The change does not
establish how many chunk bytes changed during the window.
Replaced: One capacity timestamp and a last-line-wins lookup.
Undo: Revert this report change. Collection and warning thresholds are unchanged.
