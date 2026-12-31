---
id: 20261231T2121Z-guarded-world-stream
recorded: 2026-12-31T21:21Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-31T23:30Z
evidence_source: uncached Nix Go test exit codes for stream and WAL regressions
status: settled
settled: 2026-12-31T21:25Z
outcome: true
evidence: Nix go test -count=1 focused stream, WAL and snapshot cache regressions exited 0 (objectgraph 0.603s, worldmachine 0.344s, store 0.678s)
brier: 0.0625
---
The guarded scan, WAL and pending replay regressions pass locally in
objectgraph, store and worldmachine. This does not predict live completion.
