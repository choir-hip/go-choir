---
id: 20270101T0650Z-cold-snapshot-front-loop
recorded: 2027-01-01T06:50Z
who: orchestrator
kind: landing
p: 0.80
settle_by: 2027-01-02T06:50Z
evidence_source: live Paper pprof, scripts/check-live-paper-health, and gateway/console traces within 20 minutes of deploy
status: settled
settled: 2027-01-01T11:55Z
outcome: false
evidence: Routing progress within 5 minutes and 0 RegisterNewsroomStory/worldMachineFrameContext cold-snapshot stalls held on 32c5615405/894707c8fb03, but completed front:front runs on 894707c8fb03 (run 18883f92: 24 cells; next run: 18 cells) still exceeded the <=8 LLM calls/run threshold despite dropping from 40.5.
brier: 0.64
---
On the deployed revision containing the cold WM snapshot and Front single-cell
pagination fixes, Paper shows routing progress within 5 minutes of boot with
zero RegisterNewsroomStory or worldMachineFrameContext cold-snapshot stalls in
pprof, and completed Front runs average at most 8 LLM calls per run (down from
40.5 on 01968f1dd24b).
