---
id: 20261231T0130Z-cached-resolve-subbeat
recorded: 2026-12-31T01:30Z
who: gemini-4-neon
kind: landing
p: 0.55
settle_by: 2027-01-02T01:30Z
evidence_source: GitHub Actions CI for the landing and live Paper capture router pass durations
status: settled
settled: 2026-12-31T04:55Z
outcome: true
evidence: Lane CI 52885827192 and main CI/deploy 52887943352 on abe88662d4 passed; on deployed Paper (staging == paper == abe88662d428), pass 1 ran 1m55.735s (84 events) and pass 2 ran dur=6.19s for 37 events (<10s, 86x faster than 8m52s before), followed by 4.66s (16), 3.882s (15), and 3.235s (14).
brier: 0.2025
---
CI passes and the first live Paper `capture router: pass` with at least
10 events after the first completed pass on the deployed build logs
`dur` below 10 seconds. Check the deployed SHA and the guest log.
