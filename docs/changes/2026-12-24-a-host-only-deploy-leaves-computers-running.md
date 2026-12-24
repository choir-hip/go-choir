---
date: 2026-12-24
title: a deploy that changes no guest content restarts no computer at home
class: red
---
What: vmctl on the home host compares what a guest release contains, not only
its id. A new release is still walked ring by ring, but the walk counts a
computer whose image has the target's content as on the target and does not
restart it; one that an earlier walk left on other content is still caught up.
The retry sweep and the owner's update leave a computer on equal content
running, and the update notice is not shown; neither
drops a deferred operator restart of it for that reason (what is still wrong
with those: `docs/problems/a-deferred-operator-restart-is-dropped-2026-12-24.md`). Its snapshots, the busy ones of a host
stop included, are judged by content too, and do not age out of support while
that content is current; the release clean-up keeps any release vmctl lists for
a snapshot that can still load, at any age. A release whose content cannot be
read is still treated as different. `scripts/check-live-paper-health` accepts a
Paper on an older commit when its image's content is a current image's.

Why: every deploy that rebuilds the host mints new image ids, because the image
holds the build commit. The deploy of `420e80815` changed no guest content and
restarted the Paper at 16:49:48Z; a restart costs the Paper its warm state and
a few minutes of startup work.

Proof: not proved live yet; claim
`20261224T1710Z-a-host-only-deploy-leaves-the-paper-running`. Tests in
`internal/vmctl/ring_walk_content_test.go`.

Replaced: the comparison of release ids at home. The sites (Node A) have
compared content since 2026-12-08.

Undo: revert the commit. The one new stored field
(`restart` in the pending refreshes) is ignored by the older vmctl. The next deploy then restarts
computers as before.

Limits: a computer left running keeps the launch settings it booted with
(memory, devices, kernel arguments, its jail, user and cgroup, and the
credentials handed to it at boot) until its next boot, because the digest covers
the guest and not those. A host-side fix that must reach a running computer
needs an operator restart. The walk's health guards now also judge computers it
did not restart: one that was already unwell can end the walk as rolled back,
which holds the later rings until the next release, and a deploy with no guest
change no longer restarts an unwell computer as a side effect. A computer that
answers but is stuck is called current by the owner's update. A release past the support window
is named by neither a running computer nor a snapshot from the moment the guest
is stopped for its snapshot until that snapshot is committed; a clean-up in that gap makes the next wake a
cold boot. The digest counts `internal/vmctl` and
`internal/vmmanager` as guest content, so a change to vmctl, this one included,
still restarts every computer. Its `/health`
commit stays the older one on purpose.
