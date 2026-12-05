---
date: 2026-12-05
title: the mover never reuses a boot epoch home already reserved
class: red
---
What: home's status, which the mover reads before a start, now reports the highest boot epoch ever reserved for the VM (not the last one booted), and the credential the mover mints for a start on a site is keyed by the placement epoch as well as the boot epoch.
Why: the owner's always-on computer could not start on Node A. While it was held for the move the always-on policy kept trying to start it on home; each try reserved a boot epoch and had a credential issued before it was refused. The mover then chose one of those epochs, and home's issuer replayed the credential issued before the move. Record: docs/problems/the-owners-computer-could-not-start-on-the-site-2026-12-05.md.
Proof: two new tests, both red before the fix. Not proved on staging until an always-on computer reaches `moved`.
Replaced: a status that reported the ownership's last booted epoch; a credential key of realization and boot epoch only.
Undo: revert this commit; an always-on computer then cannot be moved to a site.
