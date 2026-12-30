---
date: 2026-12-30
title: Stream Paper snapshot headers and retire verified orphan Texture source entities
class: red
---
Why: Paper's 17:47:16Z snapshot trace spent 80.238 seconds opening the
six-kind query and hit its deadline after 955,557 headers. The multi-kind
ordering can spill to a temporary B-tree. B2 leaves every entity because
a ref in any document can pin it.

Failure cases: SQLite sorts or scans after ANALYZE, duplicate kinds repeat
headers, filtering changes order or timing attribution, a cross-document
pin or malformed ref is missed, owner-level or ambiguous entities disappear,
an unmarked sibling loses a dependency, a stale plan deletes a new pin,
a missing or tombstoned origin authorizes deletion, a tombstoned or
body-scoped ref is ignored, a header-only change leaves stale keys,
replay changes the logical witness, or a restart repeats a spared page.

What: A filtered snapshot streams one indexed range per distinct
kind, or one unordered scope range for all kinds. It filters as rows arrive
and sorts the surviving headers by canonical ID before attaching bodies
inside the same read transaction. The query and iteration timers accumulate
across ranges.

Replaced: The ordered multi-kind IN query and indefinite retention of
every computer-scoped source entity after B2.

After B2, the maintenance wake visits pages of at most 256 entity IDs.
Two new families in the existing derived-key table index version pins and
revision dependencies. A versioned SQLite function decodes compressed bodies
during normal maintenance and bounded validation. This costs index space
and an initial backfill. The planner waits for validation. Missing, malformed
or inconsistent dependencies can spare a whole scope. V1 and unmarked
siblings block their document, including tombstoned rows visible to V1.
The origin must be live with a matching V2 key and marker. Ref scope comes
from the body when the header omits it. An undecodable owner-scoped ref
blocks that owner. Both families bind computer and tombstone to the body
hash so header-only changes trigger repair. The cursor beside the store is disposable
and wraps at the end.

Each recorded op names one scope and strictly increasing entity IDs.
Apply repeats the eligibility proof inside the write transaction, removes
the keys and objects together and relies on the existing body trigger.
Reconstruction validates missing families before that transaction.
The wake yields between pages and interleaves B2's bounded vacuum.

Proof: Local Go tests exercise empty and analyzed snapshot plans, complete
object parity, cross-document and legacy pins, malformed records, unmarked
siblings, V2 readers, restart progress and logical replay equality. Live
latency, eligible counts, net disk relief and writer hold time are unproved.

Undo: Revert before recording any new op. After recording, retain the
decoder and apply path for replay and revert the wake to stop new work.
Reverting code cannot restore removed rows. Recovery requires a compatible
restore from before retirement or reconstruction to the earlier tape head.
