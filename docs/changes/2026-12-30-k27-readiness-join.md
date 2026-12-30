---
date: 2026-12-30
title: Check frozen capture availability against host observations
class: red
---
What: The offline command checks one public owner and computer against a
verified seven-day intake. It prints the manifest digest, the digest of
the supplied page bytes and counts of unique captures and deliveries.
On refusal it emits a generic diagnostic and no report.

```sh
go run ./cmd/choir-k27-freeze verify-readiness \
  --intake "$CANONICAL_INTAKE" --manifest "$MANIFEST" \
  --owner "$EXPECTED_OWNER" --computer "$EXPECTED_COMPUTER" --pages "$PAGES"
```

Supply the unchanged response bodies of the host capture-readiness route
for exactly the distinct capture IDs, sorted by ID across all pages.
For more than 500 IDs, concatenate sorted batches, preserving each
response's original JSON encoding. Follow each cursor through its final
page. Use a consistent source copy. A cursor must equal the last ID on
its page. Receipt order, scope and set equality are checked across batches.
The caller must independently bind the selected owner to the manifest's
owner scope and establish provenance of both input sources.

Why: Every delivery must agree with its capture's first observed ready
time. A stored vector or refusal can establish readiness after the last
edition. A repeat may arrive later than readiness. The comparison never
replaces a delivery clock with ingestion, last seen or publication time.
It refuses missing ingestion or readiness, private or non-live objects,
mis-scoped records, ambiguous counters and recorded writer losses.

Replaced: Manual clock comparison. Existing acceptance commands remain
unchanged. The result does not certify delivery completeness or order,
the guest tape, content identity, writer continuity or custody. It cannot
recover absent observations. No deployed holdout has been verified.

Proof: TestCLIReadinessJoin first failed on an unknown command. Two
independently exhausted batches initially failed as well. Uncached local
race suites passed for the freeze command and newsroomfreeze, including
a one-microsecond mismatch, a repeated delivery and a late vector.
Local vet passed for the command.

Protected surfaces are offline evidence verification and aggregate
output. No new authority or heresy exception.

Undo: Revert the
command change. Source artifacts are untouched.
