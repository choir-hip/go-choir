---
date: 2026-12-24
title: Site host disk alarm over the tunnel, mailed by the existing host alert sweep
class: orange
---
What: `nix/choir-site.nix` now defines `go-choir-host-disk-alarm` and its
15-minute timer for both servers, using the existing
`scripts/node-b-host-disk-alarm` with host-specific thresholds in its
environment: Node B keeps 60/20 GiB warning and 24/10 GiB error; a site gets
120/40 GiB warning and 48/20 GiB error (the same fractions of Node A's 953 GiB
root as Node B's of its 476 GiB disk; Node A had 863 GiB of unpruned guest
releases at 17 GiB free before it filled, so the warning fires well before
that state and the error still leaves time for the 30-minute release retention
and a deploy). The site answers `GET /disk` only on its tunnel address at
`choirSite.hostDiskStatusPort` (8095) through the socket-activated template
`go-choir-site-disk-status@.service` running the new
`scripts/node-b-host-disk-status`; that responder runs the same alarm script
with the site's thresholds and returns its one line, and answers a failed or
empty alarm with a `<3>host disk ERROR:` line. `choirSeam.extraPeerTcpPorts`
opens 8095 from home's tunnel address only (the seam's guest guard drops guest
packets to the tunnel address). On home, `nix/choir-home.nix` adds
`go-choir-site-disk-alarm.service` (oneshot) and timer (first run 10 minutes
after activation, then every 5 minutes) running the new
`scripts/node-b-site-disk-alarm`, which fetches
`http://<site tunnel address>:8095/disk` with no credential and exits nonzero
after three bad readings in a row (a warning, an error, no answer or a
malformed one; about 15 minutes) and until six good ones in a row (about 30
minutes), so a tunnel restart or a figure hovering at a line does not flap; the
existing host alert sweep sees the failed unit and mails the owner once, reminds every 24 h and
mails one recovery when it answers ok. Neither Node A nor the new scripts send
mail or hold a mail credential. `scripts/test_node_b_disk_policy.py` checks
the shared definitions and both threshold sets; new tests cover the responder
(`scripts/test-node-b-host-disk-status.sh`), the home poll
(`scripts/test-node-b-site-disk-alarm.sh`) and both evaluated host systems
(`scripts/test-site-disk-alarm-eval.py`). `scripts/gates` runs them and
`.github/scripts/deploy-impact-classify` classifies the two new host scripts
as host OS only. `docs/current-architecture.md` and `docs/system-map.md` state
the new coverage. Problem record:
`docs/problems/node-a-host-disk-filled-without-an-alarm-2026-12-23.md`.

Why: Node A's host disk filled at 2026-12-23T18:49Z with nobody told; three
computers could not write their data disks for about 12 hours. Node B had a
disk alarm and a host alert sweep but Node A ran neither, has no maild
credential, and its host-alert route is loopback-only with Node B's token.
The smallest route using an authority already present is the WireGuard tunnel:
home reads Node A's status from the site's tunnel address and the existing
failed-unit mail path does the mailing.

Proof: deployed 2026-12-24. Node B's poll read Node A's status at 12:07Z ("host
disk ok: free 666 GiB, btrfs unallocated 176 GiB") and Node A's own alarm ran from
its timer by 12:36Z; no failing reading has been seen live. Failure lists were
written first in the three new test files and seen failing before the scripts
and Nix wiring existed. Local checks: `bash
scripts/test-node-b-host-disk-status.sh` (15 passed), `bash
scripts/test-node-b-site-disk-alarm.sh` (63 passed), `python3 -I
scripts/test-site-disk-alarm-eval.py` (both Node B and a stand-in site built
from `choir-site.nix` + `choir-site-seam.nix` evaluate with no failed
assertion and pass every check), `python3 -I
scripts/test_node_b_disk_policy.py`, `bash
scripts/test-node-b-host-disk-alarm.sh`, `bash
scripts/test-node-b-host-alerts.sh`, `.github/scripts/ci-impact-classify-test`,
`.github/scripts/deploy-impact-classify-test`, `scripts/check-entries`,
`scripts/check-doc-standing`, and `scripts/check-guest-security-epoch`.
The first lane CI run (51545094315) failed: `scripts/test-home-instruction-eval.sh`
pinned a site with no peer port, and now names port 8095 exactly. Review found
that ordering the socket after the tunnel service made a systemd cycle at boot,
which a live switch would have hidden; the socket now has no service ordering
and binds with `FreeBind`. Not proved by a reboot of Node A. Known limits: a
warning that becomes an error sends no new mail before the 24 h reminder; a host
switch or a reboot of home resets failed units, so either during an incident can
send one recovery and one alert; a disk that is low for under three readings at a
time is never mailed; while the unit is failed, a home switch that runs the poll may need
its retry, and `scripts/node_b_host_reboot.py` reports it as a failed unit; Node A
has no `go-choir-btrfs-headroom` unit (175 GiB was unallocated at 09:02Z on
2026-12-24, over the 40 GiB line). Deployed proof still owed: a low/unreadable simulated status
makes the home unit fail and the next host alert sweep mail once. Node A's
private configuration was not evaluated (not in this repository); only the
stand-in shared modules were.

Replaced: The disk alarm that lived only in `nix/node-b.nix` (Node B only,
60/20/24/10 GiB) and Node A's lack of any disk alarm or owner alert path. Node
B's existing mail path, alert sweep and thresholds are unchanged.

Undo: `git revert` the landing commit (orange; rollback: revert). Node A loses
the status socket and port 8095 admission and the shared alarm; the home poll
unit/timer stop; `go-choir-host-disk-alarm` returns to `nix/node-b.nix` as
before. No stored alert state or data is migrated or destroyed.
