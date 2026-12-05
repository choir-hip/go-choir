# The first computer moved between hosts, and what the move showed (2026-12-05)

Standing: governing | kind: happened | settled-by: the receipt of move 30eb79b04a5a on home (seen), and each residual below closed by a landing or a ruling

## What happened

At 10:24 UTC the drill account's computer finished a cold move from Node B
to Node A: stopped with its planned-restart marker, image hashed, copied over
the tunnel, hash checked on the site, started there, bound, completed. It
resumed with a tail of zero and appended to its tape through the relay. It
is the first computer to run on a host other than Node B.

Timings for a 32 GiB image holding about 13 GiB: checksum 181 s (Node B has
no SHA instructions), copy 637 s (about 54 MB/s averaged over the sparse
file), start 12 s. The computer was down 11 minutes.

It took three attempts and two landings. The two defects are recorded:
docs/problems/no-running-computer-could-be-held-for-a-move-2026-12-05.md and
docs/problems/the-site-guests-table-was-never-created-on-node-b-2026-12-05.md.
A third was found by reading before it could stop the move: the site's
controller ran with the manager's default of 20 seconds to a healthy guest
(home sets 90 minutes); the site's own configuration now sets home's values.

## Problems the move showed

1. **A person cannot reach a moved computer.** Home's proxy has a branch
   that forwards to a site; nothing configured it and nothing on a site
   received it. A moved computer does its own work and answers nobody's
   browser. Being built on `lane/edge-to-site`. No computer a person uses
   moves before it lands.
2. **Two of the guest's calls home are refused over the relay**, seen in the
   moved guest's console: the capsule memory report ("caller not bound",
   once, three seconds before the bind) and the effective release report
   ("service_restricted", every attempt). The second means home does not
   learn which release a computer on a site runs; whether a deploy's refresh
   or its skew refusal depends on that report is not yet read.
3. **The pause is long and mostly avoidable.** Three minutes hash the image
   on a host without SHA instructions and ten minutes copy 32 GiB of which
   19 are holes. For the paper (128 GiB image) the same path is about 45
   minutes down.
4. **The runbook names a file that does not exist.** It says the source
   keeps `data.img.superseded.json`; the code renames the image to
   `data.img.superseded-<epoch>`.
5. **The warmness class is not carried** to the site (read from code by the
   audit, not observed).

## Belief

The mover's logic held on first contact: every stop was safe, the abandon
worked once its table existed, and the receipt is complete. What failed was
everything around it that tests stood in for.

## Remaining error

- The way back (site to home) is being run now and is not yet seen.
- Nothing was tried under load: the drill computer was idle.
- A deploy of home while a computer lives on a site has not happened yet.
- The audit that found the timeouts read code only; its other findings are
  in the lead's scratch notes, not in the repository.
