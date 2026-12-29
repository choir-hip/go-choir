---
id: 20261229T1430Z-k23-synthetic-vfs
recorded: 2026-12-29T14:30Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T14:30Z
evidence_source: count of mismatching physical and logical readings in TestSealedVFS
status: settled
settled: 2026-12-29T14:34Z
outcome: true
evidence: TestSealedVFS matched both fixtures with zero differences and rejected all ten negative cases
brier: 0.0625
---
With the fixture removed after sealing, the pinned SQLite VFS will yield zero
physical or logical differences from the file baseline (excluding elapsed time)
with a one-chunk cache and reject missing, corrupt and changed input.

## Offline result and limits

Run `GOPROXY=off go test -count=1 -v ./internal/storeoffline -run 'TestSealedVFS|TestChunkViewLargeOffset'`.
The 421,888-byte fixture had 35 chunks and 14 trees (152 authenticated
opens). The 9,420,800-byte WAL-header fixture had three chunks at the 4 MiB
cut and 15 trees (13 opens). Content SHA-256 and all physical and logical
fields agreed after dropping per-tree elapsed time. The separate 100 GiB
addressing test reads across the last chunk boundary and EOF only.

The uncached storeoffline and choir-store-measure suites also passed with
the five Go files under those packages changed by 19e132de44 supplied via
a temporary Go overlay. The file baseline goes through Run and its report
validator. The VFS returns the measured sections only, without inventing a
filesystem stamp or certifying a report for a real root.

This test uses disposable synthetic ciphertext in memory. The view retains
one plaintext chunk, requests a 2 MiB SQLite page cache and uses memory for
temporary tables. Total RSS includes decompression, SQLite scratch, Go
allocations, metadata and rollups. No RSS or wall-time bound at Paper scale
has been proved. Two sequential verification passes surround quick_check,
dbstat and logical walks. Random misses can repeatedly open whole chunks.

A real reader would need authorized local access to a pinned record and
key, a bounded on-demand ciphertext source, and protection against pruning
for the duration. Reuse restore validation before operationalizing this
v2 state-only experiment. Partitions, tape replay, v1 witnesses and host
integration are outside the proof. Profile memory, I/O and swap in isolation
before considering home use. Preserve the 60 GiB alarm margin and refuse
any plaintext assembly fallback. No Paper measurement or attribution claim
is settled here.
