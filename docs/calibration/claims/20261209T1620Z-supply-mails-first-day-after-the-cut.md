---
id: 20261209T1620Z-supply-mails-first-day-after-the-cut
recorded: 2026-12-09T16:20Z
who: k7-alert-cut builder
kind: landing
p: 0.65
settle_by: 2026-12-11T18:00Z
evidence_source: the count of lines `host-alerts: (alerted|reminded|recovered|unobserved|combined): model supply:` (so "model supply:" qualifies every verb) in the journal of the go-choir-host-alerts unit over the 24 hours after the deploy that carries the cut, read with journalctl on the host (the paid-spend lines of the same unit, which read `model supply: paid spend` or `model supply: spend`, are counted separately and are not in the "at most 12")
status: open
---
In the 24 hours after the deploy carrying the cut (breaker trips no longer mail; model ids kept in supply mails), the host logs at most 12 supply mails of the model-down kind (opens, recovered, reminders, unobserved), none for a breaker trip and none whose title shows "[redacted]" in place of a model id. Expected 8: 2 reminders (the two model-down incidents already open on the host, mailed about 14:14 and 14:29 on 2026-12-09, are due within the day), 2 to 3 new opens, 2 to 3 recovered, and up to 2 recoveries of the old ones. The 35 minutes of 2026-12-09 showed 7 alerted mails (5 trips, 2 model-down) and 1 recovered. False if the count is 13 or more, or any such line names a trip or shows a blanked model id. Against: a bad provider day could take down more than 3 models, and each down incident mails an open and a recovery.
