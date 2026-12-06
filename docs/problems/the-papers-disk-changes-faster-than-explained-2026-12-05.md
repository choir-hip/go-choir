# The paper's disk changes faster than explained (2026-12-05)

Standing: governing | kind: exists | settled-by: a reading of what writes inside the paper's computer (which files, which process) that accounts for the changed blocks, or a second sample that does not repeat the first

## Problem

The paper's data image on Node B changes much more in ten minutes than its
visible work suggests. This sets the cost of moving it while it runs, and
it may bear on how fast the image grows.

## Evidence

Two read-only samples of the live image (128 GiB, about 82 GiB allocated)
on 2026-12-05, each read twice with the computer running:

- 23:33 to 23:44 UTC, one in ten 32 MiB pieces: 410 read, 97 empty, and
  209 of the 313 others differed after ten minutes.
- 23:47 to 23:57 UTC, one in 521 blocks of 64 KiB: 4,026 read, 1,494
  empty, and 155 of the 2,532 others differed after about nine and a half
  minutes: 6 percent.

Scaled to the allocated image, that is about 5 GiB of 64 KiB blocks touched
in ten minutes.

## Belief

The writes are small and scattered (few blocks, most large pieces), which
fits a database or a filesystem that rewrites metadata across the disk
more than it fits bulk data. Not verified: nothing inside the computer was
read. A sample taken over a minute compared with one taken ten minutes
later also counts blocks that changed and changed back as changed once,
and cannot tell one write from many.

## Remaining error

One sample of each size, on one evening, with no knowledge of what the
paper was doing. What writes is unknown. Whether the rate is steady is
unknown.

## Why it matters now

A move that copies the image while the computer runs must compare small
blocks: at 32 MiB two thirds of the image would be copied again, at 64 KiB
about 6 percent for each ten minutes the first copy takes.
