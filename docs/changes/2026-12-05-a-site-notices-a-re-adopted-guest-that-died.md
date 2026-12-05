---
date: 2026-12-05
title: a site notices a re-adopted guest that died
class: red
---
What: on a site, a VM the manager calls running is reported failed when the process table can be read and shows no process for it, so the site's status says it is down. The VM manager's boot replaces an entry it calls running when the process table shows no process for the VM and the entry's own PID is dead, where it used to answer with the stale entry and boot nothing.
Why: a site's controller that re-adopted a guest after its own restart never learned that the guest exited; the kill-and-restart drill on Node A needed a restart of the controller before the restart in place would act. Record: docs/problems/a-computer-on-a-site-gets-no-releases-and-no-restart-2026-12-05.md.
Proof: unit tests of both rules. Not proved on staging until the drill is repeated (claim 20261205T2020Z-the-drill-restarts-in-place-with-no-controller-restart).
Replaced: the manager's word was taken for a running entry, on a site and in its own boot.
Undo: revert.
