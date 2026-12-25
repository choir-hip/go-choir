---
date: 2026-12-25
title: the host database may keep 12 GB in memory instead of 4
class: orange
---
What: on Node B primary (`choirSite.isHome`), the PostgreSQL unit gets `MemoryHigh = "8G"` and `MemoryMax = "12G"`, from `MemoryMax = "4G"` with no `MemoryHigh`, and its comment says what the limit counts. Standby sites (`choirPostgres.onSite`, e.g. Node A) stay at `MemoryMax = "4G"` unchanged. On deploy, NixOS switch restarts `postgresql.service`, and systemd propagates restarts to units with `Requires=postgresql.service` including `go-choir-vmctl`, `go-choir-corpusd`, `go-choir-home-ingress`, `go-choir-checkpointd`, `go-choir-cold-tier`, `go-choir-postgresql-roles`, `go-choir-pgbackrest-stanza`, `postgresql-setup`, and `postgresql.target`; `vmctl` leaves running Firecracker guests attached (`KillMode=process`, `VMCTL_STOP_MANAGED_ON_EXIT=false`). This change lands in its own host-only deploy separate from guest-refresh trains so the DB restart does not coincide with an all-ring guest refresh.
Why: the limit counts the page cache, so 35 GB of databases had 4 GiB of it: 106 TB were read again since 2026-12-09, 145 MB a second now, while 20 GiB of the host was free for cache (`docs/problems/postgres-page-cache-is-capped-at-4-gib-2026-12-25.md`).
Proof: not proved live. Claim `20261225T0329Z-postgres-reads-a-third-from-disk`.
Replaced: 4 GiB, set on 2026-10-30 as a bound on the server's memory "page cache excluded", which it did not exclude.
Undo: `git revert` the landing commit; the deploy restarts PostgreSQL and its `Requires=` dependents once more.
