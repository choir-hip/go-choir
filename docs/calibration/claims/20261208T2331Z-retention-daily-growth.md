---
id: 20261208T2331Z-retention-daily-growth
recorded: 2026-12-08T23:31Z
who: builder-n3
kind: deploy
p: 0.1
settle_by: 2026-12-21T00:00Z
evidence_source: the paper's state file size from the snapshot producer's last_detail or the observability data volume line, two readings 7 days apart after the first full wake, compared with the 2.4 GiB a day recorded for 2026-11-23 to 2026-12-08; read by the orchestrator, not the author
status: open
---

Seven days after the first full daily retirement wake that follows the deploy of
lane k7-retention, the state file's growth over those seven days is under 2.0
GiB a day (a fall of one sixth or more from 2.4 GiB a day). The only new
retirement is completed carry slots past 30 days (584,462 entries, 13 percent of
run-memory rows on 2026-12-07, a one-off, then each day's slots as they cross 30
days); no event kind is newly retired. Freed pages are reused by new writes, but
the daily flow is mostly new rows of kinds this change leaves alone, so a fall of
this size is unlikely.

False if growth is 2.0 GiB a day or more, or if the file shrinks (it should not).
