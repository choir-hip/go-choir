# A daily backlog sample cannot establish scheduled coverage

At 388e32489d the host ledger exposes planned slots, sample clocks,
status and nullable queue measurements. The usage checker accepts at
least one sample per day. Copying the view fields alone loses both gaps
and uncertainty. In particular the view's at field can describe a planned
slot while the guest was measured later.

The boundary is a seven-day, UTC-midnight-aligned, closed copy of the
custodian's ledger. Validate it using the existing host reader. Require
every hourly edition and every five-minute standalone sample in the
independently supplied scope. Preserve measured clocks for replay and
queue accounting. Check the predecessor interval, recorded drift,
digest and exactness labels. Reject damage, missing, unavailable,
partial, unknown wait, wrong scope, extra slots and any attempt to
substitute the backlog embedded in an edition. Exercise a delayed
sample, zero counters, a missing middle sample and a damaged last day.

This yields two inputs only. It cannot establish host provenance, guest
clock correctness, identities across placements, or complete intake and
usage evidence. A verified copy under custodian control is still required.

The first predecessor may be outside the copied week. Its scheduled slot
is one hour before midnight and an observed sample may lag by at most
60 seconds. Check that boundary and one nanosecond beyond, a missing
edition, wrong computer, and edition fields on standalone backlog rows.
The projection alone cannot establish custody. Keep the source copy and
the expected scope and reproduce the arrays before use.
