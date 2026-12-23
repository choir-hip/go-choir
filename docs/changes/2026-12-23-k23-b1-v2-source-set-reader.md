---
date: 2026-12-23
title: K23-B1 readers accept the authoritative version 2 source_set backfill marker
class: red
---
What: the Texture source-graph readers in `internal/store` accept a second
`source_set` marker, `{form: "projected", version: 2, run_id}`, in which
`run_id` may be empty. It uses the unchanged version 1 projection. A version 2
revision is read from its body alone: surviving `choir.source_ref` and
`choir.source_entity` rows are ignored by the ref, entity, entity-by-ref and
batch readers, a ref outside the projection is refused, and a version 2
revision that cannot be projected is an error, not a fall back to its rows.
Version 1 (rows win) and unmarked revisions read as before. A `source_set`
marker on a computer's revision that is neither a valid version 1 nor a valid
version 2 marker (malformed, unknown version or form, version 1 without a run
id) now fails before any row is read, instead of answering from leftover rows.
`CreateTextureRevisionOG`, which `PatchRevisionMetadata` uses to rewrite a
revision object, carries an existing `source_set` marker over only while the
projection inputs are unchanged, and writes conditionally on the object it
read, retrying on conflict. Nothing writes version 2 and no row is retired
here.

Why: K23 retires about 3.83M historical source rows (16-20 GiB of the hot
store). The readers ship first, so that the later backfill and retirement
never meets a binary that cannot read what it left, and a half finished
cleanup cannot change what a reader returns.

Proof: local only; not proved on staging.
`internal/store/texture_source_graph_v2_reader_test.go` compares each reader's
answer for a version 2 revision with the literal rows, with and without a run
id and with leftover rows present; refuses bad markers over leftover rows and
forged refs; pins version 1 and unmarked behavior; and checks marker
preservation, its removal on a changed body or entities, and its tape replay.

Conjecture delta: a historical revision whose rows equal the frozen version 1
projection can lose those rows with no reader-visible change. This slice
proves the reader half on fixtures; it does not show that historical rows
equal the projection. The writer of version 2 must compare them per revision
before retiring any.

Protected surfaces: Texture source-graph reads and Texture revision object
metadata (`source_set`). No tape format, replay rule, canonical revision body,
auth or grant change.

Evidence class: local unit and reader tests against literal rows.

Heresy delta: discovered: `CreateTextureRevisionOG` replaced revision object
metadata whole, so a metadata patch would have stripped a marker. Introduced:
every computer-scoped source-graph read now reads the revision object first
(once per revision in a batch); `CreateTextureRevisionOG` reads before it
writes. Repaired: the marker survives a rewrite with the same inputs, and a
concurrent stamp makes the write retry. A version 2 writer must recompute the
object's content hash, which is what that condition compares.

Replaced: the reader rule that any version other than 1 is unknown, and the
rows fallback for a bad marker on a revision that still has rows.

Undo: revert the commit. Safe while no version 2 marker is on any tape. After
a backfill has stamped version 2 and retired rows, a reverted binary reports
those revisions' source sets as unreadable, so the revert is then not safe.

Limits: as with version 1, version 2 is honoured only for a revision with a
computer id. A backfill must not retire rows of owner-level revisions.
