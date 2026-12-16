---
date: 2026-12-16
title: PostgreSQL replication check isolates psql stderr from query stdout
class: orange
---
What: Updated `q()` in `scripts/choir-pg-replication-check` to redirect `psql` stderr to a per-run temp file (cleaned on `EXIT`) instead of merging `2>&1` into `$ans`, surfacing stderr in the diagnostic only when `psql` exits non-zero. Added regression coverage in `scripts/test-choir-pg-replication.sh`.
Why: On `node-a` (standby on glibc 2.42 replicating from `node-b` on glibc 2.44), PostgreSQL emits a non-fatal `WARNING: database "postgres" has a collation version mismatch` on stderr for every `psql` connection. Merging `2>&1` into `$ans` corrupted `SELECT pg_is_in_recovery()` from `t` into `WARNING: ...\nt`, causing `go-choir-pg-replication-check.service` to fail and rolling back `choir-follow-home` switches on `node-a` (blocking `matrix-tuwunel` activation).
Proof: `env -u BASH_ENV bash scripts/test-choir-pg-replication.sh` (failed on the new stderr-warning test before the fix, passed 141/141 after); live `choir-follow-home` activation on `node-a` pending deploy.
Replaced: `o="$($psqlcmd -c "$1" 2>&1)"` in `scripts/choir-pg-replication-check`.
Undo: revert.
