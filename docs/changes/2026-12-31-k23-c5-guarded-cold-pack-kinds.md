---
date: 2026-12-31
title: Guard historical command, revision, run and management task exports
class: red
---
Standing: built | kind: happened | settled-by: local regression tests, Paper proof pending

Failure list before implementation

- Age alone retires open tasks, unresolved runs or commands needed by live work.
- A missing or malformed reference hides a head, parent, wake or command pin.
- A head-only walk loses notebook ancestry. Ignoring commitments or legacy
  receipt events can retire revisions still needed by newsroom reads or replay.
- A run disappears from active, worker, latest-agent or trajectory reads.
- Retired rows leave keys, stale story indexes or different replay witnesses.
- Short CLI cutoffs bypass the retry and run memory windows.

Why: Historical revisions, commands, runs and tasks consume hot storage
after their work ends. Live readers still need selected rows.

Replaced: The ten-kind allowlist excluded all four kinds unconditionally.

What: Guest export now reads references and candidates in one
read-only SQLite transaction per invocation, scoped by computer and owner.
The CLI requires 14 days for closed management tasks and revisions, and
30 days for commands and terminal runs. Malformed protecting rows or
disagreement with indexed identities stop export.

Export and retire eligible lifecycle commands first. Active runs, open
engineering assignments and their report references keep receipts hot.
Use a fresh export for `choir.texture_revision` after retiring commands.
Seven classes of revision references stay hot.

1. Document heads.
2. Terminal trajectory heads.
3. Immediate parents of both kinds of head.
4. Every ancestor of a notebook head through the root, including legacy
   “My edition” documents.
5. Actor wakes of kind `owner_revision`.
6. Surviving `choir.commitment_record` rows’ `subject_refs["revision_id"]`
   and revision IDs in beat and front decision entries.
7. Surviving `choir.lifecycle_command` rows’ `stored_result` references.
   Legacy commands without a stored result pin revisions through
   `result_event_refs` → `choir.lifecycle_event.artifact_refs`.

Malformed protecting records, missing or cyclic notebook ancestry and
unresolved legacy result events abort export. After a command retires
beyond the 30-day floor, an otherwise unpinned revision can move to S3
`choir-cold`. This intentionally reduces visible history. In
`internal/textureowner/texture_observation.go`, a missing archived revision
skips the historical `version` observation without returning an error.
`CountObjectsByEdgeTo` counts surviving revisions. The retained head
preserves the maximum version.

Run retention covers active agents,
worker sources, the two latest updates per agent and trajectory and the
latest activation by creation time. Retiring revisions invalidates story
caches. The existing projector drops derived keys and checks for orphans.

Proof: Local tests cover eligibility, CLI boundaries, command retirement releasing
a revision, tape replay, derived keys, offline restoration, story generations
and lifecycle snapshot assembly. Live disk savings and health remain open
under claim 20261231T0620Z-k23-c5-guarded-cold-pack-kinds.

Undo: The guards describe the export snapshot. Apply compares version and hash
of the retired rows only. Avoid stale plans if references change. Revert
before retirement to withdraw eligibility. After retirement retain a reader
that understands the tape and rehydrate verified packs into an offline
target before rolling back. A revert alone cannot restore deleted rows.
