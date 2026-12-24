---
date: 2026-12-23
title: Research casts scored externally by Texture's committed citations
class: red
---
What: A Research Cast now has one terminal external outcome record, beside
Research's self-score, derived purely from durable per-story data. The record
is an append-only LearningRecord (`stroke: outcome`, desk the document
custodian, action `cast_research`, `ParentID` the gap forecast record,
DecisionID `research-external:<doc>:<cast>`, which carries no verdict). It is
self-contained: when a gap forecast record exists it carries that forecast's
probability; when none exists it records `ForecastMissing` with `Forecast` nil
and invents no probability, leaving the Cast out of Brier while still counting
it as used/unused (R10). Research's self verdict is computed from the Cast's
Report packets themselves (any parsed packet with claims is `supported`, all
parsed packets with no claims is `unsupported`, an unparseable packet leaves it
undecided), never from the self-score record, so ordering cannot lose it; an
unparseable packet leaves the Cast open while other Reports do not decide it
(R9). `recordResearchOutcome` still writes the `research-outcome:*` self score
unchanged; it no longer writes a marker.

The verdict is one pure function over the Cast, its Reports, the ordered
revision chain and resolved capture keys, returning used / unused / open:
- R1. Revisions walk PARENT POINTERS back from the story head by point reads,
  stopping at the first revision committed at or before the Cast's first Report
  or at the root, at most 128 revisions. Chain order (oldest first) is the
  evaluation order. Hitting the cap first or any read failure leaves history
  incomplete: open, no record. The whole story history is never listed or
  decoded. Nothing is read or written beyond the two inbox windows when no open
  Cast has a Report.
- R2. Baseline is the sources cited by the revision where the walk stopped
  plus the Cast's own captures. A source cited by an earlier revision, dropped
  before that stop revision and cited again later counts as used; it is not in
  the stop revision's sources.
- R3. Each Report source has its own time: the first Report of this Cast that
  brought it. A Texture revision uses it only if committed after that time,
  introduces the source relative to its own parent, and the source is not in
  the baseline. Sources match by the set of keys on both sides (capture id and
  normalized URI from the source or its stored capture URL); an owner-added
  citation or a Texture revision carrying its parent's citation is not an
  introduction.
- R4. `used` lands at the first such revision. `unused` counts only from the
  Cast's FINAL Report: the third eligible Texture-authored revision committed
  after it with no use so far. The chain is evaluated in one pass stopping at
  the first terminal event, so evaluating promptly, late or after a restart
  gives the same verdict. A Cast with no final Report never settles `unused`;
  it may still settle `used`, and such Casts stay open and may bias the rate.
- R5. Eligible for the count of three are ordinary Texture-authored revisions
  written by a Texture turn that could have read the final Report. Host-written
  revisions (evidence embeds, marked by `texture_evidence_embed` in
  `internal/textureowner/texture_evidence_embed.go`) are excluded. Neither a
  revision nor its run currently durably records what the frame had read, so
  the first ordinary Texture revision after the final Report may have been
  framed before it: the count starts from the second later ordinary Texture
  revision, so four ordinary Texture revisions after the final Report are
  needed to settle unused. Owner edits and reverts are neither use nor count.
  If a revision or run later carries a durable frame-read record, a turn framed
  before the Report is excluded and the first later turn that read the Report
  counts.
- R6. A capture URL lookup that fails or times out is unavailable evidence, not
  absence: if any unresolved capture key could change the answer, the Cast
  stays open. URLs are resolved only for Report sources and sources newly
  introduced after the Report (and their comparison counterpart), and only
  where capture ids and explicit URIs alone do not match.
- R7. Attribution: an explicit parent link from the Report (its record parent
  or the Report's self-score parent link) always wins, even if that Cast is
  outside the loaded window; the Report then belongs to no other Cast. The
  single-Cast-in-round fallback applies only when there is no link.
- R8. Inbox windows: each story inbox is read by sequence index, recent 256
  records. If the texture window is full and may hide an earlier Report of a
  Cast, or the research window is full and may hide the Cast or make the
  single-Cast-in-round fallback ambiguous, the Cast stays open.
- R9 and R10 are above.

The evaluation runs off the commit path.
`internal/textureowner/texture_cell_author.go` calls
`agentcore.ScheduleResearchExternalScore` with the commit's run id after a
Texture revision commits; it returns at once. One evaluation runs at a time per
story; further commits during an evaluation coalesce into one rerun (newest
run id carried for logging). The job has its own 5 s deadline
(`researchExternalSettleTimeout`), panic guard, stop cancellation and a
condition-variable active count instead of a WaitGroup, so Wait never races an
Add. Stop refuses new work as soon as it begins and waits for in-flight
evaluations to leave before returning, so no worker uses the store after close.
Every timeout or error is logged with story and run id and no packet content.
A crash, Stop or timeout before the last evaluation loses only that
evaluation: state is derived from durable story data, so the next commit covers
it (and the first evaluation on any commit evaluates all open Casts again).

The job reads only that story's two inboxes through their sequence indexes
(window 256 each), walks story revisions by point reads (at most 128), resolves
a bounded set of capture URLs lazily (R6), and uses single-record key lookups
for each Report's attribution link (when the Report record carries no parent),
each open Cast's terminal record and the gap forecast; it never lists the
computer-wide `learning:<owner>` inbox and never reads the in-memory fold.
`researchGapFold` only adds self-contained external records up: no join, no
eviction and no order dependence, with an unbounded per-record-id seen set so a
replayed id cannot be counted twice after the recent-records cache evicts it.
Old self-score-only history is counted in none of the totals.
`ResearchGapPosteriorSummary` keeps `total`, `supported`/`wasted` (used /
unused), `used`, `unused`, `self_supported_unused` and
`self_unsupported_used`, and does not expose an open count (not cheaply
derivable from the ledger alone: it needs the story inboxes and revision
histories; Casts without a final Report stay open and may bias the rate).
Probability and ExpectedQualityGain are the same Beta(2,2) posterior over the
binary external used/unused outcome (prior 0.5), and Brier is against external
used/unused from Casts that had a forecast record. The Texture and Research
track record states external used/unused counts and the self-versus-external
difference with no open count, gap, claim or source text, and makes no
independent-origin claim. Deleted from the prior draft: the union-of-all-earlier
baseline, whole-history revision listing, same-timestamp ordering tie, self-score
verdict read, default 0.5 forecast fallback, three-revision unused count and
unbounded per-commit goroutines. No switch and no new model call.

Why: Rule 1 of the learning engine, amended 2026-12-09, encourages
self-scoring but bars it from standing as sole authority and names the
difference between self-score and external score as the key signal
(`docs/learning-engine.md` section 2). `recordResearchOutcome` alone drove the
posterior and track record, measuring whether Research reported something rather
than whether the story used it
(`docs/problems/exact-texture-v2-has-no-live-writer-and-research-scores-itself-2026-12-23.md`
section 2). The synchronous first draft decided from a process-wide in-memory
fold at the commit and could mis-score or stall the commit; its derived-record
revision still listed the whole history, used a union baseline, invented a
forecast probability, attributed by a Cast in the window fallback after an
explicit link, treated failed capture reads as absence, and counted a turn that
may have been framed before the Report. This version implements the settlement
rules above as one pure table-tested function and fixes the operations around
it.

Proof: not proved on staging. Local targeted `-race` tests in
`internal/agentcore/research_external_score_test.go` (pure settlement table
covering every rule and reviewer sequence including interim, final with S cited,
three misses then a hit evaluated late, B cited before the Report, host-written
evidence embed, durable frame-read branch, unresolved URL positive/negative,
parse failure, no final Report, no forecast, self verdict from packets; plus
loader tests for stop-revision baseline, the 128-revision cap, capture lookup
failing then succeeding, explicit link to an out-of-window Cast, full inbox
windows and no-Report no-op),
`internal/agentcore/research_external_schedule_test.go` (off-path, own
deadline, panic guard, one-at-a-time coalesced reruns, Stop refusing new work
and waiting before store close, Wait concurrency, error/timeout logs with story
and run id and no content, write-failure retry),
`internal/agentcore/research_external_e2e_test.go` (real Texture Cast, real
interim then final Research Reports through the reducer, real Texture commits,
both used and unused on the production path),
`internal/agentcore/research_gap_learning_test.go`, `internal/texturewrite`,
and `internal/textureowner/research_external_score_test.go`. Live share of used
Casts is left to claim `20261224T0500Z-paper-external-research-use-share-terminal`;
Casts without a final Report stay open and are excluded from that share, so the
rate may be biased.

Replaced: the synchronous commit-path external settlement of the prior draft
(pending marker, unused-to-used upgrade, read-cursor gate, in-memory cast
candidates), its union baseline/whole-history listing/three-revision count, and
the self-score-only posterior and track record in
`internal/agentcore/research_gap_learning.go`.

Undo: revert the commit. The append-only `research-external:<doc>:<cast>`
learning records stay on the tape; the reverted self-score-only code ignores
them and returns to the self-score posterior.
