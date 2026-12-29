---
date: 2026-12-29
title: Gateway inference and Jev attempt receipts
class: red
---
What: Record admissions, retries, failures, queue and provider timing,
selected and served models and observed usage in a private host journal.
Include Anthropic relay Messages dispatches. Hash unrecognized diagnostic
names, clear retry fields and ignore Jev error metadata. Index guest run
evidence only for attribution. See the
[producer contract](../reference/system1/our-usage.md#gateway-attempt-journal-producer-contract-2026-12-29).

Why: Successful distributions and completed guest progress omit failed work
and host scoring. See the [failure list](../problems/gateway-attempt-coverage-2026-12-29.md).

Proof: Local stub counts in claim 20261229T1433Z-gateway-attempts.
Relay claim 20261229T1446Z-relay-attempts checks the existing usage counters.
Production volume, fsync latency, retention and window completeness not proved.

Replaced: Inferring attempt counts from success-only evidence. Existing
billing, authorization, breaker, credential and required receipt paths remain.

Undo: Revert the producer commit and preserve existing journal files.
