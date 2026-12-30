---
date: 2026-12-29
title: Validate synthetic K27 gateway attempt segments offline
class: red
---
What: internal/gatewayusage.Export consumes exact gateway.AttemptReceipt
JSONL and a caller-supplied Window. Provide one computer, [Start, End),
independent inclusive sequence bounds and positive write health for every
writer, plus optional timed guest references. Only contiguous closed slices
qualify. Filtering other computers out of an interleaved journal creates gaps
and must fail. Outcomes exclude admissions and retain refusals separately
via dispatched=false. Provider and model fingerprints support equality only.
Why: A valid prefix cannot establish a complete writer inventory or tail.
Run matches cannot prove an editorial decision. Unknown counts, decimal costs
and unsplit cache writes must survive until the ledger can represent them.
Proof: Synthetic go test -count=1 ./internal/gatewayusage against the
84479a0d60 producer archive. Production coverage, provenance and integration
with the 39704e2c38 verifier are unproved. Do not set SourceCoverage or
synthesize UsageRecord fields from this segment alone.
Replaced: No existing exporter or runtime path.
Undo: Revert this package and its accompanying documents.

The integration with a6edccdaab accepts protected desk names, relay usage,
circuit and quota refusals. It rejects local dispatch metadata, cross-route
usage sources and non-2xx Jev usage. The offline suite reproduced the earlier
mismatch and now passes, including a real writer to exporter round trip with
an empty credential and no dispatch. At 98b2c5af64 the ledger still requires
positive attempts, concrete token counts and priceable model names. Preserve
unknown quantities, refusal counts, unsplit writes and upstream decimal costs
in the outcome stream until attribution and pricing are independently proven.

The verifier now requires a provisional sidecar and independent post-drain
acknowledgement for the same writer, times and counters. A confirmed idle
writer has First 1 and Last 0. Duplicate IDs, unexpected rows and unmatched
confirmations invalidate the interval. Production provenance and separation
of interleaved computers remain unproved. Revert with the corresponding
gateway shutdown change.

## Closed host journals

The red follow-up adds ExportClosedHost for offline verification within
host custody. It validates complete writer sequences across computers,
including excluded calls, before returning only the requested computer's
outcomes. Each writer needs a separate opening, provisional seal and
post-drain acknowledgement. Their lifetimes must cover the window without
gaps. The existing Export contract still rejects mixed input. The new
API rejects preselected bounds and a selected call with records on
opposite sides of a cutoff. The timestamps describe admissions and
dispatches, not when responses finished.

TestClosedHostWindow and TestClosedHostOverlap exercise missing rows,
two active writers, a handoff to an idle writer, a one-nanosecond gap,
scope changes, off-window activity and caller storage isolation. The
overlap test caught reuse of caller-owned slice capacity before the fix.
The private host journal stays local. Neither the identity of the caller
nor the provenance and completeness of the process inventory can be
established from this file. Live collection, pricing and model linkage
remain unproved. Revert this follow-up to remove the host verifier.

## VM-scoped receipt identity

The relay previously journaled a product ID and the other guest routes
journaled the authenticated VM ID. Schema v2 uses the VM for all guest
attempts. The verifier rejects v1 even for an excluded caller. An authorized
Window.Computer and any guest references must name the same VM or the
separate host scoring label. A slice cannot prove cross-placement coverage.
No relay policy, peer check, product budget, guest authority or charge changes.

Red evidence change. The distinct-ID relay test and closed-host tests
failed before the fix and passed under the local race detector after it.
Coverage includes product charging, excluded-row loss, preselected bounds,
the upper boundary, an idle writer with rows and foreign model omission.
Live writer inventory, placement history and production proof remain open.
Revert the VM identity commit as a unit and separate incompatible journals.

## Catalog comparison

For v2 the exported model and provider fingerprints are lowercase SHA-256
of the original label bytes once. An absent name stays absent. Reject
malformed digest tags, Jev-only metadata on unrelated routes and dispatched
local holds. Retain cache-only usage with an unknown whole-input count
because the relay can report that combination. Record IDs use gateway/v2.
A 128-byte storage budget for the optional Jev cost literal limits queued
cost text to 256 KiB across 2,048 receipts. Larger costs remain unknown.
Other usage fields survive. No requests or model calls are limited.

Red change to host evidence and offline interpretation. No new guest or
billing authority. Three focused regressions reproduced locally before
the fix. Uncached race suites passed for gatewayusage, gatewayruntime,
gateway, provider and server. Live catalog linkage remains unproved.
Revert this change together with dependent v2 evidence before reuse.

The gateway no longer lists desk names in the public vocabulary. Admission
and outcome use the same digest for a desk outside the remaining vocabulary.
The new assertion in TestAttemptStreamAndAttribution failed before removal.
Revert the vocabulary change to restore the prior literals. Keep old and new
test journals separate because a differently encoded desk can miss a match.
