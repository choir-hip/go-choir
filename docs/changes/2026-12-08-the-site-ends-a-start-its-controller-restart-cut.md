---
date: 2026-12-08
title: The site ends a start its own controller restart cut, and reads the computer down
class: red
---
What: `HostController.Reconcile` (`internal/vmctl/host_ops.go`), run once when a site's controller starts, ends a live VM whose record is `starting` with no VMM address: it calls `stopVM` (the manager's stop, then the reap of that VM id's Firecracker processes, the same path a signed stop instruction uses and with the same identity check, a command line naming the VM id) and marks the record `stopped` without a stop floor, so the site's status says down and home's watcher restarts the computer in place. Left alone as before: a record with an address (re-adopted), a service's VM, a live process with no record or with a `stopped` record, a record whose kind or key disagrees, a null record, and a VM it cannot end (the failure is reported and the VM stays unproven). Tests: `host_cut_start_test.go` (failure list in its header).
Why: `docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md`. A deploy cut a refresh's start; reconcile left the unowned process alone for ever, the site could not say the computer was down, and neither the watcher nor the operator's restart would act: two and a half hours down.
Proof: not proved on a site. Local: the new tests (four fail on the old code) and the whole `internal/vmctl` suite. Deployed proof owed: the drill computer, with the site's controller restarted while a start is in flight, answers again within two minutes with no operator act.
Replaced: reconcile's "cannot be re-adopted; left alone, unproven" for a record in `starting`. It still says that for any other record without an address.
Undo: revert. A cut start is left running and unproven again, and a hand on the host ends it.
