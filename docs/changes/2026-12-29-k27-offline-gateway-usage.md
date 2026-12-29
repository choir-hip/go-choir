---
date: 2026-12-29
title: Validate synthetic K27 gateway attempt segments offline
class: yellow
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

After asynchronous producer integration, the local round trip waits for the
HTTP-side journal drain and reads both writer inventory records separately
from the outcome stream. ClosedBounds requires a positive acknowledgement
independent of the file. A lost row, late offer, incomplete sync, outstanding
call, missing seal or writer mismatch invalidates the interval. This checks
one nonempty writer. It cannot attest inventory completeness or isolate an
interleaved multi-computer stream. Empty writers still need separate evidence.
