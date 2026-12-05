# The mover's defects on its first real moves (clustering assessment, 2026-12-05)

Standing: governing | kind: happened | settled-by: the drill named below run after each mover landing, and the paper's move

Required by the operating contract: three bugs in one subsystem in a week.
The cold move between hosts produced more than three on the day it first ran
on real hosts.

## Members

| defect | found by | status |
| --- | --- | --- |
| A move back to home asked for a credential naming the wrong host | the first move back (the drill computer) | fixed, `a7a8aa359` |
| The mover reused a boot epoch that home's always-on policy had consumed during the hold | the first always-on computer (the owner's) | fixed, `ef8d4c5df` |
| That fix's read was not forwarded by the adapter home's controller uses | the first move after its deploy | fixed, `6ffc7df68` |
| Every call to a site had two minutes, and a site hashes a whole image inside one call | reading, before the paper's move | fixed in this change |
| Home's always-on policy still tries a computer held for a move | the records of the owner's move | open; harmless since `ef8d4c5df` (five wasted boot epochs a move) |
| A start that hangs on a site blocks that computer's stop there | the owner's failed move | open; the way out is a restart of the site's controller, which re-adopts its guests |

## What they share

Each was a path whose first run was on a real host, and three of the first
four were first run by a computer that mattered.

1. **The fixtures are not production.** Tests gave the mover a manager that
   had the new method (production has an adapter in between) and a home with
   no background policy acting on the computer (production has one).
2. **The drill computer is the easiest computer.** It is small, on demand
   and idle. The owner's is always on; the paper's image is four times the
   size. Direction mattered too: only the move away had been run.
3. **Size was never varied.** At 32 GiB a hash takes about 92 s on these
   hosts (measured: two samples in 184.8 s), under the two-minute bound. At
   128 GiB it is about six minutes. No test and no drill would have shown it.

## What changes

- **A drill after every mover landing, before any computer that matters:**
  the drill account's computer there and back, checked through the public
  address on each side. It was run by hand today; it is the gate from now.
- **Compile-time wiring:** the manager interface now carries what the mover
  needs, so an adapter cannot lack it. The same rule for the next method.
- **Read for size before the paper:** every bound in the mover was read
  against a 128 GiB image for this record. The one that failed is fixed here.
  What remains is time, not correctness. The copy skips empty chunks, so
  its time follows the data in the image, not its size: 345 s for an image
  holding 4 GiB, 673 s and 735 s for one holding 24 GiB (about 35 MB/s of
  real data). The paper's image holds 82 GiB, so its copy is about 40
  minutes, and with two source hashes and the target's hash (about six
  minutes each) the paper would be down about an hour.
- **A tuning that did not work, kept as a lesson.** The chunk was raised
  from 4 to 32 MiB (`1f603fc85`) on the belief that the fixed cost per
  chunk set the copy's time. It did for empty chunks; for data it did not.
  The drill computer's copy went from about 700 s to 614 s and 659 s, and
  its image takes 20% more disk on the target, because its data is
  scattered and a 32 MiB stretch is rarely all empty. What limits the copy
  is the rate of real bytes, about 50 MiB/s, and why it is that (each chunk
  is hashed on both ends by processors without SHA instructions, then
  synced) has not been measured part by part. The paper's image is in
  9.7 million extents, so expect all 128 GiB to cross: about 40 minutes of
  copy and up to 128 GiB on Node A, an hour down in all. The next step is
  to measure the parts and to write empty blocks sparsely on the target,
  not another constant.
- **The two open members** stay open by choice: neither can lose data, both
  have a known way out, and the paper boots in 30 s (so a hung start is
  unlikely). They are fixed before a warm move is attempted.

## Remaining error

The drill computer still does not resemble the paper. A rehearsal with a
128 GiB image on the drill account would close that and costs about 45
minutes and 128 GiB on each host for its duration; it is not run unless the
owner asks.

## Related

- [The owner's computer could not start on the site](the-owners-computer-could-not-start-on-the-site-2026-12-05.md)
- [Home could not start a computer that came back](home-could-not-start-a-computer-that-came-back-2026-12-05.md)
