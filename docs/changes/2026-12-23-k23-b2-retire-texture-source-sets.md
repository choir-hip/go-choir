---
date: 2026-12-23
title: K23-B2 tape-backed retirement of verified Texture source sets
class: red
---
Standing: built | kind: happened | settled-by: local `-race` implementation tests in the lane worktree (`internal/store/texture_source_set_retire_test.go`, `internal/computerevent/projection_texture_retire_test.go`, existing retirement/source-graph suites); staging and live Paper proof pending

What: adds `computerevent.ProjectionOpTextureSourceSetRetire`
(`"texture_source_set_retire_recorded"`) and
`TextureSourceSetRetireProjection`: a strictly ascending, non-empty, at most
128-entry list of `{revision_canonical_id, run_id}` verified
`choir.texture_revision` canonical ids with an explicit run id that may be
empty for version 2, plus a reason. `Validate` checks the structure before the
canonical CAS (empty, unsorted, duplicate, non-revision, oversized, padded/
blank run id and malformed JSON are refused before the tape moves). Adds
`internal/store/texture_source_set_retire.go` with
`projectTextureSourceSetRetire` (deterministic apply, no wall clock) and
`RetireTextureSourceSets` (bounded planner/emitter). For each named revision
the planner and apply both require a non-tombstoned computer-scoped
`choir.texture_revision` whose canonical id matches its stored identity, a
valid (or absent) `source_set` marker, replay-safe revision leaves/run id, a
successful frozen version 1 source-set projection, and field-for-field
equality between the projected records and every surviving `choir.source_ref`
row readable for the revision (record fields plus outer metadata) plus the
exact `choir.source_entity` rows the projection and verified refs pin; any
mismatch, legacy metadata, conflicting `created_run_id`, malformed marker or
decode failure spares the revision completely (no marker stamped, no row
removed, and the revision is remembered in a bounded in-memory planner skip
set). Apply stamps `metadata.source_set = {"form":"projected","version":2,
"run_id":...}`, recomputes the object's `content_hash`, writes the revision
through `WriteObjectTx`, calls `derived.Maintain`, drops every verified
`choir.source_ref` row's `og_key_index` entries before deleting the row, and
**leaves `choir.source_entity` rows untouched (Case B)**. A source entity's
canonical id is scoped by owner, computer, source kind and target identity --
not by document id -- and a source_ref row of another document can pin that
entity version; proving an entity unreferenced would require scanning every
surviving source_ref row in the store. Version 2 readers derive entities from
the revision and ignore rows, so retaining them is safe and removes the last
O(N) global scan. An unmatched `source_ref` row whose outer
`texture_revision_id` matches several targets (the same revision id across
computers/owners) is attached to **every** matching target, so all ambiguous
targets are spared deterministically live and on replay.

On a store whose `source_ref.doc_id` derived-key family is validated (the
normal Paper state), the planner iterates candidate source_ref rows through
`og_key_index` (`key_name = 'source_ref.doc_id'`, keyset `(key_value,
canonical_id)`) with a persisted in-process cursor and `len(page) < want`
exhaustion check, grouping by document so a spared document/revision is not
re-scanned from the front every pass; refs are loaded only for the targets'
documents through `idx_og_key_index_lookup` after a strict `LIMIT 1` indexed
NULL-key existence probe excluding the family mark rows (any NULL
`source_ref.doc_id` object key fails closed and spares every target in the op
with zero source_ref body reads), and entity
rows are read only by `og_objects` primary key for the pinned entity ids. The
live planner returns nothing until `source_ref.doc_id` is validated, so it
never runs a kind scan inside the writer lock. Apply keeps an exact legacy
fallback for tape replay on an unvalidated store: it uses the same
`derived_keys` JSON scalar text extractor (`true`/`false` as words, never
`1`/`0`) and the same `LIMIT 1` fail-closed NULL-key rule, so live and replay
make identical decisions for boolean, numeric, missing or malformed `doc_id`.
Planner entries are grouped by document before chunking ops: each op holds up
to 50 revisions from at most 5 documents and its revisions are sorted ascending
by canonical id. The planner appends at most 10 ops per pass, records every
op/run id on the tape, interleaves bounded `reclaimFreePagesBounded` calls
after retirement, and `RetireTextureSourceSetsBacklog` keeps draining bounded
passes (5 s yield and reclaim between passes, re-checking ctx and ready after
the yield) until a pass retires nothing, then returns to the normal wake
cadence. It is called as an isolated step in
`StartTelemetryRetirement` beside actor wake outbox retirement with its own
error handling and reclaim so a failure never starves telemetry, actor wake or
run-memory retirement. Wires the op through `project.go`, the dry-run skip
list, story-index invalidation, the vocabulary replay fence (tracking stamped
revision ids and retired rows), `tape_write_counters.go`, and
`maintainedOGWriters`.

Why: live Paper's `state.db` (99.5 GiB) holds about 3.83M historical
`choir.source_ref` rows plus their `choir.source_entity` rows and
`source_ref.doc_id` derived-key rows (~16–20 GiB of the hot database); the
`source_ref` rows and their derived keys are >90% of that. K23-B1 shipped the
authoritative version 2 reader first; this slice retires only revisions it can
prove field-for-field identical to their frozen projection, so readers return
exactly what the rows held before and after. Leaving `choir.source_entity`
rows untouched avoids any cross-document global ref scan; the backlog loop
drains the 3.83M-row backlog in hours rather than months at one pass a day.

Proof: local only; not proved on staging or the live Paper VM.
`direnv exec /Users/wiz/Dev/go-choir env GOFLAGS=-mod=readonly go build ./... && go vet ./internal/computerevent ./internal/store ./internal/agentcore`;
`go test -race ./internal/computerevent -count=1`;
`go test -race ./internal/store -run 'TestTextureSource|TestOnlyMaintainedWritersTouchOgObjects|TestVersion|TestBadMarkers|TestRevisionRewrite|TestActorWake' -count=1`;
`go test -race ./internal/textureowner -run 'TestTextureSource|TestUnreadableSourceSet' -count=1`;
`./scripts/check-entries && ./scripts/check-doc-standing`;
`./scripts/check-guest-security-epoch --base origin/lane/train-paper-k23 --head HEAD`.
The new tests compare every K23-B1 reader before/after retirement, empty run
id, mismatch/legacy/conflicting-run-id sparing in planner and direct apply,
owner-level sparing, shared entity retention (entities always untouched),
invalid-op refusal before CAS with unchanged head/tape, malformed/version-2-
zero-ref skipping, EXPLAIN QUERY PLAN of the actual candidate/ref/entity SQL
statements, deterministic sparing of both targets sharing a revision id live
and on replay, fail-closed unindexed missing-doc_id ref, validated-vs-unvalidated
parity for boolean/numeric/missing/malformed `doc_id` refs, planner wait until
validation, backlog ready re-check after yield, a 20,000-unrelated-ref scale/
bounded-work test (all queries indexed, scan rows bounded to the target
document), cursor advance past a spared document, backlog draining, and full
live-vs-tape replay equality of marker/content hash/rows/derived keys and the
`SQLiteStateExtractor` witness. Local measurement: with 20,000 unrelated
`choir.source_ref` rows seeded across other documents and `source_ref.doc_id`
validated, one planner+apply pass spent 5 ms in the retire call with 32
candidate rows (bounded index page) and 2 ref rows + 2 entity rows scanned.

Conjecture delta: historical source_ref rows that equal the frozen version 1
projection can be replaced by the authoritative version 2 marker and removed
with no reader-visible change; rows that do not match are spared rather than
migrated, and choir.source_entity rows are retained untouched.

Protected surfaces: tape format and replay equivalence (new v2-only op),
`og_objects`/`og_bodies`/`og_key_index` rows, Texture revision metadata
(`source_set`), derived-key maintenance and the existing K23-B1 readers. No
auth, session, grant, vmctl, gateway or guest-security surface changed; no
schema or derived-key family change.

Replaced: nothing; adds the retirement emitter/apply on top of K23-B1's
version 2 reader.

Undo: rollback is: stop emitting `RetireTextureSourceSets` (revert the
maintenance-loop wiring / emission) while keeping the op decoder and apply in
replay-capable binaries, because a retire op already on a tape must still
replay. A plain `git revert` is safe only while no tape holds the op; older
binaries refuse the unknown op kind at batch validation. This slice REQUIRES
the K23-B1 version 2 source-set reader commit (`09668398b`) to already be
deployed before any retire op reaches a tape; reverting B1 after rows are
retired makes version 2 revisions read as malformed/unreadable.
