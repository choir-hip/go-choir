---
date: 2026-12-31
title: Persistent Research methods and per-assignment admission
class: red
---
What: Each persistent subbeat can revise its investigation method and answer independent requests in any order. The admitter receives sourced reports at its real address. The report commit queues a wake containing the record ID. Admission rechecks the typed assignment, citations, public evidence and live target before issuing a system Cast. An unavailable store defers that wake. A permanent refusal leaves the source report on the tape.

Protocol 32.6.0 adds `choir.SaveMethod(name, revision)` and
`choir.ReadMethod(name, digest...)`. A revision supplies a prompt and
delegation ceiling, or a registered pure Exact pin. Use the previous
digest for a compare-and-swap revision. The first subbeat wake seeds
`investigate` and each activation pins its own revision. Nested calls can
resolve `method:<desk>@<digest>#<name>` with the caller’s grants, leases
and labels. Only the persistent desk can advance its own head.

The inbox projection remembers the newest 100 recommendation IDs for each
desk. Older synthetic `research-host:<slug>` addresses are read-only for
history; any pre-cutover unread final reports still queued on
`research-host:<slug>` across a live upgrade are drained through the same
custodian admission validator, and pre-cutover open `research-host:<slug>`
rounds are closed on planned-restart boot. A redirected open is scored as
the feed that actually committed.

Why: The old assignment lock excluded a second request. The store tracked multiple pending Casts but a single final closed the whole Research round. The host inbox also separated the report from its real requester.

Proof: Local Go 1.26.10 race runs exercised method CAS, scope, concurrent
and recursive calls, cold worker replacement, System 1 attenuation, crash
closure, provider-free receipt replay, reverse replies, target resolution,
capture revalidation, admission retries and legacy history. The protocol
check preserved 32.5.0 byte for byte. Release Exact execution requires
CHOIR_RANK_BINARY and was not proved here. No staging or live guest proof.

Replaced: The singleton assignment lock, synthetic Research host inbox,
its cursor drain, replay applier and bespoke routing and disclosure rules.
The shared method broker already handles recursion and concurrency.

Undo: Retain method objects, protocol locks and per-Cast folding. Drain committed admission wakes and outstanding assignments before reverting dispatch.

## Failure list and risk

Protected surfaces include the inbox fold, tape receipts, broker authority,
publication admission, capture learning and restart delivery. No new
exception to custody, taint, model admission or crash closure is intended.
The conjecture is that per-Cast settlement and a durable wake per report
allow independent progress without losing admission or issuing a second
story. The only serialized publication step uses the existing router
guard. No new heresy exemption or security epoch change.

- A stale save overwrites a revision, crosses a scope, launders labels, or
  permits an ephemeral worker to write.
- A changed head affects an active run, fails to reach the next run, or
  loses the author's digest on a nested call.
- Nested calls amplify grants, bypass cycle checks, or leak private data.
- A second Cast is refused, or one answer, cursor advance or replay
  silently settles another obligation.
- A peer can recurse or submit a story recommendation as an assignment.
- A transient read drops a report, revoked evidence opens a story, or
  retry duplicates an action or learning sample.
- History, legacy wakes, crash closure or provider-free replay regress.
