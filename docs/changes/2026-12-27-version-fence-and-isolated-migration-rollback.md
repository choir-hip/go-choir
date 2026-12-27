---
date: 2026-12-27
title: Version fences and isolated migration with exact rollback
class: orange
---
What: Added `internal/versionfence` to refuse unknown kind markers, unknown schemas, markers newer than the reader, store floors above the reader epoch, and restores that omit exact snapshot identity/head or name another head/computer. Added `internal/isolatedmigration` to copy a sealed production-schema store into a fresh workspace, migrate only the working copy, verify the source untouched by hash and logical table fingerprint, record before/after evidence, and roll back to exact original bytes and fingerprint while keeping the pristine original and moving sidecars into evidence instead of deleting them.
Why: Older binaries currently misread newer markers as empty and restores lack an exact snapshot/head fence; migration must be isolated, repeatable and exactly reversible before any production cutover.
Proof: Local `go test ./internal/versionfence ./internal/isolatedmigration` passes unknown/future marker and floor refusal, missing/inexact restore refusal, applied and failed migration, unchanged source/original proof, exact-byte/fingerprint rollback, corrupt-backup refusal leaving working untouched, and symlink/sidecar input refusal. Fence is not wired into store open/boot or restore; migration tests use a production-schema fixture copy; not deployed and no Paper data read.
Replaced: Nothing runtime; additive packages; no production activation or irreversible cutover.
Undo: Revert the commit; packages are additive and unwired.
