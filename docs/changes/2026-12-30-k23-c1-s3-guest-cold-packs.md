---
date: 2026-12-30
title: K23 C1 verified guest object packs for sealed snapshots
class: orange
---
What: Archive aged guest objects and restore them to an initialized offline copy.
The guest-packs command streams a sealed database by owner and canonical ID.
Its default is 30 days and 5,000 objects, with a 96 MiB logical frame ceiling.
It publishes each manifest after verified S3 read-back. Rehydrate-guest-packs
checks one SHA or lists the manifests under one computer and kind. It restores
one transaction per pack and refuses conflicting rows. No guest rows retire.
The existing objectgraph schema check runs on a read-only connection to
activate derived key maintenance. Missing schema cannot be installed.

Why: The host cold tier cannot offload historical guest SQLite objects.
C1 tests recoverability before any future retirement decision.

Proof: Local Nix Go 1.26.10 tests use signed fake S3 requests and compare
the guest logical object witness and schema version. Two repetitive fixture
records took 353 compressed bytes for 5,049 framed bytes. Paper compression,
space recovery and real S3 remain unproved. The original failure list follows.

- Refuse control kinds, unsafe keys, mixed scope, bad IDs, invalid JSON,
  missing bodies, wrong content hashes and duplicate IDs.
- Detect changed manifests, truncated or oversized frames, corrupt remote
  objects and partial uploads. Never publish before pack read-back.
- Keep exports read-only, age and pack bounds stable, dry runs write-free
  and repeat uploads idempotent. Never expose credentials.
- Preserve body and metadata bytes, timestamps, version, supersession,
  tombstones and derived keys. Roll back a pack on conflict or witness mismatch.

Replaced: No existing tier changes. Guest objects previously had no pack path.

Undo: Revert the command and package. Keep archived pairs for recovery.
Discard a disposable restore target if needed. The source stays intact.
