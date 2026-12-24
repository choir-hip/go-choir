---
date: 2026-12-24
title: a site computer with a read-only disk is restarted by the site watch
class: red
---
What: a guest says in `/health` that its persistent disk is read-only (`persistent_disk_refuses_writes: "EROFS"`; not ENOSPC, not EIO). When the site watch sees it on two ticks in a row at one boot, it asks the site to stop that boot, and the site asks the guest with `GET` on the planned-restart route, which writes no marker. Only the typed answer stops it, with no marker, so the restart in place that follows is a crash boot. The stopped computer gives up its address on the site until that restart binds it again. (If that stop is cut short, the address stays bound, as for any site computer that goes down: docs/problems/a-site-computer-that-is-down-keeps-its-address-bound-2026-12-24.md.) Under the maintenance hold and three restarts an hour (counted in memory, per vmctl process, while the computer stays watched). Nothing else changes: marking for a restart, refreshes, moves and home are as before.
Protected work: the guest answers `409` while an apply is in flight or a planned-restart marker could still plan its boot (on disk, or written or cleared by this process in the last 15 minutes), and `503` when it cannot tell (the disk has not answered within 5 seconds, the updater's state is unreadable, or an unfinished journal from an updater without the per-key lock). Neither stops it. A live capsule does not hold it back: it is closed as interrupted, never resumed. Nor does a candidate awaiting a decision: no decision can be recorded on a read-only disk (the appender writes its prepared row locally before it sends the event), and the crash boot closes frozen, verified and undecided candidates.
Why: on 2026-12-23 a full host disk left three guests' `/mnt/persistent` read-only for 12 hours. Refreshes failed on the marker write and nothing alarmed. Problem record: docs/problems/a-computer-on-a-site-with-an-unwritable-disk-has-no-restart-2026-12-24.md.
Proof: not proved on a host. Handler and unit tests with fakes, and a real read-only directory where the machine has one.
Not covered: home computers; a guest on an earlier release (end its VM by hand); a disk that returns EIO, or takes small writes and fails others.
Replaced: nothing for a site computer in this state; the only remedy was to end its VM by hand.
Undo: revert. No stored data changes shape.
