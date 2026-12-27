---
id: 20261227T0955Z-exact3-content-identity
recorded: 2026-12-27T09:55Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-29T12:00Z
evidence_source: Moto screen captures, fixture byte counts and mount return codes from the pinned public provider
status: settled
settled: 2026-12-27T09:57Z
outcome: false
evidence: Moto returned -4 then -6 then 0 but A at seven days showed 700 instead of 840. The previous daily rate survived.
brier: 0.5625
---
Keep message identity stable and key widget identity by the downloaded bytes.
On the physical Moto, mounting B then a truncated A twice should reject both
bad frames while retaining B. Change the slider, then refresh valid A. Its
value should equal the selected day count times 120 in the same process.
