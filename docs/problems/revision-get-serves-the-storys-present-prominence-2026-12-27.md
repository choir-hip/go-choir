# A revision's prominence is the story's score at read time, not the revision's

Status: open. Record, claims, failure list and expected-red tests only; no
runtime change. Read against `5e0ea3e136`.

## Problem

`GET /api/texture/revisions/{id}` and `GET /internal/texture/revisions/{id}`
attach `prominence` by calling `Handler.storyProminence`
(`internal/textureowner/texture.go`), which scores the whole story from the
current world-machine snapshot at `time.Now()`. A revision is immutable; the
value served with it is not. A delayed GET of revision A, after revision B is
written or after A's horizons settle, serves a different number. The internal
route's response is what publication reads, so a delayed or retried publish of
A can put B's score (or a later-settled one) into A's manifest, which the front
scorer then reads as A's explicit value.

## RevisionKey mapping (static reading)

- Early live write: `commitTextureCellWrite` calls
  `Runtime.RecordTextureWriteProminence` with `stored.RevisionID`; event ids are
  `wm:prominence:<doc>:<revision_id>:<h>h`.
- Turn bundle: `bundleWorldMachineForTextureTurn` (`internal/agentcore/wm_bundle.go`)
  keys on `firstNonEmpty(revisionID, revisionIdentity, cellID)`. `revisionID`
  comes from the commit receipt's `revision_id`, so the bundle normally emits
  the **same** ids a second time, with a later `CreatedAt`. The first write
  wins; the duplicate's `ErrAlreadyExists` is swallowed.
- If the receipt yields no `revision_id`, the bundle keys on the intent
  idempotency key, which is not a revision id. Not observed in production; a
  basis must not be looked up by that key.
- The V2 typed-document reducer path returns before the bundle.

## Why the writer cannot supply the value today

- `wmRecordTextureProminence` acquires the snapshot only to resolve topical
  entities and releases it before recording.
- It discards the events `RecordStoryProminenceForecasts` returns.
- Those events are not proof of what was stored: on a duplicate the function
  returns the events it built, not the ones already persisted. A basis must be
  computed from persisted state after a successful write.

## Retain at write, or reconstruct as of the revision

Reconstruction (filter today's snapshot to time T) is not exact:

- **Timestamps.** `CreatedAt` is the writer's clock taken before commit; the
  early write and the bundle take different ones; settlement time is the
  sweep's `now`. No single T names what the writer saw.
- **Late data and commit order.** A source or event committed after the write
  can carry an earlier `ArrivedAt`/`CreatedAt` and would enter a
  reconstruction.
- **Calibration.** The score is damped by settled forecasts on the story, so
  every input's settlement time would have to be replayed.
- **Duplicate and partial failure.** The per-item fallback can persist some
  horizons and not others; a later retry can add the rest with a new time.
- **Cost.** It needs the full snapshot, so a cold GET blocks or omits.

Retaining at write stores one value per immutable revision, written after the
forecasts persist, first successful write wins, and read by GET without the
world-machine snapshot. This is the recommended direction.

## Required states (owner and computer scoped)

| State | Meaning | GET field |
| --- | --- | --- |
| scored | forecasts persisted and public | the retained number, `0` included |
| ineligible | written; no topical entity, or owner-private | absent |
| unavailable | a write was attempted and did not persist | absent |
| no row | no prominence write for this revision (owner edit, legacy) | absent |

None of the last three may fall back to the story's present score. A cold cache
is not a reason to omit a scored revision's value. Present-day ranking
(`TopStoryProminence`, beat and front ranking, the sweep) stays computed from
the current snapshot and is not part of this change.

## Failure list (written before any fix)

1. Delayed GET of A after B serves B's score.
2. A's value moves when A's horizon settles.
3. A's value moves when a source arrives after the write.
4. A's value, including the historical calibration in force at its write, is
   replaced after a later revision.
5. An explicit `0` is replaced by a later revision's score.
6. A revision with no topical entity borrows a later story score.
7. A revision whose prominence write failed borrows a later story score.
8. A revision with no prominence write borrows a later story score.
9. An owner-private revision borrows the previous public revision's score.
10. A replayed write (the turn bundle) or a replay after B changes A's value.
11. A cold GET blocks on the full snapshot, or omits an eligible value.
12. Another owner's or computer's forecasts supply or change the value (guard).

Tests: `internal/textureowner/texture_revision_prominence_basis_test.go`.

## Remaining error

- The states `ineligible`, `unavailable` and `no row` are indistinguishable
  over HTTP; no current API exposes a retained state, so their storage form is
  untested until the fix names one.
- Partial batch failure and a crash between the forecast write and the basis
  write need fault injection that does not exist here.
- The duplicate test drives the early write twice; it does not run the cell
  path that produces the bundle call.
- Legacy revisions have no basis; whether to backfill them is not decided.
- Nothing here has been executed. No live frequency was measured.

## Diagnostic evidence only, 2026-12-27

These probes were prepared on an isolated branch while main was held.
No prediction was on main before execution. Exclude the results from
calibration, including any local provisional score. Do not reuse these
results as a future forecast outcome. Only genuinely unseen evidence after
preregistration on main qualifies. The original test plans remain in git.
