---
date: 2026-12-29
title: K23 S0 offline measurement validation and K27 S0 reader inventory reconciliation
class: yellow
---
What: Added internal consistency validation in `internal/storeoffline/validate.go` (snapshot/bounds, physical tree metadata, logical coverage/denominator partition, `Logical.Objects`/`Logical.Events` kind-to-table parity, `Logical.RunMemory` rollup-to-table parity), deterministic `EvaluateClaimAttribution` for claim `20261227T1520Z-paper-offline-sealed-measurement-attribution`, and `--verify` mode in `cmd/choir-store-measure`. Reconciled the K27 S0 editorial reader/lifecycle inventory in `docs/evidence/storage-lifecycle-inventory-2026-12-27.json` (28 entries across all 7 categories, checked against `Derive()` in `internal/storagelifecycle/inventory_test.go`, all keeping `retention: retain`) and recorded the read-only isolated sealed Paper copy search, exact remaining gaps, and complete hot-store reader audit in `docs/evidence/k23-s0-offline-measurement-and-k27-reader-inventory-2026-12-29.md`.
Why: `ValidateReport` previously accepted re-hashed reports with contradicting logical tables, kind rollups, run-memory summaries, unknown tree types, or non-zero per-tree caps, and the K27 S0 reader inventory had 9 placeholder `unknown` entries while omitting 10 live hot-store readers and key registered editorial kinds (`choir.commitment_record`, `choir.world_event`, `choir.wm_*`, `choir.source_ref`, `choir.publication*`, `choir.story_index`).
Proof: Local uncached Go tests (`GOFLAGS=-mod=mod go test -count=1 ./internal/storeoffline ./cmd/choir-store-measure ./internal/storagelifecycle ./internal/storetables`) and local repo doc gates (`scripts/check-entries`, `scripts/check-doc-standing`, `scripts/check-goal-files`). Live sealed Paper measurement itself is not proved because no pre-existing materialized isolated `state.db` copy exists on the Mac, Node B, or Node A (5 encrypted snapshot roots exist on Node B, where 142 GiB free prevents materializing a ~95-100 GiB copy without breaching the 50-60 GiB host floor); claim `20261227T1520Z-paper-offline-sealed-measurement-attribution` remains open.
Replaced: Partial top-level-only validation in `internal/storeoffline.ValidateReport` and the 9-entry placeholder `unknown` inventory in `docs/evidence/storage-lifecycle-inventory-2026-12-27.json`.
Undo: Revert this commit; no runtime behavior, tape format, host state, or frozen baseline (`storage-lifecycle-baseline-2026-12-27.json`) is changed.

Integration with the recovered shared-content reader exposed an invalid
comparison between expanded bodies and stored references. Check only
inline bytes against the stored body table. Validate shared counts against
revision totals and the sharing marker. Refuse claim attribution when
the numerator includes expanded shared bodies and the denominator measures
stored columns. The shared fixture and invalid-summary probes passed with
the four uncached measurement packages. No production measurement yet.
