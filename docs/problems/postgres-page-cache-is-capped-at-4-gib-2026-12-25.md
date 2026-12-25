# PostgreSQL re-reads its databases from disk all day because its cache is capped

Status: fixed in the change that adds this file; not proved live yet.

## Problem

`nix/postgresql.nix` gives the unit `MemoryMax = "4G"` with the comment "page
cache excluded". Cgroup v2 charges the page cache of the files a unit reads to
that unit, so the limit is on the cache too. 35 GB of databases have 4 GiB of
cache, whatever the host has free.

## Evidence (read only, Node B, 2026-12-25 03:20Z)

- `memory.max` 4,294,967,296; `memory.stat`: file 3,666 MB (includes shmem 570 MB; not additive), anon 46 MB, kernel 91 MB. `memory.events`: max 88,494,877 (times the limit was met since the unit started on 2026-12-09), no OOM.
- `workingset_refault_file`: 25.8 thousand million pages, 106 TB of cache that
  was dropped and needed again. Over 30 s now: 88 MB a second refaulted, 145 MB
  a second read from the disks. `io.stat` of the mirror: 93.7 TB read in 15
  days.
- The unit's own pressure: io 4 to 6% of the time, memory 1.4 to 2.2%, both
  "full" (every task of the unit waits). The host's io pressure (6 to 7%) and
  memory pressure (1.7%) are about the same size.
- The host: 31 GiB, 21.5 GiB available, nearly all of it file cache.

## Belief and remaining error

Scans of `og_objects` and `og_edges` (14.5 GB with indexes) and of the vector
tables evict each other every minute. The fix sets `MemoryHigh = "8G"` and
`MemoryMax = "12G"` on Node B primary (`choirSite.isHome`) while leaving standby
sites (`choirPostgres.onSite`, including Node A's shared 31 GiB host) unchanged
at `MemoryMax = "4G"`. With room for the graph database's hot part, the scans
that remain are from memory, and `MemoryHigh = "8G"` starts reclaiming
PostgreSQL's cache before competing with guests or hitting vmctl's admission
floor. Reducing the scans is the other half, and is the vector worker's change
of the same day.

Not known: how much of the refaulting is the control database, and how much
the guests' disk images lose when PostgreSQL holds more. The kernel divides
reclaim by use, and `MemAvailable`, which admits guests, counts cache either
way. `shared_buffers` (512 MB), `effective_cache_size` (4 GB),
`random_page_cost` (4) and `effective_io_concurrency` (1) are still the
defaults or near them on NVMe disks; they change plans, so they are measured
one at a time after this.
