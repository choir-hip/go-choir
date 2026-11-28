---
id: 20261128T2204Z-the-folder-is-listed-only-at-the-place
recorded: 2026-11-28T22:04Z
who: lead
kind: landing
p: 0.8
settle_by: 2026-11-29T10:00Z
evidence_source: scripts/land-queue --wait-staging list-place (exit code, CI, deployed commit), then Node B's access log for the next signed-in run of mobile/scripts/proof-real.sh: the count of GET /api/files/Imported%20documents
status: settled
settled: 2026-11-28T23:06Z
outcome: true
evidence: the lane landed on its first run (2f3de2ca8, CI green, staging served it); run 1128n of proof-real.sh on that commit, 22:20Z to 23:05Z, asked for the folder once by Node B access log (one 404), against 113 and 115; the imported drive passed its five checks, and the run printed PROOF OK with 29 drives
brier: 0.04
---
Lane `list-place` lands on its first run, and in the next signed-in proof run the app asks the server for the imported documents folder fewer than 25 times (it asked 113 and 115 in the last two runs), with the "imported" drive still passing. The earlier claim of this kind (under 60 after fixing the search source) settled false at Brier 0.49 because the cause was guessed from code; this one rests on the contract line that asks the list with the page on top, read after the count. It fails if a third asker exists (the search source's first read per launch is expected: the proof launches the app a few dozen times, and each signed-in launch that indexes may list once).
