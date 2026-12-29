---
id: 20261229T1439Z-k23-pinned-source
recorded: 2026-12-29T14:39Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T14:39Z
evidence_source: mismatch and refusal counts from TestSealedVFS and authenticated source I/O counts
status: settled
settled: 2026-12-29T14:45Z
outcome: true
evidence: TestSealedVFS matched both reports and refused 20 bad inputs or interruptions. TestSourceAccess opened 16 chunks in one 64 MiB sweep.
brier: 0.0625
---
A pinned directory of synthetic ciphertext will yield zero physical or
logical differences from both reference fixtures, reject changes, incomplete
inputs and sidecars without a report, and read each 4 MiB chunk once in a
single sequential sweep with a one-chunk plaintext cache.

Red boundary. Share restore record and version checks without changing install,
replay, key handling or selection. The conjecture changes from in-memory
feasibility to a bounded on-demand source. Synthetic evidence only. No
doctrine change, activation, host access or new trust authority. Revert the
patch to roll back. Independent review remains required before landing.

## What the offline proof establishes

Base `e33c2c479bd026f77d61f2a51260db1a15724361`. A synthetic producer
streams the original SQLite fixture into a dedicated directory as encrypted
members and deletes the reference database before the VFS opens. No
plaintext restore, host CAS path, credential acquisition or output file
exists in this reader. It pins the read-only directory descriptor, identity
and exact membership plus metadata for each file. A separately supplied
record SHA-256 and event/computer identity bind the authenticated manifest.
Changes fail closed. Both full sweeps authenticate every digest and compare
the page digest and content SHA-256. Cache misses authenticate again.

The VFS uses one transaction with the restore marker reader and registry,
captured floor, exact head, quick_check, dbstat and logical scans. A
test-only schema binds the encrypted record digest as snapshot ID. No
file stamp is serialized. The common report verifier takes the authenticated
file length. The ordinary CLI still requires its file schema. Only a complete
canonical JSON report which passes verification and final source checks
is returned. Tests also refuse truncated JSON, a wrong pin and five
rehashed contradictions on each fixture.

The first comparison falsely flagged both fixtures because one tree list
retained the internal Go traversal flag `keyed` after the other had passed
through JSON. Both reports now round-trip through their respective decoders.
All physical and logical fields agree after removing tree elapsed times.
The 421,888-byte fixture covers 16 trees, the 9,428,992-byte WAL-header
fixture 17. The separate 100 GiB boundary test checks address arithmetic only.

## Local profile

One macOS run with synthetic ciphertext, warm filesystem cache, 4 MiB
cuts, a single plaintext chunk cache and a requested 2 MiB SQLite cache.
Amplification divides bytes returned by ciphertext file reads by useful
bytes. These counts exclude directory metadata and are not physical disk
counters. Report throughput uses state file length and includes both
verification passes and report validation. Peak RSS covers the entire test
process including fixture generation. The two I/O patterns share one process.

| Workload | Useful bytes | Ciphertext bytes | Chunk opens | Amplification | Useful MiB/s | Peak RSS MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Complete WAL-header report | 9,428,992 | 39,842,907 | 13 | 4.23× | 54.85 | 95.97 |
| Sequential sweep | 67,108,864 | 67,109,504 | 16 | 1.00× | 273.13 | 77.84 |
| 256 seeded uniform 4 KiB reads | 1,048,576 | 1,015,031,248 | 242 | 968.01× | 0.33 | 77.84 |

The random reads missed on 242 of 256 requests. Each miss fetches and
authenticates a full cut. This explains the measured amplification.
A preliminary strided run missed all 256 times (1,024.01×). Throughput
varied with load, including 12.54 MiB/s for an earlier WAL run. Neither
timings nor RSS are bounds for a 95–100 GiB store.

```sh
export GOPROXY=off
go test -count=1 ./internal/snapshot ./internal/versionfence
go test -count=1 ./internal/storeoffline ./cmd/choir-store-measure
d=$(mktemp -d)
go test -c -o "$d/measure.test" ./internal/storeoffline
/usr/bin/time -l "$d/measure.test" -test.run '^TestSealedVFS$/^wal-4MiB$' -test.v
/usr/bin/time -l "$d/measure.test" -test.run '^TestSourceAccess$' -test.v
rm "$d/measure.test"
rmdir "$d"
```

## Remaining limits

Only standalone v2 state records are accepted. Partition-bearing records
are refused until all required members can be pinned and verified. The
mock producer owns the directory. Read-only permissions, descriptor pinning,
identity checks and digest verification detect changes but cannot grant a
production retention lease or prevent an external writer pruning a file.
Production would require a custodian-provided immutable view over existing
objects without staging another copy. No host free-space, swap, cold reads,
large-store scratch RAM, time budget or Paper attribution was measured.
Profile realistic locality and a bounded authenticated cache before any
operational proposal. Preserve the 60 GiB home alarm margin and never
fall back to assembling plaintext.
