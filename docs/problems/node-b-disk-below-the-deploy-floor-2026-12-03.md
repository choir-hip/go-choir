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

## Belief

Nothing is leaking. The host is full of data the product keeps on purpose,
and the margin above the floor was 4 GiB before tonight; a new guest
release (3.3 GiB) and one hibernation snapshot (8 GiB) used it. The floor
did its job. This is the condition the multi-host work exists to end: the
other host has about 468 GiB free.

## Remaining error

- Not measured: how much of the 7 GiB tonight was the guest releases, the
  snapshot, and ordinary growth of the tape and captures.
- No reclaim was found that is both safe and not the owner's to decide.
  Candidates, none taken: lowering the floor (weakens a guard); deleting
  data of a computer (irreversible); moving cold platform artifacts to the
  other host (needs code that reads them from there).
- The lead named two computers "candidate machines" in reports on
  2026-12-02 from their VM ids; they are ordinary owner computers created
  in July, one of them always on.
