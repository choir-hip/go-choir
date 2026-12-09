---
id: 20261209T1620Z-supply-mails-first-day-after-the-cut
recorded: 2026-12-09T16:20Z
who: k7-alert-cut builder
kind: landing
p: 0.7
settle_by: 2026-12-11T18:00Z
evidence_source: the count of supply mails (subjects starting "model supply:", "still failing: model supply:", "recovered: model supply:" or "no longer observed (not a recovery): model supply:") accepted by maild in the host alert journal (`host-alerts: alerted|reminded|recovered|unobserved` lines of the go-choir-host-alerts unit) over the 24 hours after the deploy that carries the cut, read with journalctl on the host
status: open
---
In the 24 hours after the deploy carrying the cut (breaker trips no longer mail; model ids kept in supply mails), the host sends at most 10 supply mails in total (model-down opens, recovered, reminders, unobserved and spend), none of them for a breaker trip and none whose subject or body holds "[redacted]" in place of a model id. Expected 7 (3 opens, 3 recovered, 1 reminder); the day of 2026-12-09 showed 2 model-down incidents in 35 minutes and 5 trip mails that no longer go out. False if the count is 11 or more, or any such mail names a trip, or shows a blanked model id. Against: a bad provider day could take down more than 3 models, and each down incident mails an open and a recovery.
