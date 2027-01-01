---
date: 2026-12-31
title: Composable RLM method and model broker
class: red
---
What: Call, Eval, Infer and Wake extend the signed desk frame and the subcall ledger.

Why: Research previously admitted four children concurrently, prohibited decomposition and retained only a bounded excerpt. We expect inherited deadlines, physical admission and caller grants to support decomposition while preserving the isolation of private results.

Proof: The macOS Go 1.26.10 race runs passed for the protocol, kernel,
types, actor runtime and selected agentcore and store tests. With two busy
ancestors the third Call refused in under 500 ms and the open set drained.
The rollback test timed out before the repair and now passes. The Linux
admission test cross-compiled. No live guest, provider or staging proof.
The release Exact execution test skipped without CHOIR_RANK_BINARY.

Replaced: The independent Research dispatch loop. The legacy cell spelling stays available to its existing callers.

Undo: Retain receipt decoders and both locks. Revert dispatch, including new worker grants.

Protected surfaces include frame authority, leases, provider calls, records and inbox wakes. No change to canonical Texture custody or restart markers. No exception to the prohibition on arbitrary model limits.

## Failure list

1. Ordered concurrent calls serialize or lose ancestry when nested or followed by another cell call.
2. Canonically identical direct and indirect cycles run again, or distinct evidence is rejected.
3. A missing grant, private ancestor, forged role or effectful child bypasses the broker.
4. Deadlines inflate, siblings disappear, partial output goes unrecorded or a restart reissues work.
5. Pure evaluation can invoke effects, misbind a pin, or reuse a different input.
6. Model selection, token usage, private labels or shadow resource costs disappear on replay.
7. A duplicate self-wake re-enters the desk, loses its delay or reaches another inbox.
8. The old Research API changes its ordering, scoring or grant boundary.

## Broker contract

The 32.5.0 lock adds Call, CallMethods, Infer, Eval and Wake. BrokerAction
is now an open wire enum. Unknown values still fail frame authorization.
The 32.4.0 lock stays byte-identical. Persistent system desks with a prompt
and cast authority obtain these verbs. A worker receives a separate grant
intersection. Its signed handle, host frame check and read dispatch enforce
that intersection. An author label identifies the source of a method and
never supplies a grant.

A call accepts one or more maps. CallMethods accepts the same maps as a
slice. Sequence them in ordinary Go. A batch returns receipts in input
order. An omitted read role defaults to computation. An explicit empty
grant list delegates nothing. Web and Texture are disjoint read roles.
A Texture descendant borrows its parent's live search lease. The broker
joins stored and in-memory labels again at close. The capture floor alone permits
corpus-first web research. Every other owner-private atom closes external
web reads at every depth. Local corpus search retains its grant check.
Ephemeral workers receive no file or directory grant on the caller's root.

Cycle checks compare the built-in role across Research and Call and
normalize decimal numbers and objective whitespace. Receipts still name
the actual prompt. Call keeps Research's per-child byte bounds and checks
the serialized response against the 4 MiB frame including its envelope.

A pending goroutine reserves the mean host stack. Only a cell that needs
a new worker reserves its sandbox budget, from spawn to admission.
Linux checks guest MemAvailable and the desks cgroup's remaining memory.
Darwin counts free and file-backed pages. The sandbox and process pools can reclaim idle
sessions, then refuse a method that would have to wait for busy ancestors.
Admission refusal and timeout return partial receipts. No depth or model
call quota was added.

A Cast and Report update the computer's open invocation set atomically.
Both restart paths close unfinished methods without running them.
Bounded retries reconcile a matching immutable Report or a rollback
closure with a stale open entry. A different receipt is a conflict. Given
one scoped Report ID, ReplayInvocationBatch reconstructs the ordered batch
without a provider. Shadow units count one dispatch, elapsed milliseconds
and input plus output tokens. The cached token count is itemized separately.
A Wake places a request and its due occurrence in one store transaction.
The inbox actor delivers it once under the existing restart contract.
A second request for the same inbox and canonical basis is refused.
Delivery rechecks the basis and delay. Invalid requests close as durable
failures. Early delivery and transient store errors defer.

## Bootstrap scope

A pinned method uses `texture:<doc>@<revision>#<name>`. The custodian can
resolve its own document's `choir_methods` revision metadata. An RLM entry
has a prompt and grant ceiling. A pure entry binds `exact` to the embedded
ranking contract. Only that registered contract can run in Eval. The cache
retains the last pure result and excludes labels and grants. Evaluator
digests require absolute paths and track file identity, size and mtime.

Infer validates inherited and explicit text routes against the catalog.
The computer's cheap and frontier pools take precedence, with verifier
and management policy roles as their respective defaults. System 1 uses
the bound decision judge. The guest has no local model binding, so
on_device fails before provider dispatch. The broker rejects unsupported
schema keywords. R1b still owns the Research subbeat migration. No change to deployment, canonical writes or the security epoch.

Local evidence uses the real worker, broker and store with scripted
model responses. End-to-end Exact checks require a release evaluator. The claim
`20270101T0023Z-r1a-broker` remains open for lane CI.

## Review failure list and clustering assessment

The review of c81cd26b5 found four places where two views of one decision
could disagree. A child reserved host memory while the sandbox queue waited
for its busy ancestors. An immutable Report could already exist beside an
open Cast after rollback. The capture floor closed ordinary corpus-first
research. A class string could bypass computer routing policy. These are
boundary failures. Test with occupied workers, a legacy Report beside a
stale head, mixed labels at two depths, and a computer policy that changes
the selected models. The broker now checks the actual resource, record,
egress and provider boundaries.

Also check expansion of replies beyond the frame, oversized child fields,
persisted labels changing mid-call, equivalent numbers and built-in aliases,
invalid wake delays and metadata, and evaluator replacement after failure.
Local tests cannot establish live guest capacity or provider availability.

The wider race suite exposed a second admission error. In
`TestSubCallRoundOfThirtyTwoCastsIsOneCall` the ninth Cast in a batch
went unsettled when the host charged a full sandbox to each sibling,
including text-only calls. The host stack and the optional cell worker
have different lifetimes. Charge each only when it is requested. The
quota, provenance and family fixtures also need catalogued selections
to exercise their intended paths under strict model validation.
