---
date: 2027-01-01
title: Open conversation lookup and bounded cold Texture trust budgets
class: orange
---
What: Open rounds use a validated sparse conversation_head.open.v1 key in og_key_index. New heads stay plain for SQLite. Legacy compressed heads remain candidates until decoded and filtered. Texture waits up to 250 ms for a shared snapshot and records the existing conservative budget on timeout.

Why: Six Paper cell reads traversed historical heads and two Texture slots waited for a cold snapshot on 32c561540545.

Proof: Built locally. Not proved on staging. Claim 20270101T0735Z-open-conv-index-trust-budget requires live profiles, validation evidence and Paper health after deploy.

Replaced: The unconditional owner header scan now runs only when the index is unavailable or stale. Warm snapshots still supply calibrated trust.

Undo: Revert the commit. The old reader ignores the extra derived family. No table migration is needed.
