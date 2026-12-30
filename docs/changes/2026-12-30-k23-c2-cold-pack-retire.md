---
date: 2026-12-30
title: K23 C2 records verified guest pack retirement on the tape
class: red
---
What: guest-packs-plan verifies a C1 manifest and pack and emits ordered
batches of up to 256 object identities. A trusted caller passes those batches
to RetireColdPackBatches. Each append compares scope, ID, version and hash in
the projection transaction, drops matching keys and objects, then attempts
bounded incremental vacuum. The command itself never changes the guest.

The v1 compare-and-swap checks canonical_id, object_kind, owner_id,
computer_id, version_id and content_hash. A changed version or hash spares
the row. A tombstone or supersession flag change alone does not.

Why: C1 leaves archived bytes on disk. Recording the comparison inputs lets
replay make the same decision without S3 or a clock. The tape records digest
claims. The caller must use verified plan output, since the guest cannot
authenticate arbitrary input from digest strings alone.

Proof: Uncached Nix Go 1.26.10 tests passed for computerevent, coldpack,
choir-cold-tier and the targeted store suite. Live and replayed object
witnesses matched for all five kinds. Before the fix, a warm WorldMachine
snapshot retained all three retired rows in each relation test. After scope
invalidation, the first read after choir.wm_backing or choir.wm_citation
retirement matched fresh replay. Tests also verified that changed versions
and hashes survived, repeated retirement was idempotent, derived keys were
removed, and a fake S3 round trip restored objects, keys and the witness
losslessly on an offline copy. Live disk savings and staging replay remain
unproved.

Replaced: C1 export and offline rehydration remain unchanged. No scheduler
or live retirement policy is introduced.

Undo: Revert before first use. After an append, stop new submissions and keep
the decoder and projector for historical replay. Retain the archive pair and
rehydrate an offline copy for recovery. Reverting code cannot restore rows.
