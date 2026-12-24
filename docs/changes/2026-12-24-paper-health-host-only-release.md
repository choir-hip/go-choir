---
date: 2026-12-24
title: the Paper health check no longer calls a host-only release a P0
class: yellow
---
What: `scripts/check-live-paper-health` reads the deploy receipt on Node B. When
the release on staging selected no computer refresh, the Paper must run the
release the receipt carried forward, and the check says so. Any other difference
is still `P0 BROKEN`, as is a receipt that is missing, malformed or for another
deploy.

Why: `b3d99334a` changed only the phone app, so the deploy left the Paper on
`ad43f91a9` on purpose. The check reported a P0, which stops all feature work,
on a healthy Paper, and would have until the next guest release.

Proof: `python3 -I scripts/test_check_live_paper_health.py`, with the new cases
seen failing first, and a run against the live Paper in that state.

Replaced: the plain comparison of the two commits.

Undo: revert.
