---
date: 2026-12-31
title: Keep outstanding Research and Capture requests visible across turns
class: red
---
What: Subbeat Research and Capture conversation heads retain pending Cast IDs
and inbox sequences. Cells and Research briefs read the original records.
A Capture final names one measurement in ParentID and closes the round only
when the last measurement is answered. Capture keeps unread re-wakes and
never reclaims measurements solely because they were read. A turn that commits an answer can
wake remaining work once. A subbeat turn ending without an answer sends
each eligible caster a final system Report carrying the run state. A host
waiting on its own peer request or a late peer answer keeps its round.
A replay restores the answer only for the run whose final matches the
committed receipt. A restart park neither settles nor redispatches that
answer. Unanswered subbeat turns notify stranded legacy casters once. Crash enumeration and system
closure use the stored heads even when a legacy Cast cannot be recovered.

Why: [Three local reproductions](../problems/newsroom-inbox-accountability-2026-12-31.md)
lost the unanswered Cast behind the shared cursor. A new host request could
also reclaim a read Research assignment before its reply.

Proof: Local TestAccountableInbox and TestAccountableInboxClosure exercise
both Research reply orders, two Capture measurements, duplicate refusal,
record-fold agreement and interrupted work. TestAccountableInboxNonreply,
TestAccountableInboxPeerWait and TestInboxLegacyCrashMixedHeads cover
turn dispositions, peer waits and mixed legacy crash closure.
TestAccountableInbox also repeats the same cell after clearing answer
state and rejects reuse by another run. TestAccountableInboxRestart
exercises crash boot and marker-based passivation and reactivation.
TestAccountableInboxLegacyClosedCast checks one caster notification.
Staging delivery and restart are not proved.

Replaced: Blanket subbeat turn-end closure, idle read-based reclamation for
these desks, and first-final-wins settlement of grouped Capture assignments.
Legacy closed rounds stay closed. Old open heads recover from their records.

Undo: Drain outstanding Capture groups before reverting the change. Older
readers treat any final as closing the whole group. Preserve all records.

Before downgrade, stop new Capture assignments, let the current binary
finish the group, then quiesce writers. Run this read-only check on each
affected guest's consistent SQLite copy. Require only zeroes and one row
per expected Capture conversation. Missing rows, unreadable bodies and
query errors do not establish safety. Keep writes stopped until rollback.

Conversation heads of 512 bytes or more may be zstd-compressed in
`og_bodies.body` (magic `X'28B52FFD'`) when compression saves space.
The SQL below fails closed on these frames. `json_valid` cannot read them,
so `blocks_rollback = 1` even for a drained group. Decode the body on a
copy with `objectgraph.DecodeBody` and repeat the same checks on the JSON,
or drain with the current binary and verify a fresh copy. Never treat a
compressed row as proof of closure.

```sql
SELECT CASE WHEN json_valid(CAST(b.body AS TEXT)) THEN
  CASE WHEN json_type(CAST(b.body AS TEXT),'$.open') = 'false'
    AND json_extract(CAST(b.body AS TEXT),'$.conversation_id') =
        'conv:capture-host:capture|capture:capture'
    AND json_type(CAST(b.body AS TEXT),'$.pending_casts') IS NULL
    THEN 0 ELSE 1 END ELSE 1 END AS blocks_rollback
FROM og_objects o LEFT JOIN og_bodies b USING (obj_id)
WHERE o.object_kind = 'choir.conversation_head' AND o.tombstone = 0
  AND json_extract(o.metadata,'$.conversation_id') =
      'conv:capture-host:capture|capture:capture';
```
