---
id: 20261227T1735Z-exact3-iphone-studio-fork
recorded: 2026-12-27T17:35Z
who: lead
kind: experiment
p: 0.45
settle_by: 2026-12-30T15:00Z
evidence_source: Studio carrier iPhone shared-contract run logs, captures and fixture server state
status: settled
settled: 2026-12-27T19:10Z
outcome: false
evidence: Port Carrier 1.0.4 build 28 (framework c1e14c81a5ada71a82f32eac131c478eb8e5a11e5d1fe117e717207a33273749, unsigned IPA 490dffe30db9815a4d2e8727fad7c85bbd379a7d71a018477d7766e6ace4e937) with programmatic shared controls: edit and Save fork visible in 8 ms and server fork state in 761 ms; upstream stayed v1; cross-owner 403 owner_mismatch; rejection kept fork; upstream v2 left fork pinned v1 and unmerged submit returned stale_base; explicit merge adopted v2 lede/caption at base v2 keeping fork title; explicit approval made upstream v3. Offline save was NOT durable when the app was killed 1.2 s after the tap while the request was still pending: relaunch restored the previous fork. A repeat that waited 6 s for the -1001 failure callback saved locally, restored iPhone delayed offline fork after relaunch, and synced on reconnect. The claim as stated is refuted by the initial kill-during-pending run.
brier: 0.2025
---

Predict the shared Exact Studio contract on the physical iPhone can edit an
Autoradio/article Texture without a rebuild: changing title, lede, caption,
chart placement and compact style and pressing Save fork updates the visible
page within one second and writes a fork owned by this client; another
computer/upstream stays unchanged; a cross-owner write is refused; an author
rejection leaves the fork usable with rejected status; publishing upstream
v2 leaves the fork pinned to v1 and an unmerged submit returns stale base;
explicit Merge upstream plus submit and explicit author approval advances
upstream; an offline save survives kill and relaunch and syncs on reconnect.
Any lost fork, wrong visibility, stale overwrite, approval before author
action, or offline loss refutes this run.
