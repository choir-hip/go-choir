---
id: 20261229T1440Z-k27-n0-readiness-and-embedding-producers
recorded: 2026-12-29T14:40Z
who: implementation-subagent
kind: landing
p: 0.85
settle_by: 2027-01-05T18:00Z
evidence_source: uncached Go tests across internal/embedder, internal/objectgraph, internal/sourcegraph, internal/platform, and internal/unprovedpurge plus repo gates and two-seat review verdict on the pinned local commit
status: open
---
The K27 N0 producer implementation for GAP-N0-1 (capture arrival and first-eligibility readiness) and GAP-N0-4 (durable per-call embedding usage, retry, and failure ledger) passes all new failure-list tests and existing package test suites uncached against real PostgreSQL 17 + pgvector, passes repo gates without touching internal/newsroomfreeze, cmd/choir-k27-freeze, or host security-surface files, and receives zero blocking privacy, custody, or historic-fabrication findings in independent two-seat review.
