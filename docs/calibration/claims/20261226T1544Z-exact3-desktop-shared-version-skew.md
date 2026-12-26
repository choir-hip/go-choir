---
id: 20261226T1544Z-exact3-desktop-shared-version-skew
recorded: 2026-12-26T15:44Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-28T15:44Z
evidence_source: lane CI run on the shared Exact version-skew commit plus a fresh independent review
status: open
---
Shared Exact `desktop-sync.ts` closes the version-skew and unconfirmed-ACK gap: revision tokens are validated exactly like the server, no PUT is sent without a valid fresh GET revision, only a valid ACK revision confirms a PUT, missing/invalid ACKs reconcile through a bounded fresh-GET loop without premature snapshot/cache/epoch/delta commit, and changed incompatible state is quarantined as an owner-tagged held durable delta with explicit reapply/discard APIs. Local Bun 1.4.5 tests are green (79 desktop-sync, 6 web-stage, staged R9 2, full stage 12 pass/1 pre-existing deep-link fail); the claim is settled by the lane CI run on the pushed commit and independent review, not by the author's local run. Mixed-version old-binary rollback window remains an explicit residual.
