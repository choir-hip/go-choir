---
date: 2026-12-27
title: Offline sealed store measurement, lifecycle baseline and reader inventory
class: yellow
---
What: Added `internal/storeoffline` and `cmd/choir-store-measure` (with `storetables.ReadComplete`) for an isolated sealed SQLite copy: read-only immutable single-transaction reading, sidecar/symlink/changed-file/head-mismatch/incomplete refusals, exact page and byte reconciliation of tables/indexes/overflow/freelist/other, and distinct logical payload estimates per table/object kind/event kind/run-memory kind without row content. Added nonruntime `internal/storagelifecycle` plus generated [`docs/evidence/storage-lifecycle-baseline-2026-12-27.json`](../evidence/storage-lifecycle-baseline-2026-12-27.json) derived from `objectgraph.DefaultRegistry`, first-party app desk manifests, `types/event_retention.go` and `objectgraph.DerivedKeyFamilies`, with a declaration gate for new/changed kinds; added read-only derivation helpers `objectgraph.DerivedKeyFamilies` and `appdesk.FirstPartyDesks` with no behavior change. Documented the reader inventory (first concrete reader: run events API), a K23 sealed-copy adoption path, the remaining redesign, and recorded claim `20261227T1520Z-paper-offline-sealed-measurement-attribution`; added qualified problem record.
Why: Store measurement lacked an exact offline sealed-copy reading (live readings are partial or unsnapshotted) and new kinds had no lifecycle declaration gate; step 0 of the storage redesign must measure before migrating and existing unclassified kinds must retain.
Proof: The frozen inventory gate accepts declared additions with explicit empty query keys and refuses omitted keys. Local synthetic-fixture tests in `internal/storeoffline`, `cmd/choir-store-measure` and `internal/storagelifecycle` pass (complete fixture with overflow/freelist/WAL-header copy, unchanged input hash, no content leak, bad sidecars/missing/ambiguous heads/cancelled/incomplete refusal, baseline/gate bad-missing-no-op cases); not proved on the Paper and no live store was read. The new claim remains open for a future isolated sealed-copy report.
Replaced: Nothing runtime; existing `storetables` live behavior, runtime APIs, tape, evidence, package authority and retention are unchanged. Extends the deferred measurement/reader work in `docs/design/retention-as-tape-operations-2026-12-08.md` and K23 SD.
Undo: Revert this change; the diagnostic, baseline/gate and docs are additive and no runtime path calls them.

December 28 integration check. Uncached tests passed in cmd/choir-store-measure, internal/storeoffline, internal/storagelifecycle, internal/storetables, internal/appdesk and internal/objectgraph. The CLI fixture also verifies that a wrong expected SHA-256 leaves no output file. No production copy was opened.

### Recheck physical accounting on import (orange)

ValidateReport now rebuilds the physical breakdown and per-table totals
from the recorded trees and snapshot file size. It used to trust the
reported sums even when their components disagreed. Seven independently
rehashed contradictions passed the old checks and are refused now.
Uncached storetables, storeoffline and choir-store-measure tests passed.
No live data was read, and internal agreement does not authenticate a
snapshot. Revert this change to restore the previous validator.

Follow-up review identified that a negative leaf count could cancel an
internal page in the same tree. This failed in a rehashed fixture. Charge
each count against remaining pages before adding or multiplying and reject
invalid byte usage. Both negative and oversized fixtures and all three
uncached packages passed. No format change.
