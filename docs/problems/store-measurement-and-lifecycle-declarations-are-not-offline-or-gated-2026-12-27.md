# Store measurement and kind lifecycle are not offline-complete or gated (2026-12-27)

Status: open; recorded before the first slice of the storage redesign. No live
Paper query was made for this record. Evidence is the existing records and code.

## Problem

1. **No complete, sealed-copy measurement of the Paper store exists.** The last
   composition reading (`2026-11-23`, 51.6 GiB) left 41% of the file unattributed
   between indexes, page overhead and free pages, and was a live multi-batch
   walk, not a snapshot (`docs/evidence/store-composition-paper-2026-11-23.md`,
   `internal/storecomposition`). The live per-tree reading (`internal/storetables`)
   is bounded by a shared budget and a 15 s per-tree cap, so large trees come
   back as partial floors and it cannot produce an exact reconcile. The store
   has since grown to ~99.46 GiB (2026-12-22, `docs/system-map.md`).
2. **No kind declares its storage lifecycle, and no gate asks one to.** Kinds
   arrive through `internal/objectgraph` registrations and desk/kernel manifests,
   event kinds through `internal/types/event_retention.go`; only event
   retention is classified. Where a kind lives, whether restore includes it, how
   long it may stay, where its content lives, its schema and its query keys are
   ad hoc per kind. Four earlier designs stalled because no reader path or
   per-kind contract existed (`storage-deep-dive` plan, 2026-12-27).
3. **The keystone reader path is still absent.** `state.db` is the only read
   path for old run events, passivated run memory and acceptance synthesis, so
   nothing can leave the hot store without breaking readers.

## Evidence

- `internal/storetables/storetables.go`: `MaxTreeRead = 15s`, shared budget,
  `Partial`/`Truncated` results; `internal/storeoffline` is the missing complete
  offline reader.
- `internal/storecomposition/storecomposition.go`: live, non-snapshot reading;
  `Scope` excludes indexes/page overhead/free pages; no physical reconciliation.
- `internal/objectgraph/registry.go` has `KindRegistration` with store, identity,
  schema, writer and owner flags, but no lifecycle declaration; `deskmanifest`
  and `kernelservice` supply custody only; `internal/types/event_retention.go`
  supplies event retention only.
- Reader audit in `docs/design/retention-as-tape-operations-2026-12-08.md`:
  `loop.*`, `loop.compaction.*`, `runtime.*` and all non-event kinds are deferred
  or unclassified because their readers are not bounded in age or not audited.
- `docs/problems/paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md`:
  ~48 GiB of non-event `og_objects`/`og_bodies` growth since Nov 23 is
  unattributed by table/index/kind.
- `docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md` (K23 SD):
  next action is to measure the store by table on an isolated restore of a
  sealed snapshot.

## Belief

A read-only diagnostic over an isolated sealed `state.db` copy can give an exact
page reconciliation (tables, indexes, overflow, freelist, other) and distinct
logical payload estimates per kind without touching the live Paper or copying
row content. A nonruntime baseline derived from the existing registrations and
manifests can mark every existing kind unclassified with retention `retain`, and
refuse a new or changed kind that does not declare scope/home, custodian,
restore, retention, content placement, schema and query keys. Both are yellow
and reversible. Neither solves migration.

## Remaining error

- The first complete measurement of the Paper's sealed copy does not exist yet;
  the claim `20261227T1520Z-paper-offline-sealed-measurement-attribution`
  predicts its form and top logical shares.
- Physical table/index bytes still cannot be attributed to an individual kind
  without per-kind physical measurements; one reading cannot show growth.
- History reads still come from the hot store; opaque guest catalog, verified
  archive history, restore/version fences and ranking parity are later work,
  listed in `docs/design/storage-redesign-first-slice-2026-12-27.md`.

### Review correction

Regenerating the comparison file from the candidate would grandfather
an undeclared kind. Conversely, the all-baseline assertion rejects valid
declarations. Copying a declaration also erases an explicit empty key list.
Pin the original inventory independently, test a valid new declaration
through the package accessor, and require omission to remain distinguishable.

The first slice was corrected for the other review findings: logical coverage
refuses a missing required table, unpaired header/body half or required column
instead of returning `complete`; the report is schema-named and hash-bound to
the sealed input and its canonical body; the logical share denominator is an
explicit non-shadow table byte count with shadow tables listed separately;
production-schema tests use the real store/objectgraph DDL; lifecycle facts
separate the legacy `dolt` registration label from the physical store; and the
lifecycle inventory carries privacy, hot lookback, historical readers and
dependency fields (unknown retained), with the K27 editorial inventory checked
in.

## Reader boundary assessment, 2026-12-27

At 4e71d99e71 the archive prototype mixed three independent boundaries.
A range ending at 1 with an observed head of 2 passed coverage through
2. Staged ordinal 2 could also appear at head 1 through direct lookup
or a page continuation. At the HTTP boundary, a reader already returning
a continuation lost it when the route requested 1001 events and the reader
capped the page at 1000. The new tests reproduced all three failures.

The verified interval must reach the requested head. Both queries must
respect the tape cutoff before pagination. Only the archive reader owns
lookahead for an archive page. The existing hot reader keeps its own
lookahead. Still open are producer completeness, point-in-time digest
retention across merged ranges, consistent reads during rebuild and
multi-reader production recovery. The runtime installs no archive reader.

## Cross-computer archive blocking and amplification

At da21eecb10 the platform held historyIndexMu over receipt queries,
tape reads, cold fetches and verification. In the real guest/archive
integration fixture, blocking the cold fetch prevented the other computer
from receiving its scope refusal in two seconds. The control uses a
synthetic cold object and a real local service. It does not measure live
latency. Restrict the global lock to slot membership, serialize disposable
file initialization per computer and resolve records outside both locks.

Other blockers remain. CoverageStatus counts the computer's steps and
TapeCoverageStatus invokes LastTapeStep, decoding every row for every
page. The reader also performs a host lookup per entry, including repeated
handles. The synchronous recorder waits on the host after the canonical
commit. Startup backfills before runtime start. Do not cut over with
these costs. Verify contiguous history during bounded rebuild and
incremental append, preserve corruption refusal on reopen and concurrent
mutation, prove indexed request work, and exercise outage and catch-up
without delaying guest readiness or holding up committed writes.

## Catch-up and bounded read work correction, 2026-12-27

The integration blockers above were reproduced against the production-style
fixture. A paused host `history` fetch held the canonical writer after commit
because the recorder performed HTTP synchronously; replay and startup both
waited on that lookup, and runtime startup ran the backfill before
`rt.Start`. Ordinary coverage reads decoded every tape step; a multi-op page
issued one host lookup per op even though all ops share the event's opaque
handle; and the host index retained every lazily resolved locator forever.

The working branch now uses one lifecycle-managed catch-up worker driven by
the catalog's durable verified cursor and coalesced post-commit wakes, with
cancel/join and missed-wake/replay catch-up. Canonical writes and startup
perform no network waits. `historycatalog` updates the verified cursor in the
same transaction as each step, invalidates it with SQLite triggers on
out-of-band step/entry mutation, validates the full prefix on open/rebuild,
and serves ordinary coverage/page checks from indexed queries; missing or
mismatched cursors, gaps, replacement and stale heads are refused. Each
`historyread` page deduplicates same-handle fetches and holds at most one
verified record at a time. Host locator retention is bounded to 128 per
computer and 256 LRU slots while `fec2ce985f` per-computer isolation stays
intact.

Measured local proof is in `internal/autoputer` (paused fetch versus
committed writes and `rt.Start` readiness, interrupted catch-up restart,
catalog mutation refusal, same-handle dedup, under `-race`),
`internal/historycatalog` (cursor invalidation/open validation and
`EXPLAIN QUERY PLAN` indexed reads over a 200-step prefix), and
`internal/historyarchive` (bounded eviction and streaming bounded load).
Remaining limits: no deployed/live measurement or activation; catalog `Open`
still validates the step prefix once linearly; the single SQLite catalog
connection serializes worker writes with route reads; catch-up backlog
latency is unmeasured.

### Catch-up under sustained writes

The transient retry select accepts a write notification and resets the delay.
A busy guest can therefore retry an unavailable archive once per commit.
Also, the worker signals completion before clearing its running flag, so
immediate restart can be ignored. Require virtual-time retry spacing under
queued writes and completion after state cleanup. Production impact unmeasured.
