---
date: 2026-12-31
title: Public category placements for Front ranking
class: red
---
What: FrontRankingInputs reads committed top-level category placements in
canonical section order and preserves each origin, rank and prominence.
It resolves live public stories through the desk reader without following
child links. A scope or storage error discards the result.

Why: Front recovery needs current inputs independent of a stale Front.
A story can have a different placement in each category.

Proof: Not proved on staging. The local PostgreSQL test TestFrontRankingInputs passed for category
selection, current versions, revocation, duplicate placements and errors.

Replaced: Nothing. This read-only method adds no ranking, route or guest write.
It scans desk heads once and checks pins serially per category and placement.
Access is checked per read. Concurrent edits can span versions within a call.

Undo: Revert this change. No persistent state changes.

The Exact program in internal/deskprogram takes the strongest weighted
placement per publication. This initial policy gives no extra credit for
duplicate coverage. Run X=<pinned Exact checkout> python3
internal/deskprogram/replay.py with the K27 headless reader installed.
On December 31 at 21:24 UTC, 43 public category placements yielded 38
unique stories, the same order in reverse delivery and 37 after simulated
withdrawal. Six Exact tests and 19 headless snapshots passed. This local
evaluation neither publishes nor establishes editorial quality. Revert
the program and its fixtures to undo.

The server evaluator now sends the embedded Exact source and a typed
paper snapshot to a separate choir-rank process. The initial program
ranks all placements and displays up to 30. It reports the winning
category separately from the complete input history. A rolling day of
recent public stories without a category placement enters as observations,
with no rank and no measured prominence unless the revision matches.
This is the first evidence horizon, not a guarantee of editorial quality.
Two agreeing reads guard against input changes during evaluation. They
do not provide a serializable database snapshot.

Local tests exercised 300 placements, individual weight, rank and
cardinal changes, and a real PostgreSQL category reorder through the
pinned Rust engine. The private result records source hash, input digest,
clock, category versions and decisions. This step does not install the
binary on a server, persist the result, edit a desk or change the public
read path. Undo by reverting the evaluator and packaging together.

Activation in corpusd. Once per minute, after an editor has established
Front, evaluate fresh public inputs and emit a version of that same
Texture when selection changes. Reject concurrent desk changes and keep
the last good version on errors. The desk decision ID, digest and
three-cast stay with the originating editor. New omission IDs survive in
internal version metadata with the evaluation record. Neither omission
reasons nor the internal record go into the signed manifest. Earlier
versions have no recoverable exclusions. A wholly empty result leaves
the prior edition subject to live rights checks. The bootstrap program
is release-owned. A desk cannot yet replace its source in the REPL.

Local PostgreSQL and Exact publication replay checked automatic version
identity, repeat evaluation, omission privacy and the next editor write.
Nix evaluation includes choir-rank in corpusd's path. Linux build,
staging cost and freshness remain unproved. Roll back by reverting the
activation and evaluator together. Keep existing historic editions.

Review corrections. Exact now echoes the input digest, and the host
rejects a short slot list, mismatched revisions or missing decision
identity. The score used to rank a placement stays in the internal
record. Public prominence retains the underlying measurement and the
list omits missing measurements. The timer invokes the absolute
Nix store executable, whose derivation checks the installed program
on 300 placements. The pinned stdenv's runPhase enters sourceRoot after
the custom unpackPhase. The install fixture passed on macOS, and Node B
evaluation resolved the package. A Linux build remains unproved.

The scorer path is installed before the first evaluation. Legacy Front
versions wait for an editor decision that records exclusions, including an
explicitly empty set. Automatic versions identify the program revision
and mark selected stories with unknown prominence in the signed metadata.
Read-time filtering removes markers for inaccessible stories. Local
PostgreSQL tests with the pinned evaluator passed for legacy refusal,
unscored publication, policy inheritance, reset and lead expiry.

The first automatic version records the program even if it reproduces
the editor's order. Later equivalent results reuse it. Automatic layout
places the first story in the lead and flattens folds. Only configured
Autopaper owners are evaluated. Direct placements carry the category
editor's cardinal judgment across story corrections. Recent observations
carry revision-matched scorer measurements. Unknown observations retain
a numeric placeholder in the entry wire format. Readers must consult
`unknown_prominence`. Public list rows omit that value.

Offbeats and subbeat-only selections outside the observation window
currently need a top-level placement to remain eligible, even for a
timed lead. Extending the program's eligible set is still open.
