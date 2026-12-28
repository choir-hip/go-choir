---
date: 2026-12-28
title: Retry one refused snapshot inventory connection
class: orange
---

Why: A host service replacement coincided with
a refused inventory connection after 18 minutes of Paper's page stream.
[Observation](../problems/paper-snapshot-age-and-replay-distance-2026-12-28.md).

What: Instead of throwing away the stream immediately, repeat the identical
capture inventory call once if dialing returns ECONNREFUSED. Wait the first
sealed PUT interval (two seconds) under the existing capture context.
Replaced: Immediate failure on the first refused inventory dial.
No extra capability acquisition. No re-read of SQLite pages. No new
fallback on a server response. Persistent refusal still fails capture.
Restore, registrations, checkpoint contents, tape acceptance and authority
are unchanged. No change to the storage design or crash restart contract.

Proof: [Selected failure and pass output](../evidence/held-probe-20261228.log).
All 76 top-level snapshot tests passed locally with go test -count=1
./internal/snapshot. The package test setup reduces PUT backoff to one
millisecond. No live recovery, restore, or deployment proof yet.
Undo: Revert the transport and tests to undo. No migration.

The transport fixture now wraps the refused connection in the operating
system's connect error, checks the fixture authorization header on every
attempt and requires exactly one capability lookup. The full uncached
snapshot package passed again in 27.452 seconds.

Deployment 52316257874 installed af569b8d209b on staging and Paper.
The earlier 14:03 UTC snapshot predates this deployment. It cannot serve
as proof of the retry. No refused dial was induced in production.
