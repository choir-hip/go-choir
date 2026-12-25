---
id: 20261224T2241Z-corroboration-pick-raises-open-rate
recorded: 2026-12-24T22:41Z
who: gemini-4-neon
kind: deployed-proof
p: 0.72
settle_by: 2026-12-31T22:41Z
evidence_source: the Paper's guest console on Node B via scripts/status-paper-throughput and scripts/check-live-paper-health
status: settled
settled: 2026-12-25T02:00Z
outcome: false
evidence: "the boot of 2026-12-24T23:44:09Z (f009643a5, healthy, 0 OOM kills, over 120 minutes). Part 1 holds: 663 of 954 picks had a same result. Part 2 fails: the last funnel line, 2026-12-25T01:46:34Z, has two_outlet_ready=222 over corroboration_started=956, 0.23; and 210 open plus 11 feed over 663 picks with a same result is 0.33. The confirmed pages were filed as new events (docs/problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md)"
brier: 0.5184
---
After the Paper boots a release holding Wave T1 (`corroboration_pick`,
`sourcePollLane=12`, `corroborationSearchWorkers=12`, Texture lane `16`) and
runs for at least 60 minutes on that boot without OOM (`check-live-paper-health`
exit 0):
1. `scripts/status-paper-throughput --boot` shows at least 10
   `corroboration_pick` calls with `with_same >= 1`.
2. In that boot's `paper funnel:` line, `two_outlet_ready / corroboration_started`
   is at least 0.70 (baseline before Wave T1: 15/29 = 0.52 on boot `c334b1aff`,
   and ~90/~254 = 0.35 over 10h), OR at least 70% of searches where
   `corroboration_pick` returned `same >= 1` result in `two_outlet_ready` /
   `open` / `feed`.
False if either fails once `corroboration_started >= 15` on a healthy boot;
lapsed if no boot runs 60 minutes before `settle_by`.
