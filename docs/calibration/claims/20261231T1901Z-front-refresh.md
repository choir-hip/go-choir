---
id: 20261231T1901Z-front-refresh
recorded: 2026-12-31T19:01Z
who: implementation
kind: landing
p: 0.7
settle_by: 2027-01-02T19:01Z
evidence_source: first main CI run containing the Front refresh test
status: settled
settled: 2026-12-31T20:01Z
outcome: false
evidence: "Main run 53026560896 on af0efed05465 skipped the agentcore/textureowner matrix. The green verification on lane run 53024405330 does not satisfy this main-run prediction."
brier: 0.49
---
The first main CI run containing TestFrontRefresh will pass the agentcore
shard running it. A skipped or missing run cannot settle true.
