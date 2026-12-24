---
id: 20261224T2241Z-corroboration-pick-raises-open-rate
recorded: 2026-12-24T22:41Z
who: gemini-4-neon
kind: deployed-proof
p: 0.72
settle_by: 2026-12-31T22:41Z
evidence_source: the Paper's guest console on Node B via scripts/status-paper-throughput and scripts/check-live-paper-health
status: open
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
