---
date: 2026-12-28
title: Run the beat and front replay independently of guest storage changes
class: orange
---

What: Bring the offline packages and command from 9207ae59ae into a standalone
fixture run. Sports and Geography nominate stories to a separate front
editor. The editorial projection uses fixed heads and clocks, score overlays
and the existing front ranker. The migration tests use disposable copies.

Why: Measure replay without altering a live guest.
Replaced: Running the experiment from a branch with unrelated guest
changes. No new runtime wiring, provider calls or live migrations.

Proof: Uncached tests passed for internal/frontoverlay, internal/isolatedmigration,
internal/editorial and internal/newsroom. Build cmd/choir-newsroom-replay
and run it twice from the repository root with no arguments. The outputs
compared byte for byte with SHA-256
`92e4faf71b678551ff5b96c2effaf72533123f9651d325b604447365d7902ec9`.
Each reported two beat trajectories, two research runs, four publications,
sixteen predictions and four editions. These are scripted examples.
No live quality, cost, interruption recovery or rollout claim.

Undo: Revert the addition to remove the command and supporting packages.

The first receipt incorrectly claimed a world-machine removal. The
corrected receipt keeps the local citation difference and the CLI test
pins the hash above. Archive resume checks the digest and replayed
obligations before closing them. Every new replay reserves a fresh
projection. Ambiguous clocks and requests requiring another attempt
after insufficient or interrupted research are refused. Lessons no
longer silently discard failed citations. This remains a replay of a
sealed prefix, with no support for multiple interruption histories.

The isolated migration helper also escapes SQLite paths and prepares the
replacement before moving journals. Failed sidecar moves or a failed
replacement rename attempt to put displaced sidecars back. Local tests
reproduced the stale projection, archive, timing, repeated request,
path and displaced journal failures before correction. All five packages
passed uncached. Crash-atomic filesystem rollback remains unproved.

### Refused evidence writes

Offline replay now propagates refusals of support, prediction and
transclusion citations and of correction, delayed update and front
lessons. Previously a missing support target could still appear cited,
and other failures could silently omit intended records. The real world
machine still writes the evidence. A test wraps only Cite and Learn.

Six injected missing-target failures returned success before the change.
The same six now stop the batch. The sealed fixture does not trigger the
lead-miss lesson, so that seventh path has code inspection only.
The newsroom and replay command passed uncached race tests, including
the existing pinned receipt. Discard a failed disposable replay. There
is no in-memory rollback or live activation. Revert this change to undo.

An identical Cite or Learn write already returns nil. The offline engine
now propagates ErrAlreadyExists for conflicting bodies as well. Once
batch work begins, a failure makes the engine unusable for another batch.
Archive and BuildReceipt return zero values without digests. A rejected
index before execution still permits the correct next batch. This
discards partial work at the replay boundary without undoing writes.
Start over with a fresh projection.

[Before and after](../evidence/newsroom-evidence-refusals-20261228.log)
shows six lost conflicts and successful retries on partial state before
the correction. Both uncached race suites passed afterward, including
twelve refusal cases and a clean retry after an invalid index. These
checks cover Cite and Learn in the offline fixture. They do not establish
conflict handling for every world-machine operation. Revert the change
and discard the disposable projection to undo it.
