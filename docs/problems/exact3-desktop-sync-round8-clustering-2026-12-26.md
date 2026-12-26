# Exact 3 desktop sync Round 8: snapshot ownership, ordering, and deletion clustering assessment

Standing: settled locally | kind: happened | settled-by: Round 8 targeted Bun 1.4.5 regression tests (`R8-1`–`R8-3`) and staged close test in the local round 8 commit (staging/acceptance proof remains separate)

## Problem

`desktop-sync.ts` and its callers (`pages.ts`, `web-stage.ts`, staged `exact3-web/wire.ts`) have now been patched across five review rounds (R4–R8). Three failure classes keep returning under different edge cases:

1. **Snapshot ownership / provenance.** A page or stage snapshot has an owner, but operations are attributed to whichever session is currently bound rather than the provenance of the visible snapshot. R8 finding 1: with `PAGES_FILE` owned by Account A and Account B's initial desktop `GET` held, A's still-visible open/close/focus/pin calls pass A's pages state into B's `pendingDelta` (`notePageOp` at `desktop-sync.ts:1310`), persist a B-owned delta, and auto-PUT it to B.
2. **Snapshot ordering.** Remote `GET` results have no monotonic request/commit fence shared by pulls, pushes, and caller application. R8 finding 2: an older forced `GET` S0 held while a newer `GET`+`PUT` S1 commits and clears the delta can complete last and overwrite the newer remote snapshot, pages, frames, and cache files; two overlapping forced pulls can invert the same way.
3. **Deletion invariants.** Stage reconciliation only walks surviving windows. R8 finding 3: offline or `/auth/session` 503, closing a nonfocused window leaves focus unchanged, so `noteWebStageChanged` records no change, does not save the pruned desk cache, and a reload resurrects the window from `desk-frames.json` (the staged `pages.ts` load reads saved frames back into the open set). A naive fix must not let partial or capped views (`MAX_WINDOWS=16`, remote snapshots with more pages/windows, or stages missing windows still open in the page set) delete unrelated windows.

## Clustering assessment (recurring-bug rule)

These are not independent one-line defects. They are three views of one missing boundary: **a remote/cache snapshot is an owned, ordered document, and every mutation or deletion must be checked against that document's provenance and generation, not against the transient call stack.**

- Ownership fixes in earlier rounds fenced account switches and persisted owner tags (`R4-A1`, `R5-2N*`, `R6-*`, `R7-*`) but did not carry the provenance of each snapshot into mutation recording. `notePageOp` takes only the current session digest; staged `pages.ts` reopens saved frames from `desk-frames.json` without checking the open-page owner set.
- Ordering fixes in earlier rounds fenced generation/sign-out (`putRunId`, account generation) and single-flight GET deduplication, but not overlapping forced requests or pull/push transactions against a newer committed snapshot. Callers apply returned `remote` without checking that the snapshot revision is still current.
- Deletion fixes in earlier rounds added "severe" wipes and owner-tag cleanup, but `noteWebStageChanged` only diffs additions/changes over `nextSnap.windows`; it has no deletion event and no notion of what part of the snapshot is complete versus partial/limited. The desktop cache and staged load path were never tied to the same deletion fact.

Continuing to patch individual symptoms will keep producing cross-account leaks, stale overwrites, and resurrection bugs at the next caller. The next fix must unify three invariants in shared code before changing individual call sites.

## Unified invariants for the fix

1. **Ownership:** Each in-memory snapshot has an explicit owner digest:
   - `pages.ts` tracks the owner of the current open-page snapshot (from persisted `PAGES_FILE.ownerDigest`, or the digest of the remote snapshot that replaced it, or empty for an untagged fresh/signed-out set).
   - `notePageOp` records an op into an owner's delta only when the visible page snapshot is unowned (valid early/fresh edit) or owned by that same owner. A foreign-owned visible snapshot is ignored for the new session and never persisted into its delta or PUT.
   - `desktop-sync` tracks the authoritative open page set per owner (from loaded pages and remote snapshots) so partial/limited views can be distinguished from real closes.
   - Persisted owner tags remain part of provenance across reloads; a foreign `PAGES_FILE`/cache/delta is not adopted for the new owner.
2. **Ordering:** Every remote read transaction (pull `GET`, push `GET`+`PUT`) is issued a monotonic order. A snapshot commit is accepted only if its order is newer than the last committed snapshot order; otherwise the result is stale (returns `null`/does not mutate `pulled`, `syncEpoch`, cache files, or pages). Pull results carry the snapshot revision, and callers (`pages.ts`, `web-stage.ts`) check it immediately before applying/saving. A stale push restores its delta and retries or leaves it pending instead of overwriting the newer snapshot.
3. **Deletion:** Closing a window is a deletion fact in the same owned delta/cache pipeline, not an inference available only from missing survivors. `noteWebStageChanged` walks windows that disappeared from the previous committed baseline and records a close/removal (and saves a pruned cache) unless the missing window is still open in the authoritative page set or the stage is partial/limited (e.g. window still represented in another stage field, radio fixed, or an unowned/foreign snapshot). Partial views never delete unrelated windows. Staged `pages.ts` does not reopen closed frames from a stale `desk-frames.json`; the persisted open-page set and cache deletion agree.

## Planned proof

- RED-first Bun tests in `mobile/AutoradioLab/desktop-sync.test.ts` for:
  - R8-1: seeded `PAGES_FILE` owner A, session B bound with B desktop GET held, A-visible open/close/focus/pin; no B delta persistence, no B PUT, reload shows B's state; valid B early edits (owned B and untagged fresh) still upload.
  - R8-2: held forced GET S0 vs newer GET+PUT S1; stale S0 ignored across frames/pages/cache, reload offline retains S1, reverse two forced pulls, and stale push vs newer pull coordination plus caller apply.
  - R8-3: offline/503 close of a nonfocused window with unchanged focus through desk close and external `pagesClose`; reload does not resurrect; partial/limited stage missing still-open windows never closes them.
- Staged `mobile/exact3-web/stage.test.ts` assertions that the `wire.ts` staging output does not reopen closed saved frames on load.
- Targeted Bun 1.4.5 runs only (`~/.bun-1.4.5/bin/bun`, `TMPDIR=/private/tmp`); no heavy Mac builds or browser sweeps.

## Resolution (local, Round 8 commit)

- **Ownership:** `pages.ts` tracks `pagesOwner` from the persisted `PAGES_FILE.ownerDigest` or applied remote digest and passes it to `notePageOp`; `desktop-sync.ts` drops a foreign-owned visible-snapshot op before delta mutation, persistence, or enqueue, while allowing matching-owner and unowned (fresh/untagged) early edits. Authoritative per-owner open-page sets are updated from persisted pages, remote commits, and page ops.
- **Ordering:** `desktop-sync.ts` assigns monotonic orders to remote GET/PUT transactions and commits only newer-than-committed snapshots. Stale pulls return `null` (forced) or retry current (non-forced) without touching `pulled`, `syncEpoch`, caches, or files; pull results carry `rev`, and `pages.ts`/`web-stage.ts` apply only the current `desktopSnapshotRevision()`. A stale push restores and retries its delta instead of PUT-ing or overwriting the newer snapshot.
- **Deletion:** `noteWebStageChanged` walks removed baseline windows; real deletions record close ops and mark the commit changed (so the cache is pruned), while windows still open in the owner's page set or still referenced by stage fields (and radio/empty/partial stages) skip mutation. Staged `wire.ts` `pages.ts` no longer reopens saved frames absent from the page set; only saved focus is applied to open pages.
- **Residuals tracked:** reconnect retry remains trigger-driven, oversized delta/cache files remain stale-ignored rather than compacted, and legacy `Desktop.svelte` >12-window restore recovery remains a cutover-only behavior.

## Evidence

Red before fixes (Bun 1.4.5, `TMPDIR=/private/tmp`):
- `cd mobile/AutoradioLab && bun test desktop-sync.test.ts -t "R8-"`: **6 fail, 2 pass** of 8 R8 tests (`R8-1` page provenance persisted/PUT, `R8-2` stale forced pull and stale push/pull coordination, `R8-3` offline external/desk close cache pruning failed; partial-view and valid-early guards passed).
- `cd mobile/exact3-web && bun test stage.test.ts -t "staged close paths"`: **1 fail** (staged `pages.ts` still contained `openRoute(frame.address)` for saved frames).

Green after fixes:
- `R8-` targeted: **8 pass, 0 fail** (70 expects).
- Full `mobile/AutoradioLab/desktop-sync.test.ts`: **63 pass, 0 fail**.
- Five-file targeted Lab suite (`desktop-sync`, `web-stage`, `desk-layout`, `desk-stage`, `pages`): **134 pass, 0 fail** (4,222 expects).
- `mobile/exact3-web/stage.test.ts` targeted source/bundle/staged-close subset: **6 pass, 0 fail** (33 expects).
- No heavy build, full suite, browser sweep, or push run for this checkpoint.

## Non-blocking residuals to track

- Reconnect retry after a stale/failed push relies on the next pull/push trigger or scheduler retry; a persistent background retry loop is not added here.
- An oversized local `DESK_SYNC_DELTA_FILE`/cache is still discarded/ignored as a stale file rather than being incrementally compacted.
- Legacy `Desktop.svelte` with >12 windows still presents its restore-recovery UI during cutover; Exact handles the 16-window slice as before.
