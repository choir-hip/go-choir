---
date: 2026-12-08
title: the service VM proof waits for the supervisor's hold
class: yellow
---
What: on staging step 6 read home's log about 5 s after the fourth kill and found no SERVICE-HELD line; home logged it about 60 s after the kill, because the supervisor decides after two looks on 30 s ticks. The read raced the supervisor. Step 6 now watches the probe for `PROOF_HOLD_WAIT` seconds (default 150, three or more ticks) until both the log line and the held `service_state` row appear. Every look must find it stopped at the expected BootEpoch: a restart during the wait is a FAIL, never waited through. The same race was in the check after home's controller restart ("two supervisor ticks pass before the look" was one 5 s sleep, so a supervisor that restarted the probe later would not be seen); that check now looks at every poll for the whole wait.
Why: the service VM deployed proof cannot pass step 6 (lead, staging, 2026-12-08).
Proof: `scripts/proofs/service-vm.sh --selftest` cases `hold-late` (passes), `hold-never` (fails), `restart-in-wait` (fails). Not run against a host.
Replaced: the single read of the log and row after the fourth kill; the single look after home's restart.
Undo: revert the commit.
