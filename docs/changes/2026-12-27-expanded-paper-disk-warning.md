---
date: 2026-12-27
title: Scale the persistent disk warning on expanded volumes
class: orange
---
What: Above the default eight GiB capacity, host and guest disk warnings use the same 85 percent threshold as the live Paper check. Critical checks and default, smaller and unknown capacities are unchanged.
Why: Paper showed degraded with over 27 GiB available. The seven GiB threshold fired continuously on its expanded filesystem.
Proof: The observed Paper sample and the just-below-warning case failed before the fix. The full persistentdisk suite and focused guest and proxy telemetry tests passed afterward. Independent orange review passed. Live telemetry after deployment remains unproved.
Replaced: Applying a fixed seven GiB warning to every volume.
Undo: Revert this change. No stored data or capacity changes.
