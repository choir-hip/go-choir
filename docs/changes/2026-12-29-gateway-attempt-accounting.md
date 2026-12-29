---
date: 2026-12-29
title: Gateway inference and Jev attempt receipts
class: red
---
What: Record admissions, retries, failures, queue and provider timing,
selected and served models and observed usage in a private host journal.
Include Anthropic relay Messages dispatches. Hash unrecognized diagnostic
names, clear retry fields and ignore Jev error metadata. Index guest run
evidence only for attribution. A bounded diagnostic worker batches appends,
reports writer bounds and losses, and seals only after a successful HTTP drain.
Closing sidecars remain provisional until independently confirmed. See the
[producer contract](../reference/system1/our-usage.md#gateway-attempt-journal-producer-contract-2026-12-29).

Why: Successful distributions and completed guest progress omit failed work
and host scoring. See the [failure list](../problems/gateway-attempt-coverage-2026-12-29.md).

Proof: Local stub counts in claim 20261229T1433Z-gateway-attempts.
Relay claim 20261229T1446Z-relay-attempts checks the existing usage counters.
Claim 20261229T1500Z-attempt-writer covers a stalled sink and queue overflow.
Claim 20261229T1517Z-journal-drain checks the HTTP timeout boundary.
Production volume, fsync latency, retention and window completeness not proved.

Replaced: Synchronous diagnostic writes and inferring attempt counts from success-only evidence. Existing
billing, authorization, breaker, credential and required receipt paths remain.

Undo: Revert the shutdown and verifier change together to restore prior closure semantics. Revert the writer change to restore synchronous diagnostics or revert the producer series and preserve existing journal files.

Paid budget accounting now includes observed input or output on failed
Call and Stream responses. The previous error guard dropped both. Failures
still propagate and do not become successful calls in the served-only
shadow meter. No new grants, pricing changes or retry. Both local regression
cases observed zero cost before correction. Staging unproved. Revert to undo.

The public health endpoint omits journal identity, counts and timestamps.
The host retains in-process writer bounds and independent drain logs. A
blocked-sink regression failed before removal and the gateway and exporter
race suites passed afterwards. This red correction changes diagnostic
visibility only. It adds no authority, model calls or exceptions to the
owner budget. Revert the correction to undo. Staging remains unproved.

CI 52624535722 found a copied list of desk names. Six built-in names,
including front and beat, were missing. Attempt identifiers now use the
system and role entries from the registry. App registrations add no
public names. The desk name gate, uncached gateway and gatewayusage
tests and vet passed locally. Revert this gateway change to undo it.
