---
id: 20261205T0650Z-node-a-switches-to-the-site-config
recorded: 2026-12-05T06:50Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-05T14:00Z
evidence_source: Node A after one activation of the site configuration built from the private branch at the home wiring's lane commit, with no rollback and no second attempt; on the host afterwards ssh still answers, no new failed unit, the tunnel interface is up with no peer, the relay and the site controller are active with the controller bound to the tunnel address, the backup server is active and the agents guest is running again
status: settled
settled: 2026-12-05T07:00Z
outcome: true
evidence: one activation at 06:58 UTC (tested first with a ten-minute automatic fall-back armed, then made the boot default as generation 79 with 78 kept), no second attempt. Afterwards on Node A: ssh answers, zero failed units, the tunnel interface up with no peer, the relay listening on the guests' five ports, the site controller in site mode bound to the tunnel address and saying it starts nothing without home's key, the module's own firewall table present with the controller's port admitted from home's tunnel address only, the backup server answering, and the agents guest running again (it was restarted once by the activation, as the dry run said).
brier: 0.1225
---

Node A takes the site configuration in one activation, with no rollback and no second attempt, and afterwards: ssh answers, no new failed unit, the tunnel interface is up with no peer, the relay and the site controller are active (the controller bound to the tunnel address), the backup server is active and the agents guest is running again.
