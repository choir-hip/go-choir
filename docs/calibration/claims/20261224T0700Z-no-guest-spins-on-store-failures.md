---
id: 20261224T0700Z-no-guest-spins-on-store-failures
recorded: 2026-12-24T07:00Z
who: claude-sonnet-5-6
kind: diagnosis
p: 0.8
settle_by: 2026-12-31T07:00Z
evidence_source: host CPU readings of guest VM processes and their guest consoles on Node A and Node B
status: open
---
No guest VM that runs a release holding the dispatcher's store backoff stays at
0.5 core or more for 10 minutes while its console prints dispatcher "store
failure" lines. True if at least one such guest prints those lines before
settle_by and none stays that busy; false if one does; lapsed if no guest on
the new release meets a store failure. The claim tests that the dispatcher's
immediate retry was the spin seen on d@e, not another loop beside it.
