# vmctl logs "platform computer refused" at every start (2026-12-05)

Standing: governing | kind: happened | settled-by: the cause read from the code and either the line gone or shown to be the designed first attempt of a retry

## Problem

Each time Node B's vmctl starts it logs "vmctl: universal wire platform
computer refused: vmctl: immutable ComputerVersion route has no matching
realized ownership". The name in the line is a retired one for the paper.
Nobody has established whether the paper's start is delayed by it, whether
a retry then succeeds silently, or whether the check is stale.

## Evidence

- Node B's journal, three days to 2026-12-05: the line 15 times, each two
  to twenty seconds after a vmctl start (for example 2026-12-03 15:31:51,
  15:53:02, 16:04:49, 16:38:14 and 17:45:25 UTC, each after a deploy
  restarted vmctl). None since the last start.
- The line comes from `cmd/vmctl/main.go:1082`; line 1100 is a separate
  "refused for now, retrying" form, which was not seen.
- The paper was running and appending after each of those starts (checked
  after the deploys of 2026-12-03).

## Belief

Probably the first attempt runs before the paper's ownership is realized
after a restart, and the computer is then brought up by another path. That
is a guess from timing, not read from the code.

## Remaining error

- The code path at `main.go:1070-1100` has not been read to say which
  branch logs without retrying and what brings the paper up afterwards.
- The log line uses a retired name.
