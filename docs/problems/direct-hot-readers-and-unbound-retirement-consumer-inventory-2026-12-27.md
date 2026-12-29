# Direct hot readers and unbound retirement consumer inventory (2026-12-27)

Status: open; recorded before the fix. No live Paper data, production store,
deploy, push or destructive operation was touched.

## Problem

The storage redesign's remaining direct hot readers and its retirement gate
still had unclosed gaps:

1. **Passivated carry stayed on the hot store.** `Runtime` and the
   `runMemoryManager` selected a prior Texture activation through
   `Store.LatestActorRunMemoryEntries` even when the verified history catalog
   covered the exact projection head. The archive tracked run-memory rows but
   not historical `choir.run` object versions, so carry could not reconstruct
   latest tombstones/bodies or apply the same copy/state/order rules as
   `carryCandidates` and retirement holder safety.
2. **The runtime max-cursor path bypassed the cache interface.** The runtime
   cursor store read run-memory rows through the archive, while the hot
   `MaxInboxCursorForAgent` cache remained exposed to direct callers and did
   not have a named runtime archive path with incomplete-only fallback.
3. **Explicit live holds were missing from the retirement inventory.** The
   audited registry named carry and live run-memory reads, but not
   `store/lifecycle.go` source-run memory inside its atomic lifecycle
   transaction, `run_memory_retire.go` retirement selection as live write
   authority, or the runtime cursor/max path's fallback. A plan for
   `run_memory_entries` therefore did not show every real hot consumer.
4. **The retirement inventory was a mutable hand list, not bound to code.**
   `KnownReaders` was an exported slice not checked against actual call sites,
   and `Plan` accepted a caller-supplied `ReaderSupported` override for a live
   reader and allowed kinds with no audited consumer inventory. A new hot
   reader or a caller claim could bypass the fail-closed gate.
5. **The design still described implemented mechanisms as unbuilt.** The
   first-slice design's §7 said the opaque catalog, verified history, restore
   fences, ranking parity and content sharing remained future work, while §3,
   §5 and §6 omitted the new archive carry/cursor paths and treated the
   earlier hold list as current.

## Evidence

- `internal/agentcore/run_memory.go` (`carryActorConversation`),
  `internal/agentcore/texture_lifecycle_api.go` (`LatestTextureActorMemorySourceRun`)
  and `internal/agentcore/run_history.go` fell back only to
  `Store.LatestActorRunMemoryEntries`; the guest catalog had no
  `history_catalog_run_records` schema or marker.
- `internal/agentcore/rlm_reduce.go` (`LoadInboxCursorForDesk`) used
  `MaxInboxCursorForAgent` on the store cache or `ListRunMemoryEntriesForAgent`
  on the runtime cursor store, with no runtime `MaxInboxCursorForAgent` method.
- `internal/retirementplan/plan.go` defined `KnownReaders` as a static list
  without `run_memory.lifecycle_source` or `run_memory.retirement_selection`,
  let `inputReaders` replace audited live states with `supported`, and did not
  reject an unaudited kind.
- `docs/design/storage-redesign-first-slice-2026-12-27.md` §§3, 5, 6 and 7
  carried the stale hold and remaining-work claims.

## Belief

Adding a verified historical run-record stream (schema marker, projection
producer extraction, latest-tombstone/body verification and shared carry
rules) and routing runtime carry through it with incomplete-only hot fallback
closes the safe carry read path without changing canonical writes, tape or
retirement. A runtime max-cursor method and cursor-store implementation close
the named cursor path with the same fallback policy. Lifecycle transactions
and retirement selection remain explicit live holds because they are atomic
write-path authority, not safe for a network archive read inside the lock.
Binding the retirement inventory to real source call sites and refusing
unaudited kinds and unproved supported overrides makes the retirement planner
fail closed while deleting nothing and changing no live retention.

## Remaining error

Local disposable production-schema fixtures only; no production activation,
deploy, push, PR or live data. Lifecycle transaction source-run memory,
run-memory retirement selection, direct-store cursor cache fallback and
handler fallbacks without Core/owner-event wiring remain hot holds; no real
kind is eligible for retirement execution.

## Integration follow-up (2026-12-27)

Run-record catalog tracking, verified passivated carry and the runtime
max-cursor path with incomplete-only hot fallback are implemented and covered
by production-schema parity/failure tests; lifecycle transaction source-run
memory and retirement selection remain explicit audited hot holds. The
retirement planner now uses a private source-audit-bound consumer inventory,
refuses unaudited kinds and unproved `supported` overrides, and consumes the
existing `storagelifecycle` evaluation through `PlanEvaluated`. The first-slice
design §§3, 5, 6 and 7 were reconciled with the code. No retention rule, retire
op, live reclamation, deletion, production activation or deploy changed; local
proof and limits are in the 2026-12-27 change entry
`history-reader-carry-and-consumer-retirement-gate`.

### December 29 — support must be scoped to the data kind

At 95b3792ae, both declared historical readers and caller additions consult
a name-only map after the kind-specific inventory is exhausted. The two
paths lose the same constraint. A supplied supported state can then bypass
the unproved-reader check, and a declaration can inherit an unrelated
kind's proof. Test both against an otherwise eligible synthetic plan, plus
a positive control for the matching kind. Production holds still prevent
this observation alone from establishing an actual retirement.
