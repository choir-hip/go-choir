---
id: 20261208T0549Z-the-drill-computer-comes-back-after-its-cut-start
recorded: 2026-12-08T05:49Z
who: lead
kind: deployed-proof
p: 0.6
settle_by: 2026-12-09T06:00Z
evidence_source: the drill script's output on staging after site-cut-ac is deployed on both hosts: the drill computer, placed on the site at epoch 15, is restarted in place from home and the site's controller is restarted once a new Firecracker process for it appears; placement, firecracker processes and both vmctl journals are read at 30, 60 and 120 seconds after the cut, with no act in between
status: settled
settled: 2026-12-08T06:50Z
outcome: lapsed
evidence: the drill run at 06:43Z on staging (both hosts on 082464494): the restart act from home answered "already running" at 06:43:20 (the deploy had just refreshed the drill computer), so no start of the drill computer was in flight; the cutter saw a new Firecracker of another computer (computer-44332a88, being refreshed by the deploy) and restarted the site controller under it. That computer booted and was re-adopted, but home recorded its refresh failed with its address not bound and nothing retried; the lead bound it by a restart in place at 06:46:32. Recorded in docs/problems/a-refresh-cut-by-a-site-restart-leaves-the-computer-unbound-2026-12-08.md. The drill is to be run again with the drill computer stopped first.
---

With site-cut-ac deployed on home and on the site, the drill computer is
running on the site within two minutes of the cut of its start, with no act
by anyone after the cut, and the site's journal shows the cut start's
process ended by the site and the computer started again.

False if the drill computer is not running at 120 seconds, if the site's
journal does not show the cut start ended, or if any act was needed. Lapsed
if the cutter sees no new Firecracker process (no start was in flight to
cut) or the restart act is refused before a start begins.
