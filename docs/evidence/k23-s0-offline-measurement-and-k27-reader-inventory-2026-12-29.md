# K23 S0 Offline Sealed Measurement Readiness & K27 S0 Reader Inventory Reconciliation (2026-12-29)

Base commit inspected: `origin/main` `7233599a9e`. Scope: yellow offline diagnostic validation, nonruntime K27 S0 lifecycle/reader inventory reconciliation, and read-only search for pre-existing isolated sealed Paper copies. Zero live guest queries, zero new production snapshots, zero writes to hosts, zero copying of private state out of authority, and zero edits to mission/campaign files or frozen baseline `docs/evidence/storage-lifecycle-baseline-2026-12-27.json`.

## 1. K23 S0 Isolated Sealed Paper Copy Search & Exact Remaining Gaps

### Read-only search performed (2026-12-29 ~14:10 UTC)

- **Local Mac (`/tmp`, `/var/tmp`, `~/.local/share/choir`, `~/Dev`):** No isolated sealed Paper `state.db` exists. `~/.local/share/choir/observations/` holds only public HTTP API JSON captures (`page0`, `related*.json`, `resolve*.json`).
- **Node B (`node-b`, read-only `ls`/`find`/`df` and `BEGIN READ ONLY` `control` metadata query):**
  - No materialized isolated sealed `state.db` copy exists under `/var/lib/go-choir-restore-drill` (Nov 28 backup drill logs only), `/var/lib/go-choir/s3-backup/staging/sqlite` (`auth.db` and `mail.db` only), `/var/lib/go-choir/store-compact/vm-1669020adcece51c2f5ff9b6df399ef5` (empty), `/tmp`, or `/var/tmp`.
  - `/var/lib/go-choir/vm-state/vm-1669020adcece51c2f5ff9b6df399ef5/data.img` (128 GiB sparse, ~100 GiB allocated) is the **live** Paper VM disk image and was not opened, queried, or copied.
  - Host disk on Node B: `/dev/md127` **476 GiB total, 320 GiB used, 142 GiB free (70% used)**.
- **Node A (`node-a`, read-only `ls`/`find`/`df`):**
  - No materialized isolated Paper `state.db` exists under `/var/lib/go-choir`, `/var/tmp`, or `/tmp`.
  - Host disk on Node A: `/dev/md126` **953 GiB total, 292 GiB used, 654 GiB free (31% used)**.

### Authorized sealed Paper snapshot roots present in host storage (encrypted chunks, not materialized)

Node B `control.computer_snapshot_roots` for Paper computer `computer-1355b83bced1613eb048ee28d66688a8` (encrypted 4 MiB chunks under `/var/lib/go-choir/platform-artifacts/sha256/file-cas-chunks/computer-1355b83bced1613eb048ee28d66688a8/`):

| Snapshot root (SHA-256) | `head_sequence` | Chunks | Created (UTC) |
| --- | ---: | ---: | --- |
| `832f1a2ebad44197d0cbe1087495a0846b97837958da9857a917556ab49e178d` | `19226563` | 22,653 | `2026-12-28 14:02:59` |
| `a9b0f4b1254057951e4f8f733f614a57eb1545a97492def6614dbc1bb2942995` | `19006823` | 22,402 | `2026-12-27 04:03:36` |
| `ab74854113548b00753fc346398bd058f012560d98161c74cb5230eec7dd77f6` | `18789373` | 23,447 | `2026-12-25 16:27:49` |
| `b9967287319106d909edc7bf72c327ba3778ea4bcb2ba3579a1a2a2c2731019b` | `18574784` | 24,349 | `2026-12-23 21:16:14` |
| `58e44a49184e776b10206d3e2997c0afcadaed81b6261e2d142492ac6047d18b` | `18194170` | 25,535 | `2026-12-18 17:40:48` |

Current tape head in `control.computer_event_heads`: `sequence = 19386117`, `canonical_event_head = f08ebc02ab31baf8888699b5198e5b25e1a94d96a2dfb96c436c49005c6d9df1` (`159,554` tail events past newest root).

### Exact remaining gaps preventing Paper measurement in this task

1. **No pre-existing materialized `state.db` copy:** All five sealed Paper snapshots exist only as encrypted chunk sets; decrypting and assembling one requires host writes and access to the Paper computer's escrowed snapshot key (both outside this worker's read-only authority).
2. **Node B free-space floor:** Node B has 142 GiB free against a 50 GiB deploy floor / 55 GiB storage flag / 60 GiB host alarm. Materializing a ~95–100 GiB plaintext `state.db` directly on Node B's root filesystem would drop free space to ~42–47 GiB and breach the safety floor.
3. **Cross-host authority boundary:** Node A has 654 GiB free, but copying encrypted Paper chunks and escrowed key material off Node B home onto Node A or the local Mac requires explicit operator/owner authorization and a host-side cleanup guarantee.
4. **No standalone offline chunk-materializer CLI:** `cmd/` has no standalone offline tool to decrypt and materialize a `computer_snapshot_roots` entry into an isolated `state.db` outside guest boot recovery (`internal/snapshot/snapshot.go`).
5. **Claim `20261227T1520Z-paper-offline-sealed-measurement-attribution` remains `open`** (settle-by `2027-01-10T00:00Z`). Once an operator-authorized isolated sealed copy is materialized (e.g. from root `832f1a2ebad44197...` at `head_sequence=19226563`, plus a second earlier root such as `a9b0f4b125405795...` at `19006823` for K27 S0's two-head growth check), run:

```sh
choir-store-measure \
  --db /path/to/isolated/state.db \
  --snapshot-id 832f1a2ebad44197d0cbe1087495a0846b97837958da9857a917556ab49e178d \
  --expected-computer computer-1355b83bced1613eb048ee28d66688a8 \
  --expected-head-sequence 19226563 \
  --out /path/to/paper-s0-19226563.json

choir-store-measure \
  --verify /path/to/paper-s0-19226563.json \
  --snapshot-id 832f1a2ebad44197d0cbe1087495a0846b97837958da9857a917556ab49e178d \
  --expected-computer computer-1355b83bced1613eb048ee28d66688a8 \
  --expected-head-sequence 19226563
```

## 2. Offline Measurement Validation Hardening

Before this change, `storeoffline.ValidateReport` checked the physical tree sum (after `a5f50d69fe` / `3402644df7`) and top-level denominator totals, but accepted re-hashed reports containing internal contradictions across snapshot/bounds metadata, tree metadata, logical coverage/denominator partitions, `Logical.Objects`/`Logical.Events` kind rollups, and `Logical.RunMemory`.

Implemented (tests first in `internal/storeoffline/validate_test.go` and `cmd/choir-store-measure/main_test.go`):

- `internal/storeoffline/validate.go` (called from `ValidateReport`):
  - Enforces non-empty/valid `Snapshot.ID`, `ComputerID`, `CanonicalEventHead`, `PerTreeCapMillis == 0`, `BatchRows > 0`, non-zero monotonic `StartedAt`/`FinishedAt`, and exact `ElapsedMillis`.
  - Enforces `AutoVacuum in {0,1,2}`, non-empty `Trees`, strict `Tree.Type in {"table","index"}`, `Name == Table` for table trees, `!Partial && Error == ""`, unique tree names, and presence of physical `"table"` trees for every table in `RequiredLogicalTables`.
  - Enforces `Coverage.ObjectsPaired`, `EventsPaired`, `RunMemoryTable`, complete `RequiredTables`, exact `PresentTables` / `ShadowTables` / `NonShadowTables` partitioning with zero overlap or duplicates, non-negative `Rows`/`PayloadBytes`, no `TableStat.Failure`, and requires all `RequiredLogicalTables` to remain in `NonShadowTables`.
  - Enforces exact internal and cross-table reconciliation for `Logical.Objects` (`og_objects`/`og_bodies`) and `Logical.Events` (`choir_events`/`choir_event_bodies`): valid/unique kind labels, non-negative counts/bytes, state-count and state-byte sums, `HeaderBytes + BodyBytes == LogicalPayloadBytes`, overflow-safe min/median/max/mean body bounds, `Total` equal to the exact sum/extrema of `Kinds`, `Total.Objects == table.Rows`, `Total.HeaderBytes == table.PayloadBytes`, `Total.BodyCount <= body_table.Rows`, and `Total.BodyBytes - SharedLogicalBytes <= body_table.PayloadBytes` (subtract only expanded shared object bytes, zero for inline bodies and events).
  - Enforces exact `Logical.RunMemory` reconciliation: valid kind/age labels, unique `(Kind, Age)` cells, `ByKind` and `ByAge` matching grouped cell sums, and totals matching `run_memory_entries` in `Logical.Tables`.
  - Adds `EvaluateClaimAttribution` and `CheckExpectedReport` for deterministic, overflow-safe evaluation of claim `20261227T1520Z-paper-offline-sealed-measurement-attribution` (strict integer `> 50%` test, never conflating logical payload with physical size).
- `cmd/choir-store-measure --verify <report.json>`: decodes and validates a filed report JSON, verifies optional `--snapshot-id` / `--expected-*` assertions, and emits the claim attribution JSON summary.

## 3. Reconciled Hot-Store History Reader Inventory (`origin/main` `7233599a9e`)

Comparing every non-test caller of `ListEvents*` and `ListRunMemoryEntries*` / `GetRunMemoryEntry` in `internal/` against `docs/design/storage-redesign-first-slice-2026-12-27.md` §3 found **10 previously unlisted non-test callers** and **2 factual drifts**:

### Drifts corrected against §3

1. **Carry cap is 7 days, not 30 days:** `internal/store/run_memory_retire.go` lowered `runMemoryCarryMaxAge` from 30 days to **7 days** on 2026-12-22 (K23 PD, `ae6e46e72`); §3 still listed `30 d`.
2. **`learning_record.go` reads `loop.progress` (a `RetentionRetired` event kind) via `ListEvents`:** §3 listed `learning_record.go` only under `ListRunEventsOfKind(model.served)`, omitting line 611 (`rt.store.ListEvents(ctx, runID, 1000)` scanning `loop.progress` for `provider_call_ms`).

### Complete non-test hot-store event & run-memory reader table

| Reader | Code location | Store method | Bound today | Status vs §3 |
| --- | --- | --- | --- | --- |
| Public run trace / events API | `internal/agentcore/api_run_events.go:73` | `ListEventsAfter` | default 200 / max 1000; any age | listed (first archive-read target) |
| Internal run events API | `internal/agentcore/api.go:473` | `ListEvents` | default 200 / max 1000; any age | **was missing** |
| Run acceptance synthesis | `internal/agentcore/run_acceptance.go:92` | `ListEventsByTrajectory` | newest 10,000 window, limit 3000; any age | listed |
| Texture workflow verifier | `internal/textureowner/texture_workflow_verifier.go:126` | `ListEventsByTrajectory` | newest 10,000 window, limit 2000; any age | listed |
| Learning run call telemetry | `internal/agentcore/learning_record.go:594,611` | `ListRunEventsOfKind(model.served)` + `ListEvents(1000)` | run lifetime; reads `loop.progress` (`RetentionRetired`) | **partial in §3 (`ListEvents` missing)** |
| Model / search provenance | `internal/agentcore/model_provenance.go:52,56` | `ListRunEventsOfKind(model.served, search.served)` | document/run lifetime; any age | listed |
| Search run summary | `internal/agentcore/search_run_summary.go:183` | `ListRunEventsOfKind(loop.started)` | any age | listed |
| Live WebSocket catch-up | `internal/agentcore/live_ws.go:79` | `ListEventsByOwnerAfter` | page 500; unread past `stream_seq`, any age | listed |
| Cost anomaly scan | `internal/agentcore/cost_anomaly.go:35` | `ListEventsByOwner` | newest 10,000 events (`costWatchEvents`); any age | **was missing** |
| Costs API | `internal/apihandler/costs.go:75` | `ListEventsByOwner` | newest limit; any age | listed |
| Texture owner events | `internal/textureowner/texture.go:1948` | `ListEventsByOwner` | newest limit; any age | listed |
| Run compaction ledger | `internal/agentcore/run_memory.go:647` | `ListEvents` | limit 500; any age | listed |
| Passivated conversation carry | `internal/agentcore/run_memory.go:179`, `texture_lifecycle_api.go:247` | `LatestActorRunMemoryEntries` -> `ListRunMemoryEntries` | **7 d** carry cap, 2 slots, older pinned by holder safety | **stale in §3 (`30 d` -> `7 d`)** |
| Run memory — live/resumed/management/research/shots | `agentcore/run_memory.go`, `rlm_reduce.go`, `management_controller.go`, `desk_shots.go`, `texture_frame.go`, `research_brief.go` | `ListRunMemoryEntries` | live / just-finished run | listed |
| Management task opening | `internal/agentcore/management_tasks.go:105` | `ListRunMemoryEntries` | live/opening run | **was missing** |
| Engineering assignment control binding | `internal/agentcore/tools_engineering_assignment.go:183` | `ListRunMemoryEntries` | parent run durable memory | **was missing** |
| Store lifecycle report control proof | `internal/store/lifecycle.go:4029` | `ListRunMemoryEntries` | non-terminal producer run (`SourceRunID`) | **was missing** |
| Texture cell-author replay receipt | `internal/textureowner/texture_cell_author.go:131` | `ListRunMemoryEntries` | current authoring run | **was missing** |
| Texture recovery tail check | `internal/textureowner/texture_controller.go:1523` | `ListRunMemoryEntries` | non-terminal `RecoveryRunID` | **was missing** |
| Agent run-memory point lookup tool | `internal/agentcore/tools_evidence.go:57` | `GetRunMemoryEntry` (`get_run_memory_entry`) | own run only; retired answers not-found | **was missing** |
| Agent inbox cursor (runtime + store backfill) | `internal/agentcore/rlm_reduce.go:624`, `internal/store/run_memory_inbox_cursor.go:233` | `ListRunMemoryEntriesForAgent(rlm_inbox_cursor)` | permanent (`KeepKinds`, never retired) | **store caller missing in §3** |
| Runtime observability | `internal/storecomposition`, `internal/storetables` | schema/dbstat/table scans | on request (capped) | listed |

## 4. Reconciled K27 S0 Editorial Lifecycle & Reader Inventory

Reconciled in [`docs/evidence/storage-lifecycle-inventory-2026-12-27.json`](storage-lifecycle-inventory-2026-12-27.json) and machine-checked against `storagelifecycle.Derive()` by `TestEditorialLifecycleInventoryRetainsUnknowns` in `internal/storagelifecycle/inventory_test.go`:

- Expanded from 9 placeholder entries (all `unknown` across privacy/restore/lookback/readers/dependencies) to **28 entries** covering all 7 K27 S0 categories (`trajectory`, `prediction`, `evidence_link`, `incident`, `revision`, `edition`, `supporting_claim`): **25 registered kinds** verified against derived custodian, physical store, registered schema and derived query keys, plus **3 explicitly unregistered K27 target kinds** (`choir.prediction`, `choir.incident`, `choir.edition`) verified absent from `Derive()`.
- **Every entry retains `retention: "retain"`** — zero retirement or deletion authority is claimed.
- **Precise remaining K27 S0 inventory gaps documented per kind:**
  1. Beat and front persistent trajectories (`K27 N1/N2`), `choir.prediction`, `choir.incident`, and `choir.edition` are modeled offline in `internal/newsroom` and `internal/editorial`, not registered in `objectgraph.DefaultRegistry()` (future registration will trigger `internal/storagelifecycle` declaration enforcement).
  2. World-machine kinds (`choir.wm_event`, `choir.wm_backing`, `choir.wm_citation`, `choir.wm_settlement`) are loaded in full into `worldmachine.SnapshotCache` without an age-bounded archive reader.
  3. Unbounded guest reads remain for `choir.texture_revision` (`ListTextureRevisionsByScopeOG` with `1<<30` / `100000`), `choir.texture_document` (`store/stories.go`), `choir.event_membership` (`EventMembershipOf`), `choir.agent_evidence` (`GetEvidence`), and `choir.commitment_record` (scans up to 20,000 rows without archive fallback).
  4. Several registered kinds (`choir.trajectory`, `choir.event`, `choir.source_ref`, `choir.source_entity`, `choir.source_schedule`, `choir.texture_revision`, `choir.texture_document`, `choir.publication`, `choir.publication_version`, `choir.event_projection`, `choir.event_claim`) have empty `Schema` strings in `objectgraph.DefaultRegistry()`; inventory names the Go struct while flagging the empty registry field as an unresolved dependency.
  5. Owner decision K27 D1 (whether private world state may change home) stays open; all guest-resident kinds remain `owner_scoped` / `restore: included` (`choir.story_index`: `rebuildable`) and host Store B kinds remain `restore: excluded` per `docs/computer-ontology.md`.
