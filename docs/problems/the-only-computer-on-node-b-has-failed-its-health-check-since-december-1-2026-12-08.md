# The only computer placed on Node B has failed its health check since at least December 1 (2026-12-08)

Standing: governing | kind: happened | settled-by: the computer answers its health check, or a record says why it cannot and what was done

## Problem

The one computer placed on Node B is a primary interactive computer.
Home's vmctl has logged it as unhealthy about 80 to 100 times an hour
for the whole 12-hour window read on 2026-12-08. The journal shows the
same entries as far back as 2026-12-01T12:45Z. The lead saw it while
proving the service VM at 22:24Z.

## Evidence

- On 2026-12-08, from 10Z to 22Z, the vmctl journal logs "health check
  failed for VM vm-1669020a… / is unhealthy" 42 to 99 times an hour.
  The earliest such line in the journal is at 2026-12-01T12:45:34Z.
- Its ownership row says `kind: interactive`, `warmness_class: primary`,
  `state: active`, `last_active_at` 2026-12-08T07:51Z, epoch 13898. Its
  peak RSS is 8.5 GB and its settled RSS 8.54 GB.
- The guest memory ceiling line reads `ceiling_mib=1024 ... used_mib=7152`
  (at 10:15Z, 7525).
- A restart of home's vmctl at 22:22:54Z re-adopted it with "alive,
  health probe unanswered". It stayed unhealthy afterwards, as it was
  before.

## Belief

The guest is alive but does not answer `/health`. It may be stuck under
memory pressure, since it uses about seven times its ceiling. Nothing
restarts it because it is alive. None of this is confirmed.

## Remaining error

- Whose computer it is, and whether its user is affected, has not been
  checked.
- No guest-side log has been read.
- Whether the earlier journal shows when it began has not been read.
