---
date: 2026-12-05
title: a computer that died on a site can be restarted in place
class: red
---
What: an operator's act, `POST /internal/vmctl/computers/<id>/move/restart`, starts a computer again on the site it is placed on when the site says it is down: same placement, a boot epoch reserved at home, a credential for the placement as it stands, the address bound again. A guest the site's manager marks failed is reported down when the process table shows no process for it. The restart after an abandoned move reserves its boot epoch at home too.
Why: a site acts only on home's instructions and home had none for this, so a computer that crashed on Node A, or every computer there after a reboot, could only be brought back by moving it to Node B. Record: docs/problems/a-computer-on-a-site-gets-no-releases-and-no-restart-2026-12-05.md.
Proof: unit tests against the real site controller with a fake host. Not proved on staging until the drill computer is killed on Node A and restarted (claim 20261205T1915Z-the-drill-computer-killed-on-node-a-restarts-in-place).
Replaced: nothing; a crashed guest was reported running.
Undo: revert.
