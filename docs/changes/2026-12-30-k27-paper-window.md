---
date: 2026-12-30
title: Verify scheduled Paper evidence for K27
class: red
---
What: The offline freeze command reads an immutable artifacts root containing
the seven UTC daily files under `paper-observations/`. It projects the
measured clocks into `editions` and `backlog_samples` using the freeze
types. Each planned slot remains identifiable by its position in the
hourly or five-minute grid. The output contains an ordered digest of the
source record content hashes, each followed by a newline. The source
hash excludes finalization time. The output file is private (0600) and
an existing destination is never replaced.

```sh
go run ./cmd/choir-k27-freeze paper-window \
  --root "$COPY" --from "$UTC_MIDNIGHT" --computer "$COMPUTER" \
  --owners-sha256 "$OWNER_SET_DIGEST" --out "$NEW_OUTPUT"
```

Why: A daily sample count cannot detect a missing five-minute slot.
The host reader verifies content hashes and UTC placement. The offline
check requires a closed seven-day grid, the independently expected computer
and owner-set hash, consistent sample and interval clocks, observed editions
and exact nonnegative standalone queue observations. The ambiguous digest
of a null owner set is refused. Embedded edition backlogs provide no credit.
Standalone backlog records cannot carry edition IDs or interval starts.
The first interval starts within 60 seconds of the prior hourly slot, even
if the preceding day is outside the copy. Every subsequent interval starts
at the previous measured sample.

Replaced: Manual copying of host view fields for these two arrays. Existing
freeze and usage commands still accept separately supplied evidence. The
projection does not certify a holdout, source provenance, machine placement
continuity, guest clock accuracy, editorial quality or spend. It does not
authenticate a writer. Keep the immutable source copy under custodian control.

Proof: The CLI test first failed at unknown subcommand. Local uncached race
tests passed for the command and newsroomfreeze. A disposable PostgreSQL
fixture ran the host scheduler on a synthetic week with a day-four restart
and yielded 2,184 verified records. The CLI fixture tests missing, partial,
unavailable, damaged and mis-scoped observations, measured times, private
output and refusal to overwrite. The prior verifier accepted a first start
one nanosecond past the drift limit and both stray edition fields. The
regression suite now refuses all three and accepts exactly 60 seconds. No deployed week has been observed.

Red evidence change. The protected surfaces are host observation reads
and offline freeze input selection. There is no new host route, guest
authority, ranking rule or retention change. No heresy exception.

Undo: Revert the paper-window integration and discard its derived output.
The original daily files remain untouched.
