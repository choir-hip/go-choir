# Node B's free disk fell below the deploy floor and deploys stopped

Standing: governing | kind: happened | settled-by: a deploy to staging succeeding with the floor unchanged, or the owner's ruling on the floor

## Problem

At 02:10 UTC on 2026-12-03 the deploy of `e004e1f34` (the proxy's routing by
placement) was refused by the deploy's own disk preflight: Node B's root
filesystem had 59,806,212 KiB available after the reclaim steps and the
required headroom is 62,914,560 KiB (60 GiB). `origin/main` holds a commit
staging does not serve; staging stays on `15c30e8f6`. Every later deploy is
refused the same way until about 3 GiB more is free, and each deploy uses
space itself.

## Evidence

- Deploy job of main run 47015601031: "Deploy disk preflight failed: root
  filesystem still below required headroom (62914560 KiB)"; the nix
  retention deleted 0 store paths and the journal trim freed 0 B.
- Free space on `/` (btrfs, zstd): 64 GiB at 00:46 UTC (disk retention
  sweep), 60 GiB at 01:27 (nix retention), 57 GiB at 02:11. Three deploys
  ran in that time.
- What is on the disk: platform artifacts 235 GiB (tape segments 131,
  content store 53, capture bodies 50); computers' state 110 GiB (the
  paper's data image 75, one owner computer 17 including an 8 GiB memory
  snapshot written at 01:40, two computers created in July named
  `candidate-fleet-*` 9 and 3); PostgreSQL 49 GiB (control 30, graph 19);
  the nix store 37 GiB with two generations; guest releases 8 GiB (current
  and previous, as retention intends); the journal 1.7 GiB.
- Every retention unit ran tonight and ended clean. Nothing is held open
  after deletion (the 7.6 GiB `lsof +L1` shows is PostgreSQL shared memory,
  not disk).

- The same refusal is on record five times before
  (`pre-2026-12-16 archive `problems/node-b-deploy-disk-headroom-2026-10-04.md` (in git history)`,
  `docs/problems/node-b-deploy-refused-disk-headroom-2026-11-11.md`); the
  floor was 90 GiB in October and is 60 now.
- Growth, from the host's hourly growth meter, 02:00 UTC on 2026-12-02 to
  02:00 on 2026-12-03: free space fell 15.1 GiB. The nix store grew 6.6
  (three host deploys in the night; two generations are 21 GiB together and
  every root together holds 32), the paper's data image 2.6, the tape
  segments 2.0 (1.8 of it the paper's), the graph database 0.6, the control
  database 0.1; guest releases fell 1.1. About 3 GiB is not attributed. The
  disk alarm's readings fell steadily from 75 GiB at 04:30 to 68 at 18:30
  before the night's deploys began.

- Later the same night: free space returned to 64 GiB by 03:12 (the cause
  was not established) and the refused deploy passed on a rerun. The host's
  own retention jobs, run by hand, freed 10 GiB at 04:21. The escrow deploy
  was refused at 60 GiB and passed on a rerun at 61. The epoch fence
  (`ff7412d4e`) was refused twice at 06:00, with 55 GiB free: building a
  host release on Node B before the check takes about 5 GiB, and a refused
  deploy leaves that build in place, so each refusal makes the next one more
  likely. Main is ahead of staging by the fence until space is found.
- Guest releases hold 13 GiB in six directories (10 GiB on disk after
  sharing); retention reports current and previous and deletes none of the
  other four.

## Belief

Nothing is leaking. The host is full of data the product keeps on purpose,
and the margin above the floor was 4 GiB before tonight; a new guest
release (3.3 GiB) and one hibernation snapshot (8 GiB) used it. The floor
did its job. This is the condition the multi-host work exists to end: the
other host has about 468 GiB free.

## Remaining error

- Ordinary growth without deploys is about 5 to 7 GiB a day, most of it the
  paper. A floor lowered to 45 GiB would be reached again in two or three
  days; only moving computers off the host, or removing data, changes the
  slope. The other computers together hold about 30 GiB of disk here and
  the paper's computer 75.
- About 3 GiB of the day's fall is not attributed.
- No reclaim was found that is both safe and not the owner's to decide.
  Candidates, none taken: lowering the floor (weakens a guard); deleting
  data of a computer (irreversible); moving cold platform artifacts to the
  other host (needs code that reads them from there).
- The lead named two computers "candidate machines" in reports on
  2026-12-02 from their VM ids; they are ordinary owner computers created
  in July, one of them always on.

## 2026-12-03 14:20 UTC: what is safe to delete, measured

The owner said to find something safe to delete. Deleted: archived journals
(1.4 GiB), crash dumps (0.24 GiB), root's build caches (0.2 GiB). Free went
from 54.8 to 56.2 GiB. The floor is 60 GiB and the deploy's own build takes
about 5 GiB before the check, so a deploy needs about 65 GiB free: 9 GiB short.

Nothing else regenerable is large. Of 411 GiB used: tape segments 132 GiB
(108 GiB one computer), computer images 115 GiB (77 GiB one image), artifact
blobs 53 GiB, capture bodies 50 GiB, PostgreSQL 49 GiB, the nix store 31 GiB
after its collector ran, guest releases 9 GiB with retention at three. The
designed collectors (disk, nix, guest releases) all ran today. Left alone as
not mine and not known to be regenerable: about 1 GiB of October scratch in
root's home (a cutover's text dumps, a vector import's staging files).

Belief: no deletion that is safe by inspection clears the floor. The levers
that would are each a decision: lowering the floor, repacking the largest
tape, trimming unused blocks inside the largest image, or moving a computer
to Node A, which is the work the floor is blocking.

## 2026-12-03: the floor was lowered to 50 GiB

Owner ruling, verbatim: "Lower floor to 50gb". The deploy preflight's default is now 50 GiB, the guard is the live nix min-free plus 26 GiB (deploy 8, guest store compaction 14, margin 4), and the 10 GiB paper-regrowth term is dropped: regrowth is about 2.6 GiB a day and a deploy takes under an hour. The host disk alarm and forecast still warn at 60 GiB as an early line. This is a bridge until computers move to a second host. Condition for raising it back to 60: free space is above 100 GiB, or computers have moved off this host. Not proved on the host until the next deploy passes its preflight (docs/changes/2026-12-03-deploy-floor-50.md).

## 2026-12-05 06:40 UTC: under the 50 GiB floor

Free space is 46.0 GiB (`btrfs filesystem usage`: 2.3 GiB unallocated, data
90% used). The floor is 50 and a deploy's build takes about 5 before the
check, so a deploy needs about 55: 9 GiB short, and the host loses about
6 GiB a day (the paper's data image 2.8, its tape 1.9, capture bodies 1.0,
from the host's forecast). The home wiring that lets a computer move to
Node A is reviewed and waits in `lane/mh-stack-c2`; it cannot deploy.

Checked and ruled out today: the four hibernated computers' images hold no
freed blocks to return (each holds on the host no more than its filesystem
uses; `dumpe2fs -h` against `du`); the 21 small tape folders together are
0.6 GiB; the nix collector finds nothing dead; guest releases are at three;
the journal is 0.6 GiB. The nightly off-host backup stages about 27 GiB on
this disk at 02:40 UTC, so in about three days the backup will not fit
either.

The paper also refuses its own snapshot for lack of room inside its volume
(the-paper-refuses-its-snapshot-store-over-half-its-volume-2026-12-05.md).
No option found that needs neither a deploy, nor a deletion, nor a lower
guard. The lead did not lower the floor: the owner's ruling was 50.
