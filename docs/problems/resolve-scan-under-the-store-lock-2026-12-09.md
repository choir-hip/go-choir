# A report that answers an ask scans up to 10,000 records under the store lock (2026-12-09)

Standing: governing | kind: exists | settled-by: a report's resolve looked up by its target id through a marked derived index, with no record scan under `trajectoryMu`

## Problem

`mechanicalResolveForReport` reads up to 10,000 commitment records to find
whether the ask a report answers already has a resolve. It runs while the
store-wide trajectory lock is held, so every other writer waits for it.

## Evidence

- `internal/store/lifecycle_commit_act.go:138-196`: for a report that links to
  an open precommit, the first such link triggers
  `ListCommitmentRecords(ctx, owner, computer, "", 10000)` (line 164) and a
  linear pass with `commitmentRecordResolvesTarget` (lines 217-228). Its own
  comment (lines 150-152) puts the list at about a second on a busy computer.
- The caller holds `trajectoryMu` for the whole transition
  (`CommitLifecycleAct`, and `CommitInboxRecords` at `internal/store/inbox.go`
  around line 737 for the inbox path). Found by the paper redesign's cost pass
  (scratchpad COST.md, FIX 7).
- Why no existing query serves it (read in the lane, base 081f8fadc):
  - A resolve names its target by `parent_id` or by any element of
    `related_ids` (`commitmentRecordLinks`, `internal/types/commitment.go:333-335`).
    `related_ids` is an array. `ListCommitmentRecordsByBodyOfComputer` and
    `ListCommitmentRecordsBySubjectRef` (`internal/store/commitment.go:128,200`)
    match a scalar JSON path by equality, so they cannot match an element, and
    they are themselves a `json_extract` scan of the owner's kind
    (`internal/objectgraph/sql_store.go` `ownerBodySinceSQL`).
  - `og_key_index` is one row per object per family:
    `PRIMARY KEY (canonical_id, key_name)` (`internal/objectgraph/derived_keys.go:72-81`).
    A record with several links needs several rows. The derive expression, the
    validator, the read tripwire and the marks all assume one value per object.
  - Commitment records write no `og_edges` (`AppendCommitmentRecord`,
    `internal/store/commitment.go:26-62`).
  - A lookup by derivable record id covers only the mechanical resolve
    (`<report>:resolve:answered`) and the rule resolves; other resolves have
    arbitrary ids.

## Belief

The fix is an indexed lookup by target id, which needs a multi-valued derived
side table. It is not a change to this function alone. It lands in the paper
redesign's Phase 1, ST5, with the other multi-valued side tables, so one
mechanism builds them: `og_commitment_links(target_id, canonical_id, owner_id)`,
filled in the same transaction as the commitment-record write (from `parent_id`
and each `related_ids` element of a resolve-kind record), dropped with the
record, rebuilt from `og_objects` by the reindex path, marked, and read only
while its mark is trusted. While the family is unmarked the code falls back to
today's scan; that is a correctness guard, not a switch. Class red (a new
derived structure on the tape path). Until then the scan stays.

## Remaining error

- **The cap.** Today's scan sees only the newest 10,000 records. In a store
  over 10,000 records, a resolve older than that window is missed and the
  report gets a second mechanical resolve for an ask already resolved. The
  indexed lookup has no cap and will find those links. That is a correction,
  not a regression, and the ST5 change entry and tests must say so: identical
  results below the cap, one case above it where the new lookup finds a link
  the old scan missed.
- The size of the stall is one comment's estimate ("about a second"), not a
  measurement from a trace.
- Whether existing rows need a backfill at deploy is open; the reindex path is
  the expected answer and ST5 checks it.
