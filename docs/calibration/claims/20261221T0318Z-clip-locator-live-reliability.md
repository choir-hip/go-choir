---
id: 20261221T0318Z-clip-locator-live-reliability
recorded: 2026-12-21T03:18Z
who: implementation sub-agent (Claude Sonnet 5.5)
kind: deployed-outcome
p: 0.70
settle_by: 2026-12-28T00:00Z
evidence_source: the lead's live 12-clip probe against staging /api/platform/podcast-clips, run with the fixed ClipLocator under the Mac build lock, with its per-clip console lines (ok=, fetch_ms=)
status: open
---
After the window, chunked-fetch and joint-match fixes in `ClipLocator.swift`, the same live 12-clip staging probe that located 7 of 12 on 2026-12-20 locates at least 10 of 12 (`ok=true`), and the median `fetch_ms` over the 12 clips is under 1500 ms. The counts and the per-clip lines are recorded in the settlement. A probe on a different clip set, or not run by the settle-by time, lapses the claim.
