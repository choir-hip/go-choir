---
date: 2026-12-23
title: capture bodies tier to S3 sixteen at a time, with a 7 day hot window on Node B
class: orange
---
What: `choir-cold-tier capture-bodies` takes `--workers` (default 16, at least 1), and `TierCaptureBodies` tiers that many bodies at once, each through the same hash, HEAD, PUT, HEAD, re-stat and unlink steps; `MaxFiles`, `TimeBudget` and cancellation still hold. The S3 client keeps its idle connections to the one host instead of Go's two. On Node B `go-choir-cold-tier` now tiers `tape-seg`, capture bodies and receipts older than 7 days (were 14, 30 and 14) and runs every four hours at `00/4:15` with up to 5 minutes of jitter (was daily). Its time budgets, memory limit and idle priority are unchanged. `tape-seg` stays one segment at a time: its 7 to 14 day backlog is 794 files.

Why: on 2026-12-23 `platform-artifacts` on Node B held 185.2 GiB. Capture bodies were 53.96 GiB in 899,090 files, 30.37 GiB of it older than 30 days although tiering was on: one body at a time, each waiting on S3 round trips, a 25 minute pass stopped on its budget after about 22,000 files (1.51 GiB a day). Of `tape-seg`'s 35.75 GiB, 17.63 GiB was 7 to 14 days old. Receipts move to 7 days because only rows below a computer's oldest named snapshot root are ever archived, so the age is a margin and not what keeps replay safe.

Proof: not proved on staging. Local `-race` tests cover the counts, the `MaxFiles` bound, the budget and cancel stops, failed and corrupt bodies, a body refreshed mid-tier, the `--workers` flag and connection reuse. Not measured: the pass rate on Node B, memory under `MemoryMax=512M` with 16 workers, and how often corpusd now reads 7 to 30 day bodies back from S3 through its 512 MiB cache. Deleted receipt rows do not shrink the Postgres table until it is vacuumed.

Replaced: the serial capture-body loop, the daily timer, and the 14, 30 and 14 day windows.

Undo: revert and deploy. That restores the schedule, not the files already moved, which keep reading through from S3; `choir-cold-tier rehydrate-captures`, `rehydrate` and `rehydrate-receipts` bring them back.
