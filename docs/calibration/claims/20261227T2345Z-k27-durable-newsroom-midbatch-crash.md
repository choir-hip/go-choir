---
id: 20261227T2345Z-k27-durable-newsroom-midbatch-crash
recorded: 2026-12-27T23:45Z
who: implementation sub-agent
kind: experiment
p: 0.85
settle_by: 2027-01-10T00:00Z
evidence_source: Local bounded go test of internal/newsroom, internal/editorial, internal/types and focused internal/store tests using disposable guest SQLite stores with injected interruptions (no provider calls)
status: open
---
On disposable guest stores, the durable newsroom adapter will commit each
batch's guest worldmachine objects, commitment records, learning-inbox
checkpoint and trajectory refs in one existing guest conditional-batch
transaction, commit its editorial projection batch in one SQLite transaction
catching the derived projection up from the committed guest journal on reopen,
persist canonical batch intent/precommit/report evidence with changed-id
refusal, close interrupted obligations and uncommitted batch intents once
without resuming or repeating research, restore committed suffix/witness
parity, isolate owner/computer/epoch/scenario scopes, and write bounded
incremental engine/desk/front delta records instead of per-batch whole
checkpoint copies. Any failure of those assertions in
internal/newsroom/durable_crash_test.go or the original durable/offline suites
makes the claim false; production activation, live model quality, PostgreSQL
host parity and two-seat review are outside this claim.
