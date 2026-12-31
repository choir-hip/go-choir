---
id: 20261230T2225Z-k23-c2-cold-pack-retire
recorded: 2026-12-30T22:25Z
who: codex
kind: landing
p: 0.74
settle_by: 2027-01-02T22:25Z
evidence_source: GitHub Actions required jobs on the integrated Train 6 commit including the guest security epoch update
status: settled
settled: 2026-12-31T04:55Z
outcome: false
evidence: The first integrated Train 6 CI run failed check-guest-floor-paths because internal/computerevent/cold_pack_retire.go imported internal/objectgraph; required delta fix 848ac0e1b1 before passing CI.
brier: 0.5476
---
The first integrated Train 6 CI run containing K23 C2 will pass all required
jobs, including the store replay and maintenance tests. Cite the run URL and
commit when settling. This does not predict live disk recovery.
