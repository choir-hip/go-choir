---
id: 20261128T2044Z-the-folder-is-listed-a-handful-of-times-in-a-proof-run
recorded: 2026-11-28T20:44Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-11-29T08:00Z
evidence_source: scripts/land-queue --wait-staging files-two (exit code, CI, deployed commit), then Node B's access log for the next signed-in run of mobile/scripts/proof-real.sh: the count of GET /api/files/Imported%20documents
status: settled
settled: 2026-11-28T22:04Z
outcome: false
evidence: the lane landed on its first run (03d285d94, CI green, staging served it), but run 1128m on that commit asked for the folder 115 times by Node B access log (113 answers of 404, 2 of 200), against 113 before; the count did not move. The cause was the page resource asked on every page change, not the index passes: the diagnosis was made from code and no trace was read
brier: 0.49
---
Lane `files-two` lands on its first run of the queue, and in the next signed-in proof run (about 75 minutes, 29 drives, many launches) the app asks the server for the imported documents folder fewer than 60 times, where run 1128k asked 113 times. Each launch and each sign-in is a first read and the proof makes dozens of them, so the count will not be near zero; under 60 says the per-pass listing is gone. It fails if something other than the source lists the folder, or if passes were never the main cause.
