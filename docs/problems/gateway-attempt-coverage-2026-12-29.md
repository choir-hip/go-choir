# Gateway failures disappear from usage totals

Standing: governing | kind: happened | settled-by: the [November journal counts](model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md) and the gateway at 4c813631ee

At 18 UTC on November 28 the gateway logged 916 Jev 402s and zero successes.
Decide wrote only successful distributions. OpenCode key rotation and ChatGPT
401 retries happen below the gateway tally. Guest completed progress is neither
a count of those attempts nor an independent bill.

Red conjecture: recording each admission and observing each provider HTTP
dispatch will preserve failures while leaving auth, budgets, holds, retries,
provider bytes and the required Jev distribution receipt intact. Evidence
class is disposable HTTP and filesystem tests. No doctrine change. Revert
the producer to roll back and retain existing files. No historical backfill.

Failure list before implementation

- Missing, duplicated or reordered retries, streamed failures or host judgments.
- A hold counted as upstream work, an error billed as zero, an alias counted
  as served, or cache reads and writes added to whole prompt totals.
- Prompt, credential, raw error or answer in the usage file.
- A guest run charged again, a cross-computer join or a guessed incident.
- Lost writes look complete or accounting failure changes provider outcomes.

Remaining error includes process death, disk failure, missing upstream fields
and guest correlation unavailable beyond the run. Require independent coverage
checks before accepting any window.

## Review at 84479a0d60

Red follow-up failure list. The relay sends Messages outside the provider
wrapper. Its HTTP dispatch can disappear while its budget is charged. Jev
claims selection before dispatch and trusts error metadata. Character checks
alone admit credential-shaped identifiers. A retry can inherit prior status.
Test relay JSON, SSE, HTTP errors and unchanged spend, local refusal, untrusted
metadata, opaque identifiers and an absent retry callback. Measure synchronous
journal overhead on disposable storage. Preserve authorization, retry and
billing behavior. No doctrine change. Revert this follow-up for rollback.

## Writer isolation review at a6edccdaab

Red follow-up failure list. The synchronous benchmark spent 17.9 ms per
pair. A stalled diagnostic disk could consume the Jev deadline or hold up
relay delivery. A queue can hide lost tails, a crash can leave an open
writer, a concurrent close can race producers, and unbounded appends can
consume space needed by the mandatory Jev receipt. Test a blocked sink,
overflow, concurrent closes, failed appends and retained evidence at capacity.
Keep provider decisions, Jev transport receipts and charges unchanged.
Disposable proof only. No doctrine change. Revert the writer change to undo.

The gateway writes an error field after a partial stream. The runtime reads
only a typed error and can report partial text as a final result. Independently,
late offers during or after the closing inventory append can leave WritesOK
true. Test these boundaries and issue opening acknowledgements only after
a successful append.
