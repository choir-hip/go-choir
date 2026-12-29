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

December 29 correction, red offline evidence boundary. Validate all rows
of each closed writer from sequence one through its independent last
sequence. A call cannot change computer. Only selected outcomes join the
authorized computer's guest references. Omit whole calls outside the
window and reject target calls whose admission and dispatch timestamps
fall on different sides of a boundary. Completion time is not recorded.
A slow response stays with its dispatch even when it finishes later. Previously an omitted
prefix could pass and a shared writer could never export. Both cases
reproduced. The local exporter race suite and vet passed, including a real
two-computer local refusal journal. Writer provenance, authorization and
live drain evidence remain caller responsibilities. No authority changes.
Revert the exporter correction to undo it.

The offline race tests cover both time boundaries and failed or absent
writer inventory. The shared journal is capped and has no rotation. A
damaged or incomplete earlier writer blocks verification of that file.
This release cannot certify continuing production exports across boots.
