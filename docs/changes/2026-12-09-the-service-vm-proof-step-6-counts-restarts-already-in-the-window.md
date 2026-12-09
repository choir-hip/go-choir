---
date: 2026-12-09
title: step 6 of the service VM proof counts the restarts the supervisor already holds
class: yellow
---
What: step 6 of `scripts/proofs/service-vm.sh` assumed an empty restart window and killed the probe four times, expecting the hold on the fourth. A deploy restarts the probe, so the window already held one restart and the hold came on the third kill (staging run 10). The step now reads `service_state.restarts` and home's clock through `PROOF_HOME_SQL` (one constant SELECT, the guards of `held_row`), counts the restarts inside the window, and kills (max - prior) times expecting a restart each time, then once more expecting the hold. The prior count is in the record. A prior count at the bound refuses before any kill ("already held, release it first"); an unreadable row fails before any kill. The bound (3 in one hour) is in the script and a selftest checks it against `internal/servicecontract/sql.go`. At the end the output says the probe is left held. Selftest cases: prior 0 (hold on kill 4), prior 1 (kill 3), prior 3 (refused, no kill), unreadable (fails, no kill).
Why: the proof's assumption was wrong; the supervisor's bound was right.
Proof: not proved on a deployed host. Local: `service-vm.sh --selftest`.
Not changed: `service-worker.sh` step 5 makes one kill and expects one restart; it fails if the window is already at the bound, which is correct but not named.
Replaced: the fixed four kills with the hold expected on the fourth.
Undo: revert the commit.
