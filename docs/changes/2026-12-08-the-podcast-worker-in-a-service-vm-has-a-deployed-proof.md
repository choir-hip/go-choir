---
date: 2026-12-08
title: The podcast worker in a service VM has a deployed proof script
class: yellow
---
What: `scripts/proofs/service-worker.sh` is the deployed proof of station W4 (section 13.5 of the service VM worker design), modelled on `scripts/proofs/service-vm.sh`: `--observe` (reads only), `--full --steps` (default 0,1,2,3,4,5,9; 6, 7 and 8 run after the lead's act) and `--selftest` (a fake ssh keyed by `# TAG:`, 60-odd cases, run by `scripts/gates` through `scripts/selftest-service-worker-proof`). It does the reads, the bounded restart of Node A's vmctl unit and one kill of the worker's Firecracker (the id is checked against `service:podcast-worker` first); it checks what the lead did (the deploy, the key file's owner and modes, Node B's host unit stopped, the key rotation, the old key refused with a decoded 401 or 403). Step 3 reads the platform's list of episodes and the stored transcript from corpusd on home (`/internal/platform/operator/podcasts/episodes`, `/internal/platform/podcast-transcript`; the public routes want an operator key the script does not hold) and records the episode, the audio seconds, the wall seconds (an upper bound) and the VM process's peak memory. Every verdict comes from a decoded answer: a missing, unreadable or short answer fails. The Mac worker's stopping is an attestation (`--mac-worker-stopped`), because nothing observes it from here.
Why: the design's W4 proof needs a rerunnable script that cannot pass on an absent answer; the first transcript from a service VM is its reading.
Proof: not proved on a host. The selftest passes locally; the script has not run against Node A (the worker is not declared yet; that is part 2, after W3).
Replaced: nothing.
Undo: revert; the script, its wrapper, its fixtures and the gate line go.
