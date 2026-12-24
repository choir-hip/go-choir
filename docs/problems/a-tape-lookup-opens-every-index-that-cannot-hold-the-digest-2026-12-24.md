# A tape lookup opens every index that cannot hold the digest

Date: 2026-12-24. State: fix built, not deployed.

## Evidence

A 60 s CPU profile of corpusd on Node B from 09:17:03Z, on `70f48c9d3`, with the
sidecar parsing already gone: 129% of a core in all. `sealedSeg.read` took 49% of a
core, half of it opening and closing index files, and the garbage collector 45%.
The callers are mostly `HandleComputerEventPin`, which asks whether a new payload
is already on the tape. The Paper has 3,021 sealed indexes, 3.36 GB, about 75
million entries. A new payload is in none of them, so each pin opened all 3,021 and
read about 13 MB.

## Belief

Absence is the common answer and was the most expensive one. `openSealed` reads and
checks every entry of an index once, then kept only 256 counts of it.

## Remaining error

The directory listing still runs on every lookup (14% of a core): it reads about
6,200 names. Which share of the pins are misses was not measured.
