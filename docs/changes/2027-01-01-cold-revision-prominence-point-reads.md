---
date: 2027-01-01
title: Keep story revision reads available during Paper cold boot
class: orange
---
What: Revision prominence waits up to 250 ms for the shared snapshot, then
reads forecasts and settlements by ID for canonical and declared horizons.
The existing scorer filters private, sealed and default forecasts. Cold
scores omit source arrivals and calibration from other revisions.

Why: On Paper at 894707c8fb03 the proxy timed out fetching new revisions
while the world-machine snapshot loaded. All three publication attempts
returned HTTP 502.

Proof: The blocked snapshot regression hit the one-second deadline before
the fix. With the fix all six blocked reads took 250–260 ms each. Uncached
Go 1.26.10 race tests passed for worldmachine, textureowner and the targeted
agentcore prominence and cold reads. Live recovery is unproved pending
deployment and claim 20270101T0950Z-cold-revision-prominence-publish.

Replaced: An unconditional wait for the full snapshot on every revision read.

Undo: Revert this commit to restore the previous snapshot wait.
