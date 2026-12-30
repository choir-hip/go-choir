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
`b9ab31c491de06beedc1cef7e22c414a839d1ff9d1854ecfbddcb0e2821d1450`.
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

The offline receipt now reports trust score and interval bounds at 14
significant digits before hashing. Ranking and world-machine inputs stay
at full precision. Build the command with CGO_ENABLED=0 and GOARCH set to
amd64 and arm64, run each with -scenario internal/newsroom/testdata/sports_geography.json
and compare stdout. Both Mac binaries produced the pinned hash above.
The v2 fixture actor is fixture:newsroom:investigator. Its records use
an independent inquiry namespace. Both desk-name checks passed on the
prior revision. Four format assertions failed there and now pass in the
race suite. For v1 source fixtures rename the research field to inquiries,
change the scenario schema suffix to v2 and replay into a fresh directory.
V2 normalizes omitted, null and empty inquiries to an explicit empty array. Never edit a sealed v1 archive to relabel
it. The v2 reader refuses v1 archives. Revert and regenerate disposable
receipts from the matching fixture to undo.

### Conflicts returned directly to the offline engine

A replay could publish a receipt after the store rejected a source, outcome,
attachment, beat prediction or revision event. These direct Store calls
now propagate errors and the offline engine
refuses to seal the partially applied batch. Setup also propagates both desk
registration errors. The store accepts identical sources and events itself.
An occupied attachment slot always fails because the store cannot confirm
identity through that error. Duplicate delivery handling is unchanged.

[Before and after](../evidence/newsroom-stored-conflicts-20261228.log)
shows the five conflicting records accepted before and refused after, with
the identical source and event accepted both times. Both race suites passed,
including the pinned CLI receipt. Registration conflicts were checked by
inspection. Revert and discard the disposable replay to undo. No live desk
or durable guest changed.

The five cases exclude the shared helpers for story registration,
prominence forecasts and front teaching scores. Those helpers can return
success on a prior record. The direct-call checks establish no protection
against those conflicts.

### Shared helper conflicts in disposable replay

The private replay now requires a fresh story ID at first publication
and its continued presence on later revisions. It registers the story once.
It also requires new IDs before issuing prominence forecasts and front
teaching scores. In this one-writer fixture even an identical prior event
in those slots is unexpected. Shared production helpers are unchanged.

[Recorded tests](../evidence/newsroom-helper-conflicts-20261228.log)
show all three unexpected prior records accepted before and refused after.
Both uncached race suites passed with the same pinned CLI receipt.
This check is specific to a fresh private store. Revert and recreate the
disposable replay to undo.

### December 29 — source and topic routing in replay

Red for receipt identity and edition selection. Revert this change and
regenerate offline fixtures to roll back. No new authority, dependency,
runtime deployment, or change to the guest desk protocol surface.

The live source scheduler already addresses a mailbox by source ID. In
replay, a delivery may now name that feed independently of its publisher.
Older fixtures use publisher as the source label. Identical reporting at a
publisher URL is still a duplicate. Changed content there can enter another
vertical. Normalize question keys before grouping. One fixture investigator
uses separate inboxes per canonical question. Each report replies to the
requesting cast, including when two beats share one investigation.
The front now checks the exact reconciled publication revision and uses
the nominating beat's significance. The projection only knows how to
render the latest article, so a missed selection refuses the edition
before prediction. It cannot yet compose a retained older selection.

Three pre-fix failures reproduced in TestDeskRouting. Uncached newsroom
and replay CLI tests, vet and the focused race test passed. Against
acb664b57 the standard fixture's articles and editions were identical.
Only research records, duplicate explanations and digest changed. Current
CLI stdout SHA-256 is
`dc6120f110ded4e5a3f87de5df8bf2afdb568834413dcf4c5b6ea00733c89af3`.
The earlier beat-front overlay documents the old behavior only.
This fixture does not implement live topic scheduling, research retrieval,
authored Exact pages, or durable guest checkpoint migration. Recheck
receipt and replay compatibility when combining with K23.

### Recheck and receipt v3

Supersedes the v2 output pin above. Repeated reporting can raise a new
question against the original capture. Changed entity sets can route
identical text across verticals without adding a publisher. Explicit feed
IDs are opaque and case-sensitive. Missing IDs use a publisher label.
Research cites earlier visible revisions. Corrections reconsider related
reporting, including accounts sharing a research run across beats. The
fixture records exact transclusion edges. It does not render an Exact page.

The front validates pending nominations before draining them and freezes
each accepted revision and score. Changing a score before acceptance
changed the witnessed lead in edition 2. Changing the map afterward left
the overlay intact. Predictions append before witnessing at the decision
clock. The fixture no longer backdates them by a millisecond.

Scenario and archive inputs remain v2. Replay emits v3 with stdout SHA-256
`343679603a869fb9429a3113ec4e27e7ab6f7fd4c37d14b450fb1d5beb536c4e`.
Compared with 9b0ae9630f all four control editions retained their story
order. Citation, forecast, judgment and dependent digests changed.
Uncached newsroom and CLI tests, focused race tests and vet passed locally.
CI and live behavior remain unproved. Revert and regenerate disposable
receipts to undo this change.

### Category inboxes and proposed sub-beats

Supersedes the per-question inbox and intermediate v3 output pin. A
question identifies one investigation within a topic inbox. The first
accepted request chooses the responsible desk. Other desks retain their
own casts and receive the same result. Each edition groups pinned
nominations under top-level beats. Basketball reports through sports,
with the origin, path and score retained. The fixture parent passes
through the selected items. It does not write a new synthesis or train
a desk. No live scheduling or promotion changes here.

The replay receipt joins existing graph split proposals to distinct
research starts, finishes and pending work for that cluster. Two complete
seven-day windows with starts above finishes and outstanding work is a
hypothesis to evaluate. No new threshold on inference or source polling.
Tests cover sustained pressure, missing history, drained work, unrelated
traffic, one repeated question and a shared cross-category investigation.
Uncached newsroom and CLI suites, focused race tests and vet passed
locally. The control receipt stdout SHA-256 is
`4349fe559c18867af85f38465b3cd2673ab6d2f807613bc3ac3eb847f8e070f0`.
CI and production benefit remain unproved. Revert and regenerate fixtures.

### Separate desk responsibilities from beat membership

Supersedes the v3 receipt and v2 archive claims above. Standalone v2
scenarios replay into v4 receipts and v3 archives. Regenerate old
disposable archives from the scenario. Resume refuses older formats.
Control stdout SHA-256 is
`092768b77be959aeb40d7b625abb1737107e7bb1b8235ea6303574fa7e813419`.

Research records the responsible actor separately from the working beat
and the question. Repeated delivery can bring a new question from another
feed without changing the original witness. Each subsequent requester
gets an addressed reuse reply. The first shared cast can see each
participant's earlier reporting. Background links use the new context
citation kind. Existing supporting transclusions retain their meaning.
The front receives category nominations before ranking and exclusions.
A missing parent is refused at intake. Truncated history no longer panics.

Both adjacent windows must have a matching graph proposal. Retagged copies
count once. One shared run can block multiple verticals but incurs its
cost once. The fixture does not measure live queue capacity, allocate
compute or alter the live topic graph. Uncached newsroom, world-machine
and replay CLI tests passed locally. CI and deployed proof remain open.
Revert and regenerate offline receipts and archives for rollback.

### Report identity and research credit

Replay now keys document density and the work on later annotations by
the same report identity (publisher, normalized URL, title, body, kind).
Five originals can raise five questions through later annotations.
Those annotations add no independent arrivals. Reuse is explicit on
each reply and attribution. Editorial background pins appear only in
context_revision_ids. A new revision is required to change the relation
to supporting transclusion. The graph tests exercise this immutable
pair and verify no outlet or self-citation credit passes through context.

Supersedes the intermediate pins above. V2 scenario inputs now produce
v5 receipts and v4 archives. Regenerate disposable archives from the
scenario. CLI stdout SHA-256 is
`587d2198a0b1cdbfa6231ab6b5d822d0647a7e24bf92690a2d9b91d66fdde305`.
Uncached world-machine, newsroom and replay CLI tests, focused race tests
and vet passed locally. No live routing or storage claim. Revert and
regenerate replay artifacts to undo.

### Cross-vertical annotations and exact delivery provenance

For each window, retain one source per original report and terminal beat
using only annotations admitted by that cutoff. The earliest known report
arrival controls age across beats. Combining all tags globally would route
the report to only one terminal. Retagging cannot increase density within
a beat or refresh an old report. Requests, casts and reports retain the
delivery that asked the question. Reuse adds the requester's justification.

V2 scenarios now emit v6 receipts and v5 archives. The replay CLI fixture
SHA-256 is `57b34a59c15a204a7b2dd5da046f1f4e6e6f3b705986e4b68a5e35e7daf736f1`.
Uncached local newsroom and CLI suites passed after reproducing the missed
vertical and provenance failures. CI on this revision is pending. The
archive remains a replay input with a digest, not proof of past decisions.
Revert and regenerate disposable artifacts to undo. No live change.

### Two independent verticals, December 30

The new control asks Geography and Sports about ten identical reports
in different batches. It checks ten investigations, two proposed children,
five starts per window for each, two outlets and zero finishes. Giving
Sports a currently stamped copy of a previous Geography report in place
of one new report leaves only Geography eligible. Two temporary Go
overlays broke the original-arrival check and the per-beat grouping in
turn. Each made TestTwoVerticalPressure fail at the expected assertion.

Completed fixture replies must match the exact request delivery through
the cast, reply and attribution join. Reuse and investigation are distinct.
Check archive v5 and refuse v2 through v4. Missing parents must fail before
a projection file appears. The local newsroom and CLI suites and focused
race tests passed, with the expanded legacy archive case rerun separately.
These are offline tests only. Revert the test commit to undo.

A duplicate feed's question previously stopped at a pending request in the
test. The completed control must keep the original capture, the new feed
and delivery, the requesting desk and its exact result together. A refused
archive must produce neither an engine nor a projection. These are yellow
test changes only. Revert them to remove the controls.
