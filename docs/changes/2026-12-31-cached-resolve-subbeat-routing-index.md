---
date: 2026-12-31
title: Share the scoped beat-routing index across Capture Router events
class: orange
---
What: ResolveSubbeat shares one immutable index per owner and computer.
Concurrent callers share a detached scan and can cancel their own waits.
Entity and event writes discard stale loads if either the header or the
body identifies a desk or routing event, even when the full snapshot is
cold. Missing, malformed or ambiguous routing headers force a reload.
Reset, invalidation, tombstones and decode failures also protect readers
from stale routing inputs.

Why: Paper logged router passes of over six minutes. Each event repeated
a JSON header scan and rebuilt the index even when the desks and their
routing events were unchanged.

Proof: Local regression tests counted two scans for two reads before the
change and one afterward. Live latency is not proved. Claim
20261231T0130Z-cached-resolve-subbeat tracks CI and Paper pass times.

Replaced: A scoped scan and index build on every lookup. Handles without
a snapshot cache still use that path.

Undo: Revert this commit. No stored data changes.
