---
id: 20261205T1120Z-a-browser-reaches-the-drill-computer-on-node-a
recorded: 2026-12-05T11:20Z
who: lead
kind: landing
p: 0.4
settle_by: 2026-12-06T06:00Z
evidence_source: a signed-in request for the drill account through the public staging address while its computer is placed on the site (status and body from the guest), and the site controller's log line for the forwarded request
status: settled
settled: 2026-12-05T12:00Z
outcome: true
evidence: commit ab85de27d deployed (main run 47513693120, deploy success); home's public forwarding key placed on Node A, Node A switched to a7a8aa359 and its controller restarted (it re-adopted the running guest, no reboot). At 11:59:07 UTC five requests with the drill account's key through the public staging address, naming its computer while placed on the site at epoch 5, answered 200 from the guest - changelog 24,448 bytes, desktop state, runtime census (generated 11:59:07 by the computer), the Autoradio sheet 145,509 bytes, trust - in 0.11 to 0.64 s. For the first 30 s after the controller's restart the site refused each forward with site_starting, as designed; the site's log shows those refusals and none after. No further code change.
brier: 0.36
---

After the signed forward lands and deploys, the forwarding public key is placed on Node A and Node A runs the same commit, a signed-in request for the drill account through the public staging address is answered by its computer running on Node A, with no further code change. False if it needs another landing. The path has only run against the test site route; real hosts have stopped every first run of a mover path so far.
